// /mockcloud/sqs/* UI routes — port of src/routes/sqs.js.
package sqs

import (
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
	"github.com/mockcloud/mockcloud/internal/store"
)

// AWS's queue naming rule. It also keeps names usable as one path segment,
// which every route below depends on.
var queueNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.fifo)?$`)

const (
	maxQueueNameLen = 80
	// consoleVisibilityMs is how long the console's "Receive" hides a message.
	consoleVisibilityMs = 30_000
)

func queueSummary(q *state.Queue) map[string]any {
	surfaceExpired(q)
	available := 0
	for _, m := range q.Messages {
		if m.Visible {
			available++
		}
	}
	return map[string]any{
		"name": q.Name, "url": q.URL, "arn": q.Arn, "type": q.Type,
		"messagesAvailable": available,
		"messagesInFlight":  len(q.Messages) - available,
		"processed":         q.Processed,
		"created":           q.Created,
	}
}

func RegisterUIRoutes(st *store.Store, add func(method, pattern string, h func(http.ResponseWriter, *httpapi.Request))) {
	// withQueue runs fn under the store lock, or answers 404 without a queue.
	withQueue := func(w http.ResponseWriter, r *httpapi.Request, fn func(*state.State, *state.Queue)) bool {
		found := false
		st.With(func(s *state.State) {
			if q := s.SQS.Queues[queueURLFor(r.Params["name"])]; q != nil {
				found = true
				fn(s, q)
			}
		})
		if !found {
			respond.ErrorJSON(w, 404, "NotFound", "Queue not found")
		}
		return found
	}

	add("GET", "/mockcloud/sqs/queues", func(w http.ResponseWriter, r *httpapi.Request) {
		queues := []map[string]any{}
		st.With(func(s *state.State) {
			for _, q := range s.SQS.Queues {
				queues = append(queues, queueSummary(q))
			}
		})
		sort.Slice(queues, func(i, j int) bool { return queues[i]["name"].(string) < queues[j]["name"].(string) })
		respond.JSON(w, 200, map[string]any{"queues": queues})
	})

	add("POST", "/mockcloud/sqs/queues", func(w http.ResponseWriter, r *httpapi.Request) {
		name := httpapi.Str(r.ParsedBody, "name")
		if name == "" {
			respond.ErrorJSON(w, 400, "ValidationError", "name required")
			return
		}
		if len(name) > maxQueueNameLen || !queueNameRe.MatchString(name) {
			respond.ErrorJSON(w, 400, "ValidationError", "queue name must be 1-80 letters, digits, hyphens or underscores, optionally ending in .fifo")
			return
		}
		qurl := queueURLFor(name)
		var created map[string]any
		st.With(func(s *state.State) {
			if s.SQS.Queues[qurl] != nil {
				return
			}
			qType := "standard"
			if strings.HasSuffix(name, ".fifo") {
				qType = "fifo"
			}
			q := &state.Queue{
				Name: name, URL: qurl, Arn: state.Arn("sqs", name), Type: qType,
				Attributes: map[string]string{}, Messages: []*state.Message{}, Created: state.NowMs(),
			}
			s.SQS.Queues[qurl] = q
			created = queueSummary(q)
			s.AddTrail(map[string]any{"method": "POST", "path": "/sqs/" + name, "status": 201, "latency": 2})
		})
		if created == nil {
			respond.ErrorJSON(w, 409, "Conflict", "Queue already exists")
			return
		}
		respond.JSON(w, 201, created)
	})

	add("DELETE", "/mockcloud/sqs/queues/:name", func(w http.ResponseWriter, r *httpapi.Request) {
		name := r.Params["name"]
		if withQueue(w, r, func(s *state.State, q *state.Queue) {
			delete(s.SQS.Queues, q.URL)
			s.AddTrail(map[string]any{"method": "DELETE", "path": "/sqs/" + name, "status": 200, "latency": 1})
		}) {
			respond.JSON(w, 200, map[string]any{"deleted": name})
		}
	})

	add("POST", "/mockcloud/sqs/queues/:name/send", func(w http.ResponseWriter, r *httpapi.Request) {
		body := httpapi.Str(r.ParsedBody, "body")
		if body == "" {
			body = "{}"
		}
		var id string
		if withQueue(w, r, func(s *state.State, q *state.Queue) {
			id = EnqueueLocked(s, q.URL, body, enqueueOpts{}).ID
			s.AddTrail(map[string]any{"method": "POST", "path": "/sqs/" + q.Name + "/message", "status": 200, "latency": 3})
		}) {
			respond.JSON(w, 200, map[string]any{"messageId": id})
		}
	})

	// Peek: unlike ReceiveMessage this changes no visibility, and it shows
	// in-flight messages too.
	add("GET", "/mockcloud/sqs/queues/:name/messages", func(w http.ResponseWriter, r *httpapi.Request) {
		limit, err := strconv.Atoi(r.Query.Get("limit"))
		if err != nil || limit < 0 {
			limit = 50
		}
		var out map[string]any
		if withQueue(w, r, func(s *state.State, q *state.Queue) {
			surfaceExpired(q)
			messages := []map[string]any{}
			for _, m := range q.Messages[:min(limit, len(q.Messages))] {
				messages = append(messages, map[string]any{
					"id": m.ID, "body": m.Body, "sent": m.Sent,
					"visible": m.Visible, "receiptHandle": m.ReceiptHandle,
					"receives": m.ApproxReceiveCount,
				})
			}
			// Newest first: what has left the queue. Only the console has this.
			finished := make([]state.FinishedMessage, 0, len(q.Finished))
			for i := len(q.Finished) - 1; i >= 0; i-- {
				finished = append(finished, q.Finished[i])
			}
			out = map[string]any{
				"queue": q.Name, "messages": messages, "total": len(q.Messages),
				"finished": finished, "processed": q.Processed,
			}
		}) {
			respond.JSON(w, 200, out)
		}
	})

	// Receive: consumes like ReceiveMessage, through the same selection, so
	// FIFO order and dead-letter redrive behave as they do for a real client.
	add("POST", "/mockcloud/sqs/queues/:name/receive", func(w http.ResponseWriter, r *httpapi.Request) {
		max := 1
		if n, ok := httpapi.Num(r.ParsedBody, "max"); ok && n >= 1 {
			max = int(n)
		}
		messages := []map[string]any{}
		if withQueue(w, r, func(s *state.State, q *state.Queue) {
			for _, m := range selectMessages(s, q, max) {
				hideMessage(m, consoleVisibilityMs)
				messages = append(messages, map[string]any{
					"id": m.ID, "body": m.Body, "receiptHandle": m.ReceiptHandle, "sent": m.Sent,
				})
			}
			s.AddTrail(map[string]any{"method": "POST", "path": "/sqs/" + q.Name + "/receive", "status": 200, "latency": 2})
		}) {
			respond.JSON(w, 200, map[string]any{"messages": messages})
		}
	})

	add("POST", "/mockcloud/sqs/queues/:name/delete-message", func(w http.ResponseWriter, r *httpapi.Request) {
		handle := httpapi.Str(r.ParsedBody, "receiptHandle")
		if handle == "" {
			respond.ErrorJSON(w, 400, "ValidationError", "receiptHandle required")
			return
		}
		removed := 0
		if withQueue(w, r, func(s *state.State, q *state.Queue) {
			before := len(q.Messages)
			removeByHandle(q, handle)
			removed = before - len(q.Messages)
			s.AddTrail(map[string]any{"method": "POST", "path": "/sqs/" + q.Name + "/delete-message", "status": 200, "latency": 1})
		}) {
			respond.JSON(w, 200, map[string]any{"removed": removed})
		}
	})

	add("POST", "/mockcloud/sqs/queues/:name/purge", func(w http.ResponseWriter, r *httpapi.Request) {
		purged := 0
		if withQueue(w, r, func(s *state.State, q *state.Queue) {
			purged = purge(q)
			s.AddTrail(map[string]any{"method": "POST", "path": "/sqs/" + q.Name + "/purge", "status": 200, "latency": 2})
		}) {
			respond.JSON(w, 200, map[string]any{"purged": purged})
		}
	})
}
