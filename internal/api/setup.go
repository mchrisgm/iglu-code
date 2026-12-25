package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// setupEntry is what a person recorded for a setup step.
type setupEntry struct {
	State string    `json:"state,omitempty"` // done or skipped
	At    time.Time `json:"at"`
	Test  *zoneTest `json:"test,omitempty"`
}

type zoneTest struct {
	Zone    string    `json:"zone"`
	OK      bool      `json:"ok"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// setupSteps are the wizard's steps in order (spec §29.3). confirm marks
// those Iglu cannot check itself, which a person marks done.
var setupSteps = []struct {
	id      SetupWizardStepId
	title   string
	href    string
	confirm bool
}{
	{SetupWizardStepIdIdentity, "Confirm the sign-in providers with a test sign-in", "/admin/settings/identity_sessions", false},
	{SetupWizardStepIdProxmox, "Connect Proxmox and run the network verification", "/admin/system", true},
	{SetupWizardStepIdStorage, "Run the storage encryption check", "/admin/settings/encryption_storage", false},
	{SetupWizardStepIdWebZone, "Set the web zone and test DNS and TLS", "/admin/settings/hosting_web_names", false},
	{SetupWizardStepIdConfiguration, "Import a configuration, or start from the starter set", "/admin/settings/config_export_import", false},
	{SetupWizardStepIdAdmins, "Give a second person the admin role, and someone the approver role", "/admin/admins", false},
	{SetupWizardStepIdTemplate, "Build or register the first template", "/admin/templates", false},
	{SetupWizardStepIdSecurity, "Review the security defaults", "/admin/settings/security_monitoring", true},
}

func (s *Server) setupEntries(ctx context.Context) (map[string]setupEntry, error) {
	raw, err := store.New(store.Route(s.export.Pool)).SetupProgress(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]setupEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	out := map[string]setupEntry{}
	return out, json.Unmarshal(raw, &out)
}

func (s *Server) saveSetupEntry(ctx context.Context, step string, e *setupEntry) error {
	var raw []byte
	if e != nil {
		var err error
		if raw, err = json.Marshal(e); err != nil {
			return err
		}
	}
	return store.New(store.Route(s.export.Pool)).SaveSetupStep(ctx, store.SaveSetupStepParams{Step: step, Entry: raw})
}

// setupState is every step as Iglu sees it now: done from what it can
// check, or from a person's confirmation where it cannot.
func (s *Server) setupState(ctx context.Context) (SetupState, error) {
	entries, err := s.setupEntries(ctx)
	if err != nil {
		return SetupState{}, err
	}
	q := store.New(store.Route(s.export.Pool))
	facts, err := q.SetupFacts(ctx)
	if err != nil {
		return SetupState{}, fmt.Errorf("setup: facts: %w", err)
	}
	out := SetupState{Steps: []SetupWizardStep{}, Total: len(setupSteps), Started: len(entries) > 0}
	for _, def := range setupSteps {
		e := entries[string(def.id)]
		done, detail, err := s.setupFact(ctx, def.id, facts, e)
		if err != nil {
			return SetupState{}, err
		}
		step := SetupWizardStep{Id: def.id, Title: def.title, Automatic: !def.confirm, Detail: detail, State: SetupWizardStepStateTodo}
		if def.href != "" {
			step.Href = &def.href
		}
		switch {
		case done || def.confirm && e.State == "done":
			step.State = SetupWizardStepStateDone
			out.Done++
		case e.State == "skipped":
			step.State = SetupWizardStepStateSkipped
		}
		if t := e.Test; t != nil {
			step.Test = &struct {
				At      time.Time `json:"at"`
				Message string    `json:"message"`
				Ok      bool      `json:"ok"`
			}{t.At, t.Message, t.OK}
		}
		out.Steps = append(out.Steps, step)
	}
	out.Finished = out.Done == out.Total
	return out, nil
}

// setupFact says whether Iglu sees a step done, and what it sees.
func (s *Server) setupFact(ctx context.Context, id SetupWizardStepId, facts store.SetupFactsRow, e setupEntry) (bool, string, error) {
	switch id {
	case SetupWizardStepIdIdentity:
		used, err := store.New(store.Route(s.export.Pool)).ProvidersSignedInWith(ctx)
		if err != nil {
			return false, "", fmt.Errorf("setup: sign-ins: %w", err)
		}
		var ok, missing []string
		for _, id := range signInProviders {
			if _, enabled := s.provider(id); !enabled {
				continue
			}
			if slices.Contains(used, string(id)) {
				ok = append(ok, s.providerName(id))
			} else {
				missing = append(missing, s.providerName(id))
			}
		}
		switch {
		case len(ok)+len(missing) == 0:
			return false, "No sign-in provider is set up.", nil
		case len(missing) > 0:
			return false, "No one has signed in with " + strings.Join(missing, " or ") + " yet. Sign out and in with it to test it.", nil
		}
		// Admin rights and leavers both rest on it (extension spec §35.5).
		company, err := s.identity.Company(ctx)
		if err != nil {
			return false, "", err
		}
		if company == identity.OIDC {
			found, err := s.lastTest(ctx, s.settings.Decode)
			switch {
			case err != nil:
				return false, "", err
			case found == nil:
				return false, "Run Test sign-in for " + s.providerName(company) + ": none has passed with the settings as they are.", nil
			case !found.Refreshed:
				var watches bool
				if s.scim != nil {
					watches, err = s.scim.Watches(ctx)
				}
				if err != nil || !watches {
					return false, "Test sign-in found no refresh token that works, so Iglu would not notice when someone leaves the firm. See what the test says to do, or have the provider send its people by SCIM.", err
				}
			}
		}
		return true, "Signed in with " + strings.Join(ok, " and ") + ".", nil
	case SetupWizardStepIdProxmox:
		check, ok := s.checks["proxmox"]
		if !ok {
			return false, "Proxmox is not set up (PVE_URL). Then run scripts/verify-network.sh on a host and confirm it passed.", nil
		}
		if err := runCheck(ctx, check); err != nil {
			return false, "Proxmox does not answer: " + err.Error(), nil
		}
		return false, "Proxmox answers. Run scripts/verify-network.sh on a host and confirm it passed: an igloo must not reach an un-granted private address.", nil
	case SetupWizardStepIdStorage:
		if s.encryption == nil {
			return false, "", nil
		}
		st, err := s.encryption.Status(ctx)
		if err != nil {
			return false, "", err
		}
		if st.Encrypted {
			return true, "Every storage and folder was found encrypted in the last 7 days.", nil
		}
		open := slices.DeleteFunc(st.Items, func(i atrest.Item) bool { return i.State == atrest.Encrypted || i.Kind == atrest.Other })
		what := "1 storage or folder is"
		if len(open) != 1 {
			what = fmt.Sprintf("%d storages and folders are", len(open))
		}
		return false, what + " not known to be encrypted. See Encryption status, and run scripts/check-storage-encryption.sh on the hosts that have no iglu-hostd.", nil
	case SetupWizardStepIdWebZone:
		var zone string
		if err := s.settings.Decode("hosting.web_zone", &zone); err != nil {
			return false, "", err
		}
		switch {
		case zone == "":
			return false, "No web zone is set, so no site can be hosted under a name.", nil
		case e.Test == nil || e.Test.Zone != zone:
			return false, "The web zone is " + zone + ". Test its DNS and TLS.", nil
		case !e.Test.OK:
			return false, "The web zone is " + zone + ", and its last test failed.", nil
		}
		return true, "The web zone is " + zone + ", and its last test passed.", nil
	case SetupWizardStepIdConfiguration:
		switch {
		case facts.Imported:
			return true, "A configuration bundle has been imported.", nil
		case facts.HasGroups:
			return true, "Groups are in place.", nil
		}
		return false, "There are no groups yet: import a bundle, or start from the starter set.", nil
	case SetupWizardStepIdAdmins:
		have, need, err := s.roles.AdminCount(ctx)
		if err != nil {
			return false, "", err
		}
		approvers := -1
		if s.changes != nil {
			var st changes.State
			if st, err = s.changes.State(ctx); err != nil {
				return false, "", err
			}
			approvers = st.Approvers
		}
		words := fmt.Sprintf("%d of the %d admins Iglu needs", have, need)
		if approvers >= 0 {
			words += fmt.Sprintf(", and %d %s can approve changes", approvers, plural(approvers, "person", "people"))
		}
		return have >= need && approvers != 0 && approvers != 1, words + ".", nil
	case SetupWizardStepIdTemplate:
		if facts.HasTemplate {
			return true, "A template is ready to use.", nil
		}
		return false, "No template is ready yet: build one with scripts/build-template.sh, or register one with iglu-admin template register.", nil
	case SetupWizardStepIdSecurity:
		var fourEyes bool
		if err := s.settings.Decode("admins.require_four_eyes", &fourEyes); err != nil {
			return false, "", err
		}
		words := "Changes need a second approver"
		if !fourEyes {
			words = "Changes do not need a second approver"
		}
		return false, words + ". Read the security settings and confirm they suit the firm.", nil
	}
	return false, "", nil
}

func (r refused) VisitGetSetupResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitSetSetupStepResponse(w http.ResponseWriter) error { return r.write(w) }

// GetSetup is the first-run setup wizard (spec §29.3).
func (s *Server) GetSetup(ctx context.Context, _ GetSetupRequestObject) (GetSetupResponseObject, error) {
	st, err := s.setupState(ctx)
	return GetSetup200JSONResponse(st), err
}

// SetSetupStep confirms, skips or reopens a step.
func (s *Server) SetSetupStep(ctx context.Context, request SetSetupStepRequestObject) (SetSetupStepResponseObject, error) {
	i := slices.IndexFunc(setupSteps, func(d struct {
		id      SetupWizardStepId
		title   string
		href    string
		confirm bool
	}) bool {
		return string(d.id) == request.Step
	})
	if i < 0 {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such setup step."}}, nil
	}
	state := request.Body.State
	if !state.Valid() {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "state is done, skipped or todo."}}, nil
	}
	if state == SetSetupStepJSONBodyStateDone && !setupSteps[i].confirm {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "automatic",
			Message: "Iglu marks this step done itself once it sees it done."}}, nil
	}
	entries, err := s.setupEntries(ctx)
	if err != nil {
		return nil, err
	}
	e := entries[request.Step]
	e.State, e.At = string(state), time.Now().UTC()
	if state == SetSetupStepJSONBodyStateTodo {
		e.State = ""
	}
	if err := s.saveSetupEntry(ctx, request.Step, &e); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "setup.step", TargetType: "setup_step", TargetID: request.Step, Outcome: audit.Success,
		Details: map[string]any{"state": state}})
	st, err := s.setupState(ctx)
	return SetSetupStep200JSONResponse(st), err
}

// TestWebZone looks up a made-up name in the web zone and opens TLS to it.
func (s *Server) TestWebZone(ctx context.Context, _ TestWebZoneRequestObject) (TestWebZoneResponseObject, error) {
	var zone string
	if err := s.settings.Decode("hosting.web_zone", &zone); err != nil {
		return nil, err
	}
	t := zoneTest{Zone: zone, At: time.Now().UTC(), Message: "Set the web zone first."}
	if zone != "" {
		probe := s.webZoneProbe
		switch {
		case probe != nil:
		case s.mock:
			probe = func(context.Context, string) (bool, string) {
				return true, "Mock mode: Iglu did not look the name up. A real install checks the wildcard record and the certificate."
			}
		default:
			probe = probeWebZone
		}
		t.OK, t.Message = probe(ctx, zone)
	}
	entries, err := s.setupEntries(ctx)
	if err != nil {
		return nil, err
	}
	e := entries[string(SetupWizardStepIdWebZone)]
	e.Test = &t
	if e.At.IsZero() {
		e.At = t.At
	}
	if err := s.saveSetupEntry(ctx, string(SetupWizardStepIdWebZone), &e); err != nil {
		return nil, err
	}
	outcome := audit.Success
	if !t.OK {
		outcome = audit.Failure
	}
	s.record(ctx, audit.Event{Action: "setup.web_zone_test", Outcome: outcome, Details: map[string]any{"zone": zone, "message": t.Message}})
	st, err := s.setupState(ctx)
	return TestWebZone200JSONResponse(st), err
}

// probeWebZone resolves a random name under the zone, which only the
// wildcard record answers, and checks the certificate it serves on 443.
func probeWebZone(ctx context.Context, zone string) (bool, string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	label := make([]byte, 4)
	_, _ = rand.Read(label)
	name := "iglu-setup-check-" + hex.EncodeToString(label) + "." + zone
	addrs, err := net.DefaultResolver.LookupHost(ctx, name)
	if err != nil || len(addrs) == 0 {
		return false, "No address for " + name + ": add the wildcard record *." + zone + " to the firm's internal DNS, pointing at Iglu's edge."
	}
	d := tls.Dialer{Config: &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(name, "443"))
	if err != nil {
		return false, fmt.Sprintf("%s answers at %s, but TLS failed: %v. Install the wildcard certificate from the firm's internal CA on the edge.", name, addrs[0], err)
	}
	_ = conn.Close()
	return true, fmt.Sprintf("%s answers at %s with a trusted certificate for that name.", name, addrs[0])
}

// ValidateStarterSet checks the starter set as an import (spec §29.3).
func (s *Server) ValidateStarterSet(ctx context.Context, _ ValidateStarterSetRequestObject) (ValidateStarterSetResponseObject, error) {
	session, _ := currentSession(ctx)
	bundle, err := s.export.Starter(ctx, configio.Person{Name: session.DisplayName, UPN: session.Email})
	if err != nil {
		return nil, err
	}
	v, err := s.export.Validate(ctx, bundle, session.UserID)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "config.import_validate", Outcome: audit.Success, Details: map[string]any{
		"import_id": v.ID, "signature": v.Signature, "starter_set": true, "problems": len(v.Problems)}})
	var out ImportValidation
	b, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	return ValidateStarterSet200JSONResponse(out), err
}
