package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

const storagePath = "/api/admin/storage-encryption"

// The Encryption status card (spec §18).
func TestStorageEncryptionStatus(t *testing.T) {
	s, pool := authServer(t)
	carol, erin, dave := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "erin"), signIn(t, s, "microsoft", "dave")
	if rec := call(s, http.MethodGet, storagePath, dave); rec.Code != http.StatusForbidden {
		t.Errorf("someone without system.read = %d", rec.Code)
	}
	if rec := call(s, http.MethodPost, storagePath+"/check", erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor asking the nodes = %d", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, template_vmids)
		VALUES ('pve1', true, 16, 65536, 1000, 0, now(), now(), '{tank}', '{}', '{}'), ('pve2', true, 16, 65536, 1000, 0, now(), now(), '{tank}', '{}', '{}')`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"cluster.pve_storage","value":"tank"}]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("setting the storage = %d %s", rec.Code, rec.Body)
	}
	got := decode[StorageEncryption](t, call(s, http.MethodGet, storagePath, erin))
	if got.Encrypted || got.CheckedAt != nil || len(got.Problems) != 1 || len(got.Items) != 3 || got.Items[0].State != "unchecked" || got.Items[0].Where != "pve1" {
		t.Errorf("before any check = %+v", got)
	}

	fake := hostapi.NewFake()
	s.encryption.Hosts = func(node string) (hostapi.Host, error) {
		if node == "pve2" {
			return nil, &hostapi.Error{Status: 502, Message: "pve2 does not answer"}
		}
		return fake.Hosts()(node)
	}
	got = decode[StorageEncryption](t, call(s, http.MethodPost, storagePath+"/check", carol))
	if len(got.Failed) != 1 || got.Failed[0].Node != "pve2" || !strings.Contains(got.Failed[0].Reason, "does not answer") || got.Items[0].State != "encrypted" || got.CheckedAt == nil {
		t.Errorf("after asking the nodes = %+v", got)
	}
	if !slices.ContainsFunc(events(t, pool), func(e string) bool { return strings.HasPrefix(e, "storage.check success") }) {
		t.Errorf("not audited: %v", events(t, pool))
	}
}

// Encrypted storage cannot be required while something is known to be open,
// or not known at all: Iglu would not start again (spec §31).
func TestRequiringEncryptedStorageNeedsAGoodCheck(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	change := func(body string) (int, string) {
		t.Helper()
		rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[`+body+`]}`, carol)
		return rec.Code, rec.Body.String()
	}
	const on = `{"key":"storage.require_encrypted","value":true}`
	if c, body := change(`{"key":"cluster.pve_storage","value":"tank"},` + on); c != http.StatusConflict || !strings.Contains(body, "igloo storage tank was not found encrypted") {
		t.Fatalf("with an unchecked storage = %d %s", c, body)
	}
	report := hostapi.EncryptionReport{Version: 1, Node: "pve1", CheckedAt: time.Now(), Storages: []hostapi.EncryptedStorage{
		{ID: "tank", Type: "zfspool", Encryption: hostapi.Encryption{Encrypted: true, Cipher: "aes-256-gcm", KeysLoaded: true}}, {ID: "other", Type: "dir"}}}
	if err := s.encryption.Import(t.Context(), report); err != nil {
		t.Fatal(err)
	}
	if c, body := change(`{"key":"cluster.pve_storage","value":"tank"},` + on); c != http.StatusOK {
		t.Fatalf("with a good check = %d %s", c, body)
	}
	if c, _ := change(`{"key":"cluster.pve_storage","value":"other"}`); c != http.StatusConflict {
		t.Errorf("moving to an open storage while it is required = %d", c)
	}
	if c, body := change(`{"key":"storage.require_encrypted","reset":true}`); c != http.StatusOK {
		t.Errorf("switching it off = %d %s", c, body)
	}
	if c, _ := change(`{"key":"cluster.pve_storage","value":"other"}`); c != http.StatusOK {
		t.Errorf("moving to it then = %d", c)
	}
}

// The setup wizard reads the check itself (spec §29.3 step 3).
func TestTheSetupWizardReadsTheEncryptionCheck(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	step := func() SetupWizardStep {
		t.Helper()
		st := decode[SetupState](t, call(s, http.MethodGet, "/api/admin/setup", carol))
		return st.Steps[slices.IndexFunc(st.Steps, func(x SetupWizardStep) bool { return x.Id == SetupWizardStepIdStorage })]
	}
	if got := step(); got.State != SetupWizardStepStateTodo || !got.Automatic || !strings.Contains(got.Detail, "check-storage-encryption.sh") {
		t.Errorf("before = %+v", got)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"cluster.pve_storage","value":"tank"}]}`, carol); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	if err := s.encryption.Import(t.Context(), hostapi.EncryptionReport{Version: 1, Node: "pve1", CheckedAt: time.Now(),
		Storages: []hostapi.EncryptedStorage{{ID: "tank", Type: "zfspool", Encryption: hostapi.Encryption{Encrypted: true}}}}); err != nil {
		t.Fatal(err)
	}
	if got := step(); got.State != SetupWizardStepStateDone {
		t.Errorf("after = %+v", got)
	}
}
