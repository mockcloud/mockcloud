// Bucket sub-resources that MockCloud stores without acting on them.
// Infrastructure tools read all of them after every change, and compare the
// answer with what they asked for. An unconfigured one therefore has to answer
// what S3 answers: a default document for some, a 404 with its own error code
// for the others. (They used to fall through to ListObjects.)
package s3

import (
	"net/http"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
)

const s3Xmlns = `xmlns="http://s3.amazonaws.com/doc/2006-03-01/"`

type subResource struct {
	param string // the query parameter that selects it
	// unset is the document S3 returns when nothing is configured…
	unset string
	// …or errCode is the 404 it answers with.
	errCode, errMessage string
}

var storedSubResources = []subResource{
	// Every bucket is encrypted with SSE-S3 since January 2023.
	{param: "encryption", unset: `<ServerSideEncryptionConfiguration ` + s3Xmlns + `><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault><BucketKeyEnabled>false</BucketKeyEnabled></Rule></ServerSideEncryptionConfiguration>`},
	{param: "lifecycle", errCode: "NoSuchLifecycleConfiguration", errMessage: "The lifecycle configuration does not exist"},
	{param: "replication", errCode: "ReplicationConfigurationNotFoundError", errMessage: "The replication configuration was not found"},
	{param: "object-lock", errCode: "ObjectLockConfigurationNotFoundError", errMessage: "Object Lock configuration does not exist for this bucket"},
	{param: "logging", unset: `<BucketLoggingStatus ` + s3Xmlns + `/>`},
	{param: "accelerate", unset: `<AccelerateConfiguration ` + s3Xmlns + `/>`},
	{param: "requestPayment", unset: `<RequestPaymentConfiguration ` + s3Xmlns + `><Payer>BucketOwner</Payer></RequestPaymentConfiguration>`},
	{param: "ownershipControls", unset: `<OwnershipControls ` + s3Xmlns + `><Rule><ObjectOwnership>BucketOwnerEnforced</ObjectOwnership></Rule></OwnershipControls>`},
}

func init() {
	// The create-bucket clause skips PUTs that carry one of these.
	subResources = append(subResources, "location")
	for _, sr := range storedSubResources {
		subResources = append(subResources, sr.param)
	}
}

// handleStoredSubResource answers ?encryption, ?lifecycle and the like, and
// ?location. It returns false when the request is about something else.
func handleStoredSubResource(w http.ResponseWriter, r *httpapi.Request, st *state.State, bucketName string) bool {
	bucket := st.S3.Buckets[bucketName]
	missing := func() bool {
		if bucket == nil {
			s3Error(w, 404, "NoSuchBucket", "Bucket "+bucketName+" does not exist")
		}
		return bucket == nil
	}
	if r.Method == "GET" && r.Query.Has("location") {
		if missing() {
			return true
		}
		region := bucket.Region
		if region == "us-east-1" {
			region = "" // S3 names every region but this one
		}
		respond.XML(w, 200, `<?xml version="1.0" encoding="UTF-8"?><LocationConstraint `+s3Xmlns+`>`+respond.EscapeXML(region)+`</LocationConstraint>`)
		return true
	}
	for _, sr := range storedSubResources {
		if !r.Query.Has(sr.param) {
			continue
		}
		if missing() {
			return true
		}
		switch r.Method {
		case "PUT":
			if bucket.Configs == nil {
				bucket.Configs = map[string]string{}
			}
			bucket.Configs[sr.param] = string(r.RawBody)
			w.WriteHeader(200)
		case "GET":
			switch stored := bucket.Configs[sr.param]; {
			case stored != "":
				respond.XML(w, 200, stored)
			case sr.errCode != "":
				s3Error(w, 404, sr.errCode, sr.errMessage)
			default:
				respond.XML(w, 200, `<?xml version="1.0" encoding="UTF-8"?>`+sr.unset)
			}
		case "DELETE":
			delete(bucket.Configs, sr.param)
			w.WriteHeader(204)
		default:
			s3Error(w, 405, "MethodNotAllowed", "The specified method is not allowed against this resource.")
		}
		return true
	}
	return false
}
