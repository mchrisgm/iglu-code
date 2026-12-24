package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// SCIM is the simulated directory of the firm's identity provider (extension
// spec §41.1). It pushes people and groups over SCIM the way Okta does: it
// looks for a record by its own ID, and creates it or puts the new one.
type SCIM struct {
	// Send sends one request to a path below /scim/v2, with the token the
	// provider was given, and returns what came back.
	Send func(ctx context.Context, method, path string, body []byte) (status int, answer []byte)

	sent int
}

// The people of the simulated changes: who joins, who moves and who leaves.
const (
	joiner = "sam"
	mover  = "dave"
	leaver = "wes"
	// renamed is the group that gets another name.
	renamed, newName = "Analysts", "Research analysts"
)

// SCIMRefusal is why Iglu did not take what the directory sent.
type SCIMRefusal struct {
	Status int
	Detail string
}

func (r *SCIMRefusal) Error() string {
	return fmt.Sprintf("mock: SCIM answered %d: %s", r.Status, r.Detail)
}

type scimRecord struct {
	ID string `json:"id"`
}

func (d *SCIM) ask(ctx context.Context, method, path string, body any) ([]scimRecord, error) {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	d.sent++
	status, answer := d.Send(ctx, method, path, raw)
	var got struct {
		scimRecord
		Detail    string
		Resources []scimRecord
	}
	if len(answer) > 0 {
		if err := json.Unmarshal(answer, &got); err != nil {
			return nil, fmt.Errorf("mock: SCIM: %w", err)
		}
	}
	if status >= http.StatusMultipleChoices {
		return nil, &SCIMRefusal{status, got.Detail}
	}
	if got.ID != "" {
		return []scimRecord{got.scimRecord}, nil
	}
	return got.Resources, nil
}

// find returns the ID Iglu gave a record, or "".
func (d *SCIM) find(ctx context.Context, kind, externalID string) (string, error) {
	got, err := d.ask(ctx, http.MethodGet, kind+"?filter="+url.QueryEscape(`externalId eq "`+externalID+`"`), nil)
	if err != nil || len(got) == 0 {
		return "", err
	}
	return got[0].ID, nil
}

// put creates a record, or replaces the one that is there.
func (d *SCIM) put(ctx context.Context, kind, externalID string, body map[string]any) (string, error) {
	id, err := d.find(ctx, kind, externalID)
	if err != nil {
		return "", err
	}
	body["externalId"] = externalID
	method, path := http.MethodPost, kind
	if id != "" {
		method, path = http.MethodPut, kind+"/"+id
	}
	got, err := d.ask(ctx, method, path, body)
	if err != nil || len(got) == 0 {
		return id, err
	}
	return got[0].ID, nil
}

func (d *SCIM) person(ctx context.Context, p person) (string, error) {
	const enterprise = "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"
	given, family, _ := strings.Cut(p.name, " ")
	works := map[string]any{"department": p.department, "costCenter": p.costCentre}
	if p.manager != "" {
		works["manager"] = map[string]string{"value": "mock-sub-" + p.manager}
	}
	return d.put(ctx, "Users", "mock-sub-"+p.code, map[string]any{
		"schemas":  []string{"urn:ietf:params:scim:schemas:core:2.0:User", enterprise},
		"userName": p.microsoft, "displayName": p.name, "active": true, "title": p.title,
		"name":     map[string]string{"givenName": given, "familyName": family},
		"emails":   []map[string]any{{"value": p.microsoft, "type": "work", "primary": true}},
		enterprise: works,
	})
}

func (d *SCIM) patch(ctx context.Context, kind, externalID string, operation map[string]any) error {
	id, err := d.find(ctx, kind, externalID)
	if err != nil {
		return err
	}
	if id == "" {
		return &SCIMRefusal{http.StatusNotFound, "The directory was never sent. Send everybody first."}
	}
	_, err = d.ask(ctx, http.MethodPatch, kind+"/"+id, map[string]any{
		"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"}, "Operations": []map[string]any{operation},
	})
	return err
}

func (d *SCIM) join(ctx context.Context, id string, groups ...string) error {
	for _, name := range groups {
		if err := d.patch(ctx, "Groups", "mock-group-"+name, map[string]any{"op": "add", "path": "members", "value": []map[string]string{{"value": id}}}); err != nil {
			return err
		}
	}
	return nil
}

func (d *SCIM) load(ctx context.Context) error {
	members := map[string][]map[string]string{}
	var names []string
	for _, p := range directory {
		if p.microsoft == "" || p.code == joiner {
			continue
		}
		id, err := d.person(ctx, p)
		if err != nil {
			return err
		}
		groups, _ := OIDC{}.groups(p, nil)
		for _, g := range groups {
			if members[g.ID] == nil {
				names = append(names, g.ID)
			}
			members[g.ID] = append(members[g.ID], map[string]string{"value": id})
		}
	}
	for _, name := range names {
		if _, err := d.put(ctx, "Groups", "mock-group-"+name, map[string]any{
			"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Group"}, "displayName": name, "members": members[name],
		}); err != nil {
			return err
		}
	}
	return nil
}

// Do makes one change in the directory and says how many requests it took.
// load sends everybody but the joiner, with the groups as they were before any
// change; joiner, mover, leaver and rename are what happens in a firm.
func (d *SCIM) Do(ctx context.Context, what string) (int, error) {
	d.sent = 0
	err := d.change(ctx, what)
	return d.sent, err
}

func (d *SCIM) change(ctx context.Context, what string) error {
	person := func(code string) person {
		return directory[slices.IndexFunc(directory, func(p person) bool { return p.code == code })]
	}
	switch what {
	case "load":
		return d.load(ctx)
	case "joiner":
		p := person(joiner)
		id, err := d.person(ctx, p)
		if err != nil {
			return err
		}
		groups, _ := OIDC{}.groups(p, nil)
		for _, g := range groups {
			if err := d.join(ctx, id, g.ID); err != nil {
				return err
			}
		}
		return nil
	case "mover":
		p := person(mover)
		p.department, p.title, p.costCentre, p.manager = "Research", "Analyst", "CC-100", "maya"
		id, err := d.person(ctx, p)
		if err != nil {
			return err
		}
		return d.join(ctx, id, renamed)
	case "leaver": // as Okta says it: the person stays, and is no longer active
		return d.patch(ctx, "Users", "mock-sub-"+leaver, map[string]any{"op": "replace", "value": map[string]bool{"active": false}})
	case "rename":
		return d.patch(ctx, "Groups", "mock-group-"+renamed, map[string]any{"op": "replace", "value": map[string]string{"displayName": newName}})
	}
	return fmt.Errorf("mock: the directory knows no change %q", what)
}
