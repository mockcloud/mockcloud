// invoke.go — the /_aws/execute-api/{apiId}/{stage}/{proxy+} data plane.
// Genuinely new mechanic: no prior art anywhere in this codebase's history
// (the deleted Node prototype only ever faked apiEndpoint/invokeUrl strings;
// it never actually invoked Lambda). Real AWS routes invoke traffic by Host
// header ({apiId}.execute-api.{region}.amazonaws.com), which can't work
// against local DNS — this follows LocalStack's own precedented path-based
// workaround instead.
package apigatewayv2

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
)

var invokeRe = regexp.MustCompile(`^/_aws/execute-api/([^/]+)/([^/]+)(/.*)?$`)

// invokeArnRe pulls the Lambda function ARN out of the Terraform-provider-
// computed invoke ARN: arn:aws:apigateway:{region}:lambda:path/2015-03-31/
// functions/{function_arn}/invocations.
var invokeArnRe = regexp.MustCompile(`/functions/([^/]+)/invocations$`)

// functionNameFromInvokeArn extracts the bare Lambda function name. The
// captured segment is itself a full function ARN, so take its last
// ':'-delimited segment — same idiom dispatch.go uses for SNS/S3 notification
// targets. Parsed fresh on every invocation rather than cached on the
// Integration at create time: anything not part of the AWS wire shape needs
// a json:"-" tag to avoid being echoed back to clients, which would come
// back blank after a snapshot export/import round-trip and silently break
// invocation.
func functionNameFromInvokeArn(uri string) string {
	m := invokeArnRe.FindStringSubmatch(uri)
	if m == nil {
		return ""
	}
	parts := strings.Split(m[1], ":")
	return parts[len(parts)-1]
}

type proxyEventV2 struct {
	Version         string              `json:"version"`
	RouteKey        string              `json:"routeKey"`
	RawPath         string              `json:"rawPath"`
	RawQueryString  string              `json:"rawQueryString"`
	Cookies         []string            `json:"cookies,omitempty"`
	Headers         map[string]string   `json:"headers"`
	RequestContext  proxyRequestContext `json:"requestContext"`
	Body            string              `json:"body,omitempty"`
	IsBase64Encoded bool                `json:"isBase64Encoded"`
}

type proxyRequestContext struct {
	AccountId  string    `json:"accountId"`
	ApiId      string    `json:"apiId"`
	DomainName string    `json:"domainName"`
	Http       proxyHTTP `json:"http"`
	RequestId  string    `json:"requestId"`
	RouteKey   string    `json:"routeKey"`
	Stage      string    `json:"stage"`
	Time       string    `json:"time"`
	TimeEpoch  int64     `json:"timeEpoch"`
}

type proxyHTTP struct {
	Method    string `json:"method"`
	Path      string `json:"path"`
	Protocol  string `json:"protocol"`
	SourceIp  string `json:"sourceIp"`
	UserAgent string `json:"userAgent"`
}

func (svc *Service) handleInvoke(w http.ResponseWriter, r *httpapi.Request) {
	m := invokeRe.FindStringSubmatch(r.URL.EscapedPath())
	// apiId/stageName are URL-decoded — stage names like "$default" may arrive
	// percent-encoded ("%24default") even though the same value is stored
	// literally from a JSON request body at create time. proxyPath is left
	// as-is: real API Gateway's rawPath preserves the request's raw encoding.
	apiId, stageName, proxyPath := pathParam(m[1]), pathParam(m[2]), m[3]
	if proxyPath == "" {
		proxyPath = "/"
	}

	// One locked lookup (must not block — no I/O/process-spawn under
	// Store.With): resolve api → stage → route ($default fallback) →
	// integration → function name.
	var functionName, routeKey string
	var notFound bool
	svc.st.With(func(s *state.State) {
		api := s.ApiGatewayV2.Apis[apiId]
		if api == nil || api.Stages[stageName] == nil {
			notFound = true
			return
		}
		exactKey := r.Method + " " + proxyPath
		var route *state.Route
		for _, rt := range api.Routes {
			if rt.RouteKey == exactKey {
				route = rt
				break
			}
		}
		if route == nil {
			for _, rt := range api.Routes {
				if rt.RouteKey == "$default" {
					route = rt
					break
				}
			}
		}
		if route == nil {
			notFound = true
			return
		}
		integrationId := strings.TrimPrefix(route.Target, "integrations/")
		integ := api.Integrations[integrationId]
		if integ == nil {
			notFound = true
			return
		}
		routeKey = route.RouteKey
		functionName = functionNameFromInvokeArn(integ.IntegrationUri)
	})
	if notFound {
		writeGatewayMessage(w, 404, "Not Found")
		return
	}
	if functionName == "" {
		// Integration exists but its integrationUri didn't parse into a
		// Lambda function — a misconfigured integration, not a missing one.
		writeGatewayMessage(w, 502, "Internal Server Error")
		return
	}

	requestID := state.RandomID(36)
	now := state.NowMs()

	sourceIP := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		sourceIP = host
	}

	headers := map[string]string{}
	var cookies []string
	for k, vals := range r.Header {
		if strings.EqualFold(k, "Cookie") {
			for _, v := range vals {
				for _, c := range strings.Split(v, "; ") {
					if c != "" {
						cookies = append(cookies, c)
					}
				}
			}
			continue
		}
		headers[strings.ToLower(k)] = strings.Join(vals, ", ")
	}

	event := proxyEventV2{
		Version:        "2.0",
		RouteKey:       routeKey,
		RawPath:        proxyPath,
		RawQueryString: r.URL.RawQuery,
		Cookies:        cookies,
		Headers:        headers,
		RequestContext: proxyRequestContext{
			AccountId:  "000000000000",
			ApiId:      apiId,
			DomainName: r.Host,
			Http: proxyHTTP{
				Method:    r.Method,
				Path:      proxyPath,
				Protocol:  r.Proto,
				SourceIp:  sourceIP,
				UserAgent: r.Header.Get("User-Agent"),
			},
			RequestId: requestID,
			RouteKey:  routeKey,
			Stage:     stageName,
			Time:      state.ISO(now),
			TimeEpoch: now,
		},
		Body: string(r.RawBody),
	}
	eventJSON := string(respond.Marshal(event))

	// Synchronous — the first caller of Invoke in this codebase that actually
	// needs the Outcome to build a real response, unlike every existing
	// fan-out caller (EventBridge/SNS/SES/S3), which fires-and-forgets.
	// source="aws-api" matches the raw Lambda Invoke API's own tag, exempting
	// HTTP-API-triggered invocations from the internal re-entrancy budget —
	// this is an external front door, not an internal fan-out cascade.
	outcome := svc.lambdaSvc.Invoke(functionName, eventJSON, "aws-api", requestID)

	status := mapLambdaResponse(w, outcome.Error, outcome.Result)
	svc.st.With(func(s *state.State) {
		s.AddTrail(map[string]any{
			"method": r.Method, "path": "/_aws/execute-api/" + apiId + "/" + stageName + proxyPath,
			"status": status, "latency": outcome.Duration,
		})
	})
}

// mapLambdaResponse maps a Lambda Outcome onto an AWS_PROXY v2.0 HTTP
// response. Raw writes only (w.Header/WriteHeader/Write) — never
// respond.JSON, which hard-codes Content-Type and injects an
// x-amzn-RequestId header, wrong for a Lambda-authored body/headers that
// must pass through verbatim. Returns the status code actually written, for
// the caller's trail entry.
func mapLambdaResponse(w http.ResponseWriter, errStr, result string) int {
	if errStr != "" {
		writeGatewayMessage(w, 502, "Internal Server Error")
		return 502
	}

	dec := json.NewDecoder(strings.NewReader(result))
	dec.UseNumber()
	var parsed map[string]any
	if err := dec.Decode(&parsed); err != nil {
		writeGatewayMessage(w, 502, "Internal Server Error")
		return 502
	}
	scNum, ok := parsed["statusCode"].(json.Number)
	if !ok {
		writeGatewayMessage(w, 502, "Internal Server Error")
		return 502
	}
	statusCode, err := scNum.Int64()
	if err != nil {
		writeGatewayMessage(w, 502, "Internal Server Error")
		return 502
	}

	if hdrs, ok := parsed["headers"].(map[string]any); ok {
		for k, v := range hdrs {
			if sv, ok := v.(string); ok {
				w.Header().Set(k, sv)
			}
		}
	}
	if cookies, ok := parsed["cookies"].([]any); ok {
		for _, c := range cookies {
			if sv, ok := c.(string); ok {
				w.Header().Add("Set-Cookie", sv)
			}
		}
	}

	body, _ := parsed["body"].(string)
	isB64, _ := parsed["isBase64Encoded"].(bool)
	if isB64 {
		if decoded, err := base64.StdEncoding.DecodeString(body); err == nil {
			w.WriteHeader(int(statusCode))
			_, _ = w.Write(decoded)
			return int(statusCode)
		}
	}
	w.WriteHeader(int(statusCode))
	_, _ = w.Write([]byte(body))
	return int(statusCode)
}

func writeGatewayMessage(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(respond.Marshal(map[string]string{"message": message}))
}
