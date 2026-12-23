package igloos

import (
	"cmp"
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
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// EnrolWindow is how long after it starts an igloo may enrol (spec §12.3);
// enrolWindow has the time that a new Windows igloo gets.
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
	// Again is set by an agent that has credentials already.
	Again bool
}

// keyHash is how enrolment keys and agent tokens are stored. Both are random
// and long, so a plain SHA-256 cannot be reversed by guessing.
func keyHash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// Enrol checks a first-boot call and, if the key matches the igloo's template
// build, the address and MAC match an igloo that is starting, and the call
// is within ten minutes of the start, returns the igloo's credentials: the
// agent token, of which only the hash is kept, and the control token Iglu
// presents to the agent, kept sealed (D-122). Each igloo enrols once, and
// again only when its disk has gone back to a save point (D-911).
func (s *Service) Enrol(ctx context.Context, e Enrolment) (agentapi.Credentials, error) {
	var (
		creds            agentapi.Credentials
		refused, iglooID string
		id               pgtype.UUID
		enrolled         bool
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		id, enrolled, refused = s.check(ctx, tx, e)
		if refused == noneStarting {
			var err error
			if creds, refused, err = s.enrolDrill(ctx, tx, e); err != nil || refused == "" {
				return err
			}
			if refused == noneStarting {
				if creds, refused, err = s.enrolPublish(ctx, tx, e); err != nil || refused == "" {
					return err
				}
			}
		}
		if id.Valid {
			iglooID = id.String()
		}
		if refused != "" {
			return nil
		}
		creds = agentapi.Credentials{Token: randomToken(), Control: randomToken()}
		sealed, err := s.keys.Seal([]byte(creds.Control), controlContext(id))
		if err != nil {
			return err
		}
		q := store.New(tx)
		var n int64
		if enrolled {
			n, err = q.ReenrolIgloo(ctx, store.ReenrolIglooParams{ID: id, TokenHash: keyHash(creds.Token), ControlSealed: sealed})
		} else {
			n, err = q.EnrolIgloo(ctx, store.EnrolIglooParams{ID: id, TokenHash: keyHash(creds.Token), CertFingerprint: e.CertSHA256, ControlSealed: sealed})
		}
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
		return agentapi.Credentials{}, err
	}
	if refused == "" {
		if s.Enrolled != nil {
			s.Enrolled()
		}
		return creds, nil
	}
	if e.Again && refused == noneStarting { // it only asked, as at every boot
		return agentapi.Credentials{}, ErrEnrolRefused
	}
	slog.Warn("an igloo enrolment was refused", "event", "agent.enrol_refused", "source", e.Source.String(), "igloo_id", iglooID, "reason", refused)
	if err := s.audit.Write(ctx, enrolAudit(e, iglooID, audit.Denied, refused)); err != nil {
		return agentapi.Credentials{}, err
	}
	return agentapi.Credentials{}, ErrEnrolRefused
}

// randomToken is 32 random bytes, base64url without padding (spec §12.3).
func randomToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// controlContext binds a sealed control token to its igloo, so one igloo's
// cannot be copied onto another.
func controlContext(id pgtype.UUID) []byte {
	return []byte("igloos.agent_control_sealed:" + id.String())
}

// ResealAgentControls seals every control token that an older key sealed
// with the newest key, for rotate-keys. It returns how many it sealed again
// and how many no key opens.
func ResealAgentControls(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring) (done, failed int, err error) {
	q := store.New(pool)
	rows, err := q.AgentControls(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, r := range rows {
		if !keys.Stale(r.AgentControlSealed) {
			continue
		}
		plain, err := keys.Open(r.AgentControlSealed, controlContext(r.ID))
		if err != nil {
			failed++
			continue
		}
		sealed, err := keys.Seal(plain, controlContext(r.ID))
		if err != nil {
			return done, failed, err
		}
		n, err := q.ResealAgentControl(ctx, store.ResealAgentControlParams{ID: r.ID, ControlSealed: sealed, Was: r.AgentControlSealed})
		if err != nil {
			return done, failed, err
		}
		done += int(n)
	}
	return done, failed, nil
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

const noneStarting = "no igloo is starting at this address with this MAC"

// enrolDrill enrols an igloo that a restore drill restored (spec §15.3), if one
// is starting there: refused says why not.
func (s *Service) enrolDrill(ctx context.Context, tx pgx.Tx, e Enrolment) (agentapi.Credentials, string, error) {
	mac, err := net.ParseMAC(e.MAC)
	if err != nil {
		return agentapi.Credentials{}, "", err // check read it before
	}
	q, src := store.New(tx), e.Source.Unmap()
	row, err := q.DrillEnrolCandidate(ctx, store.DrillEnrolCandidateParams{Ip: &src, Mac: mac, BuildID: e.BuildID, KeyHash: keyHash(e.Key)})
	if errors.Is(err, pgx.ErrNoRows) {
		return agentapi.Credentials{}, noneStarting, nil
	} else if err != nil {
		return agentapi.Credentials{}, "", err
	}
	return s.enrolApart(ctx, tx, e, "restore_drill", row.ID, row.BootedAt.Time, row.KeyOk, drillContext(row.ID), func(sealed []byte) error {
		return q.EnrolDrill(ctx, store.EnrolDrillParams{ID: row.ID, CertFingerprint: e.CertSHA256, ControlSealed: sealed})
	})
}

// enrolPublish enrols the copy of an igloo that a team template is made of
// (spec §12.16), if one is starting there.
func (s *Service) enrolPublish(ctx context.Context, tx pgx.Tx, e Enrolment) (agentapi.Credentials, string, error) {
	mac, err := net.ParseMAC(e.MAC)
	if err != nil {
		return agentapi.Credentials{}, "", err
	}
	q, src := store.New(tx), e.Source.Unmap()
	row, err := q.PublishEnrolCandidate(ctx, store.PublishEnrolCandidateParams{Ip: &src, Mac: mac, BuildID: e.BuildID, KeyHash: keyHash(e.Key)})
	if errors.Is(err, pgx.ErrNoRows) {
		return agentapi.Credentials{}, noneStarting, nil
	} else if err != nil {
		return agentapi.Credentials{}, "", err
	}
	return s.enrolApart(ctx, tx, e, "team_template_publish", row.ID, row.BootedAt.Time, row.KeyOk, publishContext(row.ID), func(sealed []byte) error {
		return q.EnrolPublish(ctx, store.EnrolPublishParams{ID: row.ID, CertFingerprint: e.CertSHA256, ControlSealed: sealed})
	})
}

// enrolApart enrols a copy of an igloo that is shut in. It is given a token
// like any other, but Iglu does not keep it, so all it can do is what Iglu asks
// of its agent.
func (s *Service) enrolApart(ctx context.Context, tx pgx.Tx, e Enrolment, kind string, id pgtype.UUID, booted time.Time, keyOK bool, sealedFor []byte, keep func(sealed []byte) error) (creds agentapi.Credentials, refused string, err error) {
	switch {
	case s.Now().Sub(booted) > EnrolWindow:
		return creds, "the copy of the igloo started more than 10 minutes ago", nil
	case !keyOK:
		return creds, "no template has this build and enrolment key", nil
	}
	creds = agentapi.Credentials{Token: randomToken(), Control: randomToken()}
	sealed, err := s.keys.Seal([]byte(creds.Control), sealedFor)
	if err != nil {
		return creds, "", err
	}
	if err := keep(sealed); err != nil {
		return creds, "", err
	}
	ev := enrolAudit(e, id.String(), audit.Success, "")
	ev.TargetType = kind
	return creds, "", s.audit.Record(ctx, tx, ev)
}

// drillContext binds a sealed control token to one restore of a drill.
func drillContext(id pgtype.UUID) []byte {
	return []byte("restore_drill_samples.control_sealed:" + id.String())
}

// check returns why the enrolment is refused, or "" to allow it, and whether
// the igloo has enrolled before. It locks the igloo row so two calls cannot
// both enrol.
func (s *Service) check(ctx context.Context, tx pgx.Tx, e Enrolment) (id pgtype.UUID, enrolled bool, refused string) {
	var none pgtype.UUID
	if pin, err := hex.DecodeString(e.CertSHA256); err != nil || len(pin) != sha256.Size || e.CertSHA256 != hex.EncodeToString(pin) {
		return none, false, "the certificate fingerprint is not a lower-case hex SHA-256"
	}
	mac, err := net.ParseMAC(e.MAC)
	if err != nil || len(mac) != 6 {
		return none, false, "the MAC address cannot be read"
	}
	src := e.Source.Unmap()
	row, err := store.New(tx).EnrolCandidate(ctx, store.EnrolCandidateParams{Ip: &src, Mac: mac})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, false, noneStarting
	}
	if err != nil {
		slog.Error("enrolment could not be checked", "event", "agent.enrol_check_failed", "error", err.Error())
		return none, false, "the igloo could not be looked up"
	}
	switch {
	case s.Now().Sub(row.StatusAt.Time) > enrolWindow(row.WorkspaceKind):
		return row.ID, row.Enrolled, fmt.Sprintf("the igloo started more than %.0f minutes ago", enrolWindow(row.WorkspaceKind).Minutes())
	case row.Enrolled && subtle.ConstantTimeCompare([]byte(row.AgentCertFingerprint), []byte(e.CertSHA256)) != 1:
		return row.ID, row.Enrolled, "the certificate is not the one the igloo's agent enrolled with"
	case row.TemplateKeyHash == nil:
		return row.ID, row.Enrolled, "the igloo's template has no enrolment key"
	case subtle.ConstantTimeCompare([]byte(row.TemplateBuildID.String), []byte(e.BuildID)) != 1:
		return row.ID, row.Enrolled, "the template build does not match the igloo's template version"
	case subtle.ConstantTimeCompare(keyHash(e.Key), row.TemplateKeyHash) != 1:
		return row.ID, row.Enrolled, "the enrolment key does not match the template build"
	}
	return row.ID, row.Enrolled, ""
}

// Template is a built template version being registered (spec §12.7).
type Template struct {
	ID, Version, Name, Description, Flavour, BuildID, AgentVersion string
	VMID                                                           int
	// Manifest is the build's package manifest; nil when not imported.
	Manifest *Manifest
	// SBOM is CycloneDX JSON. Without one, a manifest gives a derived SBOM.
	SBOM []byte
	// NodeLabels are the labels a node needs to run its igloos (spec §15.3).
	NodeLabels []string
	// Kind is what its igloos are: KindContainer, unless set.
	Kind string
}

// RegisterTemplate stores a template version and the hash of its enrolment
// key. The key itself is never stored.
func RegisterTemplate(ctx context.Context, pool *pgxpool.Pool, t Template, enrolKey string) error {
	if len(enrolKey) < 32 {
		return errors.New("the enrolment key is shorter than 32 characters; use the key build-template.sh printed")
	}
	if strings.HasPrefix(t.ID, teamPrefix) {
		return errors.New("a template's id can't start with " + teamPrefix + ": those are for the templates that teams publish")
	}
	manifest := []byte("{}")
	var sbomRef string
	var driver string
	apps := []string{"vscode"} // what every build before manifests listed apps shipped
	if t.Manifest != nil && t.Manifest.Apps != nil {
		apps = t.Manifest.Apps
	}
	if len(t.NodeLabels) > 20 {
		return errors.New("a template needs at most 20 node labels")
	}
	for _, l := range t.NodeLabels {
		if !nodeLabel.MatchString(l) {
			return fmt.Errorf("node label %q: use lowercase letters, digits and dashes, up to 32 characters", l)
		}
	}
	t.Kind = cmp.Or(t.Kind, KindContainer)
	if t.Kind != KindContainer && !IsVM(t.Kind) {
		return fmt.Errorf("a template's kind is %s, %s or %s", KindContainer, KindLinuxVM, KindWindowsVM)
	}
	if t.Kind == KindWindowsVM && (t.Manifest == nil || t.Manifest.Apps == nil) {
		apps = []string{"desktop"}
	}
	if (t.Kind == KindWindowsVM) != slices.Contains(apps, "desktop") || t.Kind == KindWindowsVM && len(apps) > 1 {
		return errors.New("a Windows template ships the app desktop and nothing else, and no other template ships it")
	}
	if t.SBOM != nil && t.Manifest == nil {
		return errors.New("an SBOM needs the manifest of the same build")
	}
	if t.Manifest != nil {
		var err error
		if manifest, err = json.Marshal(t.Manifest); err != nil {
			return err
		}
		driver = t.Manifest.GPUDriver
		if t.AgentVersion == "" {
			t.AgentVersion = t.Manifest.Agent
		}
		if t.SBOM == nil {
			if t.SBOM, err = SBOMFromManifest(t.ID, t.Version, *t.Manifest); err != nil {
				return err
			}
		} else if err := CheckSBOM(t.SBOM); err != nil {
			return err
		}
		sum := sha256.Sum256(t.SBOM)
		sbomRef = "sha256:" + hex.EncodeToString(sum[:])
	}
	n, err := store.New(pool).RegisterTemplate(ctx, store.RegisterTemplateParams{
		ID: t.ID, Version: t.Version, Name: t.Name, Description: t.Description, Flavour: t.Flavour,
		Vmid: int32(t.VMID), BuildID: t.BuildID, EnrolKeyHash: keyHash(enrolKey), AgentVersion: t.AgentVersion, //nolint:gosec // checked by the table's range
		PackageManifestJson: manifest, SbomRef: sbomRef, SbomJson: t.SBOM, Apps: apps,
		NodeLabels: append([]string{}, t.NodeLabels...), Kind: t.Kind, GpuDriver: driver,
	})
	if err == nil && n == 0 {
		err = fmt.Errorf("the other versions of template %s are of another kind; use another ID, as an igloo cannot turn from a container into a virtual machine", t.ID)
	}
	return err
}

// AgentAt returns the igloo whose agent calls from source with token, or ""
// when none does. Every call an agent makes to Iglu after enrolling carries
// its token (spec §12.3), and the address must be its igloo's.
func (s *Service) AgentAt(ctx context.Context, source netip.Addr, token string) (string, error) {
	if token == "" || !source.IsValid() {
		return "", nil
	}
	src := source.Unmap()
	id, err := store.New(s.pool).IglooOfAgent(ctx, store.IglooOfAgentParams{Ip: &src, TokenHash: keyHash(token)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("igloos: agent at %s: %w", src, err)
	}
	return id.String(), nil
}
