package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/registry"
)

// versionedKind is a kind of object whose applied changes are kept as
// versions (spec §13.2), and how one is rolled back: the old content is sent
// to its change route again, which takes it through change approval.
type versionedKind struct {
	// path is the object's own route: its view, and the route a roll back
	// sends the old content to.
	path   func(id string) string
	method string
	// change, if set, is the route a roll back sends to where path only
	// shows the object among others.
	change func(id string) string
	// body makes that route's body from a version, as of the object's
	// current view.
	body func(old, current json.RawMessage, id string) ([]byte, error)
	// pick, if set, takes the object out of its route's view; nil when it
	// is not there.
	pick func(view []byte, id string) json.RawMessage
}

// versionedKinds lists the kinds with a history (D-207).
var versionedKinds = map[string]versionedKind{
	"policy":                    {path: under("/api/admin/policies/"), method: http.MethodPut, body: rollbackAs[ChangePolicyJSONRequestBody]()},
	"egress_set":                {path: under("/api/admin/egress-sets/"), method: http.MethodPut, body: rollbackAs[ChangeEgressSetJSONRequestBody]("owner")},
	"naming_rule":               {path: under("/api/admin/naming-rules/"), method: http.MethodPut, body: rollbackAs[ChangeNamingRuleJSONRequestBody]()},
	"branch_protection_profile": {path: under("/api/admin/branch-protection-profiles/"), method: http.MethodPut, body: rollbackAs[ChangeBranchProtectionProfileJSONRequestBody]()},
	"repo_location":             {path: under("/api/admin/repo-locations/"), method: http.MethodPut, body: rollbackAs[ChangeRepoLocationJSONRequestBody]()},
	"repo_template":             {path: under("/api/admin/repo-templates/"), method: http.MethodPut, body: rollbackAs[ChangeRepoTemplateJSONRequestBody]()},
	"barrier":                   {path: under("/api/admin/barriers/"), method: http.MethodPatch, body: rollbackAs[ChangeBarrierJSONRequestBody]("owner", "side_a", "side_b")},
	"package_registry":          {path: under("/api/admin/package-registries/"), method: http.MethodPut, body: rollbackAs[ChangePackageRegistryJSONRequestBody]()},
	"ca_bundle":                 {path: under("/api/admin/ca-bundles/"), method: http.MethodPut, body: rollbackAs[ChangeCABundleJSONRequestBody]()},
	"package_profile":           {path: under("/api/admin/package-profiles/"), method: http.MethodPut, body: rollbackAs[ChangePackageProfileJSONRequestBody]()},
	"code_quality_profile":      {path: under("/api/admin/code-quality-profiles/"), method: http.MethodPatch, body: rollbackAs[ChangeCodeQualityProfileJSONRequestBody]()},
	"ai_provider":               {path: under("/api/admin/ai-providers/"), method: http.MethodPatch, body: rollbackAs[ChangeAIProviderJSONRequestBody]()},
	"dlp_pattern":               {path: under("/api/admin/dlp-patterns/"), method: http.MethodPatch, body: rollbackAs[ChangeDLPPatternJSONRequestBody]()},
	"anomaly_rule":              {path: under("/api/admin/anomaly-rules/"), method: http.MethodPut, body: rollbackAs[ChangeAnomalyRuleJSONRequestBody]("scope_groups", "exempt_groups")},
	"role":                      {path: under("/api/admin/roles/"), method: http.MethodPatch, body: rollbackAs[ChangeRoleJSONRequestBody]("parents")},
	"group":                     {path: under("/api/admin/groups/"), method: http.MethodPatch, body: rollbackAs[ChangeGroupJSONRequestBody]("parents", "owners")},
	"override":                  {path: under("/api/admin/overrides/"), method: http.MethodPut, body: rollbackAs[PutOverrideJSONRequestBody]()},
	"ticket_integration":        {path: under("/api/admin/integrations/ticketing/"), method: http.MethodPatch, body: rollbackAs[ChangeTicketConnectionJSONRequestBody]()},
	"ticket_mapping":            {path: under("/api/admin/integrations/ticketing/mappings/"), method: http.MethodPut, body: rollbackAs[PutTicketMappingJSONRequestBody]()},
	"secret":                    {path: under("/api/admin/secrets/"), method: http.MethodPut, body: rollbackAs[ChangeCatalogSecretJSONRequestBody]()},
	"data_source":               {path: under("/api/admin/data-sources/"), method: http.MethodPut, body: rollbackAs[ChangeDataSourceJSONRequestBody]()},
	"tutorial":                  {path: under("/api/admin/tutorials/"), method: http.MethodPut, body: tutorialRollback},
	"group_quota": {path: func(id string) string { return "/api/admin/groups/" + url.PathEscape(id) + "/quotas" }, method: http.MethodPut,
		body: rollbackAs[PutGroupQuotasJSONRequestBody](), pick: withoutUsage},
	"budget": {path: under("/api/admin/budgets/"), method: http.MethodPut, body: rollbackAs[PutBudgetJSONRequestBody](), pick: budgetRules},
	// What a group gets is its list of policies; a roll back sets the list.
	"group_policies": {path: func(id string) string { return "/api/admin/groups/" + url.PathEscape(id) + "/policies" }, method: http.MethodPut,
		body: policiesRollback, pick: attachedPolicies},
	// An assignment never changes, so it has a version for its making and one
	// for its end; giving the role again is a new assignment.
	"role_assignment": {path: func(string) string { return "/api/admin/role-assignments" },
		body: func(json.RawMessage, json.RawMessage, string) ([]byte, error) { return nil, errNoRollBack },
		pick: func(view []byte, id string) json.RawMessage { return inList(view, "assignments", id, "id") }},
	// Rates never change either: usage keeps the price it had (D-628).
	"usage_rates": {path: func(string) string { return "/api/admin/usage-rates" },
		body: func(json.RawMessage, json.RawMessage, string) ([]byte, error) { return nil, errNoRollBack },
		pick: func(view []byte, id string) json.RawMessage { return inList(view, "rates", id, "id") }},
	// These two are named "<template or language>@<version>".
	"template_version": {path: func(string) string { return "/api/admin/templates" }, method: http.MethodPut, body: statusRollback,
		change: func(id string) string { return versionPath("/api/admin/templates/", "/versions/", id) },
		pick:   func(view []byte, id string) json.RawMessage { return inList(view, "templates", id, "id", "version") }},
	"runtime_version": {path: func(string) string { return "/api/admin/runtimes" }, method: http.MethodPut, body: statusRollback,
		change: func(id string) string { return versionPath("/api/admin/runtimes/", "/", id) },
		pick:   func(view []byte, id string) json.RawMessage { return inList(view, "runtimes", id, "lang", "version") }},
	"status_component": {path: statusOverrides, method: http.MethodPut, body: rollbackAs[SetStatusOverrideJSONRequestBody](),
		change: func(id string) string { return "/api/admin/status/components/" + url.PathEscape(id) + "/override" },
		pick:   func(view []byte, id string) json.RawMessage { return inList(view, "overrides", id, "component") }},
	// A setting's history is its value and ceiling (spec §5.7), kept per key
	// from every settings change (D-210).
	"setting": {path: func(string) string { return "/api/admin/settings" }, method: http.MethodPatch, body: settingRollback,
		pick: func(view []byte, key string) json.RawMessage {
			var one map[string]json.RawMessage
			_ = json.Unmarshal(settingsView(view, settingsBody(key)), &one) // our own view; nothing when it is not
			return one[key]
		}},
}

// tutorialRollback publishes an old version's document again over the
// current revision; its version number is the old one's, so required
// training is not made due again by going back.
func tutorialRollback(old, current json.RawMessage, _ string) ([]byte, error) {
	var was, now AdminTutorial
	if err := errors.Join(json.Unmarshal(old, &was), json.Unmarshal(current, &now)); err != nil {
		return nil, err
	}
	if now.Revision == nil {
		return nil, errors.New("tutorial: no revision to roll back over")
	}
	return json.Marshal(ChangeTutorialJSONRequestBody{Document: was.Document, Revision: *now.Revision})
}

// versionPath is the status route of "<name>@<version>".
func versionPath(prefix, between, id string) string {
	name, version, _ := strings.Cut(id, "@")
	return prefix + url.PathEscape(name) + between + url.PathEscape(version) + "/status"
}

// statusRollback gives a template or runtime version its old status.
func statusRollback(old, _ json.RawMessage, _ string) ([]byte, error) {
	var was struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(old, &was); err != nil {
		return nil, err
	}
	return json.Marshal(was)
}

func policiesRollback(old, _ json.RawMessage, _ string) ([]byte, error) {
	var was struct {
		Policies []struct {
			ID openapi_types.UUID `json:"id"`
		} `json:"policies"`
	}
	if err := json.Unmarshal(old, &was); err != nil {
		return nil, err
	}
	body := SetGroupPoliciesJSONRequestBody{Policies: []openapi_types.UUID{}}
	for _, p := range was.Policies {
		body.Policies = append(body.Policies, p.ID)
	}
	return json.Marshal(body)
}

// settingsBody is a settings change naming only key, for settingsView.
func settingsBody(key string) []byte {
	raw, _ := json.Marshal(ChangeSettingsJSONBody{Changes: []SettingChange{{Key: key}}}) // always marshals
	return raw
}

// settingRollback sets a setting's value, and its ceiling where that
// differs, back to a version. A sensitive setting's value is never shown,
// so it cannot be rolled back.
func settingRollback(old, current json.RawMessage, key string) ([]byte, error) {
	def, ok := registry.Lookup(key)
	if !ok || def.Sensitive {
		return nil, errNoRollBack
	}
	var was, now struct {
		Value   any `json:"value"`
		Ceiling any `json:"ceiling"`
	}
	if err := errors.Join(json.Unmarshal(old, &was), json.Unmarshal(current, &now)); err != nil {
		return nil, err
	}
	yes := true
	changes := []SettingChange{{Key: key, Value: was.Value}}
	switch {
	case reflect.DeepEqual(was.Ceiling, now.Ceiling):
	case was.Ceiling == nil:
		changes = append(changes, SettingChange{Key: key, Ceiling: &yes, Reset: &yes})
	default:
		changes = append(changes, SettingChange{Key: key, Ceiling: &yes, Value: was.Ceiling})
	}
	return json.Marshal(ChangeSettingsJSONBody{Changes: changes})
}

// errNoRollBack is a version that cannot be sent back to its route.
var errNoRollBack = errors.New("this version cannot be rolled back")

func under(prefix string) func(string) string {
	return func(id string) string { return prefix + url.PathEscape(id) }
}

// rollbackAs makes a change body of type T from an object's view: the
// fields T has, with references ({id, name}, or lists of them) cut to their
// ids, and the version the caller read.
func rollbackAs[T any](refs ...string) func(json.RawMessage, json.RawMessage, string) ([]byte, error) {
	return func(old, current json.RawMessage, _ string) ([]byte, error) {
		var fields map[string]any
		var now struct {
			Version int `json:"version"`
		}
		if err := errors.Join(json.Unmarshal(old, &fields), json.Unmarshal(current, &now)); err != nil {
			return nil, err
		}
		for _, k := range refs {
			fields[k] = idsOf(fields[k])
		}
		fields["version"] = now.Version
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		var body T
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}
		return json.Marshal(body)
	}
}

func idsOf(v any) any {
	switch ref := v.(type) {
	case map[string]any:
		return ref["id"]
	case []any:
		out := make([]any, 0, len(ref))
		for _, r := range ref {
			out = append(out, idsOf(r))
		}
		return out
	}
	return v
}

// keepVersion keeps the versioned objects an applied change left: the
// object itself, each setting a settings change named, or the policy a
// group's value was written to (its answer). Other kinds keep nothing.
func (s *Server) keepVersion(ctx context.Context, kind, id string, after, answer json.RawMessage, changeRequest, by string) error {
	// Their change's target is wider than the one version it changed.
	switch kind {
	case "template_version":
		id = namedBy(after, "id", "version")
	case "runtime_version":
		id = namedBy(after, "lang", "version")
	}
	switch _, versioned := versionedKinds[kind]; {
	case versioned && id != "":
		_, err := s.changes.Keep(ctx, kind, id, after, changeRequest, by)
		return err
	case kind == "settings":
		var each map[string]json.RawMessage
		if err := json.Unmarshal(after, &each); err != nil {
			return err
		}
		for _, key := range slices.Sorted(maps.Keys(each)) {
			if _, err := s.changes.Keep(ctx, "setting", key, each[key], changeRequest, by); err != nil {
				return err
			}
		}
	case kind == "group_value":
		var p struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(answer, &p) == nil && p.ID != "" {
			_, err := s.changes.Keep(ctx, "policy", p.ID, answer, changeRequest, by)
			return err
		}
	}
	return nil
}

// keepsVersions reports whether a change of this kind keeps versions even
// when it needs no change request.
func keepsVersions(kind string) bool {
	_, versioned := versionedKinds[kind]
	return versioned || kind == "settings"
}

// readable sends the object's own view as the caller: history is shown
// only to someone who may see the object now. It returns the view, or the
// refusal to answer with.
func (s *Server) readable(ctx context.Context, vk versionedKind, id string) (*recorded, bool) {
	session, _ := currentSession(ctx) // admitted, so there is one
	rec := s.run(ctx, replay{session: session}, http.MethodGet, vk.path(id), nil)
	if vk.pick != nil && rec.ok() {
		one := vk.pick(rec.body.Bytes(), id)
		rec.body.Reset()
		if one == nil {
			rec.status = http.StatusNotFound
		} else {
			rec.body.Write(one)
		}
	}
	return rec, rec.ok()
}

// answer is a recorded answer passed on as a strict response.
type passOn struct{ rec *recorded }

func (a passOn) VisitListObjectVersionsResponse(w http.ResponseWriter) error {
	a.rec.copyTo(w)
	return nil
}

func (a passOn) VisitGetObjectVersionResponse(w http.ResponseWriter) error {
	a.rec.copyTo(w)
	return nil
}

func (a passOn) VisitRollBackObjectVersionResponse(w http.ResponseWriter) error {
	a.rec.copyTo(w)
	return nil
}

var noHistory = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu keeps no history of this kind of object."}}

func versionOut(v changes.Version) ObjectVersion {
	out := ObjectVersion{Version: v.Number, Deleted: v.Deleted, AppliedAt: v.AppliedAt, AppliedBy: v.AppliedBy}
	if id, err := uuid.Parse(v.ChangeRequestID); err == nil {
		out.ChangeRequest = &id
	}
	if v.JSON != nil {
		var content map[string]any
		if json.Unmarshal(v.JSON, &content) == nil {
			out.Content = &content
		}
	}
	return out
}

// ListObjectVersions lists an object's versions, newest first.
func (s *Server) ListObjectVersions(ctx context.Context, request ListObjectVersionsRequestObject) (ListObjectVersionsResponseObject, error) {
	vk, ok := versionedKinds[string(request.Kind)]
	if !ok {
		return noHistory, nil
	}
	if rec, ok := s.readable(ctx, vk, request.Object); !ok && rec.status != http.StatusNotFound {
		return passOn{rec}, nil
	}
	list, err := s.changes.History(ctx, string(request.Kind), request.Object)
	if err != nil {
		return nil, err
	}
	out := ObjectHistory{Versions: make([]ObjectVersion, 0, len(list))}
	for _, v := range list {
		out.Versions = append(out.Versions, versionOut(v))
	}
	return ListObjectVersions200JSONResponse(out), nil
}

// GetObjectVersion returns one version with its content.
func (s *Server) GetObjectVersion(ctx context.Context, request GetObjectVersionRequestObject) (GetObjectVersionResponseObject, error) {
	vk, ok := versionedKinds[string(request.Kind)]
	if !ok {
		return noHistory, nil
	}
	if rec, ok := s.readable(ctx, vk, request.Object); !ok && rec.status != http.StatusNotFound {
		return passOn{rec}, nil
	}
	v, err := s.changes.VersionOf(ctx, string(request.Kind), request.Object, request.Version)
	if errors.Is(err, changes.ErrNotFound) {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such version."}}, nil
	}
	if err != nil {
		return nil, err
	}
	return GetObjectVersion200JSONResponse(versionOut(v)), nil
}

// RollBackObjectVersion sends a version's content to the object's change
// route as the caller, with the reason they gave: the route checks their
// permission and takes the change through approval like any other.
func (s *Server) RollBackObjectVersion(ctx context.Context, request RollBackObjectVersionRequestObject) (RollBackObjectVersionResponseObject, error) {
	vk, ok := versionedKinds[string(request.Kind)]
	if !ok {
		return noHistory, nil
	}
	rec, ok := s.readable(ctx, vk, request.Object)
	if rec.status == http.StatusNotFound {
		return refused{status: http.StatusConflict, body: Error{Error: "deleted", Message: "This object no longer exists, so it cannot be rolled back. Create it again instead."}}, nil
	}
	if !ok {
		return passOn{rec}, nil
	}
	v, err := s.changes.VersionOf(ctx, string(request.Kind), request.Object, request.Version)
	if errors.Is(err, changes.ErrNotFound) {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such version."}}, nil
	}
	if err != nil {
		return nil, err
	}
	if v.Deleted {
		return refused{status: http.StatusConflict, body: Error{Error: "deleted", Message: "This version is the object's deletion. Roll back to a version before it."}}, nil
	}
	body, err := vk.body(v.JSON, rec.body.Bytes(), request.Object)
	if errors.Is(err, errNoRollBack) {
		if request.Kind == "role_assignment" {
			return refused{status: http.StatusConflict, body: Error{Error: "unchanged", Message: "A role assignment never changes. Remove it, or give the role again."}}, nil
		}
		if request.Kind == "usage_rates" {
			return refused{status: http.StatusConflict, body: Error{Error: "unchanged", Message: "Rates never change once added. Add new ones from a later date."}}, nil
		}
		return refused{status: http.StatusConflict, body: Error{Error: "sensitive", Message: "Iglu never shows this setting's value, so it cannot put an old one back. Set it again."}}, nil
	}
	if err != nil {
		return nil, err
	}
	// The same request as the caller's, sent to the change route: same
	// session, origin, reason and emergency headers.
	x := ctx.Value(exchangeKey{}).(exchange)
	r := x.r.Clone(x.r.Context())
	to := vk.path
	if vk.change != nil {
		to = vk.change
	}
	target, err := url.Parse(to(request.Object))
	if err != nil {
		return nil, err
	}
	r.Method, r.URL, r.RequestURI = vk.method, target, ""
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Content-Length", strconv.Itoa(len(body)))
	out := &recorded{header: http.Header{}}
	s.mux.ServeHTTP(out, r)
	return passOn{out}, nil
}

func (r refused) VisitListObjectVersionsResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitGetObjectVersionResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitRollBackObjectVersionResponse(w http.ResponseWriter) error { return r.write(w) }
