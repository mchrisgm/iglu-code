package igloos

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ErrNoDesktop means that an igloo has no password for its desktop yet, as
// while it starts for the first time.
var ErrNoDesktop = errors.New("the igloo's desktop is not ready")

// SignIn is how guacd, and nobody else, signs in to a Windows igloo: the user's
// password, and the SHA-256 of the certificate that its desktop shows (spec
// §12.18).
type SignIn struct{ Password, CertSHA256 string }

// desktopContext binds a sealed password to its igloo.
func desktopContext(id pgtype.UUID) []byte {
	return []byte("vm_credentials.secret_enc:" + id.String())
}

// desktopPassword is 128 random bits that Windows takes under any password
// policy: capitals, small letters, digits and signs, and nothing like the
// user's name in it, which has a g.
func desktopPassword() string {
	const letters = "abcdefhijkmnopqrstuvwxyzACDEFHJK" // 32 of them, so that each is as likely
	raw := make([]byte, 26)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	for i, b := range raw {
		raw[i] = letters[b%32]
	}
	return "aA1-" + string(raw)
}

// setDesktop gives a Windows igloo's user a new password and learns which
// certificate its desktop shows (spec §12.18: at the first start and at every
// resume). The password is kept before the agent has it, and without a
// certificate, so that a lost answer is healed by the reconcile loop.
func (s *Service) setDesktop(ctx context.Context, id pgtype.UUID, agent Agent) error {
	q := store.New(s.pool)
	ig, err := q.IglooByID(ctx, id) // as it is now: a desktop may have been open since before a change
	if err != nil {
		return err
	}
	sudo, err := isAdmin(ig.SettingsJson)
	if err != nil {
		return err
	}
	password := desktopPassword()
	sealed, err := s.keys.Seal([]byte(password), desktopContext(id))
	if err != nil {
		return err
	}
	row := store.SaveVMCredentialsParams{IglooID: id, SecretEnc: sealed}
	if err := q.SaveVMCredentials(ctx, row); err != nil {
		return err
	}
	kms, err := s.activationServer()
	if err != nil {
		return err
	}
	ready, err := agent.SetDesktop(ctx, agentapi.Desktop{Password: password, Sudo: sudo, ActivationServer: kms})
	if err != nil {
		return fmt.Errorf("the desktop did not take its password: %w", err)
	}
	row.CertSha256 = ready.CertSHA256
	return q.SaveVMCredentials(ctx, row)
}

// isAdmin says whether an igloo's settings make its user an administrator.
func isAdmin(settings []byte) (bool, error) {
	var v struct {
		Sudo bool `json:"features.sudo"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return false, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	return v.Sudo, nil
}

// hadAdmin says whether an administrator may have changed ig's disk.
func hadAdmin(ig Igloo) bool {
	is, err := isAdmin(ig.SettingsJson)
	return ig.HadAdmin || is || err != nil
}

// activationServer is windows.activation_server, "" for none.
func (s *Service) activationServer() (string, error) {
	address := ""
	if s.Settings == nil {
		return "", nil
	}
	return address, s.Settings.Decode("windows.activation_server", &address)
}

// CountWindows is how many Windows igloos there are, for the licences.
func (s *Service) CountWindows(ctx context.Context) (int, error) {
	n, err := store.New(s.pool).CountWindowsIgloos(ctx)
	return int(n), err
}

// DesktopSignIn is how guacd signs in to ig's desktop.
func (s *Service) DesktopSignIn(ctx context.Context, ig Igloo) (SignIn, error) {
	row, err := store.New(s.pool).VMCredentials(ctx, ig.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.CertSha256 == "" {
		return SignIn{}, ErrNoDesktop
	}
	if err != nil {
		return SignIn{}, err
	}
	password, err := s.keys.Open(row.SecretEnc, desktopContext(ig.ID))
	return SignIn{Password: string(password), CertSHA256: row.CertSha256}, err
}

// RenewDesktop gives ig's desktop a new password, for one that refuses the one
// it has: Windows makes itself a new certificate every six months.
func (s *Service) RenewDesktop(ctx context.Context, ig Igloo) error {
	agent, err := s.AgentOf(ig)
	if err != nil {
		return err
	}
	return s.setDesktop(ctx, ig.ID, agent)
}

// desktop gives a Windows igloo again what its agent has lost, which keeps it in
// memory only: Windows starts again by itself after some updates.
func (r *Reconciler) desktop(ctx context.Context, t store.ReconcileTargetsRow, agent Agent, settings []byte, st *agentapi.DesktopState) error {
	if st == nil {
		return nil
	}
	missing := st.Missing
	_, err := r.svc.DesktopSignIn(ctx, Igloo{ID: t.ID})
	if errors.Is(err, ErrNoDesktop) && !slices.Contains(missing, agentapi.DesktopPassword) {
		missing = append(slices.Clone(missing), agentapi.DesktopPassword)
	} else if err != nil && !errors.Is(err, ErrNoDesktop) {
		return err
	}
	given := []string{}
	for _, part := range missing {
		var err error
		switch part {
		case agentapi.DesktopPassword:
			err = r.svc.setDesktop(ctx, t.ID, agent)
		case agentapi.DesktopConfig:
			err = r.svc.applyConfig(ctx, t.ID, t.OwnerID, t.WorkspaceKind, agent, settings)
		case agentapi.DesktopSecrets:
			if r.svc.Secrets == nil {
				continue
			}
			err = r.svc.applySecrets(ctx, t.ID, t.OwnerID, agent, settings)
		case agentapi.DesktopData:
			if r.Data == nil {
				continue
			}
			err = store.New(r.svc.pool).SetIglooDataFilesHash(ctx, store.SetIglooDataFilesHashParams{ID: t.ID}) // sent with this pass's
		default:
			continue // of a newer agent
		}
		if err != nil {
			return err
		}
		given = append(given, part)
	}
	if len(given) == 0 || slices.Equal(given, []string{agentapi.DesktopData}) { // the first data after a start comes this way too
		return nil
	}
	return r.fixed(ctx, t, "desktop", map[string]any{"given": given})
}

// startWait is how long an igloo of a kind may take from its start until its
// agent answers, and enrolWindow how long until a new one enrols: Windows takes
// longer to start, and restarts on the way when it is new.
func (s *Service) startWait(kind string) time.Duration {
	if kind == KindWindowsVM {
		return 5 * s.agentWait
	}
	return s.agentWait
}

func enrolWindow(kind string) time.Duration {
	if kind == KindWindowsVM {
		return 2 * EnrolWindow
	}
	return EnrolWindow
}
