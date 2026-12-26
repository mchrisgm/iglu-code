package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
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
		if found, err = s.findings(ctx, profile); err != nil {
			return nil, err
		}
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
func (s *Server) findings(ctx context.Context, p identity.Profile) (SignInFindings, error) {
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
	if s.scim == nil {
		return found, nil
	}
	if on, err := s.scim.Enabled(); err != nil || !on {
		return found, err
	}
	record, err := s.scim.RecordOf(ctx, p)
	if err != nil {
		return found, err
	}
	found.Record = &DirectoryRecord{Found: record != nil, Groups: []string{}}
	if record != nil {
		found.Record.UserName, found.Record.Active, found.Record.GroupsTotal = &record.UserName, &record.Active, len(record.Groups)
		for _, g := range record.Groups[:min(len(record.Groups), shown)] {
			found.Record.Groups = append(found.Record.Groups, g.Name)
		}
	}
	return found, nil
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

// decodeAfter reads a setting as it would be once those in changed are in force.
func (s *Server) decodeAfter(changed map[string]json.RawMessage) func(key string, into any) error {
	return func(key string, into any) error {
		if raw, ok := changed[key]; ok {
			return json.Unmarshal(raw, into)
		}
		return s.settings.Decode(key, into)
	}
}

// badProviders explains a change after which the lists of providers would not
// fit each other (extension spec §35.1, §35.2), or OpenID Connect would be
// offered before a test of it has passed with the settings it would have (§34.5).
func (s *Server) badProviders(ctx context.Context, changed map[string]json.RawMessage) (string, error) {
	if !slices.ContainsFunc([]string{"identity.login_providers", "identity.link_only_providers", "identity.company_provider"}, func(key string) bool { return changed[key] != nil }) {
		return "", nil
	}
	after := s.decodeAfter(changed)
	var now, nowOnly, next, only []identity.Provider
	company, err := s.identity.Company(ctx)
	if raw := changed["identity.company_provider"]; err == nil && raw != nil {
		err = json.Unmarshal(raw, &company)
	}
	if err := errors.Join(err, s.settings.Decode("identity.login_providers", &now), s.settings.Decode("identity.link_only_providers", &nowOnly),
		after("identity.login_providers", &next), after("identity.link_only_providers", &only)); err != nil {
		return "", err
	}
	if was, err := s.identity.Company(ctx); err != nil {
		return "", err
	} else if atHome := was == identity.Home; atHome != (company == identity.Home) || !atHome && slices.Contains(append(slices.Clone(next), only...), identity.Home) {
		return "Whether Iglu is for one person at home is chosen in the first start only. It cannot be changed here.", nil
	}
	if !slices.Contains(next, company) {
		// Roles count only in a session of the company sign-in (D-040).
		name := s.providerName(company)
		return "Roles count only when you sign in with " + name + ", so without it nobody could administer Iglu. Keep " + name + " in the list.", nil
	}
	for _, id := range only {
		if slices.Contains(next, id) {
			return s.providerName(id) + " cannot be a sign-in provider and a provider to link only. Take it out of one of the two lists.", nil
		}
	}
	if !slices.Contains(append(next, only...), identity.OIDC) || slices.Contains(append(now, nowOnly...), identity.OIDC) {
		return "", nil
	}
	with, err := openid.Read(after)
	if err != nil {
		return "", err
	}
	last, found, err := s.identity.LastSignInTest(ctx)
	if err != nil || found && last.Passed && last.SettingsHash == with.Hash() {
		return "", err
	}
	return "OpenID Connect sign-in has not passed a test with these settings. Save its settings, run Test sign-in, and then add it to the providers.", nil
}

// confirmed is what the sender of new settings says they mean.
type confirmed struct {
	otherProvider bool // the new issuer is another provider
	leftOut       bool // people may lose their only way in
	signedOut     bool // everybody else signs in again
}

// otherProvider asks whether a new issuer is another provider, and says what
// goes if it is.
func otherProvider(accounts, records int64, directory bool) string {
	var has, goes []string
	if accounts > 0 {
		has = append(has, fmt.Sprintf("%d %s an account at the OpenID Connect provider set now.", accounts, plural(int(accounts), "person has", "people have")))
		goes = append(goes, "those accounts are then disabled, and each person links their account or is invited again")
	}
	if directory {
		has = append(has, fmt.Sprintf("Its SCIM directory has %d %s.", records, plural(int(records), "person or group", "people and groups")))
		goes = append(goes, "the SCIM directory is emptied and its tokens end")
	}
	return strings.Join(has, " ") + " If the new issuer is another provider, confirm it: " + strings.Join(goes, "; ") + "."
}

// applySettings stores changes, and in the same transaction does what follows
// for people. The accounts at the OpenID Connect provider before a new issuer
// are disabled and its SCIM directory goes (extension spec §34.6), another client
// ID has everybody sign in again (§34.3), groups follow a new source of them (§36.5), whoever cannot sign in with the
// providers left on the sign-in page is suspended, and another company sign-in
// ends every admin session (§35.4). Unless sure says so already, it changes
// nothing and returns what the sender has to confirm.
func (s *Server) applySettings(ctx context.Context, by string, changes []settings.Change, sure confirmed) (*refused, error) {
	changed := valuesAfter(changes)
	var issuer string
	var accounts, records int64
	var directory bool // another provider's
	if raw, ok := changed["identity.oidc_issuer"]; ok {
		err := json.Unmarshal(raw, &issuer)
		if err == nil && issuer != "" {
			accounts, err = s.identity.OIDCAccountsElsewhere(ctx, issuer)
			if err == nil && s.scim != nil {
				directory, records, err = s.scim.Elsewhere(ctx, issuer)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	if (accounts > 0 || directory) && !sure.otherProvider {
		return &refused{status: http.StatusConflict, body: Error{Error: "other_provider", Message: otherProvider(accounts, records, directory)},
			details: map[string]any{"accounts": accounts, "records": records}}, nil
	}
	var out, names []string
	if raw, ok := changed["identity.login_providers"]; ok {
		var providers []identity.Provider
		err := json.Unmarshal(raw, &providers)
		if err == nil {
			out, names, err = s.identity.PeopleLeftOut(ctx, providers)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(out) > 0 && !sure.leftOut {
		const shown = 500
		return &refused{status: http.StatusConflict, body: Error{Error: "only_way_in", Message: fmt.Sprintf("%d %s sign in only with a provider that this takes off the sign-in page. "+
			"If you go on, they are suspended and signed out until they can sign in again.", len(out), plural(len(out), "person can", "people can"))},
			details: map[string]any{"people": len(out), "names": names[:min(len(names), shown)]}}, nil
	}
	var clientNow, client, groupsNow, groups string
	after := s.decodeAfter(changed)
	if err := errors.Join(s.settings.Decode("identity.oidc_client_id", &clientNow), after("identity.oidc_client_id", &client),
		s.settings.Decode(sourceKey, &groupsNow), after(sourceKey, &groups)); err != nil {
		return nil, err
	}
	var tokens int64 // made for the client ID before
	if client != clientNow && client != "" && accounts == 0 {
		var err error
		if tokens, err = s.identity.OIDCTokens(ctx); err != nil {
			return nil, err
		}
	}
	if tokens > 0 && !sure.signedOut {
		return &refused{status: http.StatusConflict, body: Error{Error: "signs_out", Message: fmt.Sprintf("%d %s signed in with the client ID set now, and what Iglu checks them with every 15 minutes works with that one only. "+
			"If you go on, they are signed out, of the iglu command too, and only you stay signed in. Whoever has not signed in again within a day, you too, is suspended until they do.", tokens, plural(int(tokens), "person has", "people have"))},
			details: map[string]any{"accounts": tokens}}, nil
	}
	regroup := groups != groupsNow && s.scim != nil
	company, err := s.identity.Company(ctx)
	if err != nil {
		return nil, err
	}
	next := company
	if raw, ok := changed[companyKey]; ok {
		if err := json.Unmarshal(raw, &next); err != nil {
			return nil, err
		}
	}
	apply := func(ctx context.Context) error { return s.settings.Apply(ctx, by, changes) }
	if accounts == 0 && !directory && len(out) == 0 && next == company && tokens == 0 && !regroup {
		return nil, apply(ctx)
	}
	var switched roles.CompanySwitch
	err = pgx.BeginFunc(ctx, store.Route(s.export.Pool), func(tx pgx.Tx) (err error) {
		in := store.WithTx(ctx, tx)
		if directory || regroup {
			if err = s.scim.Lock(in); err != nil {
				return err
			}
		}
		if next != company {
			switched, err = s.roles.SwitchCompany(in, false, apply)
		} else {
			err = apply(in)
		}
		if err == nil && tokens > 0 {
			err = s.identity.AnotherOIDCClient(in, by)
		}
		if err == nil && regroup {
			err = s.scim.Regroup(in, groups)
		}
		if err == nil && accounts > 0 {
			accounts, err = s.identity.DisableOIDCAccountsElsewhere(in, issuer)
		}
		if err == nil && directory {
			err = s.scim.Forget(in)
		}
		if err == nil && len(out) > 0 {
			err = s.identity.SuspendLeftOut(in, out)
		}
		return err
	})
	if err == nil && !store.InTx(ctx) {
		err = s.settings.Load(ctx)
	}
	if err != nil {
		return nil, err
	}
	if next != company {
		s.record(ctx, audit.Event{Action: "identity.company_change", TargetType: "sign_in_provider", TargetID: string(next), Outcome: audit.Success,
			Details: map[string]any{"from": string(company), "sessions_ended": switched.SessionsEnded, "assignments_stopped": len(switched.Stops), "people_lost_roles": len(switched.Loses)}})
		me, _ := currentSession(ctx)
		s.tell(ctx, switched.Tell, notify.Notice{
			Kind:  notify.CompanySignInChanged,
			Title: s.providerName(next) + " is now the company sign-in",
			Body:  me.DisplayName + " changed it. Every admin was signed out: roles count only when you sign in with " + s.providerName(next) + ".",
			Link:  "/admin/audit?action=identity.company_change",
		})
	}
	if accounts > 0 {
		s.record(ctx, audit.Event{Action: "identity.oidc_accounts_disable", TargetType: "sign_in_provider", TargetID: string(identity.OIDC), Outcome: audit.Success,
			Details: map[string]any{"issuer": issuer, "accounts": accounts}})
	}
	if tokens > 0 {
		s.record(ctx, audit.Event{Action: "identity.oidc_client_change", TargetType: "sign_in_provider", TargetID: string(identity.OIDC), Outcome: audit.Success,
			Details: map[string]any{"accounts": tokens}})
	}
	if directory {
		s.record(ctx, audit.Event{Action: "scim.directory.delete", TargetType: "sign_in_provider", TargetID: string(identity.OIDC), Outcome: audit.Success,
			Details: map[string]any{"issuer": issuer, "records": records}})
	}
	for _, id := range out {
		s.record(ctx, audit.Event{Action: "user.suspend", TargetType: "user", TargetID: id, Outcome: audit.Success,
			Details: map[string]any{"reason": "no sign-in provider left"}})
	}
	return nil, nil
}
