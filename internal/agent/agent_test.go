package agent

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

const control = "control-token-0123456789abcdefghijklmnopq"

// serve runs the agent's handler over TLS with a fresh certificate, and
// returns its address and certificate fingerprint and how many syncs ran.
func serve(t *testing.T, iglu *Callers) (netip.AddrPort, string, *int) {
	t.Helper()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	syncs := 0
	s := &Server{
		Iglu: iglu, ControlHash: agentapi.Hash(control), Version: "2026.12.1",
		Started: time.Now().Add(-time.Minute), Root: t.TempDir(), Now: time.Now, Sync: func() { syncs++ },
	}
	s.Files, _ = testFiles(t)
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), &syncs
}

// Iglu makes a client for each thing it does with an igloo, so one that kept
// its connection would leave a connection behind every minute.
func TestAnAgentClientLeavesNoConnectionBehind(t *testing.T) {
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{ControlHash: agentapi.Hash(control), Started: time.Now(), Root: t.TempDir(), Now: time.Now, Iglu: mustLoopback()}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	closed := make(chan struct{}, 10)
	ts.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateClosed {
			closed <- struct{}{}
		}
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
	if _, err := c.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Error("the connection is still open ten seconds after the only call")
	}
}

func TestIgluCallsTheAgentThroughThePinnedCertificate(t *testing.T) {
	ctx := context.Background()
	addr, pin, syncs := serve(t, mustLoopback())
	c := agentapi.NewClient(addr, pin, control)

	st, err := c.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Version != "2026.12.1" || st.UptimeSeconds < 60 || st.DiskTotal == 0 || st.DiskUsed > st.DiskTotal {
		t.Errorf("status %+v", st)
	}
	if err := c.Heartbeat(ctx); err != nil {
		t.Error(err)
	}
	if err := c.Sync(ctx); err != nil || *syncs != 1 {
		t.Errorf("sync: %v, ran %d times", err, *syncs)
	}

	other := agentapi.NewClient(addr, agentapi.Fingerprint([]byte("another certificate")), control)
	if _, err := other.Status(ctx); err == nil {
		t.Error("a client trusted a certificate other than the pinned one")
	}
	wrong := agentapi.NewClient(addr, pin, "guessed")
	if err := wrong.Heartbeat(ctx); err == nil {
		t.Error("the agent accepted the wrong control token")
	}
}

func TestTheAgentRefusesCallsFromAnyoneButIglu(t *testing.T) {
	addr, pin, _ := serve(t, &Callers{Iglu: netip.MustParseAddr("10.77.0.1")})
	if err := agentapi.NewClient(addr, pin, control).Heartbeat(context.Background()); err == nil {
		t.Error("the agent accepted a call from an address other than Iglu's")
	}
}

func TestAuthorizeChecksAddressTokenAndTime(t *testing.T) {
	iglu := (&Callers{Iglu: netip.MustParseAddr("10.77.0.1")}).Has
	now := time.Unix(1_800_000_000, 0)
	req := func(from, token string, at time.Time) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/status", nil)
		r.RemoteAddr = from
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if !at.IsZero() {
			r.Header.Set(agentapi.TimeHeader, strconv.FormatInt(at.Unix(), 10))
		}
		return r
	}
	cases := []struct {
		name string
		r    *http.Request
		ok   bool
	}{
		{"Iglu, fresh", req("10.77.0.1:40000", control, now.Add(-59*time.Second)), true},
		{"Iglu as IPv4-mapped IPv6", req("[::ffff:10.77.0.1]:40000", control, now), true},
		{"another igloo", req("10.77.0.9:40000", control, now), false},
		{"no token", req("10.77.0.1:40000", "", now), false},
		{"wrong token", req("10.77.0.1:40000", "guessed", now), false},
		{"no timestamp", req("10.77.0.1:40000", control, time.Time{}), false},
		{"stale", req("10.77.0.1:40000", control, now.Add(-61*time.Second)), false},
		{"from the future", req("10.77.0.1:40000", control, now.Add(61*time.Second)), false},
	}
	for _, tc := range cases {
		reason := agentapi.Authorize(tc.r, iglu, agentapi.Hash(control), now)
		if (reason == "") != tc.ok {
			t.Errorf("%s: reason %q", tc.name, reason)
		}
	}
}

func TestTheCertificateIsMadeOnceAndKeptPrivate(t *testing.T) {
	dir := t.TempDir()
	first, err := Certificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Certificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if agentapi.Fingerprint(first.Certificate[0]) != agentapi.Fingerprint(again.Certificate[0]) {
		t.Error("a second start made a new certificate, which would break the pin")
	}
	info, err := os.Stat(filepath.Join(dir, "agent.key"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key file: %v, mode %v", err, info.Mode())
	}
}

func TestEnrolKeepsTheTokenAndOnlyTheControlHash(t *testing.T) {
	var got agentapi.EnrolRequest
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/enrol" || json.NewDecoder(r.Body).Decode(&got) != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(agentapi.Credentials{Token: "agent-token", Control: control})
	}))
	defer ts.Close()
	dir := t.TempDir()
	req := agentapi.EnrolRequest{MAC: "02:aa:bb:cc:dd:ee", EnrolKey: "k", TemplateBuildID: "b", CertSHA256: "pin"}

	if _, ok, err := Enrolled(dir); ok || err != nil {
		t.Fatalf("a fresh igloo counts as enrolled: %v %v", ok, err)
	}
	hash, err := Enrol(context.Background(), ts.Client(), ts.URL, req, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != req {
		t.Errorf("Iglu received %+v", got)
	}
	stored, ok, err := Enrolled(dir)
	if err != nil || !ok || string(stored) != string(agentapi.Hash(control)) || string(hash) != string(stored) {
		t.Errorf("stored control hash ok=%v err=%v", ok, err)
	}
	token, err := os.ReadFile(filepath.Join(dir, "token")) //nolint:gosec // test temp dir
	if err != nil || string(token) != "agent-token" {
		t.Errorf("token file %q: %v", token, err)
	}
	for _, name := range []string{"token", "control.sha256"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", name, err)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		raw, _ := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // test temp dir
		if string(raw) == control {
			t.Errorf("%s holds the control token itself", e.Name())
		}
	}
}

// A duplicate is a clone of another igloo's disk (spec §25.1), so it starts
// with that one's credentials, SSH host keys and job records.
func TestACopiedDiskForgetsTheIglooItCameFrom(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := Claim(dir, "02:aa:bb:cc:dd:01"); err != nil {
		t.Fatal(err)
	}
	keep := func(name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	keep("control.sha256")
	keep("token")
	keep("jobs/run-1.json")
	keep("../ssh/" + sshHostKey) // Windows has it elsewhere, and these in the same folder
	stays := []string{"enrol.key", "build-id", "home/tools/tool.exe"}
	for _, name := range append(stays, LogFile) {
		keep(name)
	}

	ssh := filepath.Join(dir, "..", "ssh")
	if err := Claim(dir, "02:aa:bb:cc:dd:01", ssh); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Enrolled(dir); !ok || err != nil {
		t.Fatalf("a restart forgot the enrolment: %v", err)
	}

	if err := Claim(dir, "02:aa:bb:cc:dd:02", ssh); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Enrolled(dir); ok || err != nil {
		t.Errorf("the copy counts as enrolled: %v", err)
	}
	for _, name := range []string{"token", "jobs", "../ssh"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the copy kept %s: %v", name, err)
		}
	}
	for _, name := range stays {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("the copy lost %s: %v", name, err)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, LogFile)); err != nil || info.Size() != 0 { // the agent has it open
		t.Errorf("the log of the igloo it came from: %v", err)
	}
	keep("token")
	if err := Claim(dir, "02:aa:bb:cc:dd:02"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "token")); err != nil {
		t.Errorf("the copy forgot its own token at its next start: %v", err)
	}
}

func TestEnrolReportsARefusal(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"refused"}`, http.StatusForbidden)
	}))
	defer ts.Close()
	_, err := Enrol(context.Background(), ts.Client(), ts.URL, agentapi.EnrolRequest{}, t.TempDir())
	if !errors.Is(err, ErrRefused) {
		t.Errorf("got %v", err)
	}
}

func mustLoopback() *Callers { return &Callers{Iglu: netip.MustParseAddr("127.0.0.1")} }
