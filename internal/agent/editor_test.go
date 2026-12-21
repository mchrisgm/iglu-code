package agent

import (
	"context"
	"encoding/json"
	"io"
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
