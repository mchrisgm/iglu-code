package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	oidcCallback = "/auth/callback/oidc"
	oidcSecret   = "IGLU_OIDC_CLIENT_SECRET" //nolint:gosec // G101: the variable's name, not its value
	// signInSettings is where the test starts and ends.
	signInSettings = "/admin/settings/identity_sessions"
)

// testState is the state of a trip that tests the OpenID Connect provider. As
// linkState, it holds only in the session of the person who started it.
func testState(userID, secret string) string { return stateFor("test", userID+":"+secret) }

func (r refused) VisitGetSignInTestResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitStartSignInTestResponse(w http.ResponseWriter) error { return r.write(w) }

// GetSignInTest says what is still missing for OpenID Connect sign-in, and
// what its last test found (extension spec §34.5).
func (s *Server) GetSignInTest(ctx context.Context, _ GetSignInTestRequestObject) (GetSignInTestResponseObject, error) {
	now, err := openid.Read(s.settings.Decode)
	if err != nil {
		return nil, err
	}
	out := SignInTest{CallbackUrl: s.baseURL + oidcCallback, Missing: s.missingForOIDC(now)}
	_, out.On = s.provider(identity.OIDC)
	last, found, err := s.identity.LastSignInTest(ctx)
	if err != nil {
		return nil, err
	}
	if found {
		out.Last = &SignInTestReport{TestedAt: last.At, TestedBy: last.By, Passed: last.Passed, Current: last.SettingsHash == now.Hash()}
		if err := json.Unmarshal(last.Report, &out.Last.Found); err != nil {
			return nil, fmt.Errorf("sign-in test: %w", err)
		}
	}
	return GetSignInTest200JSONResponse(out), nil
}

// missingForOIDC names what is not set yet of what a sign-in needs. Mock mode
// needs nothing: its provider is made up.
func (s *Server) missingForOIDC(now openid.Settings) []string {
	missing := []string{}
	if s.mock {
		return missing
	}
	if now.Issuer == "" {
		missing = append(missing, "identity.oidc_issuer")
	}
	if now.ClientID == "" {
		missing = append(missing, "identity.oidc_client_id")
	}
	if !s.environment[oidcSecret] {
		missing = append(missing, oidcSecret)
	}
	return missing
}

// StartSignInTest sends an admin to the OpenID Connect provider, to sign in
// there afresh with the settings in force, whether or not others can yet.
func (s *Server) StartSignInTest(ctx context.Context, _ StartSignInTestRequestObject) (StartSignInTestResponseObject, error) {
	session, _ := currentSession(ctx)
	now, err := openid.Read(s.settings.Decode)
	if err != nil {
		return nil, err
	}
	provider, ok := s.providers[identity.OIDC].(identity.Reauthenticator)
	if !ok || len(s.missingForOIDC(now)) > 0 {
		r := refusals["conflict"]
		r.body.Message = "OpenID Connect is not set up yet. Save its issuer and client ID, and set " + oidcSecret + " where Iglu runs."
		return r, nil
	}
	secret, limited, err := s.beginLogin(ctx)
	if err != nil {
		return nil, err
	}
	if limited {
		return refused{status: http.StatusTooManyRequests, body: Error(tooManySignIns)}, nil
	}
	location := provider.FreshAuthURL(testState(session.UserID, secret), secret)
	if location == openid.TryAgain {
		words := "The provider does not answer."
		if ready, can := provider.(interface{ Ready(context.Context) error }); can {
			words = oidcProblem(ready.Ready(ctx), words)
		}
		return refused{status: http.StatusBadGateway, body: Error{Error: "provider_unavailable", Message: words}}, nil
	}
	return StartSignInTest200JSONResponse{Location: location}, nil
}

// oidcProblem is what an admin is told of err: a Problem is in Iglu's words,
// and anything else could repeat the provider's.
func oidcProblem(err error, otherwise string) string {
	if p, ok := errors.AsType[*openid.Problem](err); ok {
		return p.Message
	}
	return otherwise
}

// finishSignInTest is the callback of a trip StartSignInTest began. It signs
// nobody in: it keeps what the provider sent, and uses the refresh token once.
func (s *Server) finishSignInTest(ctx context.Context, request FinishLoginRequestObject, session identity.Session, secret string) (FinishLoginResponseObject, error) {
	with, err := openid.Read(s.settings.Decode)
	if err != nil {
		return nil, err
	}
	found := SignInFindings{Groups: []string{}}
	switch code := deref(request.Params.Code); {
	case request.Params.Error != nil:
		found.Problem = new("The provider refused the sign-in (error " + openid.KnownCode(*request.Params.Error) + ").")
	case code == "":
		found.Problem = new("The provider sent no code.")
	default:
		profile, err := s.providers[identity.OIDC].Exchange(ctx, code, secret)
		if err != nil {
			slog.WarnContext(ctx, "test sign-in failed", "event", "auth.test_sign_in_failed", "error", err.Error())
			found.Problem = new(oidcProblem(err, "The sign-in did not work."))
			break
		}
		found = s.findings(ctx, profile)
	}
	passed := found.Problem == nil
	report, err := json.Marshal(found)
	if err != nil {
		return nil, err
	}
	if err := s.identity.SaveSignInTest(ctx, session.UserID, identity.SignInTest{SettingsHash: with.Hash(), Passed: passed, Report: report}); err != nil {
		return nil, err
	}
	outcome := audit.Success
	if !passed {
		outcome = audit.Failure
	}
	s.record(ctx, audit.Event{Action: "identity.test_sign_in", TargetType: "sign_in_provider", TargetID: string(identity.OIDC), Outcome: outcome,
		Details: map[string]any{"issuer": with.Issuer, "login": deref(found.Login), "problem": deref(found.Problem), "refreshed": found.Refreshed, "signed_in_again": found.SignedInAgain}})
	location := signInSettings + "?tested=1"
	return FinishLogin302Response{Headers: FinishLogin302ResponseHeaders{Location: &location}}, nil
}

// findings is what a test shows of a sign-in that worked.
func (s *Server) findings(ctx context.Context, p identity.Profile) SignInFindings {
	const shown = 50 // the limit in api/openapi.yaml
	_, sub := identity.SplitOIDCSubject(p.Subject)
	found := SignInFindings{Subject: &sub, Login: &p.Login, Email: optional(p.Email), RefreshToken: p.RefreshToken != "",
		Groups: []string{}, GroupsTotal: len(p.Groups), GroupsCut: p.GroupsCut}
	if d := p.Directory; d != nil {
		found.Department, found.JobTitle, found.CostCentre = optional(d.Department), optional(d.JobTitle), optional(d.CostCentre)
	}
	for _, g := range p.Groups[:min(len(p.Groups), shown)] {
		found.Groups = append(found.Groups, g.ID)
	}
	if !p.AuthenticatedAt.IsZero() {
		found.AuthenticatedAt = &p.AuthenticatedAt
		found.SignedInAgain = time.Since(p.AuthenticatedAt) <= loginTTL*time.Second
	}
	if p.RefreshLasts > 0 {
		found.RefreshLastsSeconds = new(int64(p.RefreshLasts / time.Second))
	}
	if refresher, can := s.providers[identity.OIDC].(identity.Refresher); can && found.RefreshToken {
		got, err := refresher.Refresh(ctx, p.RefreshToken)
		switch {
		case errors.Is(err, identity.ErrRevoked):
			found.RefreshProblem = new("The provider refused the refresh token it had just given.")
		case err != nil:
			found.RefreshProblem = new(oidcProblem(err, "The refresh token did not work."))
		case got.Subject != "" && got.Subject != p.Subject:
			found.RefreshProblem = new("The refresh token brought back another person.")
		default:
			found.Refreshed = true
		}
	}
	return found
}

// valuesAfter gives the settings as they would be once changes are made. A value
// that is not valid is left out: Apply says what is wrong with it.
func valuesAfter(changes []settings.Change) map[string]json.RawMessage {
	changed := map[string]json.RawMessage{}
	for _, c := range changes {
		def, ok := registry.Lookup(c.Key)
		switch {
		case !ok || c.Ceiling:
		case c.Reset:
			changed[c.Key], _ = json.Marshal(def.Default) // a constant of the registry
		case def.Validate(c.Value) == nil:
			changed[c.Key] = c.Value
		}
	}
	return changed
}

// untested explains a change that would offer OpenID Connect sign-in before
// a test of it has passed with the settings it would have (extension spec §34.5).
func (s *Server) untested(ctx context.Context, changed map[string]json.RawMessage) (string, error) {
	raw, ok := changed["identity.login_providers"]
	if !ok {
		return "", nil
	}
	var now, next []identity.Provider
	if err := errors.Join(s.settings.Decode("identity.login_providers", &now), json.Unmarshal(raw, &next)); err != nil {
		return "", err
	}
	if !slices.Contains(next, identity.OIDC) || slices.Contains(now, identity.OIDC) {
		return "", nil
	}
	with, err := openid.Read(func(key string, into any) error {
		if raw, ok := changed[key]; ok {
			return json.Unmarshal(raw, into)
		}
		return s.settings.Decode(key, into)
	})
	if err != nil {
		return "", err
	}
	last, found, err := s.identity.LastSignInTest(ctx)
	if err != nil || found && last.Passed && last.SettingsHash == with.Hash() {
		return "", err
	}
	return "OpenID Connect sign-in has not passed a test with these settings. Save its settings, run Test sign-in, and then add it to the sign-in providers.", nil
}

// applySettings stores changes, and in the same transaction disables the
// accounts at the OpenID Connect provider before a new issuer (extension
// spec §34.6). left is how many there are, and confirmed that an admin means
// it: without that, nothing is done and moved is false.
func (s *Server) applySettings(ctx context.Context, by string, changes []settings.Change, confirmed bool) (left int64, moved bool, err error) {
	var issuer string
	if raw, ok := valuesAfter(changes)["identity.oidc_issuer"]; ok {
		if err := json.Unmarshal(raw, &issuer); err != nil {
			return 0, false, err
		}
	}
	if issuer != "" {
		if left, err = s.identity.OIDCAccountsElsewhere(ctx, issuer); err != nil {
			return 0, false, err
		}
	}
	if left == 0 {
		return 0, true, s.settings.Apply(ctx, by, changes)
	}
	if !confirmed {
		return left, false, nil
	}
	err = pgx.BeginFunc(ctx, store.Route(s.export.Pool), func(tx pgx.Tx) error {
		in := store.WithTx(ctx, tx)
		if err := s.settings.Apply(in, by, changes); err != nil {
			return err
		}
		left, err = s.identity.DisableOIDCAccountsElsewhere(in, issuer)
		return err
	})
	if err == nil && !store.InTx(ctx) {
		err = s.settings.Load(ctx)
	}
	if err == nil {
		s.record(ctx, audit.Event{Action: "identity.oidc_accounts_disable", TargetType: "sign_in_provider", TargetID: string(identity.OIDC), Outcome: audit.Success,
			Details: map[string]any{"issuer": issuer, "accounts": left}})
	}
	return left, true, err
}
