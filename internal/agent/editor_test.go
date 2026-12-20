package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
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
	call := func(method, p string) *http.Response {
		req, _ := http.NewRequestWithContext(ctx, method, "http://iglu"+p, nil)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}

	if resp := call("GET", "/v1/igloo"); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("before Iglu sent anything = %d", resp.StatusCode)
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
	if resp := call("GET", "/v1/igloo"); resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&got) != nil ||
		got.Name != "risk-model" || got.Links.Finish != sent.Links.Finish || !got.IdleStopAt.Equal(stop) {
		t.Errorf("igloo %d %+v", resp.StatusCode, got)
	}
	// Nothing with side effects is offered here.
	for _, p := range []string{"/editor", "/v1/finish", "/apps/apply", "/status"} {
		if resp := call("POST", p); resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s on the socket = %d", p, resp.StatusCode)
		}
	}
	if s.keptWorking() != nil {
		t.Error("kept working before anyone pressed it")
	}
	if resp := call("POST", "/v1/keep-working"); resp.StatusCode != http.StatusNoContent {
		t.Errorf("keep working = %d", resp.StatusCode)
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
