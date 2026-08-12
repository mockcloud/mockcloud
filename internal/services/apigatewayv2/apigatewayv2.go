// Package apigatewayv2 mocks Amazon API Gateway v2 (HTTP APIs): the
// management API (/v2/apis/...) here, and the invoke/data-plane
// (/_aws/execute-api/...) in invoke.go. Brand-new service — no Node-era
// shape to port. A Node-era prototype existed once (src/services/
// apigatewayv2.js) but was deleted before the Go migration and never
// restored, and it only ever faked the management API's response fields;
// it never actually routed a request into Lambda. Field names below follow
// the real AWS API Gateway v2 wire shape directly (camelCase — unlike most
// other AWS APIs mocked in this codebase, this is a genuine AWS quirk, not
// a mistake).
package apigatewayv2

import (
	"net/http"
	"net/url"
	"regexp"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/services/lambda"
	"github.com/mockcloud/mockcloud/internal/state"
	"github.com/mockcloud/mockcloud/internal/store"
)

// pathParam URL-decodes a captured path segment — needed for stage names
// like "$default", which AWS SDKs/Terraform's provider send percent-encoded
// (%24default) on the wire even though the same value arrives literally
// ("$default") in a JSON request body at create time. Harmless no-op for the
// hex-only generated IDs (api/integration/route).
func pathParam(s string) string {
	if v, err := url.PathUnescape(s); err == nil {
		return v
	}
	return s
}

type Service struct {
	st        *store.Store
	lambdaSvc *lambda.Service
}

func New(st *store.Store, lambdaSvc *lambda.Service) *Service {
	return &Service{st: st, lambdaSvc: lambdaSvc}
}

var (
	apisRe            = regexp.MustCompile(`^/v2/apis$`)
	apiItemRe         = regexp.MustCompile(`^/v2/apis/([^/]+)$`)
	integrationsRe    = regexp.MustCompile(`^/v2/apis/([^/]+)/integrations$`)
	integrationItemRe = regexp.MustCompile(`^/v2/apis/([^/]+)/integrations/([^/]+)$`)
	routesRe          = regexp.MustCompile(`^/v2/apis/([^/]+)/routes$`)
	routeItemRe       = regexp.MustCompile(`^/v2/apis/([^/]+)/routes/([^/]+)$`)
	stagesRe          = regexp.MustCompile(`^/v2/apis/([^/]+)/stages$`)
	stageItemRe       = regexp.MustCompile(`^/v2/apis/([^/]+)/stages/([^/]+)$`)
)

func (svc *Service) Handler(w http.ResponseWriter, r *httpapi.Request) {
	path := r.URL.EscapedPath()
	if invokeRe.MatchString(path) {
		svc.handleInvoke(w, r)
		return
	}

	method := r.Method
	switch {
	case method == "POST" && apisRe.MatchString(path):
		svc.createApi(w, r)
	case method == "GET" && apiItemRe.MatchString(path):
		svc.getApi(w, r, pathParam(apiItemRe.FindStringSubmatch(path)[1]))
	case (method == "PATCH" || method == "PUT") && apiItemRe.MatchString(path):
		svc.updateApi(w, r, pathParam(apiItemRe.FindStringSubmatch(path)[1]))
	case method == "DELETE" && apiItemRe.MatchString(path):
		svc.deleteApi(w, r, pathParam(apiItemRe.FindStringSubmatch(path)[1]))

	case method == "POST" && integrationsRe.MatchString(path):
		svc.createIntegration(w, r, pathParam(integrationsRe.FindStringSubmatch(path)[1]))
	case method == "GET" && integrationItemRe.MatchString(path):
		m := integrationItemRe.FindStringSubmatch(path)
		svc.getIntegration(w, r, pathParam(m[1]), pathParam(m[2]))
	case (method == "PATCH" || method == "PUT") && integrationItemRe.MatchString(path):
		m := integrationItemRe.FindStringSubmatch(path)
		svc.updateIntegration(w, r, pathParam(m[1]), pathParam(m[2]))
	case method == "DELETE" && integrationItemRe.MatchString(path):
		m := integrationItemRe.FindStringSubmatch(path)
		svc.deleteIntegration(w, r, pathParam(m[1]), pathParam(m[2]))

	case method == "POST" && routesRe.MatchString(path):
		svc.createRoute(w, r, pathParam(routesRe.FindStringSubmatch(path)[1]))
	case method == "GET" && routeItemRe.MatchString(path):
		m := routeItemRe.FindStringSubmatch(path)
		svc.getRoute(w, r, pathParam(m[1]), pathParam(m[2]))
	case (method == "PATCH" || method == "PUT") && routeItemRe.MatchString(path):
		m := routeItemRe.FindStringSubmatch(path)
		svc.updateRoute(w, r, pathParam(m[1]), pathParam(m[2]))
	case method == "DELETE" && routeItemRe.MatchString(path):
		m := routeItemRe.FindStringSubmatch(path)
		svc.deleteRoute(w, r, pathParam(m[1]), pathParam(m[2]))

	case method == "POST" && stagesRe.MatchString(path):
		svc.createStage(w, r, pathParam(stagesRe.FindStringSubmatch(path)[1]))
	case method == "GET" && stageItemRe.MatchString(path):
		m := stageItemRe.FindStringSubmatch(path)
		svc.getStage(w, r, pathParam(m[1]), pathParam(m[2]))
	case (method == "PATCH" || method == "PUT") && stageItemRe.MatchString(path):
		m := stageItemRe.FindStringSubmatch(path)
		svc.updateStage(w, r, pathParam(m[1]), pathParam(m[2]))
	case method == "DELETE" && stageItemRe.MatchString(path):
		m := stageItemRe.FindStringSubmatch(path)
		svc.deleteStage(w, r, pathParam(m[1]), pathParam(m[2]))

	default:
		respond.ErrorJSON(w, 404, "NotFoundException", "Unknown API Gateway v2 operation: "+method+" "+path)
	}
}

// ── response builders — shared verbatim between Create and Get handlers ────

func apiJSON(api *state.Api) map[string]any {
	return map[string]any{
		"apiId":                     api.ApiId,
		"name":                      api.Name,
		"protocolType":              api.ProtocolType,
		"apiEndpoint":               api.ApiEndpoint,
		"routeSelectionExpression":  api.RouteSelectionExpression,
		"apiKeySelectionExpression": api.ApiKeySelectionExpression,
		"disableExecuteApiEndpoint": api.DisableExecuteApiEndpoint,
		"tags":                      api.Tags,
		"createdDate":               state.ISO(api.Created),
	}
}

func integrationJSON(i *state.Integration) map[string]any {
	return map[string]any{
		"integrationId":        i.IntegrationId,
		"integrationType":      i.IntegrationType,
		"integrationUri":       i.IntegrationUri,
		"integrationMethod":    i.IntegrationMethod,
		"payloadFormatVersion": i.PayloadFormatVersion,
		"connectionType":       i.ConnectionType,
		"timeoutInMillis":      i.TimeoutInMillis,
	}
}

func routeJSON(rt *state.Route) map[string]any {
	return map[string]any{
		"routeId":           rt.RouteId,
		"routeKey":          rt.RouteKey,
		"target":            rt.Target,
		"authorizationType": rt.AuthorizationType,
		"apiKeyRequired":    rt.ApiKeyRequired,
	}
}

func stageJSON(s *state.Stage) map[string]any {
	return map[string]any{
		"stageName":    s.StageName,
		"autoDeploy":   s.AutoDeploy,
		"deploymentId": s.DeploymentId,
		"createdDate":  state.ISO(s.Created),
	}
}

// ── Api ──────────────────────────────────────────────────────────────────

func (svc *Service) createApi(w http.ResponseWriter, r *httpapi.Request) {
	body := r.ParsedBody
	name := httpapi.Str(body, "name")
	protocolType := httpapi.Str(body, "protocolType")
	if name == "" || protocolType == "" {
		respond.ErrorJSON(w, 400, "BadRequestException", "name and protocolType are required")
		return
	}
	routeSelectionExpression := httpapi.Str(body, "routeSelectionExpression")
	if routeSelectionExpression == "" && protocolType == "HTTP" {
		routeSelectionExpression = "$request.method $request.path"
	}
	tags := map[string]string{}
	if tm, ok := body["tags"].(map[string]any); ok {
		for k, v := range tm {
			if sv, ok := v.(string); ok {
				tags[k] = sv
			}
		}
	}

	apiKeySelectionExpression := httpapi.Str(body, "apiKeySelectionExpression")
	if apiKeySelectionExpression == "" {
		apiKeySelectionExpression = "$request.header.x-api-key"
	}

	apiId := state.RandomID(10)
	api := &state.Api{
		ApiId:                     apiId,
		Name:                      name,
		ProtocolType:              protocolType,
		ApiEndpoint:               "http://" + r.Host + "/_aws/execute-api/" + apiId,
		RouteSelectionExpression:  routeSelectionExpression,
		ApiKeySelectionExpression: apiKeySelectionExpression,
		Tags:                      tags,
		Created:                   state.NowMs(),
		Integrations:              map[string]*state.Integration{},
		Routes:                    map[string]*state.Route{},
		Stages:                    map[string]*state.Stage{},
	}
	svc.st.With(func(s *state.State) {
		s.ApiGatewayV2.Apis[apiId] = api
		s.AddTrail(map[string]any{"method": "POST", "path": "/v2/apis", "status": 201, "latency": 3})
	})
	respond.JSON(w, 201, apiJSON(api))
}

func (svc *Service) getApi(w http.ResponseWriter, r *httpapi.Request, apiId string) {
	var api *state.Api
	svc.st.With(func(s *state.State) { api = s.ApiGatewayV2.Apis[apiId] })
	if api == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	respond.JSON(w, 200, apiJSON(api))
}

// updateApi applies a partial update (PATCH/PUT semantics — only present
// fields change) — real AWS Terraform providers call this on refresh-
// detected drift for any field the server didn't already report, e.g.
// apiKeySelectionExpression's server-side default.
func (svc *Service) updateApi(w http.ResponseWriter, r *httpapi.Request, apiId string) {
	body := r.ParsedBody
	var api *state.Api
	svc.st.With(func(s *state.State) {
		api = s.ApiGatewayV2.Apis[apiId]
		if api == nil {
			return
		}
		if v := httpapi.Str(body, "name"); v != "" {
			api.Name = v
		}
		if v := httpapi.Str(body, "routeSelectionExpression"); v != "" {
			api.RouteSelectionExpression = v
		}
		if v := httpapi.Str(body, "apiKeySelectionExpression"); v != "" {
			api.ApiKeySelectionExpression = v
		}
		if v, ok := body["disableExecuteApiEndpoint"].(bool); ok {
			api.DisableExecuteApiEndpoint = v
		}
		if tm, ok := body["tags"].(map[string]any); ok {
			for k, v := range tm {
				if sv, ok := v.(string); ok {
					api.Tags[k] = sv
				}
			}
		}
		s.AddTrail(map[string]any{"method": "PATCH", "path": "/v2/apis/" + apiId, "status": 200, "latency": 3})
	})
	if api == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	respond.JSON(w, 200, apiJSON(api))
}

func (svc *Service) deleteApi(w http.ResponseWriter, r *httpapi.Request, apiId string) {
	var found bool
	svc.st.With(func(s *state.State) {
		if s.ApiGatewayV2.Apis[apiId] == nil {
			return
		}
		delete(s.ApiGatewayV2.Apis, apiId)
		found = true
		s.AddTrail(map[string]any{"method": "DELETE", "path": "/v2/apis/" + apiId, "status": 204, "latency": 2})
	})
	if !found {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	w.WriteHeader(204)
}

// ── Integration ──────────────────────────────────────────────────────────

func (svc *Service) createIntegration(w http.ResponseWriter, r *httpapi.Request, apiId string) {
	body := r.ParsedBody
	integrationType := httpapi.Str(body, "integrationType")
	if integrationType == "" {
		respond.ErrorJSON(w, 400, "BadRequestException", "integrationType is required")
		return
	}
	integrationMethod := httpapi.Str(body, "integrationMethod")
	if integrationMethod == "" {
		integrationMethod = "POST"
	}
	connectionType := httpapi.Str(body, "connectionType")
	if connectionType == "" {
		connectionType = "INTERNET"
	}
	timeout := 30000
	if v, ok := httpapi.Num(body, "timeoutInMillis"); ok {
		timeout = int(v)
	}
	integ := &state.Integration{
		IntegrationId:        state.RandomID(8),
		IntegrationType:      integrationType,
		IntegrationUri:       httpapi.Str(body, "integrationUri"),
		IntegrationMethod:    integrationMethod,
		PayloadFormatVersion: httpapi.Str(body, "payloadFormatVersion"),
		ConnectionType:       connectionType,
		TimeoutInMillis:      timeout,
	}

	var api *state.Api
	svc.st.With(func(s *state.State) {
		api = s.ApiGatewayV2.Apis[apiId]
		if api == nil {
			return
		}
		api.Integrations[integ.IntegrationId] = integ
		s.AddTrail(map[string]any{"method": "POST", "path": "/v2/apis/" + apiId + "/integrations", "status": 201, "latency": 3})
	})
	if api == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	respond.JSON(w, 201, integrationJSON(integ))
}

func (svc *Service) getIntegration(w http.ResponseWriter, r *httpapi.Request, apiId, integrationId string) {
	var integ *state.Integration
	svc.st.With(func(s *state.State) {
		if api := s.ApiGatewayV2.Apis[apiId]; api != nil {
			integ = api.Integrations[integrationId]
		}
	})
	if integ == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Integration identifier specified "+integrationId)
		return
	}
	respond.JSON(w, 200, integrationJSON(integ))
}

func (svc *Service) updateIntegration(w http.ResponseWriter, r *httpapi.Request, apiId, integrationId string) {
	body := r.ParsedBody
	var integ *state.Integration
	var apiFound bool
	svc.st.With(func(s *state.State) {
		api := s.ApiGatewayV2.Apis[apiId]
		if api == nil {
			return
		}
		apiFound = true
		integ = api.Integrations[integrationId]
		if integ == nil {
			return
		}
		if v := httpapi.Str(body, "integrationType"); v != "" {
			integ.IntegrationType = v
		}
		if v := httpapi.Str(body, "integrationUri"); v != "" {
			integ.IntegrationUri = v
		}
		if v := httpapi.Str(body, "integrationMethod"); v != "" {
			integ.IntegrationMethod = v
		}
		if v := httpapi.Str(body, "payloadFormatVersion"); v != "" {
			integ.PayloadFormatVersion = v
		}
		if v := httpapi.Str(body, "connectionType"); v != "" {
			integ.ConnectionType = v
		}
		if v, ok := httpapi.Num(body, "timeoutInMillis"); ok {
			integ.TimeoutInMillis = int(v)
		}
		s.AddTrail(map[string]any{"method": "PATCH", "path": "/v2/apis/" + apiId + "/integrations/" + integrationId, "status": 200, "latency": 3})
	})
	if !apiFound {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	if integ == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Integration identifier specified "+integrationId)
		return
	}
	respond.JSON(w, 200, integrationJSON(integ))
}

func (svc *Service) deleteIntegration(w http.ResponseWriter, r *httpapi.Request, apiId, integrationId string) {
	var found bool
	svc.st.With(func(s *state.State) {
		api := s.ApiGatewayV2.Apis[apiId]
		if api == nil || api.Integrations[integrationId] == nil {
			return
		}
		delete(api.Integrations, integrationId)
		found = true
		s.AddTrail(map[string]any{"method": "DELETE", "path": "/v2/apis/" + apiId + "/integrations/" + integrationId, "status": 204, "latency": 2})
	})
	if !found {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Integration identifier specified "+integrationId)
		return
	}
	w.WriteHeader(204)
}

// ── Route ────────────────────────────────────────────────────────────────

func (svc *Service) createRoute(w http.ResponseWriter, r *httpapi.Request, apiId string) {
	body := r.ParsedBody
	routeKey := httpapi.Str(body, "routeKey")
	if routeKey == "" {
		respond.ErrorJSON(w, 400, "BadRequestException", "routeKey is required")
		return
	}
	authorizationType := httpapi.Str(body, "authorizationType")
	if authorizationType == "" {
		authorizationType = "NONE"
	}
	apiKeyRequired, _ := body["apiKeyRequired"].(bool)

	rt := &state.Route{
		RouteId:           state.RandomID(8),
		RouteKey:          routeKey,
		Target:            httpapi.Str(body, "target"),
		AuthorizationType: authorizationType,
		ApiKeyRequired:    apiKeyRequired,
	}

	var api *state.Api
	svc.st.With(func(s *state.State) {
		api = s.ApiGatewayV2.Apis[apiId]
		if api == nil {
			return
		}
		api.Routes[rt.RouteId] = rt
		s.AddTrail(map[string]any{"method": "POST", "path": "/v2/apis/" + apiId + "/routes", "status": 201, "latency": 3})
	})
	if api == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	respond.JSON(w, 201, routeJSON(rt))
}

func (svc *Service) getRoute(w http.ResponseWriter, r *httpapi.Request, apiId, routeId string) {
	var rt *state.Route
	svc.st.With(func(s *state.State) {
		if api := s.ApiGatewayV2.Apis[apiId]; api != nil {
			rt = api.Routes[routeId]
		}
	})
	if rt == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Route identifier specified "+routeId)
		return
	}
	respond.JSON(w, 200, routeJSON(rt))
}

func (svc *Service) updateRoute(w http.ResponseWriter, r *httpapi.Request, apiId, routeId string) {
	body := r.ParsedBody
	var rt *state.Route
	var apiFound bool
	svc.st.With(func(s *state.State) {
		api := s.ApiGatewayV2.Apis[apiId]
		if api == nil {
			return
		}
		apiFound = true
		rt = api.Routes[routeId]
		if rt == nil {
			return
		}
		if v := httpapi.Str(body, "routeKey"); v != "" {
			rt.RouteKey = v
		}
		if v := httpapi.Str(body, "target"); v != "" {
			rt.Target = v
		}
		if v := httpapi.Str(body, "authorizationType"); v != "" {
			rt.AuthorizationType = v
		}
		if v, ok := body["apiKeyRequired"].(bool); ok {
			rt.ApiKeyRequired = v
		}
		s.AddTrail(map[string]any{"method": "PATCH", "path": "/v2/apis/" + apiId + "/routes/" + routeId, "status": 200, "latency": 3})
	})
	if !apiFound {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	if rt == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Route identifier specified "+routeId)
		return
	}
	respond.JSON(w, 200, routeJSON(rt))
}

func (svc *Service) deleteRoute(w http.ResponseWriter, r *httpapi.Request, apiId, routeId string) {
	var found bool
	svc.st.With(func(s *state.State) {
		api := s.ApiGatewayV2.Apis[apiId]
		if api == nil || api.Routes[routeId] == nil {
			return
		}
		delete(api.Routes, routeId)
		found = true
		s.AddTrail(map[string]any{"method": "DELETE", "path": "/v2/apis/" + apiId + "/routes/" + routeId, "status": 204, "latency": 2})
	})
	if !found {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Route identifier specified "+routeId)
		return
	}
	w.WriteHeader(204)
}

// ── Stage (keyed by name, not a generated id — matches how AWS addresses it) ─

func (svc *Service) createStage(w http.ResponseWriter, r *httpapi.Request, apiId string) {
	body := r.ParsedBody
	stageName := httpapi.Str(body, "stageName")
	if stageName == "" {
		respond.ErrorJSON(w, 400, "BadRequestException", "stageName is required")
		return
	}
	autoDeploy, _ := body["autoDeploy"].(bool)
	stg := &state.Stage{StageName: stageName, AutoDeploy: autoDeploy, Created: state.NowMs()}

	var api *state.Api
	var conflict bool
	svc.st.With(func(s *state.State) {
		api = s.ApiGatewayV2.Apis[apiId]
		if api == nil {
			return
		}
		if api.Stages[stageName] != nil {
			conflict = true
			return
		}
		api.Stages[stageName] = stg
		s.AddTrail(map[string]any{"method": "POST", "path": "/v2/apis/" + apiId + "/stages", "status": 201, "latency": 3})
	})
	if api == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	if conflict {
		respond.ErrorJSON(w, 409, "ConflictException", "Stage already exists: "+stageName)
		return
	}
	respond.JSON(w, 201, stageJSON(stg))
}

func (svc *Service) getStage(w http.ResponseWriter, r *httpapi.Request, apiId, stageName string) {
	var stg *state.Stage
	svc.st.With(func(s *state.State) {
		if api := s.ApiGatewayV2.Apis[apiId]; api != nil {
			stg = api.Stages[stageName]
		}
	})
	if stg == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Stage identifier specified "+stageName)
		return
	}
	respond.JSON(w, 200, stageJSON(stg))
}

func (svc *Service) updateStage(w http.ResponseWriter, r *httpapi.Request, apiId, stageName string) {
	body := r.ParsedBody
	var stg *state.Stage
	var apiFound bool
	svc.st.With(func(s *state.State) {
		api := s.ApiGatewayV2.Apis[apiId]
		if api == nil {
			return
		}
		apiFound = true
		stg = api.Stages[stageName]
		if stg == nil {
			return
		}
		if v, ok := body["autoDeploy"].(bool); ok {
			stg.AutoDeploy = v
		}
		s.AddTrail(map[string]any{"method": "PATCH", "path": "/v2/apis/" + apiId + "/stages/" + stageName, "status": 200, "latency": 3})
	})
	if !apiFound {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid API identifier specified "+apiId)
		return
	}
	if stg == nil {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Stage identifier specified "+stageName)
		return
	}
	respond.JSON(w, 200, stageJSON(stg))
}

func (svc *Service) deleteStage(w http.ResponseWriter, r *httpapi.Request, apiId, stageName string) {
	var found bool
	svc.st.With(func(s *state.State) {
		api := s.ApiGatewayV2.Apis[apiId]
		if api == nil || api.Stages[stageName] == nil {
			return
		}
		delete(api.Stages, stageName)
		found = true
		s.AddTrail(map[string]any{"method": "DELETE", "path": "/v2/apis/" + apiId + "/stages/" + stageName, "status": 204, "latency": 2})
	})
	if !found {
		respond.ErrorJSON(w, 404, "NotFoundException", "Invalid Stage identifier specified "+stageName)
		return
	}
	w.WriteHeader(204)
}
