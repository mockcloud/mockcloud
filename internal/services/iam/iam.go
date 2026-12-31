// Package iam — port of src/services/iam.js: the IAM + STS query/XML
// handler (users/roles/policies CRUD, access keys, AssumeRole /
// GetCallerIdentity / GetSessionToken). IAM state is an any-tree
// (map[string]any values) exactly like Node's plain objects.
//
// The May 2026 audit replaced the old fake <UnknownResponse><ok/> stub with
// real errors for unknown actions, and made GetSessionToken validate
// DurationSeconds (NaN used to 500 on toISOString).
package iam

import (
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/mockcloud/mockcloud/internal/httpapi"
	"github.com/mockcloud/mockcloud/internal/jsnum"
	"github.com/mockcloud/mockcloud/internal/protocol/respond"
	"github.com/mockcloud/mockcloud/internal/state"
	"github.com/mockcloud/mockcloud/internal/store"
)

type Service struct {
	st *store.Store
}

func New(st *store.Store) *Service { return &Service{st: st} }

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// tmpl — `${v}` template-literal interpolation.
func tmpl(v any) string { return jsnum.ToString(v) }

func esc(v any) string { return respond.EscapeXML(jsnum.ToString(v)) }

// wrap — Node's wrap(respTag, resultTag, inner). Note the https xmlns.
func wrap(respTag, resultTag, inner string) string {
	result := inner
	if resultTag != "" {
		result = "<" + resultTag + ">" + inner + "</" + resultTag + ">"
	}
	return `<?xml version="1.0"?><` + respTag + ` xmlns="https://iam.amazonaws.com/doc/2010-05-08/">` + result +
		`<ResponseMetadata><RequestId>` + state.RandomID(36) + `</RequestId></ResponseMetadata></` + respTag + `>`
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// formVal — params.get(k): present → string, absent → nil (Node's null).
func formVal(params url.Values, key string) any {
	if params.Has(key) {
		return params.Get(key)
	}
	return nil
}

func (svc *Service) Handler(w http.ResponseWriter, r *httpapi.Request) {
	params, _ := url.ParseQuery(string(r.RawBody))
	action := r.Query.Get("Action")
	if action == "" {
		action = params.Get("Action")
	}

	if contains(UserActions, action) {
		svc.handleUser(w, action, params)
		return
	}
	if contains(ManagedPolicyActions, action) {
		svc.handleManagedPolicy(w, action, params)
		return
	}

	switch action {
	// ── STS ───────────────────────────────────────────────────────────────
	case "GetCallerIdentity":
		respond.XML(w, 200, wrap("GetCallerIdentityResponse", "GetCallerIdentityResult",
			`<Arn>arn:aws:iam::000000000000:user/local</Arn><UserId>AIDAIOSFODNN7EXAMPLE</UserId><Account>000000000000</Account>`))
	case "AssumeRole":
		roleArn := params.Get("RoleArn")
		if roleArn == "" {
			roleArn = "arn:aws:iam::000000000000:role/default"
		}
		session := params.Get("RoleSessionName")
		if session == "" {
			session = "session"
		}
		respond.XML(w, 200, wrap("AssumeRoleResponse", "AssumeRoleResult",
			`<Credentials><AccessKeyId>ASIAIOSFODNN7EXAMPLE</AccessKeyId><SecretAccessKey>wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY</SecretAccessKey><SessionToken>FQoGZXIvYXdzEJr//fake-session-token</SessionToken><Expiration>`+
				state.ISO(state.NowMs()+3600000)+`</Expiration></Credentials><AssumedRoleUser><Arn>`+
				respond.EscapeXML(roleArn)+`/`+respond.EscapeXML(session)+`</Arn><AssumedRoleId>AROAIOSFODNN7EXAMPLE:`+
				respond.EscapeXML(session)+`</AssumedRoleId></AssumedRoleUser>`))
	case "GetSessionToken":
		// Real STS rejects non-numeric / out-of-range durations with a 400 —
		// without the guard a NaN duration makes toISOString() throw → 500.
		duration := 43200.0
		if params.Has("DurationSeconds") {
			duration = jsnum.ParseIntPrefix(params.Get("DurationSeconds"))
		}
		if math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 900 || duration > 129600 {
			respond.ErrorXML(w, 400, "ValidationError", "DurationSeconds must be between 900 and 129600")
			return
		}
		exp := state.ISO(state.NowMs() + int64(duration*1000))
		respond.XML(w, 200, wrap("GetSessionTokenResponse", "GetSessionTokenResult",
			`<Credentials><AccessKeyId>ASIAIOSFODNN7EXAMPLE</AccessKeyId><SecretAccessKey>wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY</SecretAccessKey><SessionToken>FQoGZXIvYXdzEJr//fake-session-token</SessionToken><Expiration>`+exp+`</Expiration></Credentials>`))

	// ── Users ─────────────────────────────────────────────────────────────
	case "CreateUser":
		name := params.Get("UserName")
		var exists bool
		var xmlBody string
		svc.st.With(func(s *state.State) {
			if s.IAM.Users[name] != nil {
				exists = true
				return
			}
			path := params.Get("Path")
			if path == "" {
				path = "/"
			}
			tags := map[string]any{}
			addTags(tags, params)
			user := map[string]any{
				"name": name, "arn": state.IamArn("user" + path + name), "created": float64(state.NowMs()),
				"path": path, "userId": "AIDA" + strings.ToUpper(state.RandomID(16)), "tags": tags,
				"groups": []any{}, "policies": []any{}, "mfa": false, "accessKeys": []any{},
			}
			s.IAM.Users[name] = user
			xmlBody = "<User>" + userXML(user) + tagsXML(tags) + "</User>"
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/CreateUser/" + name, "status": 200, "latency": 2})
		})
		if exists {
			respond.ErrorXML(w, 409, "EntityAlreadyExists", "User "+name+" already exists")
			return
		}
		respond.XML(w, 200, wrap("CreateUserResponse", "CreateUserResult",
			xmlBody))
	case "GetUser":
		name := params.Get("UserName")
		if name == "" {
			name = "local"
		}
		xmlBody := ""
		svc.st.With(func(s *state.State) {
			u := asMap(s.IAM.Users[name])
			if u == nil && name == "local" {
				u = localUser
			}
			if u != nil {
				xmlBody = "<User>" + userXML(u) + tagsXML(asMap(u["tags"])) + "</User>"
			}
		})
		if xmlBody == "" {
			respond.ErrorXML(w, 404, "NoSuchEntity", "User "+name+" not found")
			return
		}
		respond.XML(w, 200, wrap("GetUserResponse", "GetUserResult",
			xmlBody))
	case "DeleteUser":
		name := params.Get("UserName")
		found, busy := false, false
		svc.st.With(func(s *state.State) {
			u := asMap(s.IAM.Users[name])
			if found = u != nil; !found {
				return
			}
			// Like AWS, a user must be emptied first.
			if busy = len(asSlice(u["accessKeys"])) > 0 || len(asSlice(u["policies"])) > 0 || len(asMap(u["inlinePolicies"])) > 0; busy {
				return
			}
			delete(s.IAM.Users, name)
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/DeleteUser/" + name, "status": 200, "latency": 1})
		})
		if !found {
			respond.ErrorXML(w, 404, "NoSuchEntity", "The user with name "+name+" cannot be found.")
			return
		}
		if busy {
			respond.ErrorXML(w, 409, "DeleteConflict", "Cannot delete entity, must delete access keys and policies first.")
			return
		}
		respond.XML(w, 200, wrap("DeleteUserResponse", "", ""))
	case "ListVirtualMFADevices":
		// MockCloud has no MFA devices. Terraform asks before it deletes a user.
		respond.XML(w, 200, wrap(action+"Response", action+"Result", "<VirtualMFADevices></VirtualMFADevices><IsTruncated>false</IsTruncated>"))
	case "ListUsers":
		var users strings.Builder
		svc.st.With(func(s *state.State) {
			for _, k := range sortedKeys(s.IAM.Users) {
				u := asMap(s.IAM.Users[k])
				if u == nil {
					continue
				}
				users.WriteString("<member>" + userXML(u) + "</member>")
			}
		})
		respond.XML(w, 200, wrap("ListUsersResponse", "ListUsersResult", "<Users>"+users.String()+"</Users>"))

	// ── Roles ─────────────────────────────────────────────────────────────
	case "CreateRole":
		name := params.Get("RoleName")
		var exists bool
		var role map[string]any
		svc.st.With(func(s *state.State) {
			if s.IAM.Roles[name] != nil {
				exists = true
				return
			}
			path := params.Get("Path")
			if path == "" {
				path = "/"
			}
			role = map[string]any{
				"name": name, "arn": state.IamArn("role/" + name),
				"roleId": "AROA" + strings.ToUpper(state.RandomID(16)),
				"path":   path, "created": float64(state.NowMs()),
				"policies": []any{}, "trustPolicy": formVal(params, "AssumeRolePolicyDocument"),
				"attached": float64(0),
			}
			s.IAM.Roles[name] = role
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/CreateRole/" + name, "status": 200, "latency": 2})
		})
		if exists {
			respond.ErrorXML(w, 409, "EntityAlreadyExists", "Role "+name+" already exists")
			return
		}
		respond.XML(w, 200, wrap("CreateRoleResponse", "CreateRoleResult", roleXML(role)))
	case "GetRole":
		name := params.Get("RoleName")
		var role map[string]any
		svc.st.With(func(s *state.State) { role = asMap(s.IAM.Roles[name]) })
		if role == nil {
			respond.ErrorXML(w, 404, "NoSuchEntity", "Role "+name+" not found")
			return
		}
		respond.XML(w, 200, wrap("GetRoleResponse", "GetRoleResult", roleXML(role)))
	case "DeleteRole":
		name := params.Get("RoleName")
		svc.st.With(func(s *state.State) {
			delete(s.IAM.Roles, name)
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/DeleteRole/" + name, "status": 200, "latency": 1})
		})
		respond.XML(w, 200, wrap("DeleteRoleResponse", "DeleteRoleResult", ""))
	case "ListRoles":
		var roles strings.Builder
		svc.st.With(func(s *state.State) {
			for _, k := range sortedKeys(s.IAM.Roles) {
				r := asMap(s.IAM.Roles[k])
				if r == nil {
					continue
				}
				roles.WriteString("<member><RoleName>" + esc(r["name"]) + "</RoleName><Arn>" + esc(r["arn"]) + "</Arn></member>")
			}
		})
		respond.XML(w, 200, wrap("ListRolesResponse", "ListRolesResult", "<Roles>"+roles.String()+"</Roles>"))
	case "ListRolePolicies":
		var members strings.Builder
		svc.st.With(func(s *state.State) {
			role := asMap(s.IAM.Roles[params.Get("RoleName")])
			if role == nil {
				return
			}
			inline := asMap(role["inlinePolicies"])
			for _, n := range sortedKeys(inline) {
				members.WriteString("<member>" + respond.EscapeXML(n) + "</member>")
			}
		})
		respond.XML(w, 200, wrap("ListRolePoliciesResponse", "ListRolePoliciesResult",
			"<PolicyNames>"+members.String()+"</PolicyNames><IsTruncated>false</IsTruncated>"))
	case "ListAttachedRolePolicies":
		respond.XML(w, 200, wrap("ListAttachedRolePoliciesResponse", "ListAttachedRolePoliciesResult",
			"<AttachedPolicies></AttachedPolicies><IsTruncated>false</IsTruncated>"))
	case "ListRoleTags":
		respond.XML(w, 200, wrap("ListRoleTagsResponse", "ListRoleTagsResult",
			"<Tags></Tags><IsTruncated>false</IsTruncated>"))
	case "ListInstanceProfilesForRole":
		roleName := params.Get("RoleName")
		var members strings.Builder
		svc.st.With(func(s *state.State) {
			for _, k := range sortedKeys(s.IAM.InstanceProfiles) {
				p := asMap(s.IAM.InstanceProfiles[k])
				if p == nil {
					continue
				}
				for _, rn := range asSlice(p["roles"]) {
					if jsnum.ToString(rn) == roleName {
						members.WriteString("<member>" + instanceProfileInnerXML(p, s.IAM.Roles) + "</member>")
						break
					}
				}
			}
		})
		respond.XML(w, 200, wrap("ListInstanceProfilesForRoleResponse", "ListInstanceProfilesForRoleResult",
			"<InstanceProfiles>"+members.String()+"</InstanceProfiles><IsTruncated>false</IsTruncated>"))

	// ── Instance profiles — CreateInstanceProfile/GetInstanceProfile/
	// AddRoleToInstanceProfile/RemoveRoleFromInstanceProfile/
	// DeleteInstanceProfile were never implemented at all, which broke every
	// aws_iam_instance_profile resource (fell through to the S3 default
	// handler: 200 with an S3-shaped body, "CreateInstanceProfileResult node
	// not found"). ──────────────────────────────────────────────────────────
	case "CreateInstanceProfile":
		name := params.Get("InstanceProfileName")
		if name == "" {
			respond.ErrorXML(w, 400, "ValidationError", "InstanceProfileName is required")
			return
		}
		var exists bool
		var xmlBody string
		svc.st.With(func(s *state.State) {
			if s.IAM.InstanceProfiles[name] != nil {
				exists = true
				return
			}
			path := params.Get("Path")
			if path == "" {
				path = "/"
			}
			profile := map[string]any{
				"name": name, "arn": state.IamArn("instance-profile" + path + name),
				"instanceProfileId": "AIPA" + strings.ToUpper(state.RandomID(16)),
				"path":              path, "created": float64(state.NowMs()), "roles": []any{},
			}
			s.IAM.InstanceProfiles[name] = profile
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/CreateInstanceProfile/" + name, "status": 200, "latency": 2})
			xmlBody = instanceProfileXML(profile, s.IAM.Roles)
		})
		if exists {
			respond.ErrorXML(w, 409, "EntityAlreadyExists", "Instance profile "+name+" already exists")
			return
		}
		respond.XML(w, 200, wrap("CreateInstanceProfileResponse", "CreateInstanceProfileResult", xmlBody))

	case "GetInstanceProfile":
		name := params.Get("InstanceProfileName")
		var xmlBody string
		var found bool
		svc.st.With(func(s *state.State) {
			p := asMap(s.IAM.InstanceProfiles[name])
			if p == nil {
				return
			}
			found = true
			xmlBody = instanceProfileXML(p, s.IAM.Roles)
		})
		if !found {
			respond.ErrorXML(w, 404, "NoSuchEntity", "Instance profile "+name+" not found")
			return
		}
		respond.XML(w, 200, wrap("GetInstanceProfileResponse", "GetInstanceProfileResult", xmlBody))

	case "AddRoleToInstanceProfile":
		profileName := params.Get("InstanceProfileName")
		roleName := params.Get("RoleName")
		var missingProfile, missingRole bool
		svc.st.With(func(s *state.State) {
			p := asMap(s.IAM.InstanceProfiles[profileName])
			if p == nil {
				missingProfile = true
				return
			}
			if s.IAM.Roles[roleName] == nil {
				missingRole = true
				return
			}
			// Real AWS allows exactly one role per instance profile.
			p["roles"] = []any{roleName}
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/AddRoleToInstanceProfile/" + profileName, "status": 200, "latency": 1})
		})
		if missingProfile {
			respond.ErrorXML(w, 404, "NoSuchEntity", "Instance profile "+profileName+" not found")
			return
		}
		if missingRole {
			respond.ErrorXML(w, 404, "NoSuchEntity", "Role "+roleName+" not found")
			return
		}
		respond.XML(w, 200, wrap("AddRoleToInstanceProfileResponse", "", ""))

	case "RemoveRoleFromInstanceProfile":
		profileName := params.Get("InstanceProfileName")
		roleName := params.Get("RoleName")
		svc.st.With(func(s *state.State) {
			if p := asMap(s.IAM.InstanceProfiles[profileName]); p != nil {
				kept := []any{}
				for _, rn := range asSlice(p["roles"]) {
					if jsnum.ToString(rn) != roleName {
						kept = append(kept, rn)
					}
				}
				p["roles"] = kept
			}
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/RemoveRoleFromInstanceProfile/" + profileName, "status": 200, "latency": 1})
		})
		respond.XML(w, 200, wrap("RemoveRoleFromInstanceProfileResponse", "", ""))

	case "DeleteInstanceProfile":
		name := params.Get("InstanceProfileName")
		svc.st.With(func(s *state.State) {
			delete(s.IAM.InstanceProfiles, name)
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/DeleteInstanceProfile/" + name, "status": 200, "latency": 1})
		})
		respond.XML(w, 200, wrap("DeleteInstanceProfileResponse", "", ""))
	case "AttachRolePolicy":
		name := params.Get("RoleName")
		var found bool
		svc.st.With(func(s *state.State) {
			role := asMap(s.IAM.Roles[name])
			if role == nil {
				return
			}
			found = true
			policyArn := formVal(params, "PolicyArn")
			policies, _ := role["policies"].([]any)
			has := false
			for _, p := range policies {
				if jsnum.StrictEq(p, policyArn) {
					has = true
					break
				}
			}
			if !has {
				role["policies"] = append(policies, policyArn)
			}
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/AttachRolePolicy/" + name, "status": 200, "latency": 1})
		})
		if !found {
			respond.ErrorXML(w, 404, "NoSuchEntity", "Role "+name+" not found")
			return
		}
		respond.XML(w, 200, wrap("AttachRolePolicyResponse", "", ""))
	case "DetachRolePolicy":
		name := params.Get("RoleName")
		svc.st.With(func(s *state.State) {
			if role := asMap(s.IAM.Roles[name]); role != nil {
				policyArn := formVal(params, "PolicyArn")
				kept := []any{}
				for _, p := range asSlice(role["policies"]) {
					if !jsnum.StrictEq(p, policyArn) {
						kept = append(kept, p)
					}
				}
				role["policies"] = kept
			}
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/DetachRolePolicy/" + name, "status": 200, "latency": 1})
		})
		respond.XML(w, 200, wrap("DetachRolePolicyResponse", "", ""))
	case "CreatePolicy":
		name := params.Get("PolicyName")
		if name == "" {
			respond.ErrorXML(w, 400, "ValidationError", "PolicyName is required")
			return
		}
		var exists bool
		var arn, policyID, now string
		var path string
		svc.st.With(func(s *state.State) {
			if s.IAM.Policies[name] != nil {
				exists = true
				return
			}
			path = params.Get("Path")
			if path == "" {
				path = "/"
			}
			arn = state.IamArn("policy" + path + name)
			policyID = "ANPA" + strings.ToUpper(state.RandomID(16))
			now = state.ISO(state.NowMs())
			tags := map[string]any{}
			addTags(tags, params)
			s.IAM.Policies[name] = map[string]any{
				"tags": tags, "description": params.Get("Description"),
				"name": name, "arn": arn, "policyId": policyID, "path": path,
				"document": formVal(params, "PolicyDocument"), "created": float64(state.NowMs()),
			}
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/CreatePolicy/" + name, "status": 200, "latency": 2})
		})
		if exists {
			respond.ErrorXML(w, 409, "EntityAlreadyExists", "Policy "+name+" already exists")
			return
		}
		respond.XML(w, 200, wrap("CreatePolicyResponse", "CreatePolicyResult",
			"<Policy><PolicyName>"+respond.EscapeXML(name)+"</PolicyName><PolicyId>"+policyID+"</PolicyId><Arn>"+
				respond.EscapeXML(arn)+"</Arn><Path>"+respond.EscapeXML(path)+"</Path><DefaultVersionId>v1</DefaultVersionId><AttachmentCount>0</AttachmentCount><IsAttachable>true</IsAttachable><CreateDate>"+
				now+"</CreateDate><UpdateDate>"+now+"</UpdateDate></Policy>"))
	case "PutRolePolicy":
		name := params.Get("RoleName")
		policyName := params.Get("PolicyName")
		var found bool
		svc.st.With(func(s *state.State) {
			role := asMap(s.IAM.Roles[name])
			if role == nil {
				return
			}
			found = true
			if policyName == "" {
				return
			}
			inline := asMap(role["inlinePolicies"])
			if inline == nil {
				inline = map[string]any{}
				role["inlinePolicies"] = inline
			}
			inline[policyName] = params.Get("PolicyDocument") // `|| ''` — Get gives "" for absent
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/PutRolePolicy/" + name, "status": 200, "latency": 1})
		})
		if !found {
			respond.ErrorXML(w, 404, "NoSuchEntity", "Role "+name+" not found")
			return
		}
		if policyName == "" {
			respond.ErrorXML(w, 400, "ValidationError", "PolicyName is required")
			return
		}
		respond.XML(w, 200, wrap("PutRolePolicyResponse", "", ""))
	case "DeleteRolePolicy":
		name := params.Get("RoleName")
		svc.st.With(func(s *state.State) {
			if role := asMap(s.IAM.Roles[name]); role != nil {
				if inline := asMap(role["inlinePolicies"]); inline != nil {
					delete(inline, params.Get("PolicyName"))
				}
			}
			s.AddTrail(map[string]any{"method": "POST", "path": "/iam/DeleteRolePolicy/" + name, "status": 200, "latency": 1})
		})
		respond.XML(w, 200, wrap("DeleteRolePolicyResponse", "", ""))
	case "CreateAccessKey":
		userName := params.Get("UserName")
		accessKeyID := "AKIA" + strings.ToUpper(state.RandomID(16))
		secret := state.RandomID(40)
		svc.st.With(func(s *state.State) {
			key := map[string]any{
				"AccessKeyId": accessKeyID, "SecretAccessKey": secret,
				"Status": "Active", "Created": float64(state.NowMs()),
			}
			if user := asMap(s.IAM.Users[userName]); user != nil {
				keys, _ := user["accessKeys"].([]any)
				user["accessKeys"] = append(keys, key)
			}
			// Register the credential so opt-in SigV4 verification can
			// validate it.
			s.IAM.AccessKeys[accessKeyID] = secret
			if userName != "" {
				if s.IAM.AccessKeyOwners == nil {
					s.IAM.AccessKeyOwners = map[string]string{}
				}
				s.IAM.AccessKeyOwners[accessKeyID] = userName
			}
		})
		respond.XML(w, 200, wrap("CreateAccessKeyResponse", "CreateAccessKeyResult",
			"<AccessKey><UserName>"+respond.EscapeXML(userName)+"</UserName><AccessKeyId>"+accessKeyID+
				"</AccessKeyId><SecretAccessKey>"+secret+"</SecretAccessKey><Status>Active</Status></AccessKey>"))

	default:
		// Don't fake a 200 success for actions we don't implement — that
		// silently breaks IaC (e.g. Terraform thinks a policy attached when it
		// didn't).
		if action == "" {
			action = "(none)"
		}
		respond.ErrorXML(w, 400, "InvalidAction", "Unsupported IAM/STS action: "+action)
	}
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// instanceProfileInnerXML is the shared field set between a single
// InstanceProfile result (wrapped in <InstanceProfile>...</InstanceProfile> by
// instanceProfileXML) and an InstanceProfile appearing as a list item (wrapped
// in <member>...</member> by ListInstanceProfilesForRole) — the same
// list-serialization split as roleXML/roleInnerXML. Reusing
// instanceProfileXML's <InstanceProfile>-wrapped output directly inside a
// list produces the wrong element name for a list item, which the AWS SDK's
// XML parser silently treats as zero matches rather than an error.
func instanceProfileInnerXML(p map[string]any, allRoles map[string]any) string {
	var rolesXML strings.Builder
	for _, rn := range asSlice(p["roles"]) {
		if role := asMap(allRoles[jsnum.ToString(rn)]); role != nil {
			rolesXML.WriteString("<member>" + roleInnerXML(role) + "</member>")
		}
	}
	created := state.ISO(int64(jsnum.ToNumber(p["created"])))
	path := "/"
	if jsnum.Truthy(p["path"]) {
		path = jsnum.ToString(p["path"])
	}
	instanceProfileID := "AIPA0000000000000000"
	if jsnum.Truthy(p["instanceProfileId"]) {
		instanceProfileID = jsnum.ToString(p["instanceProfileId"])
	}
	return "<InstanceProfileId>" + respond.EscapeXML(instanceProfileID) + "</InstanceProfileId>" +
		"<Roles>" + rolesXML.String() + "</Roles>" +
		"<InstanceProfileName>" + esc(p["name"]) + "</InstanceProfileName>" +
		"<Path>" + respond.EscapeXML(path) + "</Path>" +
		"<Arn>" + esc(p["arn"]) + "</Arn>" +
		"<CreateDate>" + created + "</CreateDate>"
}

func instanceProfileXML(p map[string]any, allRoles map[string]any) string {
	return "<InstanceProfile>" + instanceProfileInnerXML(p, allRoles) + "</InstanceProfile>"
}

// roleInnerXML is the shared field set between a single Role result
// (wrapped in <Role>...</Role> by roleXML) and a Role appearing as a list
// item (wrapped in <member>...</member> — see instanceProfileXML). AWS's
// list-serialization convention always uses the generic <member> wrapper for
// list items, never the type name, so the two contexts need different
// wrapping around the same fields.
func roleInnerXML(r map[string]any) string {
	trust := ""
	if jsnum.Truthy(r["trustPolicy"]) {
		trust = esc(r["trustPolicy"])
	}
	created := state.ISO(int64(jsnum.ToNumber(r["created"])))
	roleID := "AROA0000000000000000"
	if jsnum.Truthy(r["roleId"]) {
		roleID = jsnum.ToString(r["roleId"])
	}
	path := "/"
	if jsnum.Truthy(r["path"]) {
		path = jsnum.ToString(r["path"])
	}
	return "<RoleName>" + esc(r["name"]) + "</RoleName>" +
		"<RoleId>" + respond.EscapeXML(roleID) + "</RoleId>" +
		"<Arn>" + esc(r["arn"]) + "</Arn>" +
		"<Path>" + respond.EscapeXML(path) + "</Path>" +
		"<CreateDate>" + created + "</CreateDate>" +
		"<AssumeRolePolicyDocument>" + trust + "</AssumeRolePolicyDocument>" +
		"<MaxSessionDuration>3600</MaxSessionDuration>" +
		"<RoleLastUsed></RoleLastUsed>"
}

func roleXML(r map[string]any) string {
	return "<Role>" + roleInnerXML(r) + "</Role>"
}
