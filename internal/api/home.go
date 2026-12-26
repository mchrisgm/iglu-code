package api

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/homeports"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// DeviceIdle is how long a device at home stays signed in without being used
// (home spec §44.2).
const DeviceIdle = 180 * 24 * time.Hour

// onePerson refuses to let somebody else into a home (D-977).
const onePerson = "This Iglu is for one person at home. Several people need the company setup, where each has an account."

var (
	notHome       = ErrorJSONResponse{Error: "not_found", Message: "This Iglu is not in home mode."}
	wrongPasscode = ErrorJSONResponse{Error: "wrong_passcode", Message: "That is not the passcode. Try again."}
	tooManyWrong  = ErrorJSONResponse{Error: "too_many_passcodes", Message: "Too many wrong passcodes. Devices that are signed in still work. Try again in an hour, or set a new passcode on the server with iglu-admin home passcode."}
	notNear       = ErrorJSONResponse{Error: "not_near", Message: "Iglu takes the passcode only from your home network. Connect to it, or to a VPN into it, and try again."}
)

// overHTTPS says whether the browser reached Iglu over HTTPS, itself or by way
// of a proxy. Whoever sends a false header changes only their own cookies.
func overHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// withAddress notes which address of Iglu a request at home used. A home has
// several, such as a name and an IP address, and a device may know only that one.
func (s *Server) withAddress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.home != nil {
			if s.tooPlain(w, r) {
				return
			}
			at := "http://" + r.Host
			if overHTTPS(r) {
				at = "https://" + r.Host
			}
			r = r.WithContext(homeports.Used(r.Context(), at, r.TLS != nil))
		}
		next.ServeHTTP(w, r)
	})
}

// address is Iglu's for the request of ctx, without a slash at its end.
func (s *Server) address(ctx context.Context) string { return cmp.Or(homeports.Iglu(ctx), s.baseURL) }

// EnterPasscode starts a device's session at home. Every attempt is audited,
// and a new device makes a notice.
func (s *Server) EnterPasscode(ctx context.Context, request EnterPasscodeRequestObject) (EnterPasscodeResponseObject, error) {
	if s.home == nil {
		return EnterPasscode404JSONResponse(notHome), nil
	}
	if s.signInLimited(ctx) {
		return EnterPasscode429JSONResponse(tooManySignIns), nil
	}
	refused := func(reason string) {
		slog.WarnContext(ctx, "passcode refused", "event", "auth.passcode_refused", "reason", reason)
		s.record(ctx, audit.Event{Actor: audit.Actor{Provider: string(identity.Home)}, Action: "auth.passcode", Outcome: audit.Denied,
			Details: map[string]any{"reason": reason}})
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	if !home.Near(x.r) {
		now, err := s.home.Installation(ctx)
		if err != nil {
			return nil, err
		}
		if now == nil || !now.PasscodeAnywhere {
			refused("not_near")
			return EnterPasscode403JSONResponse(notNear), nil
		}
	}
	owner, err := s.home.Enter(ctx, request.Body.Passcode)
	switch {
	case errors.Is(err, home.ErrWrongPasscode):
		refused("wrong")
		return EnterPasscode401JSONResponse{wrongPasscode}, nil
	case errors.Is(err, home.ErrTooManyPasscodes):
		refused("too_many")
		return EnterPasscode429JSONResponse(tooManyWrong), nil
	case err != nil:
		return nil, err
	}

	var token string
	err = s.together(ctx, func(ctx context.Context) (err error) {
		token, err = s.identity.SignIn(ctx, home.OwnerProfile(owner.Name), identity.Client{IP: ClientIP(ctx), UserAgent: truncate(x.r.UserAgent(), 512)})
		if err != nil {
			return err
		}
		if old, err := x.cookie(sessionCookie); err == nil {
			if err := s.identity.SignOut(ctx, old.Value); err != nil {
				return err
			}
		}
		session, err := s.identity.Session(ctx, token)
		if err != nil {
			return err
		}
		s.record(ctx, audit.Event{Actor: s.auditActor(ctx, session), Action: "auth.passcode", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, known := currentSession(ctx); !known && s.notify != nil {
		if _, err := s.notify.Send(ctx, []string{owner.ID}, notify.Notice{
			Kind:  notify.DeviceNew,
			Title: "A new device opened Iglu",
			Body:  "From " + ClientIP(ctx).String() + ". If that was not you, change the passcode and sign your other devices out.",
			Link:  "/home-settings/passcode",
		}); err != nil {
			slog.ErrorContext(ctx, "the owner was not told of a new device", "event", "notify.device_failed", "error", err.Error())
		}
	}
	setCookie(ctx, sessionCookie, token, int(DeviceIdle.Seconds()))
	return EnterPasscode200JSONResponse{Location: returnTo(ctx)}, nil
}

// GetHome is what Home settings shows. guard has checked, here and below, that
// the caller may manage the settings.
func (s *Server) GetHome(ctx context.Context, _ GetHomeRequestObject) (GetHomeResponseObject, error) {
	if s.home == nil {
		return GetHome404JSONResponse(notHome), nil
	}
	owner, err := s.home.Owner(ctx)
	if err != nil {
		return nil, err
	}
	now, err := s.home.Installation(ctx)
	if err != nil {
		return nil, err
	}
	out := GetHome200JSONResponse{Name: owner.Name, PasscodeAnywhere: now != nil && now.PasscodeAnywhere, StartedAt: startedAt}
	var address, tokenID, storage string
	if err := errors.Join(s.settings.Decode("cluster.pve_url", &address), s.settings.Decode("cluster.pve_token_id", &tokenID),
		s.settings.Decode("cluster.pve_storage", &storage)); err != nil {
		return nil, err
	}
	if address != "" {
		out.Proxmox = HomeServer{Connected: true, Address: &address, TokenId: &tokenID, Storage: &storage}
	}
	out.Proxmox.Managed = s.connections != nil && s.connections.Managed
	accounts, err := s.identity.Identities(ctx, owner.ID)
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		if a.Provider == identity.GitHub && a.Active {
			out.Github = &a.Login
		}
	}
	return out, nil
}

// GetHomeFeatures lists the switches of home spec §46.1.
func (s *Server) GetHomeFeatures(ctx context.Context, _ GetHomeFeaturesRequestObject) (GetHomeFeaturesResponseObject, error) {
	if s.home == nil {
		return GetHomeFeatures404JSONResponse(notHome), nil
	}
	out, err := s.homeFeatures(ctx)
	return GetHomeFeatures200JSONResponse(out), err
}

func (s *Server) homeFeatures(ctx context.Context) (HomeFeatures, error) {
	switches, err := s.home.Switches(ctx)
	if err != nil {
		return HomeFeatures{}, err
	}
	out := HomeFeatures{Features: make([]HomeFeature, len(switches))}
	for i, f := range switches {
		out.Features[i] = homeFeature(f.Feature, f.On)
		if f.Needs != "" {
			out.Features[i].Needs = &f.Needs
		}
	}
	return out, nil
}

func homeFeature(f home.Feature, on bool) HomeFeature {
	return HomeFeature{Id: f.ID, Group: f.Group, Name: f.Name, Help: f.Help, On: on}
}

// SetHomeFeatures switches features off, and all others on.
func (s *Server) SetHomeFeatures(ctx context.Context, request SetHomeFeaturesRequestObject) (SetHomeFeaturesResponseObject, error) {
	if s.home == nil {
		return SetHomeFeatures404JSONResponse(notHome), nil
	}
	err := s.recording(ctx, audit.Event{Action: "home.features", TargetType: "home", Outcome: audit.Success, Details: map[string]any{"off": request.Body.Off}},
		func(ctx context.Context) error { return s.home.SetFeatures(ctx, request.Body.Off) })
	if errors.Is(err, home.ErrNoFeature) {
		return SetHomeFeatures400JSONResponse{ErrorJSONResponse{Error: "no_feature", Message: "There is no feature with that name."}}, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.homeFeatures(ctx)
	return SetHomeFeatures200JSONResponse(out), err
}

// enterAgain checks the passcode that change needs. It records a refusal, and
// says what kind it is.
func (s *Server) enterAgain(ctx context.Context, change audit.Event, passcode string) (wrong, limited bool, err error) {
	_, err = s.home.Enter(ctx, passcode)
	wrong, limited = errors.Is(err, home.ErrWrongPasscode), errors.Is(err, home.ErrTooManyPasscodes)
	if wrong || limited {
		change.Outcome = audit.Denied
		s.record(ctx, change)
	}
	return wrong, limited, err
}

// SetHomePasscode changes the passcode, or where it is taken from.
func (s *Server) SetHomePasscode(ctx context.Context, request SetHomePasscodeRequestObject) (SetHomePasscodeResponseObject, error) {
	if s.home == nil {
		return SetHomePasscode404JSONResponse(notHome), nil
	}
	token, here := sessionToken(ctx)
	if !here {
		return SetHomePasscode401JSONResponse(unauthenticated), nil
	}
	want := request.Body
	if want.Passcode != nil {
		if err := home.CheckPasscode(*want.Passcode); err != nil {
			return SetHomePasscode400JSONResponse{ErrorJSONResponse{Error: "weak_passcode", Message: err.Error()}}, nil
		}
	}
	e := audit.Event{Action: "home.passcode", TargetType: "home", Outcome: audit.Success}
	switch wrong, limited, err := s.enterAgain(ctx, e, want.Current); {
	case wrong:
		return SetHomePasscode403JSONResponse(wrongPasscode), nil
	case limited:
		return SetHomePasscode429JSONResponse(tooManyWrong), nil
	case err != nil:
		return nil, err
	}
	e.Details = map[string]any{"passcode": want.Passcode != nil, "signed_out_others": deref(want.SignOutOthers)}
	if want.Anywhere != nil {
		e.Details["anywhere"] = *want.Anywhere
	}
	err := s.recording(ctx, e, func(ctx context.Context) error {
		if want.Passcode != nil {
			if err := s.home.SetPasscode(ctx, *want.Passcode); err != nil {
				return err
			}
		}
		if want.Anywhere != nil {
			if err := s.home.AllowAnywhere(ctx, *want.Anywhere); err != nil {
				return err
			}
		}
		if deref(want.SignOutOthers) {
			_, err := s.identity.SignOutOthers(ctx, token)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return SetHomePasscode204Response{}, nil
}
