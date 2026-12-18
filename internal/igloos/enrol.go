package igloos

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// EnrolWindow is how long after it starts an igloo may enrol (spec §12.3).
const EnrolWindow = 10 * time.Minute

// ErrEnrolRefused is all an igloo is told when enrolment fails; the reason
// is logged and audited instead.
var ErrEnrolRefused = errors.New("enrolment refused")

// Enrolment is what a new igloo's agent sends on first boot (spec §12.3).
type Enrolment struct {
	// Source is the address the call came from, not anything the agent says.
	Source netip.Addr
	MAC    string
	// Key is the template-build enrolment key and BuildID the build it
	// belongs to.
	Key, BuildID string
	// CertSHA256 is the SHA-256 of the agent's self-signed certificate, in
	// hex. Iglu pins it for every later call to the agent (§12.4).
	CertSHA256 string
}

// keyHash is how enrolment keys and agent tokens are stored. Both are random
// and long, so a plain SHA-256 cannot be reversed by guessing.
func keyHash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// Enrol checks a first-boot call and, if the key matches the igloo's template
// build, the address and MAC match an igloo that is starting, and the call
// is within ten minutes of the start, returns the igloo's agent token. Only
// the token's hash is kept. Each igloo enrols once.
func (s *Service) Enrol(ctx context.Context, e Enrolment) (string, error) {
	var (
		token, refused, iglooID string
		id                      pgtype.UUID
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		id, refused = s.check(ctx, tx, e)
		if id.Valid {
			iglooID = id.String()
		}
		if refused != "" {
			return nil
		}
		raw := make([]byte, 32)
		_, _ = rand.Read(raw) // never fails (crypto/rand)
		token = base64.RawURLEncoding.EncodeToString(raw)
		q := store.New(tx)
		n, err := q.EnrolIgloo(ctx, store.EnrolIglooParams{ID: id, TokenHash: keyHash(token), CertFingerprint: e.CertSHA256})
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("igloo %s moved on while enrolling", iglooID)
		}
		data, _ := json.Marshal(map[string]string{"cert_sha256": e.CertSHA256})
		if err := q.InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: id, Kind: "agent.enrolled", DataJson: data}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, enrolAudit(e, iglooID, audit.Success, ""))
	})
	if err != nil {
		return "", err
	}
	if refused == "" {
		return token, nil
	}
	slog.Warn("an igloo enrolment was refused", "source", e.Source.String(), "igloo", iglooID, "reason", refused)
	if err := s.audit.Write(ctx, enrolAudit(e, iglooID, audit.Denied, refused)); err != nil {
		return "", err
	}
	return "", ErrEnrolRefused
}

func enrolAudit(e Enrolment, iglooID, outcome, reason string) audit.Event {
	details := map[string]any{"source": e.Source.String(), "build_id": e.BuildID}
	if reason != "" {
		details["reason"] = reason
	}
	return audit.Event{
		Actor: audit.Actor{IP: e.Source.String()}, Action: "igloo.enrol",
		TargetType: "igloo", TargetID: iglooID, Outcome: outcome, Details: details,
	}
}

// check returns why the enrolment is refused, or "" to allow it. It locks
// the igloo row so two calls cannot both enrol.
func (s *Service) check(ctx context.Context, tx pgx.Tx, e Enrolment) (pgtype.UUID, string) {
	var none pgtype.UUID
	if pin, err := hex.DecodeString(e.CertSHA256); err != nil || len(pin) != sha256.Size || e.CertSHA256 != hex.EncodeToString(pin) {
		return none, "the certificate fingerprint is not a lower-case hex SHA-256"
	}
	mac, err := net.ParseMAC(e.MAC)
	if err != nil || len(mac) != 6 {
		return none, "the MAC address cannot be read"
	}
	src := e.Source.Unmap()
	row, err := store.New(tx).EnrolCandidate(ctx, store.EnrolCandidateParams{Ip: &src, Mac: mac})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, "no igloo is starting at this address with this MAC"
	}
	if err != nil {
		slog.Error("enrolment could not be checked", "error", err.Error())
		return none, "the igloo could not be looked up"
	}
	switch {
	case s.Now().Sub(row.StatusAt.Time) > EnrolWindow:
		return row.ID, "the igloo started more than 10 minutes ago"
	case row.TemplateKeyHash == nil:
		return row.ID, "the igloo's template has no enrolment key"
	case subtle.ConstantTimeCompare([]byte(row.TemplateBuildID.String), []byte(e.BuildID)) != 1:
		return row.ID, "the template build does not match the igloo's template version"
	case subtle.ConstantTimeCompare(keyHash(e.Key), row.TemplateKeyHash) != 1:
		return row.ID, "the enrolment key does not match the template build"
	}
	return row.ID, ""
}

// Template is a built template version being registered (spec §12.7).
type Template struct {
	ID, Version, Name, Description, Flavour, BuildID, AgentVersion string
	VMID                                                           int
}

// RegisterTemplate stores a template version and the hash of its enrolment
// key. The key itself is never stored.
func RegisterTemplate(ctx context.Context, pool *pgxpool.Pool, t Template, enrolKey string) error {
	if len(enrolKey) < 32 {
		return errors.New("the enrolment key is shorter than 32 characters; use the key build-template.sh printed")
	}
	return store.New(pool).RegisterTemplate(ctx, store.RegisterTemplateParams{
		ID: t.ID, Version: t.Version, Name: t.Name, Description: t.Description, Flavour: t.Flavour,
		Vmid: int32(t.VMID), BuildID: t.BuildID, EnrolKeyHash: keyHash(enrolKey), AgentVersion: t.AgentVersion, //nolint:gosec // checked by the table's range
	})
}
