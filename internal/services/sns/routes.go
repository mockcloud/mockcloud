// /mockcloud/sns/* UI routes — port of src/routes/sns.js. One difference: the
// console's publish delivers to the subscribers, where Node only counted it.
package sns

import (
	"net/http"
	"regexp"
	"sort"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
)

// AWS's topic naming rule.
var topicNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.fifo)?$`)

const maxTopicNameLen = 256

// topicJSON copies what the console shows, so nothing is read after the store
// lock is released.
func topicJSON(t *state.Topic) map[string]any {
	subs := make([]state.Subscription, 0, len(t.Subscriptions))
	for _, sub := range t.Subscriptions {
		subs = append(subs, *sub)
	}
	return map[string]any{
		"name": t.Name, "arn": t.Arn, "created": t.Created,
		"published": t.Published, "subscriptions": subs,
	}
}

func (svc *Service) RegisterUIRoutes(add func(method, pattern string, h func(http.ResponseWriter, *httpapi.Request))) {
	add("GET", "/mockcloud/sns/topics", func(w http.ResponseWriter, r *httpapi.Request) {
		topics := []map[string]any{}
		svc.st.With(func(s *state.State) {
			for _, t := range s.SNS.Topics {
				topics = append(topics, topicJSON(t))
			}
		})
		sort.Slice(topics, func(i, j int) bool { return topics[i]["name"].(string) < topics[j]["name"].(string) })
		respond.JSON(w, 200, map[string]any{"topics": topics})
	})

	add("POST", "/mockcloud/sns/topics", func(w http.ResponseWriter, r *httpapi.Request) {
		name := httpapi.Str(r.ParsedBody, "name")
		if name == "" {
			respond.ErrorJSON(w, 400, "ValidationError", "name required")
			return
		}
		if len(name) > maxTopicNameLen || !topicNameRe.MatchString(name) {
			respond.ErrorJSON(w, 400, "ValidationError", "topic name must be 1-256 letters, digits, hyphens or underscores, optionally ending in .fifo")
			return
		}
		var created map[string]any
		svc.st.With(func(s *state.State) {
			t := newTopic(name, nil)
			if s.SNS.Topics[t.Arn] != nil {
				return
			}
			s.SNS.Topics[t.Arn] = t
			created = topicJSON(t)
			s.AddTrail(map[string]any{"method": "POST", "path": "/sns/" + name, "status": 201, "latency": 2})
		})
		if created == nil {
			respond.ErrorJSON(w, 409, "Conflict", "Topic already exists")
			return
		}
		respond.JSON(w, 201, created)
	})

	add("DELETE", "/mockcloud/sns/topics/:arn", func(w http.ResponseWriter, r *httpapi.Request) {
		arn := r.Params["arn"]
		found := false
		svc.st.With(func(s *state.State) {
			if s.SNS.Topics[arn] == nil {
				return
			}
			found = true
			delete(s.SNS.Topics, arn)
			s.AddTrail(map[string]any{"method": "DELETE", "path": "/sns/topic", "status": 200, "latency": 1})
		})
		if !found {
			respond.ErrorJSON(w, 404, "NotFound", "Topic not found")
			return
		}
		respond.JSON(w, 200, map[string]any{"deleted": arn})
	})

	add("POST", "/mockcloud/sns/topics/:name/publish", func(w http.ResponseWriter, r *httpapi.Request) {
		name := r.Params["name"]
		arn := state.Arn("sns", name)
		found := false
		svc.st.With(func(s *state.State) {
			t := s.SNS.Topics[arn]
			if t == nil {
				return
			}
			found = true
			t.Published++
			s.AddTrail(map[string]any{"method": "POST", "path": "/sns/" + name + "/publish", "status": 200, "latency": 4})
		})
		if !found {
			respond.ErrorJSON(w, 404, "NotFound", "Topic not found")
			return
		}
		msgID := state.RandomID(36)
		go svc.Fanout(arn, msgID, httpapi.Str(r.ParsedBody, "message"), "", nil)
		respond.JSON(w, 200, map[string]any{"messageId": msgID, "topic": name})
	})
}
