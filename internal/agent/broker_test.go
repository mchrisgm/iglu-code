package agent

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestTheSocketRelaysDataCredentialRequestsToIglu(t *testing.T) {
	ctx := context.Background()
	var asked agentapi.DataCredentialRequest
	s := &Server{Iglu: netip.MustParseAddr("127.0.0.1"), Now: time.Now,
		Broker: func(_ context.Context, r agentapi.DataCredentialRequest) (int, []byte, error) {
			asked = r
			if r.Source == "gone" {
				return http.StatusForbidden, []byte(`{"error":"not_attached","message":"That data source is not attached."}`), nil
			}
			return http.StatusOK, []byte(`{"source":"trades-uat","password":"pw"}`), nil
		}}
	path := filepath.Join(t.TempDir(), "agent.sock")
	l, err := ListenSocket(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: s.Socket(), ReadHeaderTimeout: time.Second}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	call := func(body string) (int, string) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://iglu/v1/data-credential", strings.NewReader(body))
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, body := call(`{"source":"trades-uat","purpose":"connect"}`); code != http.StatusOK || !strings.Contains(body, `"password":"pw"`) || asked.Source != "trades-uat" {
		t.Errorf("relayed = %d %s (asked %+v)", code, body, asked)
	}
	if code, body := call(`{"source":"gone","purpose":"connect"}`); code != http.StatusForbidden || !strings.Contains(body, "not_attached") {
		t.Errorf("Iglu's refusal = %d %s", code, body)
	}
	asked = agentapi.DataCredentialRequest{}
	for _, bad := range []string{`{"source":"../etc","purpose":"connect"}`, `{"source":"a","purpose":"Two words"}`, `not json`} {
		if code, _ := call(bad); code != http.StatusBadRequest || asked.Source != "" {
			t.Errorf("%s = %d, relayed %+v", bad, code, asked)
		}
	}
	s.Broker = func(context.Context, agentapi.DataCredentialRequest) (int, []byte, error) {
		return 0, nil, io.ErrUnexpectedEOF
	}
	if code, body := call(`{"source":"trades-uat","purpose":"connect"}`); code != http.StatusBadGateway || strings.Contains(body, "EOF") {
		t.Errorf("Iglu unreachable = %d %s", code, body)
	}
}
