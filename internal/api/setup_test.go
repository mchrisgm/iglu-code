package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

func setupStep(t *testing.T, st SetupState, id SetupWizardStepId) SetupWizardStep {
	t.Helper()
	for _, s := range st.Steps {
		if s.Id == id {
			return s
		}
	}
	t.Fatalf("no step %s in %+v", id, st)
	return SetupWizardStep{}
}

// Spec §29.3: the first-run setup wizard has eight steps, resumable, each
// skippable but flagged until done; Iglu checks what it can itself.
func TestTheSetupWizardTracksEightSteps(t *testing.T) {
	s, pool := changeServer(t) // carol is the only approver: bootstrap mode applies at once
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	const path = "/api/admin/setup"
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("setup for someone without settings.manage = %d", rec.Code)
	}
	st := decode[SetupState](t, call(s, http.MethodGet, path, carol))
	if len(st.Steps) != 8 || st.Total != 8 || st.Started || st.Finished {
		t.Fatalf("a fresh install's setup = %+v", st)
	}
	if setupStep(t, st, SetupWizardStepIdConfiguration).State != SetupWizardStepStateTodo {
		t.Errorf("configuration before any groups = %+v", setupStep(t, st, SetupWizardStepIdConfiguration))
	}

	// Each provider counts once somebody has signed in with it.
	if id := setupStep(t, st, SetupWizardStepIdIdentity); id.State != SetupWizardStepStateTodo || !strings.HasPrefix(id.Detail, "No one has signed in with GitHub yet.") {
		t.Errorf("identity before a GitHub sign-in = %+v", id)
	}
	signIn(t, s, "github", "hugo")
	st = decode[SetupState](t, call(s, http.MethodGet, path, carol))
	if id := setupStep(t, st, SetupWizardStepIdIdentity); id.State != SetupWizardStepStateDone || id.Detail != "Signed in with Microsoft and GitHub." {
		t.Errorf("identity after one = %+v", id)
	}

	// A person confirms what Iglu cannot see, and skips what can wait.
	if rec := send(s, http.MethodPut, path+"/steps/template", `{"state":"done"}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("confirming a step Iglu checks itself = %d", rec.Code)
	}
	if rec := send(s, http.MethodPut, path+"/steps/nonsense", `{"state":"skipped"}`, carol); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown step = %d", rec.Code)
	}
	st = decode[SetupState](t, send(s, http.MethodPut, path+"/steps/security", `{"state":"done"}`, carol))
	if !st.Started || setupStep(t, st, SetupWizardStepIdSecurity).State != SetupWizardStepStateDone {
		t.Fatalf("after confirming the security review = %+v", st)
	}
	st = decode[SetupState](t, send(s, http.MethodPut, path+"/steps/template", `{"state":"skipped"}`, carol))
	if setupStep(t, st, SetupWizardStepIdTemplate).State != SetupWizardStepStateSkipped {
		t.Errorf("a skipped step = %+v", setupStep(t, st, SetupWizardStepIdTemplate))
	}
	done := st.Done
	st = decode[SetupState](t, send(s, http.MethodPut, path+"/steps/security", `{"state":"todo"}`, carol))
	if st.Done != done-1 {
		t.Errorf("reopening a step: %d done, was %d", st.Done, done)
	}

	// The web zone counts once its DNS and TLS test passes for that zone.
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('hosting.web_zone', '"apps.firm.internal"')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s.webZoneProbe = func(context.Context, string) (bool, string) { return false, "No address for it." }
	zone := setupStep(t, decode[SetupState](t, send(s, http.MethodPost, path+"/web-zone-test", ``, carol)), SetupWizardStepIdWebZone)
	if zone.State == SetupWizardStepStateDone || zone.Test == nil || zone.Test.Ok {
		t.Errorf("a failing zone test = %+v", zone)
	}
	s.webZoneProbe = func(_ context.Context, z string) (bool, string) { return z == "apps.firm.internal", "Answers." }
	if zone := setupStep(t, decode[SetupState](t, send(s, http.MethodPost, path+"/web-zone-test", ``, carol)), SetupWizardStepIdWebZone); zone.State != SetupWizardStepStateDone {
		t.Errorf("a passing zone test = %+v", zone)
	}

	// The starter set goes through the import like any bundle.
	v := decode[ImportValidation](t, send(s, http.MethodPost, path+"/starter-set", ``, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	if len(v.Problems) > 0 || v.Signature.Status != "trusted" || got["groups/developers"] != "create" || got["policies/analysts-starter"] != "create" {
		t.Fatalf("starter set = %+v, problems %v", got, v.Problems)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"skip"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	st = decode[SetupState](t, call(s, http.MethodGet, path, carol))
	if setupStep(t, st, SetupWizardStepIdConfiguration).State != SetupWizardStepStateDone {
		t.Errorf("configuration after the starter set = %+v", setupStep(t, st, SetupWizardStepIdConfiguration))
	}
	// With the last steps done or confirmed the wizard is finished.
	if _, err := pool.Exec(ctx, `INSERT INTO templates (id, version, name, flavour, vmid, status) VALUES ('base', '1', 'Base', 'base', 9000, 'current')`); err != nil {
		t.Fatal(err)
	}
	signIn(t, s, "github", "hugo")    // the other provider's test sign-in
	signIn(t, s, "microsoft", "lucy") // a second admin, who can approve too
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"cluster.pve_storage","value":"tank"}]}`, carol); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	if err := s.encryption.Import(ctx, hostapi.EncryptionReport{Version: 1, Node: "pve1", CheckedAt: time.Now(),
		Storages: []hostapi.EncryptedStorage{{ID: "tank", Type: "zfspool", Encryption: hostapi.Encryption{Encrypted: true}}}}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"proxmox", "security"} {
		if st.Finished {
			t.Errorf("finished before %s", step)
		}
		st = decode[SetupState](t, send(s, http.MethodPut, path+"/steps/"+step, `{"state":"done"}`, carol))
	}
	if !st.Finished || st.Done != 8 {
		t.Errorf("after every step: %d of %d done, finished %v: %+v", st.Done, st.Total, st.Finished, st.Steps)
	}
	var audited int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('setup.step', 'setup.web_zone_test')`).Scan(&audited); err != nil || audited != 7 {
		t.Errorf("setup audit = %d (%v)", audited, err)
	}
}
