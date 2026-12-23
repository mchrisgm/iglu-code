package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// §30: mock mode's editors read a real socket holding what Iglu sent.
func TestTheMockAgentServesTheEditorSocket(t *testing.T) {
	ctx := context.Background()
	editors := &mockEditors{dir: t.TempDir()}
	t.Cleanup(editors.close)
	info := agentapi.EditorInfo{IglooID: "09000000-0000-0000-0000-000000000000", Name: "risk-model",
		Sources: []agentapi.EditorSource{{Slug: "demo-market-data", Name: "Demo market data", EnvVars: []string{}}},
		Sites:   []agentapi.EditorSite{{Name: "riskapp", State: "live"}}}
	if err := editors.dial(netip.AddrPort{}, "", "").SetEditor(ctx, info); err != nil {
		t.Fatal(err)
	}
	socket := editors.socket(info.IglooID)
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	call := func(method, path string) (int, string) {
		req, _ := http.NewRequestWithContext(ctx, method, "http://iglu"+path, strings.NewReader(`{"source":"demo-market-data"}`))
		res, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var body json.RawMessage
		_ = json.NewDecoder(res.Body).Decode(&body)
		return res.StatusCode, string(body)
	}
	code, body := call("GET", "/v1/igloo")
	for _, want := range []string{`"demo-market-data"`, `"riskapp"`, `"port":8501`, `"streamlit"`} {
		if code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("igloo = %d %s, want %s", code, body, want)
		}
	}
	if strings.Contains(body, `"port":8081`) {
		t.Errorf("the agent's own port is listed: %s", body)
	}
	if code, body := call("POST", "/v1/data-test"); code != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Errorf("test = %d %s", code, body)
	}
	if code, _ := call("POST", "/v1/keep-working"); code != http.StatusNoContent {
		t.Errorf("keep working = %d", code)
	}

	// The mock workspace page shows the same.
	rec := httptest.NewRecorder()
	ig := store.Igloo{ID: pgtype.UUID{Bytes: [16]byte{9}, Valid: true}, Name: "risk-model"}
	editors.page(ig, workspace.Visitor{Role: workspace.Owner, App: "vscode"}).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	for _, want := range []string{"Demo market data", "riskapp", "8501", socket} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("page lacks %q: %s", want, rec.Body)
		}
	}
}
