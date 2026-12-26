package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entra"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/servers"
)

const (
	// sessionCookie is the session cookie of spec §4. The __Host- prefix makes
	// browsers refuse it unless it is Secure, has no Domain and Path is /, so a
	// sibling host cannot set or read it.
	sessionCookie = "__Host-iglu"
	// loginCookie ties a sign-in in progress to the browser that started it.
	// It holds a random secret; the state sent to the provider is derived
	// from it (loginState), and so are the provider's PKCE verifier and nonce.
	loginCookie = "__Host-iglu-login"
	// loginTTL is how long someone has to finish signing in at the provider.
	loginTTL = 600 // seconds

	// loginRatePerMinute is the login-start limit per client (spec §31).
	loginRatePerMinute = 20
)

// signInProviders are the providers in display order.
var signInProviders = []identity.Provider{identity.Microsoft, identity.OIDC, identity.GitHub}

// providerName is what people call a sign-in provider. The firm names its own
// OpenID Connect provider (identity.oidc_name).
func (s *Server) providerName(id identity.Provider) string {
	switch id {
	case identity.Microsoft:
		return "Microsoft"
	case identity.GitHub:
		return "GitHub"
	case identity.Home:
		return "Passcode"
	}
	name := "Company account"
	if s.settings != nil {
		if err := s.settings.Decode("identity.oidc_name", &name); err != nil {
			slog.Error("cannot read identity.oidc_name", "event", "settings.read_failed", "error", err.Error())
		}
	}
	return name
}

// exchange is the HTTP request and response of the call a strict handler is
// serving. Strict handlers see only typed request objects; the few that set
// cookies reach the real ones through the context.
type exchange struct {
	w http.ResponseWriter
	r *http.Request
	// plain is true at home when the browser came over plain HTTP (home spec
	// §48). It then refuses a cookie that is Secure, or has the prefix that
	// asks for it. A company's cookies are always strict.
	plain bool
}

// cookieName is the name that one of Iglu's own cookies has here.
func (x exchange) cookieName(name string) string {
	if x.plain {
		return strings.TrimPrefix(name, "__Host-")
	}
	return name
}

// cookie returns one of Iglu's own cookies.
func (x exchange) cookie(name string) (*http.Cookie, error) { return x.r.Cookie(x.cookieName(name)) }

type exchangeKey struct{}

type sessionKey struct{}

// uploads are the operations whose body is a file rather than JSON, with its
// media type. Like JSON, neither is a type a cross-site form can send.
var uploads = map[string]string{"ValidateConfigImport": "application/zip", "ImportIglooSettings": "application/yaml", "UploadRepoTemplateArchive": "application/gzip",
	"UploadTutorialImage": "application/octet-stream", "RestoreFirstStart": "application/octet-stream"}

// webhookOperations are called by the providers, which send no Origin. They
// read no cookie: each request proves itself (webhooks.go).
var webhookOperations = map[string]bool{"GitHubWebhook": true, "AzureDevOpsWebhook": true, "JiraWebhook": true, "ServiceNowWebhook": true}

const formEncoding = "application/x-www-form-urlencoded"

// oauthOperations are the sign-in of the iglu command (spec §24.7) and of AI
// assistants (extension spec §51), with the encoding that OAuth gives each. A
// page of another site could send them, and would gain nothing: they read no
// cookie, and act only on a code or token in the body.
var oauthOperations = map[string]string{"StartDeviceLogin": formEncoding, "GetDeviceToken": formEncoding, "RevokeDeviceToken": formEncoding,
	"RegisterAssistant": "application/json", "GetAssistantToken": formEncoding, "RevokeAssistantToken": formEncoding}

// guard runs for every route in api/openapi.yaml before its handler. It keeps
// API answers out of caches, enforces the rules for requests that change
// something (spec §4), and loads the session.
func (s *Server) guard(next StrictHandlerFunc, operation string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		w.Header().Set("Cache-Control", "no-store")
		// A change the server itself is trying or applying (spec §13.1): the
		// marker is set only by run, and names whose change it is.
		rp, replaying := ctx.Value(replayKey{}).(replay)
		encoding, oauth := oauthOperations[operation]
		// What an assistant does for its person through call_operation, which
		// alone sets this (mcpops.go).
		assisted, assisting := ctx.Value(assistedKey{}).(identity.Session)
		cli := cliBearer(r)
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !replaying && !assisting {
			// A browser adds a cookie to another site's request, but never a
			// CLI token, so a request with one needs no origin.
			if !oauth && !webhookOperations[operation] && cli == "" && !sameOrigin(r) {
				WriteError(w, http.StatusForbidden, "bad_origin", "This request did not come from Iglu's own pages.", nil)
				return nil, nil
			}
			if r.ContentLength != 0 {
				want := "application/json"
				if t, ok := uploads[operation]; ok {
					want = t
				} else if oauth {
					want = encoding
				}
				if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != want {
					WriteError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Send the request body as "+want+".", nil)
					return nil, nil
				}
			}
		}
		x := exchange{w: w, r: r, plain: (s.home != nil || s.firstStart != nil) && !overHTTPS(r)}
		ctx = context.WithValue(ctx, exchangeKey{}, x)
		if m := iglooPath.FindStringSubmatch(r.URL.Path); m != nil {
			noteLogIgloo(ctx, m[1])
		}
		if replaying {
			ctx = context.WithValue(ctx, sessionKey{}, rp.session)
		} else if assisting {
			ctx = context.WithValue(ctx, sessionKey{}, assisted)
		} else if cli != "" {
			var ok bool
			if ctx, ok = s.cliSession(ctx, w, operation, cli); !ok {
				return nil, nil
			}
		} else if c, err := x.cookie(sessionCookie); err == nil && s.identity != nil {
			read := s.identity.Session
			if background(r) {
				read = s.identity.Look
			}
			session, err := read(ctx, c.Value)
			switch {
			case err == nil:
				ctx = context.WithValue(ctx, sessionKey{}, session)
				noteLogUser(ctx, session.UserID)
			case !errors.Is(err, identity.ErrNoSession):
				// Fail closed, and say so: this is our fault, not a sign-out.
				slog.ErrorContext(ctx, "session check failed", "event", "auth.session_check_failed", "error", err.Error())
				WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
				return nil, nil
			default:
				slog.InfoContext(ctx, "no session belongs to this cookie", "event", "auth.session_ended")
			}
		}
		// /api/groups/ is the group owners' own way in (spec §4.2), and /api/home
		// the one of a home's owner (home spec §44.3), checked the same way.
		if (strings.HasPrefix(r.URL.Path, "/api/admin/") || strings.HasPrefix(r.URL.Path, "/api/groups/") || strings.HasPrefix(r.URL.Path, "/api/home")) && !s.admit(ctx, w, r, operation) {
			return nil, nil
		}
		if !replaying && !s.withinPersonLimit(ctx, w, operation) {
			return nil, nil
		}
		g, governed := governedOperations[operation]
		governed = governed && s.changes != nil
		if governed && !replaying && s.govern(ctx, w, r, operation, g, request) {
			return nil, nil
		}
		if governed && !lookedUpFirst[operation] || recordedTogether[operation] {
			return s.answerTogether(ctx, operation, func(ctx context.Context) (any, error) { return next(ctx, w, r, request) })
		}
		return next(ctx, w, r, request)
	}
}

// background says that a page asks this by itself, with nobody at it, so it
// does not put off the idle timeout (spec §4.1): web/src/api/client.ts marks
// such requests, and an open connection reconnects without being asked to.
func background(r *http.Request) bool {
	return r.Header.Get("Iglu-Background") != "" || r.Header.Get("Upgrade") != "" || r.Header.Get("Accept") == "text/event-stream"
}

// sameOrigin reports whether a request that changes something was sent by a
// page of this server: its Origin header must name the host it was sent to.
// Browsers always send Origin on such requests, so a missing one is refused.
func sameOrigin(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && origin.Host != "" && strings.EqualFold(origin.Host, r.Host)
}

// currentSession returns the session of the request ctx belongs to.
func currentSession(ctx context.Context) (identity.Session, bool) {
	session, ok := ctx.Value(sessionKey{}).(identity.Session)
	return session, ok
}

func setCookie(ctx context.Context, name, value string, maxAge int) {
	x := ctx.Value(exchangeKey{}).(exchange)
	http.SetCookie(x.w, &http.Cookie{ //nolint:gosec // G124: only a home without HTTPS has a cookie that is not Secure (D-978)
		Name: x.cookieName(name), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: !x.plain, SameSite: http.SameSiteLaxMode,
	})
}

// provider returns a sign-in provider if it is configured and the
// identity.login_providers setting allows it at this moment.
func (s *Server) provider(id identity.Provider) (identity.Authenticator, bool) {
	if s.allowed != nil && !slices.Contains(s.allowed(), id) {
		return nil, false
	}
	return s.configured(id)
}

// linkable is provider for linking an account, which people can also do with
// the providers that have no button on the sign-in page (extension spec §35.2).
func (s *Server) linkable(id identity.Provider) (identity.Authenticator, bool) {
	if p, ok := s.provider(id); ok {
		return p, true
	}
	if !slices.Contains(s.linkOnly(), id) {
		return nil, false
	}
	return s.configured(id)
}

func (s *Server) linkOnly() []identity.Provider {
	if s.settings == nil {
		return nil
	}
	var only []identity.Provider
	if err := s.settings.Decode("identity.link_only_providers", &only); err != nil {
		// Fail closed: with the setting unreadable, nobody links there.
		slog.Error("cannot read identity.link_only_providers", "event", "settings.read_failed", "error", err.Error())
		return nil
	}
	return only
}

func (s *Server) configured(id identity.Provider) (identity.Authenticator, bool) {
	p, ok := s.providers[id]
	if !ok {
		return nil, false
	}
	// OpenID Connect is set up while Iglu runs.
	if live, can := p.(interface{ Configured() bool }); can && !live.Configured() {
		return nil, false
	}
	return p, true
}

// GetAuthProviders lists the enabled providers for the sign-in page, the
// company sign-in first, and those whose accounts can only be linked.
func (s *Server) GetAuthProviders(context.Context, GetAuthProvidersRequestObject) (GetAuthProvidersResponseObject, error) {
	out := AuthProviders{Home: s.home != nil, Mock: s.mock, InsecureDev: &s.insecureDev, Providers: []OfferedProvider{}, LinkOnly: []OfferedProvider{}}
	company := signInProviders[0]
	if s.settings != nil {
		if err := s.settings.Decode("identity.company_provider", &company); err != nil {
			return nil, err
		}
	}
	others := slices.DeleteFunc(slices.Clone(signInProviders), func(id identity.Provider) bool { return id == company })
	for _, id := range append([]identity.Provider{company}, others...) {
		offered := OfferedProvider{Id: ProviderID(id), Name: s.providerName(id)}
		if _, enabled := s.provider(id); enabled {
			out.Providers = append(out.Providers, offered)
		} else if _, linkable := s.linkable(id); linkable {
			out.LinkOnly = append(out.LinkOnly, offered)
		}
	}
	return GetAuthProviders200JSONResponse(out), nil
}

// loginState is the state parameter for a login secret. Only a browser
// holding the secret's cookie can come back with a state that matches, and
// seeing the state in an address does not reveal the secret.
func loginState(secret string) string { return stateFor("login", secret) }

// freshState is loginState for a trip that has to bring back a new sign-in, or
// nothing (extension spec §34.4).
func freshState(secret string) string { return stateFor("fresh", secret) }

func stateFor(trip, secret string) string {
	sum := sha256.Sum256([]byte("iglu " + trip + " state:" + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// StartLogin sends the browser to the provider with a fresh random secret
// in a cookie and the state derived from it in the address (spec §4).
func (s *Server) StartLogin(ctx context.Context, request StartLoginRequestObject) (StartLoginResponseObject, error) {
	id := identity.Provider(request.Provider)
	if request.Provider == StartLoginParamsProviderCompany && s.identity != nil {
		var err error
		if id, err = s.identity.Company(ctx); err != nil {
			return nil, err
		}
	}
	provider, enabled := s.provider(id)
	if !enabled {
		return StartLogin404JSONResponse{providerNotEnabled}, nil
	}
	secret, limited, err := s.beginLogin(ctx)
	if err != nil {
		return nil, err
	}
	if limited {
		return StartLogin429JSONResponse(tooManySignIns), nil
	}
	var location string
	if again, can := provider.(identity.Reauthenticator); can && deref(request.Params.Fresh) {
		location = again.FreshAuthURL(freshState(secret), secret)
	} else {
		location = provider.AuthURL(loginState(secret), secret)
	}
	return StartLogin302Response{Headers: StartLogin302ResponseHeaders{Location: &location}}, nil
}

var (
	providerNotEnabled = ErrorJSONResponse{Error: "not_found", Message: "That sign-in provider is not enabled."}
	tooManySignIns     = ErrorJSONResponse{Error: "rate_limited", Message: "Too many sign-in attempts. Wait a moment and try again."}
)

// signInLimited counts one request against the client's sign-in limit, which
// every route that sends Iglu to a provider shares. When the client is over
// it, it sets Retry-After and reports true.
func (s *Server) signInLimited(ctx context.Context) bool {
	ok, retry, err := servers.Allow(ctx, s.export.Pool, "login:"+limiterKey(ClientIP(ctx)).String(), loginRatePerMinute)
	if err != nil { // no sign-in works without the database either
		slog.ErrorContext(ctx, "the sign-in limit could not be read", "event", "http.limit_failed", "limit", "login", "error", err.Error())
		retry = time.Second
	}
	if !ok {
		retryAfter(ctx.Value(exchangeKey{}).(exchange).w, retry)
	}
	return !ok
}

// beginLogin starts one trip to a provider: it applies the per-client limit,
// then makes the login secret and puts it in the login cookie. When limited
// it sets Retry-After and makes no secret.
func (s *Server) beginLogin(ctx context.Context) (secret string, limited bool, err error) {
	if s.signInLimited(ctx) {
		return "", true, nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", false, err
	}
	secret = base64.RawURLEncoding.EncodeToString(raw)
	setCookie(ctx, loginCookie, secret, loginTTL)
	return secret, false, nil
}

// FinishLogin handles the provider's redirect back. It always answers with a
// redirect: home with a session, or the sign-in page with an error code. The
// page shows fixed text for each code, so nothing from the URL is displayed.
func (s *Server) FinishLogin(ctx context.Context, request FinishLoginRequestObject) (FinishLoginResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	redirect := func(location string) (FinishLoginResponseObject, error) {
		return FinishLogin302Response{Headers: FinishLogin302ResponseHeaders{Location: &location}}, nil
	}
	fail := func(code, reason string) (FinishLoginResponseObject, error) {
		slog.WarnContext(ctx, "sign-in refused", "event", "auth.sign_in_refused", "provider", string(request.Provider), "reason", reason)
		// The code, never the reason: that can hold the provider's own words.
		outcome := audit.Failure
		if code != "sign_in_failed" {
			outcome = audit.Denied
		}
		s.record(ctx, audit.Event{Actor: audit.Actor{Provider: string(request.Provider)}, Action: "auth.login", Outcome: outcome,
			Details: map[string]any{"reason": code}})
		location := "/sign-in?error=" + code
		if request.Provider == ProviderIDOidc {
			// The page says who refused, and IT finds the reason in the logs.
			location += "&provider=oidc&ref=" + RequestID(ctx)
		}
		return redirect(location)
	}

	// The state is single-use: whatever happens next, this sign-in is over.
	sent, _ := x.cookie(loginCookie)
	setCookie(ctx, loginCookie, "", -1)

	provider, enabled := s.provider(identity.Provider(request.Provider))
	state, code := deref(request.Params.State), deref(request.Params.Code)
	matches := func(want string) bool { return subtle.ConstantTimeCompare([]byte(want), []byte(state)) == 1 }
	session, signedIn := currentSession(ctx)
	linking := signedIn && sent != nil && sent.Value != "" && matches(linkState(session.UserID, sent.Value))
	if linking {
		provider, enabled = s.linkable(identity.Provider(request.Provider))
	}
	var fresh bool
	switch {
	case signedIn && request.Provider == ProviderIDOidc && s.identity != nil && sent != nil && sent.Value != "" && matches(testState(session.UserID, sent.Value)):
		// Started by StartSignInTest: it signs nobody in, and works before
		// people can sign in with the provider.
		return s.finishSignInTest(ctx, request, session, sent.Value)
	case !enabled || s.identity == nil:
		return fail("sign_in_failed", "provider not enabled")
	case sent == nil || sent.Value == "":
		return fail("sign_in_failed", "state does not match")
	case linking:
		// Started by StartLink in this person's session: link, don't sign in.
		return s.finishLink(ctx, request, provider, session, sent.Value)
	case matches(freshState(sent.Value)):
		fresh = true
	case !matches(loginState(sent.Value)):
		return fail("sign_in_failed", "state does not match")
	}
	switch {
	case request.Params.Error != nil:
		// Checked after the state, so only the browser that started this
		// sign-in can be shown the policy page.
		if ref, policy := entra.PolicyError(deref(request.Params.ErrorDescription)); policy && request.Provider == ProviderID(identity.Microsoft) {
			code := "policy"
			if ref != "" {
				code += "&ref=" + ref // a UUID by construction (entra.PolicyError)
			}
			return fail(code, "conditional access policy, correlation ID "+ref)
		}
		reason := "provider returned an error"
		if request.Provider == ProviderIDOidc {
			reason += ": " + openid.KnownCode(*request.Params.Error)
		}
		return fail("sign_in_failed", reason)
	case code == "":
		return fail("sign_in_failed", "no code")
	}

	profile, err := provider.Exchange(ctx, code, sent.Value)
	if errors.Is(err, identity.ErrDenied) {
		// The provider's own rule keeps this person out (GitHub: not an
		// active member of one of the firm's organisations).
		return fail("access_denied", "refused by the provider: "+err.Error())
	}
	if err != nil {
		return fail("sign_in_failed", "code exchange failed: "+err.Error())
	}
	if fresh && time.Since(profile.AuthenticatedAt) > s.stepUpWindow() {
		// Never the time the token was issued: that proves nothing about the
		// person (extension spec §34.4).
		return fail("not_fresh", "the provider sent no auth_time from the last few minutes")
	}
	// The same person confirming who they are keeps what they have open.
	from, _ := currentSession(ctx)
	var token string
	err = s.together(ctx, func(ctx context.Context) (err error) {
		token, err = s.identity.SignInFrom(ctx, profile, identity.Client{IP: ClientIP(ctx), UserAgent: truncate(x.r.UserAgent(), 512)}, from.Key)
		if err != nil {
			return err
		}
		// Somebody else signing in replaces the browser's session, so the old
		// one ends here instead of living on unseen until it times out.
		if old, err := x.cookie(sessionCookie); err == nil {
			if err := s.identity.SignOut(ctx, old.Value); err != nil {
				return err
			}
		}
		session, err := s.identity.Session(ctx, token)
		if err != nil {
			return err
		}
		s.record(ctx, audit.Event{Actor: s.auditActor(ctx, session), Action: "auth.login", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success})
		return nil
	})
	if errors.Is(err, identity.ErrDenied) {
		return fail("access_denied", "user suspended, identity disabled, or not active in the firm's SCIM directory")
	}
	if err != nil {
		slog.ErrorContext(ctx, "sign-in failed", "event", "auth.sign_in_failed", "error", err.Error())
		return fail("sign_in_failed", "internal error")
	}
	s.identity.TellDirectory(ctx, profile)
	// No Max-Age: the cookie goes when the browser closes, and the server
	// ends the session at its lifetime or idle timeout either way.
	setCookie(ctx, sessionCookie, token, 0)
	return redirect(returnTo(ctx))
}

// Logout ends the current session, if there is one, and clears the cookie.
func (s *Server) Logout(ctx context.Context, _ LogoutRequestObject) (LogoutResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	if c, err := x.cookie(sessionCookie); err == nil && s.identity != nil {
		if session, ok := currentSession(ctx); ok && s.workspace != nil {
			s.workspace.SignedOut(ctx, session.Key)
		}
		err := s.together(ctx, func(ctx context.Context) error {
			if err := s.identity.SignOut(ctx, c.Value); err != nil {
				return err
			}
			if session, ok := currentSession(ctx); ok {
				s.record(ctx, audit.Event{Action: "auth.logout", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	setCookie(ctx, sessionCookie, "", -1)
	return Logout204Response{}, nil
}

// GetMe returns the signed-in person.
func (s *Server) GetMe(ctx context.Context, _ GetMeRequestObject) (GetMeResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMe401JSONResponse{ErrorJSONResponse{Error: "unauthenticated", Message: "Sign in to continue."}}, nil
	}
	if token, here := sessionToken(ctx); here && s.home != nil {
		// A device is remembered for as long as it is used (home spec §44.2).
		setCookie(ctx, sessionCookie, token, int(DeviceIdle.Seconds()))
	}
	company, err := s.identity.Company(ctx)
	if err != nil {
		return nil, err
	}
	me := Me{DisplayName: session.DisplayName, AuthProvider: SessionProvider(session.AuthProvider), CompanyProvider: ProviderID(company),
		Home: s.home != nil, OidcName: s.providerName(identity.OIDC), InsecureDev: &s.insecureDev, Microsoft: !s.noMicrosoft}
	if err := me.Id.UnmarshalText([]byte(session.UserID)); err != nil {
		return nil, err
	}
	identities, err := s.identity.Identities(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	me.Identities = make([]Identity, len(identities))
	for i, id := range identities {
		me.Identities[i] = Identity{Provider: ProviderID(id.Provider), Login: id.Login, LinkedAt: id.LinkedAt, Active: id.Active}
		if id.Provider == identity.OIDC {
			_, sub := identity.SplitOIDCSubject(id.Subject)
			me.Identities[i].Subject = &sub
		}
	}
	if session.Email != "" {
		me.Email = &session.Email
	}
	if s.settings != nil {
		var zone string
		if err := s.settings.Decode("system.display_tz", &zone); err != nil {
			return nil, err
		}
		me.DisplayTz = &zone
	}
	me.Permissions = []string{}
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
		if err != nil {
			return nil, err
		}
		me.Permissions = held.Names()
		me.EmergencyChanges = globalAdmin(held)
	}
	if me.OwnsGroups, err = s.owns(ctx, session, "ListGroups", ""); err != nil {
		return nil, err
	}
	if s.pending != nil {
		day, note, waiting, err := s.pending.StartsOn(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		if waiting {
			me.AccessStartsOn = &openapi_types.Date{Time: day}
			me.WelcomeNote = &note
		}
	}
	if s.reviews != nil {
		r, err := s.reviewer(ctx, session)
		if err != nil {
			return nil, err
		}
		items, err := s.reviews.Mine(ctx, r)
		if err != nil {
			return nil, err
		}
		for _, i := range items {
			if i.SubjectType != "external_member" {
				me.ReviewItems++
			}
		}
	}
	if s.dataAccess != nil {
		if me.DataRequests, err = s.openDataRequests(ctx, session); err != nil {
			return nil, err
		}
	}
	if s.jobs != nil {
		shown, err := s.jobs.Shown(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		me.Jobs = &shown
	}
	if s.igloos != nil {
		sees, err := s.seesTeamTemplates(ctx, session)
		if err != nil {
			return nil, err
		}
		me.TeamTemplates = &sees
	}
	waiting, err := s.approvals(ctx, session)
	if err != nil {
		return nil, err
	}
	me.Approvals = len(waiting)
	return GetMe200JSONResponse(me), nil
}

// openDataRequests counts the open data requests the caller decides, and their own.
func (s *Server) openDataRequests(ctx context.Context, session identity.Session) (*int, error) {
	decide, err := s.dataToDecide(ctx, session)
	if err != nil {
		return nil, err
	}
	mine, err := s.dataAccess.Mine(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	n := len(decide)
	for _, r := range mine {
		if r.Status == "pending" {
			n++
		}
	}
	return &n, nil
}

// ListMockPeople feeds the mock sign-in picker (spec §30). Outside mock mode
// the route does not exist.
func (s *Server) ListMockPeople(_ context.Context, request ListMockPeopleRequestObject) (ListMockPeopleResponseObject, error) {
	if !s.mock {
		return ListMockPeople404JSONResponse{ErrorJSONResponse{Error: "not_found", Message: "There is nothing at this address."}}, nil
	}
	people := []MockPerson{}
	for _, p := range mock.People(identity.Provider(request.Params.Provider)) {
		people = append(people, MockPerson{Code: p.Code, Name: p.Name, Login: p.Login, Note: p.Note})
	}
	return ListMockPeople200JSONResponse{People: people}, nil
}

// deref is what p points at, or the zero value for nil.
func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
