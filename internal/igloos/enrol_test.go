package igloos

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/network"
)

const (
	testKey     = "template-build-enrolment-key-0123456789"
	testBuild   = "base-2026.12.1-b7"
	testCertPin = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
)

// starting builds an igloo up to starting and gives its template a build id
// and enrolment key. It returns the igloo and what a correct enrolment sends.
func (f *fixture) starting(t *testing.T) (pgtype.UUID, Enrolment) {
	t.Helper()
	ctx := context.Background()
	p := f.provisioning(t)
	id := f.queue(t, "enrolling", "2026.12.1", size(1, 2048, 10, false))
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(testKey))
	if _, err := f.pool.Exec(ctx, "UPDATE templates SET build_id = $1, enrol_key_hash = $2", testBuild, sum[:]); err != nil {
		t.Fatal(err)
	}
	return id, Enrolment{
		Source: netip.MustParseAddr("10.77.0.3"), MAC: network.MAC(id).String(),
		Key: testKey, BuildID: testBuild, CertSHA256: testCertPin,
	}
}

func (f *fixture) audits(t *testing.T, action, outcome string) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action = $1 AND outcome = $2", action, outcome).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnIglooEnrolsOnceWithItsTemplateKey(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, req := f.starting(t)
	req.MAC = strings.ToUpper(req.MAC) // the agent may print it either way

	creds, err := f.Enrol(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	token := creds.Token
	for _, tok := range []string{creds.Token, creds.Control} {
		if raw, err := base64.RawURLEncoding.DecodeString(tok); err != nil || len(raw) != 32 {
			t.Fatalf("token %q is not 32 random bytes: %v", tok, err)
		}
	}
	var hash, sealed []byte
	var pin, status, detail string
	if err := f.pool.QueryRow(ctx, "SELECT agent_token_hash, agent_control_sealed, agent_cert_fingerprint, status, status_detail FROM igloos WHERE id = $1", id).Scan(&hash, &sealed, &pin, &status, &detail); err != nil {
		t.Fatal(err)
	}
	if plain, err := f.keys.Open(sealed, controlContext(id)); err != nil || string(plain) != creds.Control {
		t.Errorf("the control token is not sealed to this igloo: %v", err)
	}
	if strings.Contains(string(sealed), creds.Control) {
		t.Error("the control token is stored in clear")
	}
	sum := sha256.Sum256([]byte(token))
	if string(hash) != string(sum[:]) || pin != testCertPin || status != "configuring" || detail != "Waiting for the agent" {
		t.Errorf("stored hash ok=%v, pin %q, status %s, detail %q", string(hash) == string(sum[:]), pin, status, detail)
	}
	if len(f.events(t, id, "agent.enrolled")) != 1 || f.audits(t, "igloo.enrol", "success") != 1 {
		t.Error("the enrolment is not in the event log and the audit log")
	}
	if _, err := f.Enrol(ctx, req); !errors.Is(err, ErrEnrolRefused) {
		t.Errorf("a second enrolment gave %v", err)
	}
}

func TestEnrolmentRefusesWhatDoesNotMatch(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, f *fixture, id pgtype.UUID, e *Enrolment)
	}{
		{"wrong key", func(_ *testing.T, _ *fixture, _ pgtype.UUID, e *Enrolment) { e.Key = "guessed" }},
		{"another template build", func(_ *testing.T, _ *fixture, _ pgtype.UUID, e *Enrolment) { e.BuildID = "base-2026.11.9" }},
		{"wrong MAC", func(_ *testing.T, _ *fixture, _ pgtype.UUID, e *Enrolment) { e.MAC = "02:00:00:00:00:01" }},
		{"another address", func(_ *testing.T, _ *fixture, _ pgtype.UUID, e *Enrolment) {
			e.Source = netip.MustParseAddr("10.77.0.9")
		}},
		{"too late", func(t *testing.T, f *fixture, id pgtype.UUID, _ *Enrolment) {
			if _, err := f.pool.Exec(context.Background(), "UPDATE igloos SET status_at = now() - interval '11 minutes' WHERE id = $1", id); err != nil {
				t.Fatal(err)
			}
		}},
		{"template without a key", func(t *testing.T, f *fixture, _ pgtype.UUID, _ *Enrolment) {
			if _, err := f.pool.Exec(context.Background(), "UPDATE templates SET enrol_key_hash = NULL"); err != nil {
				t.Fatal(err)
			}
		}},
		{"not a certificate fingerprint", func(_ *testing.T, _ *fixture, _ pgtype.UUID, e *Enrolment) { e.CertSHA256 = "abc" }},
		{"not a MAC", func(_ *testing.T, _ *fixture, _ pgtype.UUID, e *Enrolment) { e.MAC = "nonsense" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			id, req := f.starting(t)
			tc.change(t, f, id, &req)
			if creds, err := f.Enrol(ctx, req); !errors.Is(err, ErrEnrolRefused) || creds != (agentapi.Credentials{}) {
				t.Fatalf("Enrol = %+v, %v", creds, err)
			}
			if status, _ := f.statusOf(t, id); status != "starting" {
				t.Errorf("a refused enrolment moved the igloo to %s", status)
			}
			if f.audits(t, "igloo.enrol", "denied") != 1 {
				t.Error("the refusal is not audited")
			}
		})
	}
}

// A save point holds the agent's credentials as they were, and every start
// since has replaced them. The agent asks for new ones, and only an igloo that
// went back gets them.
func TestTheAgentOfARestoredSavePointEnrolsAgain(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, req := f.starting(t)
	then, err := f.Enrol(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	d := &dialled{accepts: then.Control}
	req.Again = true
	var refused []error
	f.Dial, f.agentWait, f.retry = d.dial, time.Second, 10*time.Millisecond
	d.unknown = func() { // as agent.AskAgain does
		thief := req
		thief.CertSHA256 = strings.Repeat("ab", 32)
		_, err := f.Enrol(ctx, thief)
		refused = append(refused, err)
		if creds, err := f.Enrol(ctx, req); err == nil {
			d.accepts = creds.Control
		}
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = f.Snapshot(ctx, id.String(), "before", 5, audit.Event{})
	f.done(t, id, err, "running")
	saved := f.guest(t, id).Snapshots[1]
	_, err = f.Stop(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	_, err = f.Start(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "running")
	if d.accepts == then.Control || len(refused) != 0 {
		t.Fatalf("the start did not rotate the tokens, or the agent had to ask: %v", refused)
	}

	denied := f.audits(t, "igloo.enrol", audit.Denied)
	if _, err := f.Enrol(ctx, req); !errors.Is(err, ErrEnrolRefused) || f.audits(t, "igloo.enrol", audit.Denied) != denied {
		t.Errorf("an agent that only asked: %v, %d refusals audited", err, f.audits(t, "igloo.enrol", audit.Denied)-denied)
	}

	d.accepts = then.Control // its disk goes back
	_, err = f.Restore(ctx, id.String(), saved, audit.Event{})
	f.done(t, id, err, "running")
	if len(refused) != 1 || !errors.Is(refused[0], ErrEnrolRefused) {
		t.Errorf("another certificate: %v", refused)
	}
	if n := f.audits(t, "igloo.enrol", audit.Success); n != 2 {
		t.Errorf("%d enrolments audited", n)
	}
	if _, err := f.Enrol(ctx, req); !errors.Is(err, ErrEnrolRefused) {
		t.Errorf("a second time after one restore: %v", err)
	}

	// One that goes back while it is stopped enrols at its next start.
	_, err = f.Stop(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	d.accepts = then.Control
	_, err = f.Reset(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	_, err = f.Start(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "running")
}
