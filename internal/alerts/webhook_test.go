package alerts

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTheWebhookGetsEachAlertSigned: an alert reaches the webhook once, signed
// and without a name; one it did not take is tried again, later each
// time, and never sent on to where it redirects.
func TestTheWebhookGetsEachAlertSigned(t *testing.T) {
	f := newFixture(t)
	f.only(t, "crypto-mining")
	answer := http.StatusFound
	var got []http.Header
	var bodies [][]byte
	hook := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hook" {
			t.Errorf("a redirect was followed to %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		got, bodies = append(got, r.Header), append(bodies, body)
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(answer)
	}))
	defer hook.Close()
	f.svc.Client.Transport = hook.Client().Transport
	f.svc.BaseURL = "https://iglu.firm.example"
	f.settings["alerts.webhook_url"] = strconv.Quote(hook.URL + "/hook?token=s3cret")
	f.busy(t, 30, 3.9)
	if err := f.svc.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Send(t.Context()); err == nil || !strings.Contains(err.Error(), "IGLU_ALERT_WEBHOOK_SECRET") || len(got) != 0 {
		t.Fatalf("without a secret: %v, %d sent", err, len(got))
	}
	f.svc.WebhookSecret = "a webhook secret"
	f.pass(t)
	f.pass(t) // the next try is a minute away
	if len(got) != 1 {
		t.Fatalf("%d sent, want 1", len(got))
	}
	f.now = f.now.Add(time.Minute)
	f.pass(t)
	f.now = f.now.Add(time.Minute) // and then two
	f.pass(t)
	if len(got) != 2 {
		t.Fatalf("%d sent after two minutes, want 2", len(got))
	}
	answer = http.StatusNoContent
	f.now = f.now.Add(time.Minute)
	f.pass(t)
	f.now = f.now.Add(24 * time.Hour)
	f.pass(t)
	if len(got) != 3 || f.row(t, `SELECT count(*)::text FROM alerts WHERE webhook_due_at IS NOT NULL`) != "0" {
		t.Fatalf("%d sent, want 3 and none due", len(got))
	}

	sent := strconv.FormatInt(f.now.Add(-24*time.Hour).Unix(), 10)
	if want := sign("a webhook secret", f.now.Add(-24*time.Hour).Unix(), bodies[2]); got[2].Get(SignatureHeader) != want || !strings.HasPrefix(want, "t="+sent+",v1=") {
		t.Errorf("signature %q, want %q", got[2].Get(SignatureHeader), want)
	}
	var m message
	if err := json.Unmarshal(bodies[2], &m); err != nil {
		t.Fatal(err)
	}
	if m.Type != "alert.raised" || m.RuleID != "crypto-mining" || m.Severity != "high" || m.UserID != f.owner || m.IglooID != f.igloo ||
		m.URL != "https://iglu.firm.example/admin/alerts/"+m.ID || m.Text != "High alert: Possible crypto mining. "+m.URL || strings.Contains(string(bodies[2]), "Alice") || strings.Contains(string(bodies[2]), `"risk"`) {
		t.Errorf("message %s", bodies[2])
	}
}

func TestTheWebhookStartsAtItsSeverity(t *testing.T) {
	f := newFixture(t)
	f.settings["alerts.webhook_url"] = `"https://hook.firm.example"`
	f.settings["alerts.webhook_from"] = `"high"`
	for severity, want := range map[string]bool{"low": false, "medium": false, "high": true, "critical": true} {
		if url, err := f.svc.webhook(severity); err != nil || (url != "") != want {
			t.Errorf("%s: %q, %v", severity, url, err)
		}
	}
	// Turned off, what was still to be sent is not.
	f.only(t, "crypto-mining")
	f.busy(t, 30, 3.9)
	f.svc.WebhookSecret = "a webhook secret"
	f.settings["alerts.webhook_url"] = `"https://127.0.0.1:1/hook"`
	f.pass(t)
	due := `SELECT count(*)::text FROM alerts WHERE webhook_due_at IS NOT NULL`
	if got := f.row(t, due); got != "1" {
		t.Fatalf("%s due, want 1", got)
	}
	f.settings["alerts.webhook_url"] = `""`
	f.pass(t)
	if got := f.row(t, due); got != "0" {
		t.Errorf("%s due after it was turned off", got)
	}
}
