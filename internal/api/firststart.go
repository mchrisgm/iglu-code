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

// setupCode says whether a request may use the first start. Only a wrong code
// counts against the client's sign-in limit, and a client over it has to wait.
func (s *Server) setupCode(ctx context.Context, sent *SetupCode) (right, limited bool) {
	if s.firstStart.Code == "" {
		return true, false
	}
	if s.signInLimited(ctx) {
		return false, true
	}
	return subtle.ConstantTimeCompare([]byte(deref(sent)), []byte(s.firstStart.Code)) == 1, false
}

// GetFirstStart says what is configured already, and that Iglu is not set up.
func (s *Server) GetFirstStart(ctx context.Context, request GetFirstStartRequestObject) (GetFirstStartResponseObject, error) {
	if s.firstStart == nil {
		return GetFirstStart404JSONResponse{alreadySetUp}, nil
	}
	right, limited := s.setupCode(ctx, request.Params.IgluSetupCode)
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
	right, limited := s.setupCode(ctx, request.Params.IgluSetupCode)
	if limited || s.signInLimited(ctx) {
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
	right, limited := s.setupCode(ctx, request.Params.IgluSetupCode)
	if limited || s.signInLimited(ctx) {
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
		scheme := "http"
		if overHTTPS(x.r) {
			scheme = "https"
		}
		answers.Address, answers.Name = scheme+"://"+x.r.Host, strings.TrimSpace(deref(b.Name))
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
