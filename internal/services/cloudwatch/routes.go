// /mockcloud/cloudwatch/* UI routes — port of src/routes/cloudwatch.js.
package cloudwatch

import (
	"net/http"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
	"github.com/mockcloud/mockcloud/internal/store"
)

// dashboardPoints is how many of the latest samples each chart gets.
const dashboardPoints = 24

func RegisterUIRoutes(st *store.Store, add func(method, pattern string, h func(http.ResponseWriter, *httpapi.Request))) {
	add("GET", "/mockcloud/cloudwatch/dashboard", func(w http.ResponseWriter, r *httpapi.Request) {
		var out map[string]any
		st.With(func(s *state.State) {
			series := func(key string) []map[string]any {
				pts := s.CloudWatch.Metrics["MockCloud/"+key]
				pts = pts[max(0, len(pts)-dashboardPoints):]
				res := make([]map[string]any, 0, len(pts))
				for _, p := range pts {
					res = append(res, map[string]any{"t": p.T, "v": p.V})
				}
				return res
			}

			var invocations, errors int64
			for _, f := range s.Lambda.Functions {
				invocations += f.Invocations
				errors += f.Errors
			}
			objects := 0
			for _, b := range s.S3.Buckets {
				objects += len(b.Objects)
			}
			// A message whose hiding time has passed counts as visible, whether
			// or not anything has read its queue since.
			now, messages := state.NowMs(), 0
			for _, q := range s.SQS.Queues {
				for _, m := range q.Messages {
					if m.Visible || (m.VisibleAt > 0 && now >= m.VisibleAt) {
						messages++
					}
				}
			}
			running := 0
			for _, raw := range s.EC2.Instances {
				if inst, ok := raw.(map[string]any); ok && inst["state"] == "running" {
					running++
				}
			}
			rules := 0
			for _, b := range s.EventBridge.Buses {
				rules += len(b.Rules)
			}

			out = map[string]any{
				"lambdaInvocations": series("Lambda/Invocations"),
				"lambdaErrors":      series("Lambda/Errors"),
				"s3Objects":         series("S3/NumberOfObjects"),
				"s3Bytes":           series("S3/BucketSizeBytes"),
				"sqsMessages":       series("SQS/NumberOfMessagesSent"),
				"dynamoLatency":     series("DynamoDB/SuccessfulRequestLatency"),
				"ec2Running":        series("EC2/RunningInstances"),
				"live": map[string]any{
					"lambdaFunctions":   len(s.Lambda.Functions),
					"lambdaInvocations": invocations,
					"lambdaErrors":      errors,
					"s3Buckets":         len(s.S3.Buckets),
					"s3Objects":         objects,
					"sqsQueues":         len(s.SQS.Queues),
					"sqsMessages":       messages,
					"dynamoTables":      len(s.DynamoDB.Tables),
					"ec2Running":        running,
					"snsTopics":         len(s.SNS.Topics),
					"ebRules":           rules,
				},
			}
		})
		respond.JSON(w, 200, out)
	})
}
