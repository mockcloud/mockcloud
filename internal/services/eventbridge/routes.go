// /mockcloud/eventbridge/* UI routes — port of src/routes/eventbridge.js.
package eventbridge

import (
	"net/http"
	"sort"
	"strconv"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
)

func (svc *Service) RegisterUIRoutes(add func(method, pattern string, h func(http.ResponseWriter, *httpapi.Request))) {
	byName := func(list []map[string]any) {
		sort.Slice(list, func(i, j int) bool { return list[i]["name"].(string) < list[j]["name"].(string) })
	}

	add("GET", "/mockcloud/eventbridge/buses", func(w http.ResponseWriter, r *httpapi.Request) {
		buses := []map[string]any{}
		svc.st.With(func(s *state.State) {
			for _, b := range s.EventBridge.Buses {
				buses = append(buses, map[string]any{"name": b.Name, "ruleCount": len(b.Rules)})
			}
		})
		byName(buses)
		respond.JSON(w, 200, map[string]any{"buses": buses})
	})

	add("GET", "/mockcloud/eventbridge/buses/:bus/rules", func(w http.ResponseWriter, r *httpapi.Request) {
		rules := []map[string]any{}
		found := false
		svc.st.With(func(s *state.State) {
			bus := s.EventBridge.Buses[r.Params["bus"]]
			if bus == nil {
				return
			}
			found = true
			for _, rule := range bus.Rules {
				rules = append(rules, map[string]any{
					"name": rule.Name, "arn": rule.Arn, "state": rule.State,
					"scheduleExpression": rule.ScheduleExpression,
					"eventPattern":       rule.EventPattern,
					"targetCount":        len(rule.Targets),
					"created":            rule.Created,
				})
			}
		})
		if !found {
			respond.ErrorJSON(w, 404, "NotFound", "Bus not found")
			return
		}
		byName(rules)
		respond.JSON(w, 200, map[string]any{"rules": rules})
	})

	add("DELETE", "/mockcloud/eventbridge/buses/:bus/rules/:name", func(w http.ResponseWriter, r *httpapi.Request) {
		name := r.Params["name"]
		missing := ""
		svc.st.With(func(s *state.State) {
			bus := s.EventBridge.Buses[r.Params["bus"]]
			if bus == nil {
				missing = "Bus not found"
				return
			}
			if bus.Rules[name] == nil {
				missing = "Rule not found"
				return
			}
			delete(bus.Rules, name)
			s.AddTrail(map[string]any{"method": "DELETE", "path": "/events/rule/" + name, "status": 200, "latency": 2})
		})
		if missing != "" {
			respond.ErrorJSON(w, 404, "NotFound", missing)
			return
		}
		respond.JSON(w, 200, map[string]any{"deleted": name})
	})

	// Newest first, as putEvents stores them. A recorded event never changes,
	// so copying the slice is enough.
	add("GET", "/mockcloud/eventbridge/events", func(w http.ResponseWriter, r *httpapi.Request) {
		limit, err := strconv.Atoi(r.Query.Get("limit"))
		if err != nil || limit < 0 {
			limit = 100
		}
		events := []map[string]any{}
		svc.st.With(func(s *state.State) {
			all := s.EventBridge.Events
			events = append(events, all[:min(limit, len(all))]...)
		})
		respond.JSON(w, 200, map[string]any{"events": events})
	})
}
