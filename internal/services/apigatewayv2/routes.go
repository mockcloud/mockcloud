// /mockcloud/apigatewayv2/* console routes. Mirrors ec2/routes.go's working
// pattern (constructed in main.go, wired into the shared control-plane
// router) rather than the aspirational one some other services have (SNS/
// SQS/EventBridge ship UI pages with no matching routes.go at all, so those
// calls 404 against a real running server).
package apigatewayv2

import (
	"net/http"
	"sort"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
)

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (svc *Service) RegisterUIRoutes(add func(method, pattern string, h func(http.ResponseWriter, *httpapi.Request))) {

	add("GET", "/mockcloud/apigatewayv2/apis", func(w http.ResponseWriter, r *httpapi.Request) {
		list := []map[string]any{}
		svc.st.With(func(s *state.State) {
			for _, id := range sortedKeys(s.ApiGatewayV2.Apis) {
				api := s.ApiGatewayV2.Apis[id]
				list = append(list, map[string]any{
					"apiId":            api.ApiId,
					"name":             api.Name,
					"protocolType":     api.ProtocolType,
					"apiEndpoint":      api.ApiEndpoint,
					"createdDate":      state.ISO(api.Created),
					"integrationCount": len(api.Integrations),
					"routeCount":       len(api.Routes),
					"stageCount":       len(api.Stages),
				})
			}
		})
		respond.JSON(w, 200, map[string]any{"apis": list})
	})

	add("GET", "/mockcloud/apigatewayv2/apis/:apiId", func(w http.ResponseWriter, r *httpapi.Request) {
		apiId := r.Params["apiId"]
		var detail map[string]any
		svc.st.With(func(s *state.State) {
			api := s.ApiGatewayV2.Apis[apiId]
			if api == nil {
				return
			}
			integrations := []map[string]any{}
			for _, id := range sortedKeys(api.Integrations) {
				integrations = append(integrations, integrationJSON(api.Integrations[id]))
			}
			routes := []map[string]any{}
			for _, id := range sortedKeys(api.Routes) {
				routes = append(routes, routeJSON(api.Routes[id]))
			}
			stages := []map[string]any{}
			for _, name := range sortedKeys(api.Stages) {
				stages = append(stages, stageJSON(api.Stages[name]))
			}
			detail = apiJSON(api)
			detail["integrations"] = integrations
			detail["routes"] = routes
			detail["stages"] = stages
		})
		if detail == nil {
			respond.ErrorJSON(w, 404, "NotFound", "API not found: "+apiId)
			return
		}
		respond.JSON(w, 200, detail)
	})

	add("DELETE", "/mockcloud/apigatewayv2/apis/:apiId", func(w http.ResponseWriter, r *httpapi.Request) {
		apiId := r.Params["apiId"]
		var found bool
		svc.st.With(func(s *state.State) {
			if s.ApiGatewayV2.Apis[apiId] == nil {
				return
			}
			delete(s.ApiGatewayV2.Apis, apiId)
			found = true
			s.AddTrail(map[string]any{"method": "DELETE", "path": "/apigatewayv2/apis/" + apiId, "status": 200, "latency": 2})
		})
		if !found {
			respond.ErrorJSON(w, 404, "NotFound", "API not found: "+apiId)
			return
		}
		respond.JSON(w, 200, map[string]any{"deleted": true, "apiId": apiId})
	})
}
