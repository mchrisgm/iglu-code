package api

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// ListSettings serves the global values, one category's or all (spec §5.7).
func (s *Server) ListSettings(ctx context.Context, request ListSettingsRequestObject) (ListSettingsResponseObject, error) {
	category := deref(request.Params.Category)
	if _, known := registry.CategoryByID(category); category != "" && !known {
		r := refusals["invalid"]
		r.body.Message = "There is no such category of settings."
		return r, nil
	}
	values, err := s.settings.Values(ctx, category)
	if err != nil {
		return nil, err
	}
	out := ListSettings200JSONResponse{Settings: []SettingValue{}} // never null in JSON
	for _, v := range values {
		def, _ := registry.Lookup(v.Key)
		out.Settings = append(out.Settings, settingValue(def, v))
	}
	return out, nil
}

// ChangeSettings stores new global values, all or none (spec §5.7), or sends
// them for a second person's approval (§13.1).
func (s *Server) ChangeSettings(ctx context.Context, request ChangeSettingsRequestObject) (ChangeSettingsResponseObject, error) {
	me, _ := currentSession(ctx)
	if request.Body == nil || len(request.Body.Changes) > 100 { // the limit in api/openapi.yaml
		r := refusals["invalid"]
		r.body.Message = "Send between 1 and 100 changes."
		return r, nil
	}
	changes := make([]settings.Change, 0, len(request.Body.Changes))
	for _, c := range request.Body.Changes {
		change := settings.Change{Key: c.Key, Reset: deref(c.Reset), Ceiling: deref(c.Ceiling)}
		if c.Value != nil {
			raw, err := json.Marshal(c.Value)
			if err != nil {
				return nil, err
			}
			change.Value = raw
		}
		changes = append(changes, change)
	}
	if why, err := s.locksOut(ctx, me, changes); err != nil {
		return nil, err
	} else if why != "" {
		r := refusals["conflict"]
		r.body.Message = why
		return r, nil
	}
	before, err := s.settings.Values(ctx, "")
	if err != nil {
		return nil, err
	}
	confirm, err := s.applySettings(ctx, me.UserID, changes, confirmed{otherProvider: deref(request.Body.DisableOidcAccounts), leftOut: deref(request.Body.SuspendLeftOut), signedOut: deref(request.Body.SignOutEveryone)})
	if invalid, ok := errors.AsType[*settings.Invalid](err); ok {
		r := refusals["invalid"]
		r.body.Message = "Some of these changes cannot be made. Nothing was changed."
		details := make(map[string]any, len(invalid.Problems))
		for key, problem := range invalid.Problems {
			details[key] = problem
		}
		r.details = details
		return r, nil
	}
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if confirm != nil {
		return *confirm, nil
	}
	values, err := s.settings.Values(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		s.record(ctx, settingEvent(c, find(before, c.Key), find(values, c.Key)))
	}
	out := ChangeSettings200JSONResponse{Applied: []SettingValue{}}
	sent := map[string]bool{}   // a value and a ceiling change show the setting once
	for _, c := range changes { // in the order they were sent
		for _, v := range values {
			if v.Key == c.Key && !sent[c.Key] {
				sent[c.Key] = true
				def, _ := registry.Lookup(v.Key)
				out.Applied = append(out.Applied, settingValue(def, v))
			}
		}
	}
	return out, nil
}

// settingEvent records one setting change with the value, or ceiling, before
// and after; a sensitive setting's values are never written (spec §21).
func settingEvent(c settings.Change, before, after settings.Value) audit.Event {
	e := audit.Event{Action: "settings.change", TargetType: "setting", TargetID: c.Key, Outcome: audit.Success,
		Details: map[string]any{"before": before.Value, "after": after.Value, "reset": c.Reset}}
	if c.Ceiling {
		e.Action = "settings.ceiling.change"
		e.Details["before"], e.Details["after"] = before.Ceiling, after.Ceiling
	}
	if def, ok := registry.Lookup(c.Key); !ok || def.Sensitive {
		e.Details["before"], e.Details["after"] = "masked", "masked"
	}
	return e
}

func find(values []settings.Value, key string) settings.Value {
	for _, v := range values {
		if v.Key == key {
			return v
		}
	}
	return settings.Value{}
}

// locksOut explains a change that would end the person's own admin rights,
// so that nobody saws off the branch they sit on: undoing it would need the
// emergency list and a restart. Values that are not valid give "", and Apply
// refuses them with the reason.
func (s *Server) locksOut(ctx context.Context, me identity.Session, changes []settings.Change) (string, error) {
	if why, err := s.leavesOpen(ctx, changes); why != "" || err != nil {
		return why, err
	}
	if why, err := s.badProviders(ctx, valuesAfter(changes)); why != "" || err != nil {
		return why, err
	}
	if why, err := s.companyRefused(ctx, me, changes); why != "" || err != nil {
		return why, err
	}
	if why, err := s.groupsRefused(ctx, me, changes); why != "" || err != nil {
		return why, err
	}
	if why, err := s.directoryRefused(ctx, me, valuesAfter(changes)); why != "" || err != nil {
		return why, err
	}
	for _, c := range changes {
		if c.Value == nil {
			continue
		}
		switch c.Key {
		case "admins.admin_upn_pattern":
			var pattern string
			if json.Unmarshal(c.Value, &pattern) != nil {
				continue
			}
			// An empty rule matches every account, here as in roles.
			rule, err := regexp.Compile("(?i:" + pattern + ")") // as roles applies it
			if err != nil {
				continue
			}
			company, err := s.identity.Company(ctx)
			if err != nil {
				return "", err
			}
			accounts, err := s.identity.Identities(ctx, me.UserID)
			if err != nil {
				return "", err
			}
			for _, account := range accounts {
				if account.Provider == company && !rule.MatchString(account.Login) {
					return "This rule does not match your own account, " + account.Login + ", so it would switch off your roles. Sign in with an account the rule matches and set it from there.", nil
				}
			}
		}
	}
	return "", nil
}

// leavesOpen explains a change that would keep Iglu from starting again,
// because encrypted storage is required and something would not be known to
// be (spec §31).
func (s *Server) leavesOpen(ctx context.Context, changes []settings.Change) (string, error) {
	if s.encryption == nil {
		return "", nil
	}
	missing, err := s.encryption.Stops(ctx, valuesAfter(changes))
	if err != nil || len(missing) == 0 {
		return "", err
	}
	return "Encrypted storage is required, and with this change Iglu would not start again: " + strings.Join(missing, "; ") +
		". Run the storage encryption check first (Admin → Settings → Encryption & storage).", nil
}

// settingValue is what the API shows of a value: everything but the value
// itself when the setting is sensitive.
func settingValue(def registry.Definition, v settings.Value) SettingValue {
	out := SettingValue{
		Key:             v.Key,
		Changed:         v.Changed,
		DiffersFromSeed: v.DiffersFromSeed,
		UpdatedAt:       v.UpdatedAt,
		UpdatedBy:       optional(v.UpdatedBy),
	}
	if !def.Sensitive {
		_ = json.Unmarshal(v.Value, &out.Value) // validated when stored; null if not
		if v.Ceiling != nil {
			var c any
			_ = json.Unmarshal(v.Ceiling, &c) // validated when read
			out.Ceiling = c
		}
	}
	return out
}

// GetSettingsRegistry serves every setting's definition, so the dashboard
// builds its forms from the same list the server validates with (spec §5.7).
func (s *Server) GetSettingsRegistry(_ context.Context, _ GetSettingsRegistryRequestObject) (GetSettingsRegistryResponseObject, error) {
	out := definitions(func(registry.Definition) bool { return true })
	// Whether Iglu is a home is chosen in the first start only, so neither kind is offered the other (home spec §44.1).
	for i, d := range out.Settings {
		if d.Key == companyKey || d.Key == "identity.login_providers" {
			fits := slices.DeleteFunc(slices.Clone(*d.Allowed), func(v string) bool { return (v == string(identity.Home)) != (s.home != nil) })
			out.Settings[i].Allowed = &fits
		}
	}
	return GetSettingsRegistry200JSONResponse(out), nil
}

// ListPolicyFields answers with the definitions a policy can set (spec §5.2),
// for the policy editor.
func (s *Server) ListPolicyFields(_ context.Context, _ ListPolicyFieldsRequestObject) (ListPolicyFieldsResponseObject, error) {
	return ListPolicyFields200JSONResponse(definitions(func(d registry.Definition) bool { return slices.Contains(d.Scopes, registry.ScopePolicy) })), nil
}

// definitions maps the registry's definitions that keep accepts, and every category.
func definitions(keep func(registry.Definition) bool) SettingsRegistry {
	out := SettingsRegistry{
		Categories: []SettingCategory{},
		Settings:   []SettingDefinition{},
	}
	for _, c := range registry.Categories() {
		out.Categories = append(out.Categories, SettingCategory{Id: c.ID, Name: c.Name})
	}
	for _, d := range registry.All() {
		if !keep(d) {
			continue
		}
		def := SettingDefinition{
			Key:         d.Key,
			Label:       d.Label,
			Help:        d.Help,
			DocsLink:    optional(d.DocsLink),
			Type:        SettingDefinitionType(d.Type),
			Elem:        optional(string(d.Elem)),
			Default:     d.Default,
			Min:         d.Min,
			Max:         d.Max,
			Pattern:     optional(d.Pattern),
			Unit:        optional(d.Unit),
			Category:    d.Category,
			Subcategory: d.Subcategory,
			Scopes:      []SettingDefinitionScopes{},
			Merge:       optional(string(d.Merge)),
			Control:     SettingDefinitionControl(d.Control),
			Restart:     SettingDefinitionRestart(d.Restart),
			Sensitive:   d.Sensitive,
			FourEyes:    d.RequiresFourEyes(),
			Since:       d.Since,
			HasCeiling:  d.HasCeiling(),
			EnvSeed:     optional(d.EnvSeed),
		}
		if len(d.Allowed) > 0 {
			def.Allowed = &d.Allowed
		}
		if d.ZeroIsUnlimited {
			def.ZeroIsUnlimited = &d.ZeroIsUnlimited
		}
		if d.EmptyMeansAll {
			def.EmptyMeansAll = &d.EmptyMeansAll
		}
		for _, scope := range d.Scopes {
			def.Scopes = append(def.Scopes, SettingDefinitionScopes(scope))
		}
		whole := settingPart(d)
		def.Fields, def.Values, def.KeyLabel, def.Item = whole.Fields, whole.Values, whole.KeyLabel, whole.Item
		out.Settings = append(out.Settings, def)
	}
	return out
}

// settingPart describes one part of an object value, and its own parts, for
// the forms that edit it (spec §5.7).
func settingPart(d registry.Definition) SettingPart {
	p := SettingPart{Key: d.Key, Label: d.Label, Type: SettingPartType(d.Type), Elem: optional(string(d.Elem)), Min: d.Min, Max: d.Max,
		Unit: optional(d.Unit), KeyLabel: optional(d.KeyLabel)}
	if len(d.Allowed) > 0 {
		p.Allowed = &d.Allowed
	}
	if d.Required {
		p.Required = &d.Required
	}
	if d.EmptyMeansAll {
		p.EmptyMeansAll = &d.EmptyMeansAll
	}
	if len(d.Fields) > 0 {
		fields := make([]SettingPart, len(d.Fields))
		for i, f := range d.Fields {
			fields[i] = settingPart(f)
		}
		p.Fields = &fields
	}
	if d.Values != nil {
		values := settingPart(*d.Values)
		p.Values = &values
	}
	if d.Item != nil {
		item := settingPart(*d.Item)
		p.Item = &item
	}
	return p
}

// Environment notes which of the bootstrap values are set, so that only that
// fact, never a value, is kept for the Settings screen (spec §5.7).
func Environment(getenv func(string) string) map[string]bool {
	set := map[string]bool{}
	for _, e := range environment {
		set[e.Name] = getenv(e.Name) != ""
	}
	return set
}

// environment is what stays outside the dashboard (spec §5.7): what Iglu
// needs before it can read its database, and its master secrets. A value
// joins the list in the change that makes the server read it.
var environment = []EnvironmentSetting{
	{Name: "IGLU_BASE_URL", Label: "Address of Iglu", Help: "The address people open Iglu at. Sign-in providers send people back to it."},
	{Name: "IGLU_DATABASE_URL", Label: "Database connection", Help: "The Postgres database Iglu keeps everything in."},
	{Name: "IGLU_ENC_KEYS", Label: "Encryption keys", Help: "The keys that encrypt stored secrets. The first one encrypts; the others still decrypt."},
	{Name: "IGLU_DATA_DIR", Label: "Data folder", Help: "Where Iglu keeps the encryption keys that the first start in the browser makes, when IGLU_ENC_KEYS does not name them. Unset, /var/lib/iglu."},
	{Name: "IGLU_SETUP_CODE", Label: "Setup code", Help: "What the first start in the browser asks for, so that nobody else on the network sets this Iglu up. It has no use after that."},
	{Name: "IGLU_ENTRA_CLIENT_SECRET", Label: "Microsoft client secret", Help: "The secret of Iglu's app registration in Microsoft Entra. Microsoft sign-in needs it."},
	{Name: "IGLU_ENTRA_PUSH_CLIENT_SECRET", Label: "Azure DevOps push secret", Help: "The secret of the second app registration, which lets igloos push to Azure DevOps. Unset, nobody can push there."},
	{Name: "IGLU_OIDC_CLIENT_SECRET", Label: "OpenID Connect client secret", Help: "The secret of Iglu's application at the firm's own OpenID Connect provider. Sign-in there needs it."},
	{Name: "IGLU_GITHUB_CLIENT_SECRET", Label: "GitHub App client secret", Help: "The client secret of the firm's GitHub App. GitHub sign-in needs it."},
	{Name: "IGLU_GITHUB_APP_KEY_FILE", Label: "GitHub App private key", Help: "The file with a private key of the firm's GitHub App, unless source.github_app_key_ref names one in the secrets store. Iglu protects new repositories' branches with it."},
	{Name: "IGLU_PVE_TOKEN_SECRET", Label: "Proxmox token secret", Help: "The secret of the Proxmox API token Iglu creates and runs igloos with."},
	{Name: "IGLU_PVE_CA", Label: "Proxmox certificate authority", Help: "The certificate that Iglu checks the Proxmox server against, in PEM. The first start in the browser and the home installer set it; elsewhere cluster.pve_ca_file names a file."},
	{Name: "IGLU_HOSTD_NODES", Label: "Node helpers", Help: "Each Proxmox node's iglu-hostd and its management address. Network drives and Docker igloos need it."},
	{Name: "IGLU_HOSTD_CA", Label: "Node helper certificate authority", Help: "The file with the certificate authority iglu-hostd is checked against."},
	{Name: "IGLU_HOSTD_CERT", Label: "Node helper client certificate", Help: "The file with the certificate Iglu shows to iglu-hostd."},
	{Name: "IGLU_HOSTD_KEY", Label: "Node helper client key", Help: "The file with the key of that certificate."},
	{Name: "IGLU_DATA_AWS_ACCESS_KEY_ID", Label: "Data source AWS key ID", Help: "Iglu's own key for S3 data sources that name a role to assume and no service account."},
	{Name: "IGLU_DATA_AWS_SECRET_ACCESS_KEY", Label: "Data source AWS secret key", Help: "The secret half of that key."},
	{Name: "AZURE_KEYVAULT_URL", Label: "Azure Key Vault", Help: "The Key Vault Iglu reads secrets from. Set this or IGLU_VAULT_ADDR, not both."},
	{Name: "AZURE_TENANT_ID", Label: "Azure Key Vault tenant", Help: "The Microsoft Entra tenant Iglu signs in to the vault with."},
	{Name: "AZURE_CLIENT_ID", Label: "Azure Key Vault client", Help: "The app registration Iglu signs in to the vault with."},
	{Name: "AZURE_CLIENT_SECRET", Label: "Azure Key Vault client secret", Help: "The secret of that app registration. A certificate can take its place."},
	{Name: "AZURE_CLIENT_CERTIFICATE_PATH", Label: "Azure Key Vault certificate", Help: "The file with the certificate Iglu signs in to the vault with, in place of a secret."},
	{Name: "IGLU_VAULT_ADDR", Label: "HashiCorp Vault or OpenBao", Help: "The address of the store Iglu reads secrets from, in place of Azure Key Vault."},
	{Name: "IGLU_VAULT_MOUNT", Label: "Vault engine", Help: "The path the store's key/value engine is mounted at. Unset, it is secret."},
	{Name: "IGLU_VAULT_PREFIX", Label: "Vault prefix", Help: "The path in front of every secret's name. Unset, it is iglu/."},
	{Name: "IGLU_VAULT_ROLE_ID", Label: "Vault role ID", Help: "The role ID of the AppRole Iglu signs in to the store with."},
	{Name: "IGLU_VAULT_SECRET_ID_FILE", Label: "Vault secret ID", Help: "The file with the secret ID of that AppRole."},
	{Name: "IGLU_VAULT_CA_FILE", Label: "Vault certificate authority", Help: "The file with the certificate authority the store is checked against. Unset, the system's count."},
	{Name: "IGLU_VAULT_NAMESPACE", Label: "Vault namespace", Help: "The namespace Iglu's secrets and AppRole are in, for a store that has namespaces."},
	{Name: "IGLU_BOOTSTRAP_ADMIN_UPNS", Label: "Emergency admin list", Help: "Accounts that are admins whatever roles are stored: Microsoft sign-in names, or oidc: and the subject ID that Profile shows. For first setup and emergencies; remove it once roles are assigned."},
	{Name: "ROLE_MAP", Label: "Role map", Help: "Gives built-in roles to groups of Entra or the OpenID Connect provider at the first start only. After that the stored assignments count."},
	{Name: "AUDIT_LOG_FILE", Label: "Audit log file", Help: "The file that receives a copy of every audit event, for a SIEM to pick up."},
	{Name: "AUDIT_ARCHIVE_DIR", Label: "Audit archive folder", Help: "Where old audit events are archived before they are purged. Unset, they are kept for ever."},
	{Name: "IGLU_FORENSIC_EXPORT_PATH", Label: "Forensic bundles folder", Help: "Where the evidence of quarantined igloos is written. It should be on an encrypted volume."},
	{Name: "IGLU_ALERT_WEBHOOK_SECRET", Label: "Alert webhook secret", Help: "Signs what Iglu sends to the alert webhook, so the receiver can tell it is from Iglu. Without it nothing is sent."},
	{Name: "IGLU_COLLAB_KEY", Label: "Collaboration server key", Help: "Signs the passes by which the collaboration server knows people. It must be the same there. Without it nobody shares VS Code."},
	{Name: "GEOIP_DATABASE_FILE", Label: "GeoIP database", Help: "A country database file in .mmdb format. With it, alerts about sign-ins from somewhere new go by country; without it, by address range."},
	{Name: "METRICS_TOKEN", Label: "Metrics token", Help: "Lets a caller that sends it read /metrics."},
	{Name: "METRICS_ALLOW_CIDRS", Label: "Metrics addresses", Help: "Address ranges that may read /metrics without a token."},
	{Name: "IGLU_WORKSPACE_DOMAIN", Label: "Workspace domain", Help: "The domain igloos' workspaces are served under, each at its own address, so their pages can never act as you in Iglu."},
	{Name: "IGLU_HOME_PORTS", Label: "Ports for apps and sites", Help: "At home and without a workspace domain, the ports of this server that igloos' apps and sites open on, each on its own. Unset, 8800-8899."},
	{Name: "IGLU_ALLOW_PATH_WORKSPACES", Label: "Workspaces on Iglu's address", Help: "Serves workspaces under /w/ on Iglu's own address instead. For development and mock mode only."},
	{Name: "IGLU_SHORT_NAME_ADDR", Label: "Short-name listener", Help: "Where Iglu listens on plain HTTP for bare site names, such as :80, and sends each to its full HTTPS address. Unset, short names are not served."},
	{Name: "SSH_GATEWAY_PORT", Label: "SSH gateway port", Help: "Where Iglu listens for people's own editors and terminals, 2222 when unset. Write off to run without the SSH gateway."},
	{Name: "IGLU_RELEASE_DIR", Label: "Signed programs folder", Help: "Where the signed agent and iglu-hostd of this release are, for igloos and nodes to update themselves. Unset, /usr/local/share/iglu/release."},
	{Name: "IGLU_MOCK", Label: "Mock mode", Help: "Runs Iglu with made-up people and no real sign-in. Never set it with real users or data."},
	{Name: "IGLU_DEMO", Label: "Demo data", Help: "With mock mode, 1 adds the demo organisation's igloos, sites and projects, fresh leaves the setup wizard half done, home is Iglu for one person, and first-start begins with setting it up."},
	{Name: "IGLU_ALLOW_INSECURE_DEV", Label: "Allow plain HTTP", Help: "Lets Iglu run at an address without TLS, for local development only."},
}

// GetSystemSettings lists the values Iglu takes from its environment and
// whether each is set (spec §5.7, Settings → System).
func (s *Server) GetSystemSettings(_ context.Context, _ GetSystemSettingsRequestObject) (GetSystemSettingsResponseObject, error) {
	out := make([]EnvironmentSetting, len(environment))
	for i, e := range environment {
		e.Set = s.environment[e.Name]
		out[i] = e
	}
	return GetSystemSettings200JSONResponse{Settings: out}, nil
}
