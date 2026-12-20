package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/changes"
)

// versionedKind is a kind of object whose applied changes are kept as
// versions (spec §13.2), and how one is rolled back: the old content is sent
// to its change route again, which takes it through change approval.
type versionedKind struct {
	// path is the object's own route: its view, and the route a roll back
	// sends the old content to.
	path   func(id string) string
	method string
	// body makes that route's body from a version, as of current.
	body func(old json.RawMessage, current int) ([]byte, error)
}

// versionedKinds lists the kinds with a history (D-207).
var versionedKinds = map[string]versionedKind{
	"policy":           {path: under("/api/admin/policies/"), method: http.MethodPut, body: rollbackAs[ChangePolicyJSONRequestBody]()},
	"egress_set":       {path: under("/api/admin/egress-sets/"), method: http.MethodPut, body: rollbackAs[ChangeEgressSetJSONRequestBody]("owner")},
	"package_registry": {path: under("/api/admin/package-registries/"), method: http.MethodPut, body: rollbackAs[ChangePackageRegistryJSONRequestBody]()},
	"ca_bundle":        {path: under("/api/admin/ca-bundles/"), method: http.MethodPut, body: rollbackAs[ChangeCABundleJSONRequestBody]()},
	"package_profile":  {path: under("/api/admin/package-profiles/"), method: http.MethodPut, body: rollbackAs[ChangePackageProfileJSONRequestBody]()},
	"role":             {path: under("/api/admin/roles/"), method: http.MethodPatch, body: rollbackAs[ChangeRoleJSONRequestBody]("parents")},
	"group":            {path: under("/api/admin/groups/"), method: http.MethodPatch, body: rollbackAs[ChangeGroupJSONRequestBody]("parents", "owners")},
	"override":         {path: under("/api/admin/overrides/"), method: http.MethodPut, body: rollbackAs[PutOverrideJSONRequestBody]()},
	"secret":           {path: under("/api/admin/secrets/"), method: http.MethodPut, body: rollbackAs[ChangeCatalogSecretJSONRequestBody]()},
}

func under(prefix string) func(string) string {
	return func(id string) string { return prefix + url.PathEscape(id) }
}

// rollbackAs makes a change body of type T from an object's view: the
// fields T has, with references ({id, name}, or lists of them) cut to their
// ids, and the version the caller read.
func rollbackAs[T any](refs ...string) func(json.RawMessage, int) ([]byte, error) {
	return func(old json.RawMessage, current int) ([]byte, error) {
		var fields map[string]any
		if err := json.Unmarshal(old, &fields); err != nil {
			return nil, err
		}
		for _, k := range refs {
			fields[k] = idsOf(fields[k])
		}
		fields["version"] = current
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

// keepVersion keeps a versioned object as it is after an applied change.
// Other kinds have no history, and do nothing.
func (s *Server) keepVersion(ctx context.Context, kind, id string, after json.RawMessage, changeRequest, by string) error {
	if _, ok := versionedKinds[kind]; !ok || id == "" {
		return nil
	}
	_, err := s.changes.Keep(ctx, kind, id, after, changeRequest, by)
	return err
}

// readable sends the object's own view as the caller: history is shown
// only to someone who may see the object now. It returns the view, or the
// refusal to answer with.
func (s *Server) readable(ctx context.Context, vk versionedKind, id string) (*recorded, bool) {
	session, _ := currentSession(ctx) // admitted, so there is one
	rec := s.run(ctx, replay{session: session}, http.MethodGet, vk.path(id), nil)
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
	var now struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(rec.body.Bytes(), &now); err != nil {
		return nil, err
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
	body, err := vk.body(v.JSON, now.Version)
	if err != nil {
		return nil, err
	}
	// The same request as the caller's, sent to the change route: same
	// session, origin, reason and emergency headers.
	x := ctx.Value(exchangeKey{}).(exchange)
	r := x.r.Clone(x.r.Context())
	r.Method, r.URL, r.RequestURI = vk.method, &url.URL{Path: vk.path(request.Object)}, ""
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
