// The parts of the IAM user API that infrastructure tools read back after
// every change: inline and attached policies, access keys, tags, groups and
// the credentials a user can hold. They were never routed to this package, so
// they fell through to S3 and answered 200 without a result element, which
// SDKs cannot read.
package iam

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
)

// UserActions are the actions handled by handleUser. The dispatcher routes them.
var UserActions = []string{
	"PutUserPolicy", "GetUserPolicy", "DeleteUserPolicy", "ListUserPolicies",
	"AttachUserPolicy", "DetachUserPolicy", "ListAttachedUserPolicies",
	"ListAccessKeys", "UpdateAccessKey", "DeleteAccessKey", "GetAccessKeyLastUsed",
	"TagUser", "UntagUser", "ListUserTags", "ListGroupsForUser",
	"GetLoginProfile", "DeleteLoginProfile", "ListMFADevices", "ListSSHPublicKeys", "ListSigningCertificates", "ListServiceSpecificCredentials",
}

func contains(actions []string, action string) bool {
	for _, a := range actions {
		if a == action {
			return true
		}
	}
	return false
}

// localUser is the identity GetCallerIdentity reports for every caller.
// GetUser knows it too, as it would in a real account.
var localUser = map[string]any{"name": "local", "arn": state.IamArn("user/local"), "userId": "AIDAIOSFODNN7EXAMPLE", "path": "/"}

// userXML is what CreateUser, GetUser and ListUsers say about a user.
func userXML(u map[string]any) string {
	path, id := "/", "AIDA0000000000000000"
	if p, _ := u["path"].(string); p != "" {
		path = p
	}
	if i, _ := u["userId"].(string); i != "" {
		id = i
	}
	created := int64(0)
	if c, ok := u["created"].(float64); ok {
		created = int64(c)
	}
	return "<Path>" + respond.EscapeXML(path) + "</Path><UserName>" + esc(u["name"]) + "</UserName><UserId>" + respond.EscapeXML(id) +
		"</UserId><Arn>" + esc(u["arn"]) + "</Arn><CreateDate>" + state.ISO(created) + "</CreateDate>"
}

func tagsXML(tags map[string]any) string {
	var sb strings.Builder
	for _, k := range sortedKeys(tags) {
		sb.WriteString("<member><Key>" + respond.EscapeXML(k) + "</Key><Value>" + esc(tags[k]) + "</Value></member>")
	}
	return "<Tags>" + sb.String() + "</Tags>"
}

// addTags reads Tags.member.N.Key / Value into tags.
func addTags(tags map[string]any, params url.Values) {
	for i := 1; ; i++ {
		prefix := "Tags.member." + strconv.Itoa(i) + "."
		if !params.Has(prefix + "Key") {
			return
		}
		tags[params.Get(prefix+"Key")] = params.Get(prefix + "Value")
	}
}

// child returns the map stored under key, creating it when it is missing.
func child(m map[string]any, key string) map[string]any {
	c := asMap(m[key])
	if c == nil {
		c = map[string]any{}
		m[key] = c
	}
	return c
}

func (svc *Service) handleUser(w http.ResponseWriter, action string, params url.Values) {
	const notTruncated = "<IsTruncated>false</IsTruncated>"
	name := params.Get("UserName")
	result := "" // the XML inside <ActionResult>, or none when hasResult is false
	hasResult := false
	code, message := "", ""
	fail := func(c, m string) { code, message = c, m }
	reply := func(xml string) { result, hasResult = xml, true }

	svc.st.With(func(s *state.State) {
		if action == "GetAccessKeyLastUsed" {
			id := params.Get("AccessKeyId")
			if _, ok := s.IAM.AccessKeys[id]; !ok {
				fail("NoSuchEntity", "The Access Key with id "+id+" cannot be found.")
				return
			}
			reply("<UserName>" + respond.EscapeXML(s.IAM.AccessKeyOwners[id]) + "</UserName><AccessKeyLastUsed><ServiceName>N/A</ServiceName><Region>N/A</Region></AccessKeyLastUsed>")
			return
		}
		u := asMap(s.IAM.Users[name])
		if u == nil {
			fail("NoSuchEntity", "The user with name "+name+" cannot be found.")
			return
		}
		switch action {
		// ── Inline policies ──────────────────────────────────────────────
		case "PutUserPolicy":
			child(u, "inlinePolicies")[params.Get("PolicyName")] = params.Get("PolicyDocument")
		case "GetUserPolicy":
			policy := params.Get("PolicyName")
			doc, ok := asMap(u["inlinePolicies"])[policy].(string)
			if !ok {
				fail("NoSuchEntity", "The user policy with name "+policy+" cannot be found.")
				return
			}
			// AWS returns the document URL-encoded.
			reply("<UserName>" + respond.EscapeXML(name) + "</UserName><PolicyName>" + respond.EscapeXML(policy) +
				"</PolicyName><PolicyDocument>" + strings.ReplaceAll(url.QueryEscape(doc), "+", "%20") + "</PolicyDocument>")
		case "DeleteUserPolicy":
			policy := params.Get("PolicyName")
			inline := asMap(u["inlinePolicies"])
			if _, ok := inline[policy]; !ok {
				fail("NoSuchEntity", "The user policy with name "+policy+" cannot be found.")
				return
			}
			delete(inline, policy)
		case "ListUserPolicies":
			var sb strings.Builder
			for _, p := range sortedKeys(asMap(u["inlinePolicies"])) {
				sb.WriteString("<member>" + respond.EscapeXML(p) + "</member>")
			}
			reply("<PolicyNames>" + sb.String() + "</PolicyNames>" + notTruncated)

		// ── Attached policies ────────────────────────────────────────────
		case "AttachUserPolicy":
			arn := params.Get("PolicyArn")
			for _, p := range asSlice(u["policies"]) {
				if p == arn {
					return
				}
			}
			u["policies"] = append(asSlice(u["policies"]), arn)
		case "DetachUserPolicy":
			kept := []any{}
			for _, p := range asSlice(u["policies"]) {
				if p != params.Get("PolicyArn") {
					kept = append(kept, p)
				}
			}
			u["policies"] = kept
		case "ListAttachedUserPolicies":
			var sb strings.Builder
			for _, p := range asSlice(u["policies"]) {
				arn, _ := p.(string)
				sb.WriteString("<member><PolicyName>" + respond.EscapeXML(arn[strings.LastIndex(arn, "/")+1:]) + "</PolicyName><PolicyArn>" + respond.EscapeXML(arn) + "</PolicyArn></member>")
			}
			reply("<AttachedPolicies>" + sb.String() + "</AttachedPolicies>" + notTruncated)

		// ── Access keys ──────────────────────────────────────────────────
		case "ListAccessKeys":
			var sb strings.Builder
			for _, k := range asSlice(u["accessKeys"]) {
				key := asMap(k)
				created, _ := key["Created"].(float64)
				sb.WriteString("<member><UserName>" + respond.EscapeXML(name) + "</UserName><AccessKeyId>" + esc(key["AccessKeyId"]) +
					"</AccessKeyId><Status>" + esc(key["Status"]) + "</Status><CreateDate>" + state.ISO(int64(created)) + "</CreateDate></member>")
			}
			reply("<AccessKeyMetadata>" + sb.String() + "</AccessKeyMetadata>" + notTruncated)
		case "UpdateAccessKey", "DeleteAccessKey":
			id := params.Get("AccessKeyId")
			kept, found := []any{}, false
			for _, k := range asSlice(u["accessKeys"]) {
				key := asMap(k)
				if key["AccessKeyId"] != id {
					kept = append(kept, k)
					continue
				}
				found = true
				if action == "UpdateAccessKey" {
					key["Status"] = params.Get("Status")
					kept = append(kept, k)
				}
			}
			if !found {
				fail("NoSuchEntity", "The Access Key with id "+id+" cannot be found.")
				return
			}
			u["accessKeys"] = kept
			if action == "DeleteAccessKey" {
				delete(s.IAM.AccessKeys, id)
				delete(s.IAM.AccessKeyOwners, id)
			}

		// ── Tags ─────────────────────────────────────────────────────────
		case "TagUser":
			addTags(child(u, "tags"), params)
		case "UntagUser":
			for i := 1; params.Has("TagKeys.member." + strconv.Itoa(i)); i++ {
				delete(asMap(u["tags"]), params.Get("TagKeys.member."+strconv.Itoa(i)))
			}
		case "ListUserTags":
			reply(tagsXML(asMap(u["tags"])) + notTruncated)

		// ── What MockCloud's users never have ────────────────────────────
		case "ListGroupsForUser":
			reply("<Groups></Groups>" + notTruncated)
		case "GetLoginProfile", "DeleteLoginProfile":
			fail("NoSuchEntity", "Login Profile for User "+name+" cannot be found.")
		case "ListMFADevices":
			reply("<MFADevices></MFADevices>" + notTruncated)
		case "ListSSHPublicKeys":
			reply("<SSHPublicKeys></SSHPublicKeys>" + notTruncated)
		case "ListSigningCertificates":
			reply("<Certificates></Certificates>" + notTruncated)
		case "ListServiceSpecificCredentials":
			reply("<ServiceSpecificCredentials></ServiceSpecificCredentials>")
		}
		if code == "" && !strings.HasPrefix(action, "List") && !strings.HasPrefix(action, "Get") {
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/" + action + "/" + name, "status": 200, "latency": 1})
		}
	})
	if code != "" {
		respond.ErrorXML(w, 404, code, message)
		return
	}
	if !hasResult {
		respond.XML(w, 200, wrap(action+"Response", "", ""))
		return
	}
	respond.XML(w, 200, wrap(action+"Response", action+"Result", result))
}
