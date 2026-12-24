package igloos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// wanted is what an igloo should hold now: the catalogue secrets its
// settings choose and its owner is entitled to, the owner's personal secrets
// in scope, and ids naming them all, kept as delivered_secrets so the
// reconcile loop sees a change (a personal id carries its delivery and when
// it was last rotated, so a rotation is a change too).
type wanted struct {
	catalog  []secrets.Secret
	personal []secrets.PersonalSecret
	// The profiles' registries whose credentials go (creds) and those whose
	// Key Vault secret the owner is not entitled to (refused), spec §12.10.
	profiles       []packages.Profile
	registries     []packages.Registry
	creds, refused []packages.Registry
	ids            []string
}

func (s *Service) wantedSecrets(ctx context.Context, id, owner pgtype.UUID, settings []byte) (wanted, error) {
	w := wanted{ids: []string{}}
	var v struct {
		Chosen   []string `json:"secrets.secret_names"`
		Profiles []string `json:"packages.package_profiles"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return w, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	var entitled []string
	var personal bool
	if s.Entitlements != nil {
		ents, err := s.Entitlements.For(ctx, owner.String())
		if err != nil {
			return w, err
		}
		if f, ok := ents["secrets.secret_names"]; ok {
			if err := json.Unmarshal(f.Value, &entitled); err != nil {
				return w, fmt.Errorf("secrets.secret_names: %w", err)
			}
		}
		if f, ok := ents["secrets.personal"]; ok {
			_ = json.Unmarshal(f.Value, &personal) // anything but true grants nothing
		}
	}
	var err error
	if w.catalog, err = s.Secrets.Allowed(ctx, v.Chosen, entitled); err != nil {
		return w, err
	}
	for _, c := range w.catalog {
		w.ids = append(w.ids, c.ID)
	}
	if len(v.Profiles) > 0 {
		if err := s.wantedCreds(ctx, &w, v.Profiles, entitled); err != nil {
			return w, err
		}
	}
	if personal && s.Personal != nil {
		if w.personal, err = s.Personal.For(ctx, owner, id); err != nil {
			return w, err
		}
		for _, p := range w.personal {
			w.ids = append(w.ids, fmt.Sprintf("personal:%s:%s:%d", p.Name, p.Delivery, p.Rotated.UnixMicro()))
		}
	}
	return w, nil
}

// wantedCreds sorts the registries whose credentials the profiles need: a
// registry's Key Vault secret goes only when a catalogue entry holding it is
// one the owner is entitled to, so a profile cannot hand out a secret its
// user could not choose (spec §12.10).
func (s *Service) wantedCreds(ctx context.Context, w *wanted, ids, entitled []string) error {
	var err error
	if w.profiles, w.registries, err = s.packageSources(ctx, ids); err != nil {
		return err
	}
	needs := packages.CredentialNeeds(w.profiles, w.registries)
	if len(needs) == 0 {
		return nil
	}
	catalog, err := s.Secrets.Catalog.List(ctx)
	if err != nil {
		return err
	}
	for _, r := range needs {
		if mayUse(catalog, entitled, r) {
			w.creds = append(w.creds, r)
			w.ids = append(w.ids, "registry:"+r.ID+":"+r.SecretName)
		} else {
			w.refused = append(w.refused, r)
		}
	}
	return nil
}

// mayUse says whether a catalogue entry the owner is entitled to holds the
// registry's secret.
func mayUse(catalog []secrets.Secret, entitled []string, r packages.Registry) bool {
	return slices.ContainsFunc(catalog, func(c secrets.Secret) bool { return c.VaultName == r.SecretName && secrets.Matches(entitled, c.ID) })
}

// LockedProfiles names, by profile id, the registries whose credentials a
// profile needs but whose secret the owner may not use, so the dialog can
// show the profile unavailable and a request for it is refused (spec
// §12.10). A profile that does not exist is left out.
func (s *Service) LockedProfiles(ctx context.Context, ids, entitled []string) (map[string][]string, error) {
	locked := map[string][]string{}
	if s.Secrets == nil || len(ids) == 0 {
		return locked, nil
	}
	profiles, regs, err := s.packageSources(ctx, ids)
	if err != nil || len(profiles) == 0 {
		return locked, err
	}
	catalog, err := s.Secrets.Catalog.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		for _, r := range packages.CredentialNeeds([]packages.Profile{p}, regs) {
			if !mayUse(catalog, entitled, r) {
				locked[p.ID] = append(locked[p.ID], r.Name)
			}
		}
	}
	return locked, nil
}

// applySecrets fetches what the igloo should hold and hands it to the
// agent (spec §12.10). Every fetch is audited by name. A secret that cannot
// be read is left out and the others still go, so one missing secret does
// not stop an igloo. Values live only in this call: nothing keeps them after
// the agent has them.
// shortcut: Go strings cannot be wiped, so a value stays in freed memory
// until the collector reuses it; nothing references it after this call.
func (s *Service) applySecrets(ctx context.Context, id, owner pgtype.UUID, agent Agent, settings []byte) error {
	if s.Secrets == nil {
		return nil
	}
	none := func() error {
		if err := agent.ApplySecrets(ctx, agentapi.Secrets{Secrets: []agentapi.Secret{}}); err != nil {
			return fmt.Errorf("agent: %w", err)
		}
		return store.New(s.pool).SetDeliveredSecrets(ctx, store.SetDeliveredSecretsParams{ID: id, Ids: []string{}})
	}
	// Its owner is root in it, so a cut igloo gets none, not even for a moment.
	if ig, err := s.Get(ctx, id.String()); err != nil {
		return err
	} else if ig.NetworkCutAt.Valid {
		return none()
	}
	w, err := s.wantedSecrets(ctx, id, owner, settings)
	if err != nil {
		return err
	}
	out := agentapi.Secrets{Secrets: []agentapi.Secret{}}
	taken := map[string]bool{}
	note := func(e audit.Event, failed error) error {
		if failed != nil {
			e.Outcome, e.Details["reason"] = audit.Failure, failed.Error()
			slog.WarnContext(ctx, "a secret was not fetched", "event", "igloo.secret_fetch_failed", "igloo_id", id.String(), "secret", e.Details["secret"], "error", failed.Error())
		}
		return s.audit.Write(ctx, e)
	}
	for _, f := range s.Secrets.Read(ctx, w.catalog) {
		e := audit.Event{Action: "secret.fetch", TargetType: "igloo", TargetID: id.String(), Outcome: audit.Success,
			Details: map[string]any{"owner": owner.String(), "secret": f.Secret.ID, "keyvault_secret_name": f.Secret.VaultName, "env_var": f.Secret.EnvVar}}
		if f.Err == nil {
			out.Secrets = append(out.Secrets, agentapi.Secret{Name: f.Secret.EnvVar, Value: f.Value})
			taken[f.Secret.EnvVar] = true
		}
		if err := note(e, f.Err); err != nil {
			return err
		}
	}
	for _, p := range w.personal {
		e := audit.Event{Action: "personal_secret.inject", TargetType: "igloo", TargetID: id.String(), Outcome: audit.Success,
			Details: map[string]any{"owner": owner.String(), "secret": p.Name, "delivery": p.Delivery}}
		var failed error
		if taken[p.Name] {
			failed = fmt.Errorf("a catalogue secret is delivered as %s", p.Name)
		} else if value, err := s.Personal.Value(ctx, owner, p.ID); err != nil {
			failed = err
		} else {
			out.Secrets = append(out.Secrets, agentapi.Secret{Name: p.Name, Value: value, File: p.Delivery == "file", Personal: true})
			taken[p.Name] = true
		}
		if err := note(e, failed); err != nil {
			return err
		}
	}
	values := map[string]string{}
	fetchErr := map[string]error{}
	for _, r := range w.creds {
		f := s.Secrets.Read(ctx, []secrets.Secret{{VaultName: r.SecretName}})[0]
		if f.Err != nil {
			fetchErr[r.ID] = f.Err
		} else {
			values[r.ID] = f.Value
		}
	}
	creds, problems := packages.Credentials(w.profiles, w.registries, values)
	out.Creds = creds
	for _, r := range append(slices.Clone(w.creds), w.refused...) {
		e := audit.Event{Action: "secret.fetch", TargetType: "igloo", TargetID: id.String(), Outcome: audit.Success,
			Details: map[string]any{"owner": owner.String(), "registry": r.ID, "keyvault_secret_name": r.SecretName}}
		failed := cmp.Or(fetchErr[r.ID], problems[r.ID])
		if slices.Contains(w.refused, r) {
			failed = fmt.Errorf("no catalogue secret the owner is entitled to holds %s", r.SecretName)
		}
		if err := note(e, failed); err != nil {
			return err
		}
	}
	if err := agent.ApplySecrets(ctx, out); err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	// A quarantine marks the cut before it wipes the secrets, so what these
	// brought back is taken away again. The reconciler sends them once the
	// network is restored.
	ig, err := s.Get(ctx, id.String())
	if err != nil || ig.NetworkCutAt.Valid {
		return errors.Join(err, none())
	}
	return store.New(s.pool).SetDeliveredSecrets(ctx, store.SetDeliveredSecretsParams{ID: id, Ids: w.ids})
}

// RefreshSecrets fetches a running igloo's secrets again and hands them to
// its agent, so a value rotated in the vault takes effect without a restart
// (the "Refresh secrets" of spec §12.10). by says who asked.
func (s *Service) RefreshSecrets(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if ig.Status != "running" {
		return Igloo{}, &Busy{Status: ig.Status}
	}
	if ig.NetworkCutAt.Valid {
		return Igloo{}, &Refusal{"network_cut", "IT has cut this igloo off from the network, so it gets no secrets."}
	}
	if s.Secrets == nil {
		return ig, nil
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return Igloo{}, err
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.refresh_secrets", "igloo", ig.ID.String(), audit.Success
	by.Details = map[string]any{"owner": ig.OwnerID.String()}
	if err := s.applySecrets(ctx, ig.ID, ig.OwnerID, agent, ig.SettingsJson); err != nil {
		by.Outcome, by.Details["reason"] = audit.Failure, err.Error()
		if auditErr := s.audit.Write(ctx, by); auditErr != nil {
			return Igloo{}, auditErr
		}
		return Igloo{}, err
	}
	return ig, s.audit.Write(ctx, by)
}
