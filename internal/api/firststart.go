package api

import (
	"cmp"
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// Wizard sets Iglu up from the browser, on a database that nobody has used
// (home spec §45). A server that has one serves nothing else.
type Wizard struct {
	// Code is what the browser has to send, if anything (IGLU_SETUP_CODE).
	Code string
	// Proxmox is the server that the environment names.
	Proxmox home.Server
	// Look tries a server. The certificate with the fingerprint trusted is
	// accepted.
	Look func(ctx context.Context, server home.Server, trusted string) (proxmox.Found, error)
	// Finish checks the answers and saves them in the transaction of ctx. An
	// answer that cannot work is a home.WrongError.
	Finish func(ctx context.Context, answers home.Answers, trusted string) error
	// Restore puts a backup in place of the unused database, with a home at
	// address, and by in the audit log. lost says that the Proxmox server of the
	// backup cannot be used.
	Restore func(ctx context.Context, file *backup.File, address string, by audit.Event) (lost bool, err error)
}

// ErrNotSetUp is what /readyz fails with until Iglu is set up.
var ErrNotSetUp = errors.New("Iglu is not set up yet: open it in a browser") //nolint:staticcheck // ST1005: Iglu is a name

var (
	alreadySetUp = ErrorJSONResponse{Error: "not_found", Message: "This Iglu is set up already."}
	badTokenID   = ErrorJSONResponse{Error: "bad_token_id", Message: "That is not the ID of an API token. It has three parts, such as iglu@pve!iglu."}
	wrongCode    = ErrorJSONResponse{Error: "wrong_code", Message: "That is not the setup code. The installer printed it, and it is IGLU_SETUP_CODE on the server."}
)

// firstStartOnly keeps everything but the first start away until Iglu is set
// up, and everybody but the home network away from the first start (§45.2).
func (s *Server) firstStartOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := r.URL.Path; {
		case path == "/healthz" || path == "/readyz":
		case !home.Near(r) || !home.LocalName(r.Host):
			WriteError(w, http.StatusForbidden, "not_near", "Iglu is not set up yet. Open it from your home network, by the server's IP address.", nil)
			return
		case path == "/api/first-start" || strings.HasPrefix(path, "/api/first-start/"):
		case strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/auth/") || strings.HasPrefix(path, "/scim/") || path == "/metrics":
			WriteError(w, http.StatusServiceUnavailable, "not_set_up", "Iglu is not set up yet.", nil)
			return
		default:
			if !s.serveUI(w, r) {
				WriteError(w, http.StatusNotFound, "not_found", "There is nothing at this address.", nil)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// setupCode says whether a request may use the first start. A code that may be a
// guess, and tries at another server, count against the client's sign-in limit.
func (s *Server) setupCode(ctx context.Context, sent *SetupCode, tries bool) (right, limited bool) {
	code := s.firstStart.Code
	if (code != "" || tries) && s.signInLimited(ctx) {
		return false, true
	}
	return code == "" || subtle.ConstantTimeCompare([]byte(deref(sent)), []byte(code)) == 1, false
}

// GetFirstStart says what is configured already, and that Iglu is not set up.
func (s *Server) GetFirstStart(ctx context.Context, request GetFirstStartRequestObject) (GetFirstStartResponseObject, error) {
	if s.firstStart == nil {
		return GetFirstStart404JSONResponse{alreadySetUp}, nil
	}
	right, limited := s.setupCode(ctx, request.Params.IgluSetupCode, false)
	if limited {
		return GetFirstStart429JSONResponse(tooManySignIns), nil
	}
	if !right {
		return GetFirstStart200JSONResponse{CodeNeeded: true}, nil
	}
	features := make([]HomeFeature, len(home.Features))
	for i, f := range home.Features {
		features[i] = homeFeature(f, true)
	}
	out := GetFirstStart200JSONResponse{Mock: &s.mock, Features: &features, Proxmox: &HomeServer{}}
	if p := s.firstStart.Proxmox; p.Address != "" {
		out.Proxmox = &HomeServer{Connected: true, Managed: true, Address: &p.Address, TokenId: &p.TokenID, Storage: &p.Storage}
	}
	return out, nil
}

// TryFirstStartProxmox looks at the server that the person names, or at the one
// that the environment does. The environment's token goes to its own server only.
func (s *Server) TryFirstStartProxmox(ctx context.Context, request TryFirstStartProxmoxRequestObject) (TryFirstStartProxmoxResponseObject, error) {
	if s.firstStart == nil {
		return TryFirstStartProxmox404JSONResponse(alreadySetUp), nil
	}
	right, limited := s.setupCode(ctx, request.Params.IgluSetupCode, true)
	if limited {
		return TryFirstStartProxmox429JSONResponse(tooManySignIns), nil
	}
	if !right {
		return TryFirstStartProxmox401JSONResponse(wrongCode), nil
	}
	server := home.Server{Address: deref(request.Body.Address), TokenID: deref(request.Body.TokenId), Secret: deref(request.Body.Secret)}
	if server == (home.Server{}) {
		server = s.firstStart.Proxmox
	}
	out, wrong := lookAt(ctx, s.firstStart.Look, server, deref(request.Body.Fingerprint))
	if wrong != nil {
		return TryFirstStartProxmox400JSONResponse{*wrong}, nil
	}
	return TryFirstStartProxmox200JSONResponse(out), nil
}

// tokenID is <user>@<realm>!<token>, as Proxmox shows it.
var tokenID = regexp.MustCompile(`^[^\s@!]+@[^\s@!]+![^\s@!]+$`)

// lookAt tries a Proxmox server and puts what it found, or what is wrong, in
// words.
func lookAt(ctx context.Context, look func(context.Context, home.Server, string) (proxmox.Found, error), server home.Server, trusted string) (ProxmoxLook, *ErrorJSONResponse) {
	server.TokenID, server.Secret = strings.TrimSpace(server.TokenID), strings.TrimSpace(server.Secret)
	if strings.TrimSpace(server.Address) == "" || server.TokenID == "" || server.Secret == "" {
		return ProxmoxLook{}, &ErrorJSONResponse{Error: "incomplete", Message: "Enter the address of your Proxmox server, and the ID and the secret of an API token."}
	}
	if !tokenID.MatchString(server.TokenID) {
		return ProxmoxLook{}, &badTokenID
	}
	address, ok := proxmoxAddress(server.Address)
	if !ok {
		return ProxmoxLook{}, &ErrorJSONResponse{Error: "bad_address", Message: "That is not an address of a Proxmox server. Enter its name or IP address, such as 192.168.1.10."}
	}
	server.Address = address
	found, err := look(ctx, server, trusted)
	if err == nil {
		out := ProxmoxLook{Address: address, Version: &found.Version, Nodes: &found.Nodes}
		storages := make([]struct {
			Fits      bool   `json:"fits"`
			FreeBytes int64  `json:"free_bytes"`
			Kind      string `json:"kind"`
			Name      string `json:"name"`
			SizeBytes int64  `json:"size_bytes"`
		}, len(found.Storages))
		for i, one := range found.Storages {
			storages[i].Name, storages[i].Kind, storages[i].Fits = one.Name, one.Kind, one.Fits
			storages[i].FreeBytes, storages[i].SizeBytes = one.Free, one.Size
		}
		out.Storages = &storages
		return out, nil
	}
	if unknown, ok := errors.AsType[*proxmox.UntrustedError](err); ok {
		out := ProxmoxLook{Address: address}
		out.Certificate = &struct {
			ExpiresAt   time.Time `json:"expires_at"`
			Fingerprint string    `json:"fingerprint"`
			Issuer      string    `json:"issuer"`
			Names       []string  `json:"names"`
		}{unknown.Expires, unknown.Fingerprint, unknown.Issuer, unknown.Names}
		return out, nil
	}
	slog.WarnContext(ctx, "a Proxmox server was tried in vain", "event", "proxmox.look_failed", "error", err.Error())
	code, message := ProxmoxProblem(err)
	return ProxmoxLook{}, &ErrorJSONResponse{Error: code, Message: message}
}

// ProxmoxProblem says why a first look at a Proxmox server failed, for the
// person who typed its address. Proxmox's own words may repeat what was sent.
func ProxmoxProblem(err error) (code, message string) {
	if _, ok := errors.AsType[*proxmox.UntrustedError](err); ok {
		return "untrusted", "Nothing vouches for the certificate of that server. Test the connection, and trust it if its fingerprint is the right one."
	}
	if other, ok := errors.AsType[*proxmox.OtherNameError](err); ok {
		return "other_name", "The certificate of that server is for other addresses. Use one of these: " + strings.Join(other.Names, ", ") + "."
	}
	if pe, ok := errors.AsType[*proxmox.Error](err); ok && pe.Kind == proxmox.Denied {
		return "token_refused", "Proxmox does not accept this token. Check its ID and its secret."
	}
	return "unreachable", "Iglu cannot reach a Proxmox server at that address. Check the address, and that Iglu's server may connect to it."
}

// proxmoxAddress makes an API address of what a person types: Proxmox listens
// on port 8006, with HTTPS only.
func proxmoxAddress(typed string) (string, bool) {
	typed = strings.TrimSpace(typed)
	if !strings.Contains(typed, "://") {
		typed = "https://" + typed
	}
	u, err := url.Parse(typed)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(u.Host, " \t") {
		return "", false
	}
	if u.Port() == "" {
		u.Host = strings.TrimSuffix(u.Host, ":") + ":8006"
	}
	return "https://" + u.Host, true
}

func (p ProxmoxChoice) server() home.Server {
	address, _ := proxmoxAddress(p.Address)
	return home.Server{Address: cmp.Or(address, p.Address), TokenID: strings.TrimSpace(p.TokenId), Secret: strings.TrimSpace(p.Secret), Storage: p.Storage}
}

// FinishFirstStart sets Iglu up, all or nothing, and signs the owner of a home in.
func (s *Server) FinishFirstStart(ctx context.Context, request FinishFirstStartRequestObject) (FinishFirstStartResponseObject, error) {
	if s.firstStart == nil {
		return FinishFirstStart404JSONResponse(alreadySetUp), nil
	}
	right, limited := s.setupCode(ctx, request.Params.IgluSetupCode, true)
	if limited {
		return FinishFirstStart429JSONResponse(tooManySignIns), nil
	}
	if !right {
		return FinishFirstStart401JSONResponse{wrongCode}, nil
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	b := request.Body
	answers := home.Answers{Home: b.Home, TimeZone: b.TimeZone}
	kind := "company"
	if b.Home {
		kind = "home"
		answers.Address, answers.Name = askedAt(x.r), strings.TrimSpace(deref(b.Name))
		answers.Passcode, answers.FeaturesOff = deref(b.Passcode), deref(b.FeaturesOff)
		answers.GitHubToken = strings.TrimSpace(deref(b.GithubToken))
	} else {
		answers.Address = strings.TrimSuffix(strings.TrimSpace(deref(b.Address)), "/")
		if c := b.Company; c != nil {
			answers.Company = home.Company{WorkspaceDomain: strings.TrimSpace(c.WorkspaceDomain), Provider: identity.Provider(c.Provider), Tenant: strings.TrimSpace(deref(c.Tenant)),
				ProviderName: strings.TrimSpace(deref(c.ProviderName)), Issuer: strings.TrimSpace(deref(c.Issuer)), ClientID: strings.TrimSpace(c.ClientId),
				ClientSecret: strings.TrimSpace(c.ClientSecret), Admin: strings.TrimSpace(c.Admin)}
		}
	}
	var trusted string
	if p := b.Proxmox; p != nil {
		server := p.server()
		answers.Proxmox, trusted = &server, deref(p.Fingerprint)
	}

	var token string
	err := s.together(ctx, func(ctx context.Context) (err error) {
		if err := s.firstStart.Finish(ctx, answers, trusted); err != nil {
			return err
		}
		e := audit.Event{Action: "first_start.finish", TargetType: "installation", Outcome: audit.Success, Details: map[string]any{"kind": kind, "proxmox": answers.Proxmox != nil}}
		if answers.Home {
			token, err = s.identity.SignIn(ctx, home.OwnerProfile(answers.Name), identity.Client{IP: ClientIP(ctx), UserAgent: truncate(x.r.UserAgent(), 512)})
			if err != nil {
				return err
			}
			session, err := s.identity.Session(ctx, token)
			if err != nil {
				return err
			}
			e.Actor = s.auditActor(ctx, session)
		}
		s.record(ctx, e)
		return nil
	})
	if wrong, ok := errors.AsType[*home.WrongError](err); ok {
		return FinishFirstStart400JSONResponse{Error: "wrong_answer", Message: wrong.Message, Details: &map[string]any{"page": wrong.Page}}, nil
	}
	if errors.Is(err, home.ErrSetUp) {
		return FinishFirstStart409JSONResponse{Error: "set_up", Message: "Somebody else has just set this Iglu up. Reload the page."}, nil
	}
	if err != nil {
		return nil, err
	}
	if token != "" {
		setCookie(ctx, sessionCookie, token, int(DeviceIdle.Seconds()))
	}
	return FinishFirstStart200JSONResponse{Address: answers.Address}, nil
}

// askedAt is the address that the browser of a home has open.
func askedAt(r *http.Request) string {
	if overHTTPS(r) {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// RestoreFirstStart says what a backup is, and puts it back once the person has
// seen that (§49.4).
func (s *Server) RestoreFirstStart(ctx context.Context, request RestoreFirstStartRequestObject) (RestoreFirstStartResponseObject, error) {
	if s.firstStart == nil {
		return RestoreFirstStart404JSONResponse(alreadySetUp), nil
	}
	right, limited := s.setupCode(ctx, request.Params.IgluSetupCode, true)
	if limited {
		return RestoreFirstStart429JSONResponse(tooManySignIns), nil
	}
	if !right {
		return RestoreFirstStart401JSONResponse(wrongCode), nil
	}
	// Trying a passphrase takes a second and 256 MB.
	if !s.restoring.TryLock() {
		return RestoreFirstStart409JSONResponse{Error: "busy", Message: "Iglu is busy with a backup already. Try again in a moment."}, nil
	}
	defer s.restoring.Unlock()
	refused := func(code, message string) (RestoreFirstStartResponseObject, error) {
		return RestoreFirstStart400JSONResponse{ErrorJSONResponse{Error: code, Message: message}}, nil
	}
	passphrase, err := url.PathUnescape(request.Params.IgluBackupPassphrase)
	if err != nil {
		return refused("incomplete", "Enter the passphrase of the backup.")
	}
	file, err := backup.Open(request.Body, passphrase)
	var out FirstStartBackup
	if err == nil {
		m := file.Manifest
		out = FirstStartBackup{Home: m.Home, Of: m.Of, MadeAt: m.MadeAt, Version: m.Version, Igloos: m.Igloos}
		if !deref(request.Params.Confirm) {
			return RestoreFirstStart200JSONResponse(out), nil
		}
		address := m.Of
		if m.Home {
			address = askedAt(ctx.Value(exchangeKey{}).(exchange).r)
		}
		by := audit.Event{Action: "first_start.restore", TargetType: "installation", Outcome: audit.Success, RequestID: RequestID(ctx),
			Details: map[string]any{"made_at": m.MadeAt, "version": m.Version, "igloos": m.Igloos}}
		var lost bool
		lost, err = s.firstStart.Restore(ctx, file, address, by)
		out.Address, out.ProxmoxLost = &address, &lost
	}
	if err == nil {
		return RestoreFirstStart200JSONResponse(out), nil
	}
	if errors.Is(err, home.ErrSetUp) {
		return RestoreFirstStart409JSONResponse{Error: "set_up", Message: "Somebody else has just set this Iglu up. Reload the page."}, nil
	}
	if code, message := notRestored(err); code != "" {
		slog.WarnContext(ctx, "a backup was not put back", "event", "server.restore_refused", "error", err.Error())
		return refused(code, message)
	}
	return nil, err
}

// notRestored puts into words what is wrong with a backup.
func notRestored(err error) (code, message string) {
	if wrong, ok := errors.AsType[*home.WrongError](err); ok {
		return "wrong_answer", wrong.Message
	}
	if newer, ok := errors.AsType[*backup.NewerError](err); ok {
		return "newer", "This backup is from Iglu " + newer.Version + ", which is newer than this one. Install that version first, then restore."
	}
	switch {
	case errors.Is(err, backup.ErrPassphrase):
		return "wrong_passphrase", "That is not the passphrase of this backup."
	case errors.Is(err, backup.ErrNotABackup):
		return "not_a_backup", "This file is not a backup of Iglu. The name of one ends in .tar.gz.age."
	case errors.Is(err, backup.ErrDamaged):
		return "damaged", "This backup is damaged or incomplete, so nothing was changed. Copy it again, or use an older one."
	}
	return "", ""
}
