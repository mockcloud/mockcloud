// Reading and deleting customer managed policies. CreatePolicy existed, but
// nothing could read a policy back, so tools that manage one could not either.
package iam

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
)

// ManagedPolicyActions are handled by handleManagedPolicy. The dispatcher routes them.
var ManagedPolicyActions = []string{
	"GetPolicy", "GetPolicyVersion", "ListPolicyVersions", "ListPolicies", "DeletePolicy",
	"ListEntitiesForPolicy", "TagPolicy", "UntagPolicy", "ListPolicyTags",
}

func attachments(s *state.State, arn string) (users, roles []string) {
	find := func(all map[string]any) (names []string) {
		for _, name := range sortedKeys(all) {
			for _, p := range asSlice(asMap(all[name])["policies"]) {
				if p == arn {
					names = append(names, name)
				}
			}
		}
		return names
	}
	return find(s.IAM.Users), find(s.IAM.Roles)
}

func policyXML(s *state.State, p map[string]any) string {
	arn, _ := p["arn"].(string)
	users, roles := attachments(s, arn)
	createdMs, _ := p["created"].(float64)
	created := state.ISO(int64(createdMs))
	description := ""
	if d, _ := p["description"].(string); d != "" {
		description = "<Description>" + respond.EscapeXML(d) + "</Description>"
	}
	return "<PolicyName>" + esc(p["name"]) + "</PolicyName><PolicyId>" + esc(p["policyId"]) + "</PolicyId><Arn>" + respond.EscapeXML(arn) +
		"</Arn><Path>" + esc(p["path"]) + "</Path><DefaultVersionId>v1</DefaultVersionId><AttachmentCount>" + strconv.Itoa(len(users)+len(roles)) +
		"</AttachmentCount><IsAttachable>true</IsAttachable><CreateDate>" + created + "</CreateDate><UpdateDate>" + created + "</UpdateDate>" + description
}

func (svc *Service) handleManagedPolicy(w http.ResponseWriter, action string, params url.Values) {
	const notTruncated = "<IsTruncated>false</IsTruncated>"
	arn := params.Get("PolicyArn")
	status, code, message := 0, "", ""
	result, hasResult := "", true

	svc.st.With(func(s *state.State) {
		if action == "ListPolicies" {
			var sb strings.Builder
			for _, name := range sortedKeys(s.IAM.Policies) {
				if p := asMap(s.IAM.Policies[name]); p != nil {
					sb.WriteString("<member>" + policyXML(s, p) + "</member>")
				}
			}
			result = "<Policies>" + sb.String() + "</Policies>" + notTruncated
			return
		}
		// Policies are stored by name; the ARN has to match as well.
		name := arn[strings.LastIndex(arn, "/")+1:]
		p := asMap(s.IAM.Policies[name])
		if p == nil || p["arn"] != arn {
			status, code, message = 404, "NoSuchEntity", "Policy "+arn+" does not exist or is not attachable."
			return
		}
		createdMs, _ := p["created"].(float64)
		created := "<CreateDate>" + state.ISO(int64(createdMs)) + "</CreateDate>"
		switch action {
		case "GetPolicy":
			result = "<Policy>" + policyXML(s, p) + tagsXML(asMap(p["tags"])) + "</Policy>"
		case "GetPolicyVersion":
			if v := params.Get("VersionId"); v != "v1" {
				status, code, message = 404, "NoSuchEntity", "Policy "+arn+" version "+v+" does not exist or is not attachable."
				return
			}
			doc, _ := p["document"].(string)
			result = "<PolicyVersion><Document>" + strings.ReplaceAll(url.QueryEscape(doc), "+", "%20") +
				"</Document><VersionId>v1</VersionId><IsDefaultVersion>true</IsDefaultVersion>" + created + "</PolicyVersion>"
		case "ListPolicyVersions":
			result = "<Versions><member><VersionId>v1</VersionId><IsDefaultVersion>true</IsDefaultVersion>" + created + "</member></Versions>" + notTruncated
		case "ListEntitiesForPolicy":
			users, roles := attachments(s, arn)
			var u, r strings.Builder
			for _, n := range users {
				u.WriteString("<member><UserName>" + respond.EscapeXML(n) + "</UserName></member>")
			}
			for _, n := range roles {
				r.WriteString("<member><RoleName>" + respond.EscapeXML(n) + "</RoleName></member>")
			}
			result = "<PolicyGroups></PolicyGroups><PolicyUsers>" + u.String() + "</PolicyUsers><PolicyRoles>" + r.String() + "</PolicyRoles>" + notTruncated
		case "ListPolicyTags":
			result = tagsXML(asMap(p["tags"])) + notTruncated
		case "TagPolicy":
			addTags(child(p, "tags"), params)
			hasResult = false
		case "UntagPolicy":
			for i := 1; params.Has("TagKeys.member." + strconv.Itoa(i)); i++ {
				delete(asMap(p["tags"]), params.Get("TagKeys.member."+strconv.Itoa(i)))
			}
			hasResult = false
		case "DeletePolicy":
			if users, roles := attachments(s, arn); len(users)+len(roles) > 0 {
				status, code, message = 409, "DeleteConflict", "Cannot delete a policy attached to entities."
				return
			}
			delete(s.IAM.Policies, name)
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/DeletePolicy/" + name, "status": 200, "latency": 1})
			hasResult = false
		}
	})
	if code != "" {
		respond.ErrorXML(w, status, code, message)
		return
	}
	if !hasResult {
		respond.XML(w, 200, wrap(action+"Response", "", ""))
		return
	}
	respond.XML(w, 200, wrap(action+"Response", action+"Result", result))
}
