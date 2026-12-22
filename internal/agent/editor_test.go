package agent

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestEditorsReadWhatIgluSentOnTheSocketAndKeepWorkingCounts(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0).UTC()
	s := &Server{Iglu: netip.MustParseAddr("127.0.0.1"), Now: func() time.Time { return now }}

	path := filepath.Join(t.TempDir(), "run", "agent.sock")
	l, err := ListenSocket(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o660 || fi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket %v, %v", fi.Mode(), err)
	}
	hs := &http.Server{Handler: s.Socket(), ReadHeaderTimeout: time.Second}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	call := func(method, p string) (int, []byte) {
		req, _ := http.NewRequestWithContext(ctx, method, "http://iglu"+p, nil)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}

	if code, _ := call("GET", "/v1/igloo"); code != http.StatusServiceUnavailable {
		t.Errorf("before Iglu sent anything = %d", code)
	}
	stop := now.Add(25 * time.Minute)
	sent := agentapi.EditorInfo{IglooID: "ig-1", Name: "risk-model", Apps: []string{"vscode"}, IdleStopAt: &stop,
		Links: agentapi.EditorLinks{Finish: "https://iglu.example/igloos/ig-1?action=finish&source=editor"}}
	if s.editorHash() != "" {
		t.Error("a hash before Iglu sent anything")
	}
	s.editor.info = &sent
	if s.editorHash() != agentapi.EditorHash(sent) {
		t.Error("the hash differs from Iglu's")
	}
	var got agentapi.EditorInfo
	if code, body := call("GET", "/v1/igloo"); code != http.StatusOK || json.Unmarshal(body, &got) != nil ||
		got.Name != "risk-model" || got.Links.Finish != sent.Links.Finish || !got.IdleStopAt.Equal(stop) {
		t.Errorf("igloo %d %+v", code, got)
	}
	// Nothing with side effects is offered here.
	for _, p := range []string{"/editor", "/v1/finish", "/apps/apply", "/status"} {
		if code, _ := call("POST", p); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s on the socket = %d", p, code)
		}
	}
	if s.keptWorking() != nil {
		t.Error("kept working before anyone pressed it")
	}
	if code, _ := call("POST", "/v1/keep-working"); code != http.StatusNoContent {
		t.Errorf("keep working = %d", code)
	}
	if k := s.keptWorking(); k == nil || !k.Equal(now) {
		t.Errorf("kept working at %v", k)
	}
}

func TestIgluSendsTheEditorInfo(t *testing.T) {
	ctx := context.Background()
	addr, pin, _ := serve(t, netip.MustParseAddr("127.0.0.1"))
	c := agentapi.NewClient(addr, pin, control)
	if err := c.SetEditor(ctx, agentapi.EditorInfo{Name: "risk-model", Apps: []string{"vscode"}}); err != nil {
		t.Fatal(err)
	}
}

func TestEditorsAreToldOfPinFallbacks(t *testing.T) {
	work, pins := filepath.Join(t.TempDir(), "work"), t.TempDir()
	for path, text := range map[string]string{
		filepath.Join(work, "models", ".mise.local.toml"): "# Written by Iglu (spec §12.22): x\n# python 3.9 is pinned; 3.12.8 is used.\n[tools]\n",
		filepath.Join(work, "own", ".mise.local.toml"):    "# mine\n# python 1 is pinned; 2 is used.\n",
		filepath.Join(pins, "models", "r"):                "4.5.1\n4.1\n",
		filepath.Join(pins, "models", "dotnet"):           "10.0.1\n\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{Git: Git{WorkDir: work}, Runtimes: Runtimes{Pins: pins}}
	s.editor.info = &agentapi.EditorInfo{IglooID: "ig-1"}
	rec := httptest.NewRecorder()
	s.Socket().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/igloo", nil))
	var got agentapi.EditorInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []agentapi.EditorFallback{{Dir: "models", Lang: "python", Pinned: "3.9", Used: "3.12.8"}, {Dir: "models", Lang: "r", Pinned: "4.1", Used: "4.5.1"}}
	if !slices.Equal(got.Fallbacks, want) {
		t.Errorf("fallbacks = %+v", got.Fallbacks)
	}
}

func TestTheSocketShowsWhatIsListeningNow(t *testing.T) {
	proc := t.TempDir()
	// 8501 (0x2135) on two addresses, and the agent's own 8788 (0x2254), which no site may use.
	write(t, proc, map[string]string{
		"net/tcp": "  sl\n" +
			"  0: 00000000:2135 00000000:0000 0A 0:0 0:0 0 1000 0 11 1\n" +
			"  1: 0100007F:2135 00000000:0000 0A 0:0 0:0 0 1000 0 12 1\n" +
			"  2: 00000000:2254 00000000:0000 0A 0:0 0:0 0 0 0 13 1\n",
		"100/comm": "streamlit\n",
	})
	if err := os.MkdirAll(filepath.Join(proc, "100", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[11]", filepath.Join(proc, "100", "fd", "3")); err != nil {
		t.Fatal(err)
	}
	s := &Server{ProcRoot: proc, Git: Git{WorkDir: filepath.Join(t.TempDir(), "work")}}
	s.editor.info = &agentapi.EditorInfo{Name: "risk-model", Ports: []agentapi.EditorPort{}}
	rec := httptest.NewRecorder()
	s.Socket().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/igloo", nil))
	var got agentapi.EditorInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if want := []agentapi.EditorPort{{Port: 8501, Process: "streamlit"}}; !slices.Equal(got.Ports, want) {
		t.Errorf("ports = %+v, want %+v", got.Ports, want)
	}
}

func TestEditorsTestAConnectionThroughTheSocket(t *testing.T) {
	var ran [][]string
	s := &Server{Git: Git{Run: func(_ context.Context, argv, _ []string, _ io.Writer) ([]byte, error) {
		ran = append(ran, argv)
		return []byte("motd\n{\"ok\": true, \"check\": \"SELECT 1\", \"detail\": \"\"}\n"), nil
	}}}
	post := func(body string) (int, agentapi.DataTest) {
		rec := httptest.NewRecorder()
		s.Socket().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/data-test", strings.NewReader(body)))
		var got agentapi.DataTest
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		return rec.Code, got
	}
	if code, got := post(`{"source":"trades-uat"}`); code != http.StatusOK || !got.OK || got.Check != "SELECT 1" || len(ran) != 1 || ran[0][len(ran[0])-1] != "trades-uat" {
		t.Errorf("test = %d %+v, ran %v", code, got, ran)
	}
	for _, body := range []string{`{"source":"../etc"}`, `{"source":""}`, `nonsense`} {
		if code, _ := post(body); code != http.StatusBadRequest || len(ran) != 1 {
			t.Errorf("%s = %d, ran %v", body, code, ran)
		}
	}
}

func TestTheSocketSaysWhenTheIglooIsPatching(t *testing.T) {
	s := &Server{Git: Git{WorkDir: filepath.Join(t.TempDir(), "work")}, ProcRoot: t.TempDir()}
	s.editor.info = &agentapi.EditorInfo{Status: "running"}
	status := func() string {
		rec := httptest.NewRecorder()
		s.Socket().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/igloo", nil))
		var got agentapi.EditorInfo
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		return got.Status
	}
	s.patching.Add(1)
	if got := status(); got != "patching" {
		t.Errorf("while patching = %q", got)
	}
	s.patching.Add(-1)
	if got := status(); got != "running" {
		t.Errorf("after = %q", got)
	}
}
