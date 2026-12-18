package hostd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

const mountinfo = `22 1 0:21 / /proc rw,nosuid,nodev,noexec,relatime shared:12 - proc proc rw
101 29 0:55 / /srv/iglu/drives/shared/research/ro ro,nosuid,nodev,noexec,relatime shared:60 - cifs //files.firm/research rw,vers=3.1.1,seal
102 29 0:56 / /srv/iglu/drives/igloo-7f3a/team\040share rw,nosuid,nodev,noexec,relatime shared:61 - nfs4 files.firm:/team rw
103 29 0:57 / /srv/iglu/drivesextra rw - tmpfs tmpfs rw
`

func server(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	info := filepath.Join(dir, "mountinfo")
	if err := os.WriteFile(info, []byte(mountinfo), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Server{Creds: filepath.Join(dir, "creds"), MountInfo: info}
}

func post(t *testing.T, h http.Handler, action string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/"+action, bytes.NewReader(raw)))
	return rec
}

func TestListMountsReportsOnlyTheDrivesTree(t *testing.T) {
	rec := post(t, server(t).Handler(), "list_mounts", struct{}{})
	var got hostapi.Mounts
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	want := []hostapi.Mount{
		{Path: "/srv/iglu/drives/shared/research/ro", Source: "//files.firm/research", FSType: "cifs", ReadOnly: true},
		{Path: "/srv/iglu/drives/igloo-7f3a/team share", Source: "files.firm:/team", FSType: "nfs4"},
	}
	if len(got.Mounts) != len(want) || got.Mounts[0] != want[0] || got.Mounts[1] != want[1] {
		t.Errorf("mounts %+v", got.Mounts)
	}
}

func TestCredentialsAreKeptForRootAloneAndDropped(t *testing.T) {
	s := server(t)
	h := s.Handler()
	if rec := post(t, h, "put_credential", hostapi.Credential{ID: "research-ro", Content: "username=svc\npassword=s3cret\n"}); rec.Code != http.StatusNoContent {
		t.Fatalf("put %d %s", rec.Code, rec.Body)
	}
	file := filepath.Join(s.Creds, "research-ro")
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("credential file %v, %v", st, err)
	}
	if dir, _ := os.Stat(s.Creds); dir.Mode().Perm() != 0o700 {
		t.Errorf("credentials folder mode %v", dir.Mode().Perm())
	}
	for range 2 { // dropping twice is fine
		if rec := post(t, h, "drop_credential", hostapi.CredentialRef{ID: "research-ro"}); rec.Code != http.StatusNoContent {
			t.Fatalf("drop %d %s", rec.Code, rec.Body)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the credential is still there: %v", err)
	}
}

func TestBadCallsAreRefused(t *testing.T) {
	h := server(t).Handler()
	for name, c := range map[string]struct {
		action string
		body   any
		status int
	}{
		"a path in the id":    {"put_credential", hostapi.Credential{ID: "../etc/passwd", Content: "x"}, http.StatusBadRequest},
		"an upper-case id":    {"drop_credential", hostapi.CredentialRef{ID: "Research"}, http.StatusBadRequest},
		"an empty credential": {"put_credential", hostapi.Credential{ID: "a", Content: ""}, http.StatusBadRequest},
		"a huge credential":   {"put_credential", hostapi.Credential{ID: "a", Content: strings.Repeat("x", hostapi.MaxCredential+1)}, http.StatusBadRequest},
		"an unknown field":    {"drop_credential", map[string]string{"id": "a", "path": "/etc"}, http.StatusBadRequest},
		"an unknown action":   {"run", map[string]string{"cmd": "id"}, http.StatusNotFound},
	} {
		if rec := post(t, h, c.action, c.body); rec.Code != c.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/list_mounts", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET list_mounts: %d", rec.Code)
	}
}
