package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// trustsRepos says which repositories' settings files count for a person
// (spec §11.1): their policy allows it, and an administrator listed the
// repository.
func (s *Server) trustsRepos(ents map[string]entitlements.Field) (func(source.Repo) bool, error) {
	var patterns []string
	if entitled[string](ents, "source.repo_config") == "trusted_only" {
		if err := s.settings.Decode("source.trusted_repo_patterns", &patterns); err != nil {
			return nil, err
		}
	}
	return func(r source.Repo) bool { return source.Matches(patterns, r) }, nil
}

// commitID is what git may read as a commit, whole or shortened.
var commitID = regexp.MustCompile(`^[0-9a-fA-F]{4,40}$`)

// ownRef says whether ref can only be a branch or a tag, which only people
// with write access to the repository make. A commit or a pull request may be
// from a fork, and GitHub finds those through the repository too.
func ownRef(ref string) bool {
	name := strings.TrimPrefix(ref, "refs/")
	return !commitID.MatchString(ref) && !strings.HasPrefix(name, "pull/") && !strings.ContainsAny(ref, "~^:") && !strings.Contains(ref, "@{") &&
		(name == ref || strings.HasPrefix(name, "heads/") || strings.HasPrefix(name, "tags/"))
}

// lookAtRepo reads a repository's settings file as the person. The file is
// empty when there is none, and read holds nothing when the repository is
// not trusted: what such a file says never leaves here.
func (s *Server) lookAtRepo(ctx context.Context, user string, ents map[string]entitlements.Field, provider, name, ref string) (v igloos.RepoSetup, read repoconfig.Read, trusted bool, err error) {
	if s.source == nil {
		return v, read, false, source.ErrNoRepo
	}
	trusts, err := s.trustsRepos(ents)
	if err != nil {
		return v, read, false, err
	}
	repo, file, data, err := s.source.FirstFile(ctx, user, provider, name, ref, repoconfig.Files)
	if err != nil && !errors.Is(err, source.ErrNoFile) {
		return v, read, false, err
	}
	v = igloos.RepoSetup{Provider: provider, Repo: repo.FullName, Ref: ref, Dir: agentapi.DirFor(repo.Name), File: file}
	if trusted = trusts(repo) && ownRef(ref); trusted && file != "" {
		read = repoconfig.Parse(file, data)
		v.SHA256, v.Config = repoconfig.Digest(data), read.Config
	}
	return v, read, trusted, nil
}

// GetRepoConfig says what a repository's own file asks for, checked against
// what the person may have (spec §11.1).
func (s *Server) GetRepoConfig(ctx context.Context, request GetRepoConfigRequestObject) (GetRepoConfigResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	v, read, trusted, err := s.lookAtRepo(ctx, session.UserID, ents, string(request.Provider), request.Params.Repo, deref(request.Params.Ref))
	switch {
	case errors.Is(err, source.ErrNoRepo):
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such repository among the ones you may clone."}}, nil
	case err != nil:
		slog.WarnContext(ctx, "a repository's settings file could not be read", "event", "source.repo_config_failed", "provider", request.Provider, "error", err.Error())
		return repoUnread, nil
	}
	c := read.Config
	out := GetRepoConfig200JSONResponse{Found: v.File != "", Trusted: trusted, File: optional(v.File), Errors: problemsOut(read.Errors), Warnings: problemsOut(read.Warnings),
		Ignored: append([]string{}, read.Ignored...), Settings: map[string]any{}, Runtimes: map[string]string{}, Data: []IglooDataChoice{}, Refused: []RepoConfigRefused{},
		Env: map[string]string{}, Steps: []RepoSetupStep{}, Sites: repoSites(c.Sites), Jobs: repoJobs(c.Jobs), Extensions: []string{}}
	if v.SHA256 == "" || len(read.Errors) > 0 {
		return out, nil
	}
	out.Sha256 = &v.SHA256
	maps.Copy(out.Env, c.Env)
	for _, st := range c.Setup {
		out.Steps = append(out.Steps, RepoSetupStep{Name: st.Name, Run: st.Run, TimeoutMinutes: st.TimeoutMinutes})
	}
	ask := repoAsk{s: s, user: session.UserID, ents: ents, out: (*RepoConfig)(&out)}
	return out, ask.all(ctx, c)
}

// repoAsk sorts what a repository asks for into what the person may have
// and what they may not.
type repoAsk struct {
	s    *Server
	user string
	ents map[string]entitlements.Field
	out  *RepoConfig
}

func (a repoAsk) refuse(field, value, message string) {
	a.out.Refused = append(a.out.Refused, RepoConfigRefused{Field: field, Value: value, Message: message})
}

const beyond = "This is beyond what you may choose."

func (a repoAsk) all(ctx context.Context, c repoconfig.Config) error {
	if err := a.template(ctx, c.Template); err != nil {
		return err
	}
	ents, _, err := a.s.forTemplate(ctx, a.ents, deref(a.out.TemplateId)) // the sizes it asks for are of that template's kind
	if err != nil {
		return err
	}
	a.ents = ents
	for _, v := range []struct {
		key  string
		n    int
		unit string
	}{{"igloos.cores", c.Size.Cores, "CPU cores"}, {"igloos.memory_mb", c.Size.MemoryMB, "MB of memory"}, {"igloos.disk_gb", c.Size.DiskGB, "GB of disk"}} {
		if v.n == 0 {
			continue
		}
		why, err := a.may(v.key, v.n)
		if err != nil {
			return err
		}
		if why != "" {
			a.refuse(v.key, strconv.Itoa(v.n)+" "+v.unit, why)
			continue
		}
		a.out.Settings[v.key] = v.n
	}
	unusable, err := a.unusable(ctx, c)
	if err != nil {
		return err
	}
	for key, ids := range map[string][]string{"network.egress_sets": c.EgressSets, "packages.package_profiles": c.Profiles, "ai.ai_providers": c.Providers, "secrets.secret_names": c.Secrets} {
		for _, id := range ids {
			why, err := a.may(key, []string{id})
			if err != nil {
				return err
			}
			if why = cmp.Or(why, unusable[key][id]); why != "" {
				a.refuse(key, id, why)
				continue
			}
			have, _ := a.out.Settings[key].([]string)
			a.out.Settings[key] = append(have, id)
		}
	}
	if err := a.runtimes(ctx, c.Runtimes); err != nil {
		return err
	}
	if err := a.data(ctx, c.Data); err != nil {
		return err
	}
	if err := a.extensions(ctx, c); err != nil {
		return err
	}
	slices.SortStableFunc(a.out.Refused, func(x, y RepoConfigRefused) int { return cmp.Compare(x.Field, y.Field) })
	return nil
}

// may says why the person may not have v for an igloo setting; empty when
// they may.
func (a repoAsk) may(key string, v any) (string, error) {
	def, _ := registry.Lookup(key)
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	_, wrong, err := entitlements.ValidateSettings([]registry.Definition{def}, a.ents, map[string]json.RawMessage{key: raw})
	if err != nil || len(wrong) == 0 {
		return "", err
	}
	return wrong[0].Message, nil
}

// unusable are the asked-for ids a policy may grant but nobody can pick now:
// a package profile without its registry's credentials, an AI provider turned
// off, a secret that is not in the catalogue. By setting and id, with why.
func (a repoAsk) unusable(ctx context.Context, c repoconfig.Config) (map[string]map[string]string, error) {
	out := map[string]map[string]string{"packages.package_profiles": {}, "ai.ai_providers": {}, "secrets.secret_names": {}}
	if len(c.Profiles) > 0 && a.s.igloos != nil {
		locked, err := a.s.igloos.LockedProfiles(ctx, c.Profiles, entitled[[]string](a.ents, "secrets.secret_names"))
		if err != nil {
			return nil, err
		}
		for id, names := range locked {
			out["packages.package_profiles"][id] = lockedReason(names)
		}
	}
	if len(c.Providers) > 0 {
		usable, _, err := a.s.aiChoosable(ctx, a.user, a.ents)
		if err != nil {
			return nil, err
		}
		for _, id := range c.Providers {
			if !slices.ContainsFunc(usable, func(p aiproviders.Provider) bool { return p.ID == id }) {
				out["ai.ai_providers"][id] = beyond
			}
		}
	}
	if len(c.Secrets) > 0 && a.s.secretsCatalog != nil {
		all, err := a.s.secretsCatalog.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range c.Secrets {
			if !slices.ContainsFunc(all, func(x secrets.Secret) bool { return x.ID == id }) {
				out["secrets.secret_names"][id] = beyond
			}
		}
	}
	return out, nil
}

// template finds the template a file names: by its id, or as the first of
// that flavour the person may use.
func (a repoAsk) template(ctx context.Context, want string) error {
	if want == "" || a.s.igloos == nil {
		return nil
	}
	mine, err := a.s.igloos.TemplatesFor(ctx, a.user, entitled[[]string](a.ents, "igloos.allowed_templates"))
	if err != nil {
		return err
	}
	mine = slices.DeleteFunc(mine, func(t igloos.LatestTemplate) bool { return t.Status == "blocked" || !mayHave(a.ents, t.Kind) })
	i := slices.IndexFunc(mine, func(t igloos.LatestTemplate) bool { return t.ID == want })
	if i < 0 { // a flavour is an official template's
		i = slices.IndexFunc(mine, func(t igloos.LatestTemplate) bool { return t.Flavour == want && t.Scope != "team" })
	}
	if i < 0 {
		a.refuse("igloos.allowed_templates", want, "You may not use this template.")
		return nil
	}
	a.out.TemplateId = &mine[i].ID
	return nil
}

// runtimes takes, for each language, the version a file names or the newest
// under it: 3.12 is 3.12.8 where that is what Iglu installs.
func (a repoAsk) runtimes(ctx context.Context, want map[string]string) error {
	if len(want) == 0 {
		return nil
	}
	offers, err := a.s.runtimeOffers(ctx, a.ents["runtimes.allowed"].Value, a.ents)
	if err != nil {
		return err
	}
	for lang, version := range want {
		found := false
		for _, o := range offers {
			if o.Lang != lang {
				continue
			}
			for _, v := range o.Versions { // the newest first
				if found = v.Version == version || strings.HasPrefix(v.Version, version+"."); found {
					a.out.Runtimes[lang] = v.Version
					break
				}
			}
		}
		if !found {
			a.refuse("runtimes.allowed", lang+" "+version, "You may not use this version.")
		}
	}
	return nil
}

func (a repoAsk) data(ctx context.Context, want []repoconfig.Data) error {
	if len(want) == 0 || a.s.dataCheck == nil {
		return nil
	}
	use, err := a.s.dataUseOf(ctx, a.user, "", deref(a.out.TemplateId), nil)
	if err != nil {
		return err
	}
	for _, d := range want {
		_, _, no, err := a.s.choose(ctx, use, d.Source, d.Mode)
		switch {
		case err != nil:
			return err
		case no == nil:
			a.out.Data = append(a.out.Data, IglooDataChoice{Source: d.Source, Mode: IglooDataChoiceMode(d.Mode)})
		default:
			a.refuse("data", d.Source+" ("+d.Mode+")", dataChoiceRefused(no).body.Message)
		}
	}
	return nil
}

func (a repoAsk) extensions(ctx context.Context, c repoconfig.Config) error {
	if len(c.Extensions) == 0 || a.s.igloos == nil {
		return nil
	}
	mode := entitled[string](a.ents, "features.extensions")
	ai := entitled[[]string](a.ents, "ai.ai_providers")
	may, err := a.s.igloos.MayInstall(ctx, mode, entitled[[]string](a.ents, "features.extension_allowlist"), c.Providers, ai)
	if err != nil {
		return err
	}
	field := "features.extensions"
	if mode == "allowlist" {
		field = "features.extension_allowlist"
	}
	for _, id := range c.Extensions {
		if may(id) {
			a.out.Extensions = append(a.out.Extensions, id)
		} else {
			a.refuse(field, id, "Your policy does not allow this extension.")
		}
	}
	return nil
}

func problemsOut(list []repoconfig.Problem) []RepoConfigProblem {
	out := make([]RepoConfigProblem, len(list))
	for i, p := range list {
		out[i] = RepoConfigProblem{Path: p.Path, Message: p.Message}
		if p.Line > 0 {
			out[i].Line = &p.Line
		}
	}
	return out
}

func repoSites(list []repoconfig.Site) []RepoSite {
	out := make([]RepoSite, len(list))
	for i, v := range list {
		out[i] = RepoSite{Label: v.Label, Port: v.Port}
		if len(v.Start) > 0 {
			out[i].Start = &v.Start
		}
	}
	return out
}

func repoJobs(list []repoconfig.Job) []RepoJob {
	out := make([]RepoJob, len(list))
	for i, v := range list {
		out[i] = RepoJob{Name: v.Name, Run: v.Run}
	}
	return out
}

// repoSetupFor is what the repository a new igloo clones first declares, for
// the file with the digest the person agreed to in the dialog.
func (s *Server) repoSetupFor(ctx context.Context, n igloos.NewIgloo, sha string) (*igloos.RepoSetup, *refused, error) {
	if len(n.Repos) == 0 {
		return nil, &refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Send the repository whose settings file the igloo follows."}}, nil
	}
	first := n.Repos[0]
	v, no, err := s.trustedSetup(ctx, n.Owner, first.Provider, first.Repo, cmp.Or(first.Ref, first.Branch))
	if no == nil && err == nil && v.SHA256 != sha {
		no = &refused{status: http.StatusConflict, body: Error{Error: "repo_config_changed", Message: "The repository's settings file changed since you opened this. Check what it asks for now, then create the igloo again."}}
	}
	return &v, no, err
}

// trustedSetup is a repository's settings file as it is now, for one that
// may still shape the owner's igloos and has no mistakes.
func (s *Server) trustedSetup(ctx context.Context, owner, provider, repo, ref string) (igloos.RepoSetup, *refused, error) {
	conflict := func(code, message string) *refused {
		return &refused{status: http.StatusConflict, body: Error{Error: code, Message: message}}
	}
	ents, err := s.entitlements.For(ctx, owner)
	if err != nil {
		return igloos.RepoSetup{}, nil, err
	}
	v, read, trusted, err := s.lookAtRepo(ctx, owner, ents, provider, repo, ref)
	switch {
	case errors.Is(err, source.ErrNoRepo):
		return v, conflict("repo_config_missing", "You may no longer clone "+repo+"."), nil
	case err != nil:
		slog.WarnContext(ctx, "a repository's settings file could not be read", "event", "source.repo_config_failed", "provider", provider, "error", err.Error())
		return v, &repoUnread, nil
	case !trusted:
		return v, conflict("repo_config_untrusted", "Iglu does not use the settings file of "+repo+" for you."), nil
	case v.File == "":
		return v, conflict("repo_config_missing", repo+" no longer has a settings file."), nil
	case len(read.Errors) > 0:
		return v, conflict("repo_config_invalid", fmt.Sprintf("%s has a mistake: %s", v.File, read.Errors[0].Message)), nil
	}
	return v, nil, nil
}

// setupIgloo is the igloo the request names, for one the person may see, or
// for its owner alone, with its repository's setup.
func (s *Server) setupIgloo(ctx context.Context, id string, ownerOnly bool) (igloos.Igloo, *igloos.Setup, *refused, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return igloos.Igloo{}, nil, &notSignedIn, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, id, "igloos.control")
	if err != nil {
		return ig, nil, nil, err
	}
	if !see || ownerOnly && ig.OwnerID.String() != session.UserID {
		return ig, nil, &noIgloo, nil
	}
	v, err := s.igloos.SetupOf(ctx, ig.ID)
	if err == nil && v == nil {
		return ig, nil, &noSetup, nil
	}
	return ig, v, nil, err
}

var (
	noSetup    = refused{status: http.StatusNotFound, body: Error{Error: "no_setup", Message: "This igloo was not set up from its repository."}}
	repoUnread = refused{status: http.StatusBadGateway, body: Error{Error: "provider_unavailable", Message: "The repository's settings file could not be read just now. Try again in a minute."}}
)

// GetIglooSetup is how far the setup from an igloo's repository is.
func (s *Server) GetIglooSetup(ctx context.Context, request GetIglooSetupRequestObject) (GetIglooSetupResponseObject, error) {
	ig, v, no, err := s.setupIgloo(ctx, request.Id.String(), false)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	session, _ := currentSession(ctx)
	return GetIglooSetup200JSONResponse(setupOut(*v, ig.OwnerID.String() == session.UserID)), nil
}

func setupOut(v igloos.Setup, owner bool) IglooSetup {
	out := IglooSetup{Provider: SourceProvider(v.Provider), Repo: v.Repo, Ref: optional(v.Ref), File: v.File, Dir: v.Dir, State: IglooSetupState(v.State),
		Steps: make([]IglooSetupStep, len(v.Config.Setup)), Sites: repoSites(v.Config.Sites), Jobs: repoJobs(v.Config.Jobs)}
	for i, st := range v.Config.Setup {
		o := IglooSetupStep{Name: st.Name, Run: st.Run, TimeoutMinutes: st.TimeoutMinutes, State: "waiting"}
		log := false
		switch {
		case i < len(v.Results):
			r := v.Results[i]
			o.State, o.ExitCode, o.Reason, o.StartedAt, o.EndedAt = IglooSetupStepState(r.Result), r.ExitCode, optional(r.Reason), &r.StartedAt, &r.EndedAt
			log = r.Run != "" && time.Since(r.EndedAt) < igloos.SetupOutputDays*24*time.Hour
		case i == v.Step && v.State == "running" && v.Run != "":
			o.State, o.StartedAt, log = "running", &v.StartedAt, true
		}
		if owner && log {
			o.HasLog = &log
		}
		out.Steps[i] = o
	}
	return out
}

// RetryIglooSetup runs an igloo's setup again, from the file as it is now.
func (s *Server) RetryIglooSetup(ctx context.Context, request RetryIglooSetupRequestObject) (RetryIglooSetupResponseObject, error) {
	ig, was, no, err := s.setupIgloo(ctx, request.Id.String(), true)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	v, no, err := s.trustedSetup(ctx, ig.OwnerID.String(), was.Provider, was.Repo, was.Ref)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	session, _ := currentSession(ctx)
	err = s.igloos.RetrySetup(ctx, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}, ig.ID, v)
	if why, ok := errors.AsType[*igloos.Refusal](err); ok {
		return refused{status: http.StatusConflict, body: Error{Error: why.Code, Message: why.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	now, err := s.igloos.SetupOf(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	return RetryIglooSetup202JSONResponse(setupOut(*now, true)), nil
}

// GetIglooSetupLog is what a setup step printed, for the igloo's owner.
func (s *Server) GetIglooSetupLog(ctx context.Context, request GetIglooSetupLogRequestObject) (GetIglooSetupLogResponseObject, error) {
	ig, _, no, err := s.setupIgloo(ctx, request.Id.String(), true)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	out, err := s.igloos.SetupOutput(ctx, ig, request.Step)
	return jobLog{log: []byte(out)}, err
}

// StreamIglooSetupLog follows the setup step that runs, for the owner.
func (s *Server) StreamIglooSetupLog(ctx context.Context, request StreamIglooSetupLogRequestObject) (StreamIglooSetupLogResponseObject, error) {
	ig, v, no, err := s.setupIgloo(ctx, request.Id.String(), true)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	if ig.Status != "running" || v.Run == "" || v.Step != request.Step {
		return refused{status: http.StatusConflict, body: Error{Error: "not_running", Message: "This step does not run now."}}, nil
	}
	s.streamUnit(ctx, ig, agentapi.JobUnit(v.Run), time.Time{})
	return nil, nil
}

// addSetups fills in how far each igloo's repository setup is.
func (s *Server) addSetups(ctx context.Context, igs []Igloo) error {
	ids := make([]pgtype.UUID, len(igs))
	for i := range igs {
		ids[i] = pgtype.UUID{Bytes: igs[i].Id, Valid: true}
	}
	setups, err := s.igloos.SetupsOf(ctx, ids)
	for i := range igs {
		v, ok := setups[ids[i]]
		if !ok {
			continue
		}
		p := IglooSetupProgress{State: IglooSetupProgressState(v.State), Step: v.Step, Steps: len(v.Config.Setup)}
		if v.Step < p.Steps {
			p.Step, p.Name = v.Step+1, &v.Config.Setup[v.Step].Name
		}
		igs[i].Setup = &p
	}
	return err
}

func (r refused) VisitGetRepoConfigResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitGetIglooSetupResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitRetryIglooSetupResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitGetIglooSetupLogResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitStreamIglooSetupLogResponse(w http.ResponseWriter) error { return r.write(w) }
func (l jobLog) VisitGetIglooSetupLogResponse(w http.ResponseWriter) error {
	return l.VisitGetJobRunLogResponse(w)
}
