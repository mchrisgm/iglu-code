package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// governedOp says how an operation goes through change approval (spec
// §13.1, D-202).
type governedOp struct {
	// kind is the kind of object it changes.
	kind string
	// target is the path segment that names the object, counted from 1; 0
	// for an operation that makes a new one.
	target int
	// view gives the GET path that shows the object before and after, from
	// the operation's own path. Nil for a new object: the operation's
	// answer is the object.
	view func(path string) string
	// pick, if set, takes the object out of the view's list.
	pick func(view []byte, path string) json.RawMessage
	// when, if set, says whether this request is one that needs approval.
	when func(ctx context.Context, s *Server, path string, body []byte) (bool, error)
	// key is the field of a new object's answer that names it as its path
	// does; empty means "id".
	key string
	// always waits for a second approver even where change approval is off
	// or in bootstrap mode.
	always bool
}

func own(path string) string { return path }

// first returns the view made of the path's first n segments.
func first(n int) func(string) string {
	return func(path string) string {
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		return "/" + strings.Join(parts[:min(n, len(parts))], "/")
	}
}

func segment(path string, n int) string {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if n < 1 || n > len(parts) {
		return ""
	}
	if s, err := url.PathUnescape(parts[n-1]); err == nil {
		return s
	}
	return parts[n-1]
}

// inList takes the item whose fields, joined by "@", are id out of a view's
// list; nil when there is none.
func inList(view []byte, list, id string, fields ...string) json.RawMessage {
	var v map[string]json.RawMessage
	var items []json.RawMessage
	_ = json.Unmarshal(view, &v) // not a list: nothing picked
	_ = json.Unmarshal(v[list], &items)
	for _, item := range items {
		if namedBy(item, fields...) == id {
			return item
		}
	}
	return nil
}

func namedBy(item json.RawMessage, fields ...string) string {
	var one map[string]any
	_ = json.Unmarshal(item, &one) // our own view
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i], _ = one[f].(string)
	}
	return strings.Join(names, "@")
}

// attachedPolicies cuts a group's policies to what the list itself says: which
// policies, not what each one sets.
func attachedPolicies(view []byte, _ string) json.RawMessage {
	type named struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	list := struct {
		Policies []named `json:"policies"`
	}{Policies: []named{}}
	if json.Unmarshal(view, &list) != nil {
		return nil
	}
	raw, _ := json.Marshal(list) // our own type
	return raw
}

func statusOverrides(string) string { return "/api/admin/status/overrides" }

func statusOverride(view []byte, path string) json.RawMessage {
	return inList(view, "overrides", segment(path, 5), "component")
}

func templateVersions(string) string { return "/api/admin/templates" }

func templateVersion(view []byte, path string) json.RawMessage {
	return inList(view, "templates", segment(path, 4)+"@"+segment(path, 6), "id", "version")
}

// governedOperations lists the operations in the spec's scope. Every other
// operation that changes something is named in ungoverned, with the reason
// (a test holds the two lists against the routes).
var governedOperations = map[string]governedOp{
	"CreatePolicy": {kind: "policy"},
	"ChangePolicy": {kind: "policy", target: 4, view: own},
	"DeletePolicy": {kind: "policy", target: 4, view: own},
	// What a group gets is the list of its policies, so that list is the object.
	"AttachGroupPolicy": {kind: "group_policies", target: 4, view: first(5), pick: attachedPolicies},
	"DetachGroupPolicy": {kind: "group_policies", target: 4, view: first(5), pick: attachedPolicies},
	"SetGroupPolicies":  {kind: "group_policies", target: 4, view: first(5), pick: attachedPolicies},
	"PutOverride":       {kind: "override", target: 4, view: own},
	"DeleteOverride":    {kind: "override", target: 4, view: own},
	"SetGroupValue": {kind: "group_value", target: 4, view: func(path string) string {
		return strings.TrimSuffix(path, "/group-values") + "/usage"
	}},
	"ChangeSettings": {kind: "settings", when: settingsNeedApproval, view: own},
	// Removing a legal hold always needs a second admin (spec §15.2).
	"RemoveLegalHold": {kind: "legal_hold", target: 4, always: true},
	// So does opening another person's workspace (spec §20); seeing its files does not.
	"StartSupportAccess": {kind: "support_access", target: 4, when: opensWorkspace, always: true},
	"ImportConfig":       {kind: "config_import"},

	"CreateRole":           {kind: "role"},
	"ChangeRole":           {kind: "role", target: 4, view: own},
	"DeleteRole":           {kind: "role", target: 4, view: own},
	"CreateRoleAssignment": {kind: "role_assignment"},
	"DeleteRoleAssignment": {kind: "role_assignment", target: 4, view: first(3), pick: func(view []byte, path string) json.RawMessage {
		return inList(view, "assignments", segment(path, 4), "id")
	}},

	// A group's parents and external links decide who gets its policies.
	// Making a group under a parent, and deleting one, change the same.
	"CreateGroup":     {kind: "group", when: namesParents},
	"ChangeGroup":     {kind: "group", target: 4, view: own, when: namesParents},
	"DeleteGroup":     {kind: "group", target: 4, view: own},
	"AddGroupLink":    {kind: "group", target: 4, view: first(4)},
	"RemoveGroupLink": {kind: "group", target: 4, view: first(4)},
	"PutGroupQuotas":  {kind: "group_quota", target: 4, view: own, pick: withoutUsage},
	"AddUsageRates":   {kind: "usage_rates"},
	"RemoveUsageRates": {kind: "usage_rates", target: 4, view: first(3), pick: func(view []byte, path string) json.RawMessage {
		return inList(view, "rates", segment(path, 4), "id")
	}},
	"PutBudget": {kind: "budget", target: 4, view: own, pick: budgetRules},
	// Members are in scope only with admins.membership_changes_need_approval.
	"AddGroupMembers":     {kind: "group_members", target: 4, view: first(5), when: membershipNeedsApproval},
	"InvitePendingMember": {kind: "pending_user", when: membershipNeedsApproval},
	"RemovePendingMember": {kind: "pending_user", target: 5, view: func(path string) string {
		return "/api/admin/groups/" + segment(path, 3) + "/members"
	}, when: membershipNeedsApproval},
	"ImportPendingUsers": {kind: "pending_user", when: importNeedsApproval},
	"ImportGroupMembers": {kind: "group_members", target: 4, view: first(5), when: membershipNeedsApproval},
	"RemoveGroupMember":  {kind: "group_members", target: 4, view: first(5), when: membershipNeedsApproval},

	// An invitation is in scope when it gives roles, or groups while
	// membership changes need approval (spec §4.2).
	"CreatePendingUser": {kind: "pending_user", when: invitationNeedsApproval},
	"ChangePendingUser": {kind: "pending_user", target: 4, view: own, when: invitationNeedsApproval},

	"CreateBarrier":                 {kind: "barrier"},
	"ChangeBarrier":                 {kind: "barrier", target: 4, view: own},
	"CreateEgressSet":               {kind: "egress_set"},
	"ChangeEgressSet":               {kind: "egress_set", target: 4, view: own},
	"DeleteEgressSet":               {kind: "egress_set", target: 4, view: own},
	"CreateNamingRule":              {kind: "naming_rule"},
	"ChangeNamingRule":              {kind: "naming_rule", target: 4, view: own},
	"DeleteNamingRule":              {kind: "naming_rule", target: 4, view: own},
	"CreateBranchProtectionProfile": {kind: "branch_protection_profile"},
	"ChangeBranchProtectionProfile": {kind: "branch_protection_profile", target: 4, view: own},
	"DeleteBranchProtectionProfile": {kind: "branch_protection_profile", target: 4, view: own},
	"CreateRepoLocation":            {kind: "repo_location"},
	"ChangeRepoLocation":            {kind: "repo_location", target: 4, view: own},
	"DeleteRepoLocation":            {kind: "repo_location", target: 4, view: own},
	"CreateRepoTemplate":            {kind: "repo_template"},
	"ChangeRepoTemplate":            {kind: "repo_template", target: 4, view: own},
	"DeleteRepoTemplate":            {kind: "repo_template", target: 4, view: own},

	"CreatePackageRegistry": {kind: "package_registry"},
	"ChangePackageRegistry": {kind: "package_registry", target: 4, view: own},
	"DeletePackageRegistry": {kind: "package_registry", target: 4, view: own},
	"CreateCABundle":        {kind: "ca_bundle"},
	"ChangeCABundle":        {kind: "ca_bundle", target: 4, view: own},
	"DeleteCABundle":        {kind: "ca_bundle", target: 4, view: own},
	"CreateCatalogSecret":   {kind: "secret"},
	// Data sources are named by their slug, in paths and in history.
	"CreateDataSource":    {kind: "data_source", key: "slug"},
	"ChangeDataSource":    {kind: "data_source", target: 4, view: own},
	"DeleteDataSource":    {kind: "data_source", target: 4, view: own},
	"ChangeCatalogSecret": {kind: "secret", target: 4, view: own},
	"DeleteCatalogSecret": {kind: "secret", target: 4, view: own},
	// shortcut: the target names the template, not the version, so a change to
	// one version marks pending changes to the template's other versions stale
	// too; their authors propose them again. Give the version its own target if
	// that proves a nuisance.
	"SetTemplateStatus":            {kind: "template_version", target: 4, view: templateVersions, pick: templateVersion},
	"DeleteAnyTeamTemplateVersion": {kind: "template_version", target: 4, view: templateVersions, pick: templateVersion},
	// Publishing and blocking a runtime version (spec §12.22, §13.1).
	// shortcut: the target names the language, as for templates.
	"SetRuntimeStatus": {kind: "runtime_version", target: 4, view: first(3), pick: func(view []byte, path string) json.RawMessage {
		return inList(view, "runtimes", segment(path, 4)+"@"+segment(path, 5), "lang", "version")
	}},
	// A component's state on the status page, set by hand. Posting an
	// incident stays immediate, so news of one never waits (D-609).
	"SetStatusOverride":        {kind: "status_component", target: 5, view: statusOverrides, pick: statusOverride},
	"ClearStatusOverride":      {kind: "status_component", target: 5, view: statusOverrides, pick: statusOverride},
	"CreateCodeQualityProfile": {kind: "code_quality_profile"},
	"ChangeCodeQualityProfile": {kind: "code_quality_profile", target: 4, view: own},
	"CreateAIProvider":         {kind: "ai_provider"},
	"ChangeAIProvider":         {kind: "ai_provider", target: 4, view: own},
	"CreateTicketConnection":   {kind: "ticket_integration"},
	"ChangeTicketConnection":   {kind: "ticket_integration", target: 5, view: own},
	"PutTicketMapping":         {kind: "ticket_mapping", target: 6, view: own},
	// Publishing a tutorial waits for a second approver only with
	// learning.publish_needs_approval (spec §29.3); it is versioned either way.
	"CreateTutorial":       {kind: "tutorial", when: tutorialNeedsApproval, always: true},
	"ChangeTutorial":       {kind: "tutorial", target: 4, view: own, when: tutorialNeedsApproval, always: true},
	"DeleteTutorial":       {kind: "tutorial", target: 4, view: own, when: tutorialNeedsApproval, always: true},
	"CreateDLPPattern":     {kind: "dlp_pattern"},
	"ChangeDLPPattern":     {kind: "dlp_pattern", target: 4, view: own},
	"CreateAnomalyRule":    {kind: "anomaly_rule"},
	"ChangeAnomalyRule":    {kind: "anomaly_rule", target: 4, view: own},
	"DeleteAnomalyRule":    {kind: "anomaly_rule", target: 4, view: own},
	"CreatePackageProfile": {kind: "package_profile"},
	"ChangePackageProfile": {kind: "package_profile", target: 4, view: own},
	"DeletePackageProfile": {kind: "package_profile", target: 4, view: own},
}

// ungoverned names the admin operations that change something without a
// change request, and why the spec leaves each out of four-eyes approval.
var ungoverned = map[string]string{
	"RevokeAdminSessions":          "ends sessions; it gives nobody anything",
	"SignOutUser":                  "ends sessions; it gives nobody anything",
	"CloseProblemReport":           "answers a person; it changes no setting or access",
	"SuspendUser":                  "an urgent helpdesk action on one account (§4.2)",
	"ReinstateUser":                "the undo of suspending",
	"MergeUser":                    "joins two accounts of one person; minimum-admin rules still apply",
	"UnlinkUserIdentity":           "takes a sign-in account away and gives nothing; minimum-admin rules still apply",
	"ExportPersonalData":           "a privacy officer answers a person's legal access request (§21.1); it is audited and changes no setting or access",
	"ErasePerson":                  "a privacy officer answers a person's legal erasure request (§21.1); blockers are checked and a certificate is audited",
	"AskBudgetTopUp":               "asks for money; it changes no budget until finance decides (§14.4)",
	"DecideBudgetTopUp":            "is itself the second person's decision on what an owner asked for (§14.4)",
	"AskForCommands":               "asks a command auditor; it gives nobody anything until they decide (§21.1)",
	"DecideCommandRequest":         "is itself the second person's decision on what a privacy officer asked for (§21.1)",
	"CheckAccess":                  "a question asked with POST; it changes nothing",
	"PreviewTutorial":              "a question asked with POST; it changes nothing",
	"RevokePendingUser":            "closes an invitation; it gives nobody anything",
	"LookUpPendingUser":            "asks the directory again; it gives nobody anything",
	"MessagePendingUserTicket":     "puts a comment on a ticket in the firm's own tool; it gives nobody anything",
	"ExportConfig":                 "reads the configuration into a bundle with POST; it changes nothing",
	"TestPackageRegistry":          "tries a registry's connection; it changes nothing",
	"TestDataSource":               "tries a data source's connection; it changes nothing",
	"TestTicketConnection":         "tries a ticketing tool's connection; it changes nothing",
	"PreviewTicketMapping":         "a question asked with POST; it changes nothing",
	"RetryTicket":                  "does now what Iglu does by itself within minutes",
	"SetGroupOwners":               "owners manage members, which access reviews cover (§13.1)",
	"ProvisionUserIglooDefinition": "builds what the person saved, within their own entitlements, and tells them (§13.4)",
	"SendIglooMessage":             "a notice to an igloo's owner; it changes no setting or access",
	"AskToFinishGroupIgloo":        "a notice to a team igloo's owner; it changes no setting or access",
	"SaveStopGroupIgloo":           "saves and stops one idle igloo, as idle stop does, under a setting that is itself governed",
	"CancelQueuedIgloo":            "takes one request out of the capacity queue, as its owner may",
	"PromoteQueuedIgloo":           "reorders the capacity queue; nothing is configured",
	"ChangeClusterNode":            "labels steer where igloos are placed; they give nobody access",
	"ChangeGpu":                    "says what a graphics card is used for; policies, which need approval, say who may have one",
	"DrainClusterNode":             "maintenance has to start when the host needs it; it moves igloos and gives nobody access",
	"ReturnClusterNode":            "returning a node only lets placement use it again",
	"RecoverClusterNode":           "recovery cannot wait for a second approver while a node is down; it moves igloos and gives nobody access",
	"RecoverIgloo":                 "recovery cannot wait for a second approver while a node is down; it moves igloos and gives nobody access",
	"StartRestoreDrill":            "restores copies apart from everything else and deletes them; it changes no setting or access",
	"SetDrTargets":                 "the numbers Admin → Backups compares with; no setting that guards anything changes",
	"StartAgentRollout":            "replaces igloos' agents with the signed one of the Iglu that runs, in stages that stop by themselves; it changes no setting or access",
	"PauseAgentRollout":            "an emergency brake; waiting for a second admin would let a bad agent spread",
	"ResumeAgentRollout":           "continues a rollout of the signed agent this Iglu came with",
	"SetFeatureFlag":               "holds a feature back from a channel or lets the policies decide again, which are governed; it gives nobody more than those",
	"CheckRuntimeUpdates":          "reads upstream release indexes; it changes nothing",
	"AddRuntimeMetadata":           "adds an unpublished version with no artifact, which no igloo can get",
	"ImportRuntime":                "adds an unpublished version no igloo can get until publishing, which is governed",
	"PauseRuntimeRollout":          "an emergency brake on a rollout already approved with its publish; waiting for a second admin would let it spread",
	"ResumeRuntimeRollout":         "continues a rollout already approved with its publish, to versions the policies already allow",
	"StreamWorkspaceLogs":          "reads an igloo's logs; each session is audited with its reason and changes nothing",
	"CreateStatusIncident":         "a post on the status page; it changes no setting or access",
	"ChangeStatusIncident":         "a post on the status page; it changes no setting or access",
	"ValidateConfigImport":         "a dry run of an import; it keeps the upload and changes no configuration",
	"ProposeConfigFromGit":         "the same dry run, of the configuration repository's files",
	"ValidateStarterSet":           "a dry run of the starter set's import; applying it is the governed import",
	"SetSetupStep":                 "it records a setup checklist entry and changes no configuration",
	"CheckStorageEncryption":       "asks the nodes about their storage and keeps what they answer; it changes no setting (§18)",
	"TestWebZone":                  "it tests DNS and TLS and records the result on the setup checklist",
	"UploadRepoTemplateArchive":    "it stores a starter's files and changes no template; naming them in a template is governed",
	"UploadTutorialImage":          "it stores a picture and changes no tutorial; publishing a tutorial that shows it is governed",
	"CreateFreeze":                 "an urgent operational control (§15.1); it changes no setting or access",
	"LiftFreeze":                   "the undo of a freeze",
	"PreviewEmergencyStop":         "a read that changes nothing",
	"CreateEmergencyStop":          "an urgent operational control (§15.1); it changes no setting or access",
	"RestoreEmergencyStopNetwork":  "the undo of a network cut",
	"QuarantineIgloo":              "an urgent security control (§15.2); it grants nothing",
	"QuarantineUserIgloos":         "an urgent security control (§15.2); it grants nothing",
	"ReleaseIgloo":                 "the end of a quarantine, which only ever leaves the igloo saved",
	"ExportForensicBundle":         "evidence written to the Iglu host; it changes nothing",
	"DestroyIgloo":                 "allowed only once the legal hold, whose removal is approved, is gone",
	"AcknowledgeAlert":             "it says who looks at an alert; it changes no setting or access",
	"AssignAlert":                  "it says who looks at an alert; it changes no setting or access",
	"ResolveAlert":                 "it closes an alert with a note; what the rule did stays as it is",
	"MarkAlertFalsePositive":       "it closes an alert; exempting anyone from the rule is governed",
	"SetQuotaExclusion":            "a count toward a quota for an igloo its owner cannot use",
	"SetLegalHold":                 "it only keeps an igloo from deletion",
	"ExportIglooAsAdmin":           "a copy of work files for the caller, with a reason the owner reads (§25.3); it changes nothing",
	"ExportFullIgloo":              "a copy on storage that only admins reach, with a reason the owner reads (§25.3); it changes nothing",
	"ImportIglooExport":            "a new igloo within what its owner may have (§25.3); it grants nothing",
	"DeleteIglooExport":            "removes a copy; the igloo it was made of stays",
	"OfferTransferAsAdmin":         "an offer; the recipient's yes is its approval (§18)",
	"NarrowSite":                   "only narrows a site; waiting for a second admin would leave it open longer",
	"AdminRevokeSite":              "only takes a site offline; waiting for a second admin would leave it open longer",
	"SuspendSite":                  "only takes a site offline; waiting for a second admin would leave it open longer",
	"UnsuspendSite":                "gives a site back only what its igloo's settings, which are governed, already allow",
	"InspectSite":                  "opens one site with a reason, audited and told to its owner; it changes nothing",
	"ReserveSiteName":              "keeps a web name from being taken; it gives no access",
	"ReleaseSiteName":              "frees a web name; it gives no access",

	"ApproveChangeRequest":  "the approval itself",
	"RejectChangeRequest":   "the approval itself",
	"WithdrawChangeRequest": "the author taking a request back",
	"ReviewChangeRequest":   "the retrospective approval itself",
	"RollBackObjectVersion": "sends the old content to the object's change route, which is governed",
	"CreateBarrierCrossing": "a crossing request, which waits for its own approval (§5.9)",
	"DecideBarrierCrossing": "the crossing's own approval by barriers.cross_approve (§5.9)",
	"CreateAccessReview":    "a review checks access; its removals are the reviewers' decisions (§13.3)",
}

// settingsNeedApproval reports whether a settings change touches a ceiling
// or a setting marked four-eyes (spec §5.7). One that does is held whole,
// so a reviewed set is never half in force (D-067).
func settingsNeedApproval(_ context.Context, _ *Server, _ string, body []byte) (bool, error) {
	var in ChangeSettingsJSONBody
	if err := json.Unmarshal(body, &in); err != nil {
		return false, nil //nolint:nilerr // not a settings change: the operation refuses it
	}
	for _, c := range in.Changes {
		def, ok := registry.Lookup(c.Key)
		if ok && (def.RequiresFourEyes() || c.Ceiling != nil && *c.Ceiling) {
			return true, nil
		}
	}
	return false, nil
}

// namesParents reports whether a group is made under parents, or its
// parents are being changed.
func namesParents(ctx context.Context, s *Server, path string, body []byte) (bool, error) {
	var in struct {
		Parents *[]string `json:"parents"`
	}
	if err := json.Unmarshal(body, &in); err != nil || in.Parents == nil {
		return false, nil //nolint:nilerr // not a group: the operation refuses it
	}
	id := segment(path, 4)
	if id == "" {
		return len(*in.Parents) > 0, nil
	}
	g, err := s.groups.Get(ctx, id)
	if err != nil {
		return false, nil //nolint:nilerr // no such group: the operation says so
	}
	now := make([]string, 0, len(g.Parents))
	for _, p := range g.Parents {
		now = append(now, p.ID)
	}
	want := slices.Clone(*in.Parents)
	slices.Sort(now)
	slices.Sort(want)
	return !slices.Equal(now, want), nil
}

// invitationNeedsApproval reports whether an invitation gives roles, or
// groups while membership changes need approval.
func invitationNeedsApproval(ctx context.Context, s *Server, path string, body []byte) (bool, error) {
	var in struct {
		Groups []json.RawMessage `json:"groups"`
		Roles  []json.RawMessage `json:"roles"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return false, nil //nolint:nilerr // not an invitation: the operation refuses it
	}
	if len(in.Roles) > 0 {
		return true, nil
	}
	if len(in.Groups) == 0 {
		return false, nil
	}
	return membershipNeedsApproval(ctx, s, path, body)
}

// importNeedsApproval governs an applied invitation import as one: when a
// row gives a role, or any groups while membership approval is on (spec
// §4.2). A check without apply changes nothing.
func importNeedsApproval(ctx context.Context, s *Server, target string, body []byte) (bool, error) {
	var b struct {
		CSV   string `json:"csv"`
		Apply bool   `json:"apply"`
	}
	if json.Unmarshal(body, &b) != nil || !b.Apply {
		return false, nil
	}
	rows, err := pending.ParseCSV(b.CSV)
	if err != nil {
		return false, nil //nolint:nilerr // the handler refuses the file itself
	}
	for _, r := range rows {
		if len(r.Roles) > 0 {
			return true, nil
		}
	}
	return membershipNeedsApproval(ctx, s, target, body)
}

func tutorialNeedsApproval(_ context.Context, s *Server, _ string, _ []byte) (bool, error) {
	var on bool
	err := s.settings.Decode("learning.publish_needs_approval", &on)
	return on, err
}

func membershipNeedsApproval(_ context.Context, s *Server, _ string, _ []byte) (bool, error) {
	var on bool
	err := s.settings.Decode("admins.membership_changes_need_approval", &on)
	return on, err
}

// needsChangeNumber says whether an emergency change of a kind needs the
// number of a ServiceNow change (spec §13.5).
func (s *Server) needsChangeNumber(kind string) (bool, error) {
	if s.tickets == nil || ticketing.Exempt(kind) {
		return false, nil
	}
	var on bool
	err := s.settings.Decode("change_requests.require_ticket_ref", &on)
	return on, err
}

// replay marks a request the server sends through its own routes: a change
// being tried or applied, and the views of it.
type replay struct {
	session identity.Session
	// by is the admin the request is really from when it is made in someone
	// else's name: the audit log names them, not the person.
	by *identity.Session
	// trial is true when the transaction will be rolled back, so nothing
	// may be written outside it.
	trial bool
	// later collects the versions an import's steps keep, to be written once
	// its change request is known: versions cannot be changed afterwards.
	later *[]func(changeRequest string) error
}

// keepAll writes the versions held back in rp, pointing at changeRequest.
func (rp replay) keepAll(changeRequest string) error {
	for _, keep := range *rp.later {
		if err := keep(changeRequest); err != nil {
			return err
		}
	}
	return nil
}

type replayKey struct{}

// recorded is the answer to a replayed request.
type recorded struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorded) Header() http.Header { return r.header }
func (r *recorded) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *recorded) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

func (r *recorded) ok() bool { return r.status/100 == 2 }

// copyTo sends the recorded answer as the answer to the real request.
func (r *recorded) copyTo(w http.ResponseWriter) {
	for name, values := range r.header {
		w.Header()[name] = values
	}
	w.WriteHeader(r.status)
	_, _ = w.Write(r.body.Bytes()) // the client went away: nothing to do
}

// run sends one request through the API's own routes as rp.session, in the
// context's transaction if it has one (store.WithTx).
func (s *Server) run(ctx context.Context, rp replay, method, target string, body []byte) *recorded {
	rec := &recorded{header: http.Header{}}
	//nolint:gosec // G704: served by this server's own mux, never sent over the network
	req, err := http.NewRequestWithContext(context.WithValue(ctx, replayKey{}, rp), method, target, bytes.NewReader(body))
	if err != nil {
		rec.status = http.StatusInternalServerError
		return rec
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	s.mux.ServeHTTP(rec, req)
	return rec
}

// viewOf returns the governed object as rp.session sees it at path now, or
// nil when there is none.
func (s *Server) viewOf(ctx context.Context, rp replay, g governedOp, path string, body []byte) json.RawMessage {
	if g.view == nil {
		return nil
	}
	rec := s.run(ctx, rp, http.MethodGet, g.view(path), nil)
	if !rec.ok() {
		return nil
	}
	out := json.RawMessage(rec.body.Bytes())
	switch {
	case g.kind == "settings":
		out = settingsView(out, body)
	case g.pick != nil:
		out = g.pick(out, path)
	}
	return out
}

// settingsView narrows the list of every setting's value to the ones a
// change names, by key.
func settingsView(view, body []byte) json.RawMessage {
	var in ChangeSettingsJSONBody
	var all struct {
		Settings []map[string]any `json:"settings"`
	}
	if json.Unmarshal(body, &in) != nil || json.Unmarshal(view, &all) != nil {
		return nil
	}
	out := map[string]any{}
	for _, v := range all.Settings {
		key, _ := v["key"].(string)
		if slices.ContainsFunc(in.Changes, func(c SettingChange) bool { return c.Key == key }) {
			out[key] = map[string]any{"value": v["value"], "ceiling": v["ceiling"]}
		}
	}
	raw, _ := json.Marshal(out) // maps of JSON values always marshal
	return raw
}

// bodyOf returns the JSON body of a decoded request, as the operation got it.
func bodyOf(request any) []byte {
	v := reflect.ValueOf(request)
	if v.Kind() != reflect.Struct {
		return nil
	}
	body := v.FieldByName("Body")
	if !body.IsValid() || body.Kind() == reflect.Pointer && body.IsNil() {
		return nil
	}
	raw, err := json.Marshal(body.Interface())
	if err != nil {
		return nil
	}
	return raw
}

// govern takes an admitted request for a governed operation through change
// approval. It reports false when the request needs none and should run as
// usual; otherwise it has answered.
func (s *Server) govern(ctx context.Context, w http.ResponseWriter, r *http.Request, operation string, g governedOp, request any) bool {
	fail := func(doing string, err error) bool {
		slog.ErrorContext(ctx, "change approval failed", "event", "changes.approval_failed", "doing", doing, "operation", operation, "error", err.Error())
		WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		return true
	}
	path, body := r.URL.Path, bodyOf(request)
	// direct is a change that needs no request but still makes a version of
	// a versioned object (spec §13.2: every applied change does).
	direct := false
	if g.when != nil {
		needed, err := g.when(ctx, s, path, body)
		if err != nil {
			return fail("deciding whether it needs approval", err)
		}
		if !needed {
			if !keepsVersions(g.kind) {
				return false
			}
			direct = true
		}
	}
	mode, err := s.changes.Mode(ctx)
	if err == nil && mode == changes.Off && g.kind == "config_import" {
		mode, err = s.changes.FourEyesMode(ctx) // config.import is always four-eyes (spec §13.4)
	}
	if err != nil {
		return fail("reading the mode", err)
	}
	if direct {
		mode = changes.Off
	}
	// always is for a request in scope: one its when lets through goes direct.
	if g.always && !direct && (mode == changes.Off || mode == changes.Bootstrap) {
		mode = changes.FourEyes
	}
	session, _ := currentSession(ctx) // admitted, so there is one
	emergency := !direct && strings.EqualFold(r.Header.Get("Iglu-Change-Emergency"), "true")
	// An import can rewrite all of governance, so it is always four-eyes
	// (spec §13.4). Not g.always: bootstrap mode still applies it (D-222).
	waits := g.always || g.kind == "config_import"
	if emergency && waits {
		WriteError(w, http.StatusForbidden, "forbidden", "Denied: this change always waits for a second approver, so it cannot be an emergency change.", nil)
		return true
	}
	if emergency {
		ok, err := s.isAdmin(ctx, session)
		if err != nil {
			return fail("checking the admin role", err)
		}
		if !ok {
			WriteError(w, http.StatusForbidden, "forbidden", "Denied: only someone with the admin role for the whole organisation can make an emergency change.", nil)
			return true
		}
		if mode == changes.FourEyes {
			mode = changes.Emergency
		}
	}
	numbered, err := s.needsChangeNumber(g.kind)
	if err != nil {
		return fail("reading change_requests.require_ticket_ref", err)
	}
	reason, err := url.PathUnescape(r.Header.Get("Iglu-Change-Reason"))
	if err == nil {
		reason, err = changes.CheckText("a reason for this change", reason, mode == changes.FourEyes || mode == changes.Emergency)
	}
	if p, ok := errors.AsType[*changes.Problem](err); ok {
		WriteError(w, http.StatusUnprocessableEntity, p.Code, p.Message+" A second person reads it.", map[string]any{"emergency": !waits, "change_number": numbered}) // whether the prompt may offer one, and what it asks for
		return true
	} else if err != nil {
		WriteError(w, http.StatusUnprocessableEntity, "invalid", "The reason is not percent-encoded text.", nil)
		return true
	}

	number := ""
	if numbered && mode == changes.Emergency {
		number, err = s.tickets.OpenChange(ctx, r.Header.Get("Iglu-Change-Ticket"))
		if p, ok := errors.AsType[*ticketing.Problem](err); ok {
			WriteError(w, http.StatusUnprocessableEntity, p.Code, p.Message, nil)
			return true
		} else if err != nil {
			return fail("checking the change number", err)
		}
	}

	rp := replay{session: session, trial: mode == changes.FourEyes, later: new([]func(string) error)}
	tx, err := s.changes.Begin(ctx)
	if err != nil {
		return fail("starting the transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	in := store.WithTx(ctx, tx)

	target := r.URL.RequestURI()
	before := s.viewOf(in, rp, g, path, body)
	was, err := s.changes.Snapshot(in)
	if err != nil {
		return fail("reading the state before", err)
	}
	rec := s.run(in, rp, r.Method, target, body)
	if !rec.ok() {
		rec.copyTo(w) // the refusal the author would have got without approval
		return true
	}
	d := changes.Draft{AuthorID: session.UserID, AuthorProvider: string(session.AuthProvider), Kind: g.kind, TargetID: segment(path, g.target),
		Operation: operation, Method: r.Method, Path: target, Body: body, Before: before, Reason: reason, TicketRef: number, Mode: mode}
	d.After, d.TargetID = s.afterOf(in, rp, g, path, body, rec, d.TargetID)
	now, err := s.changes.Snapshot(in)
	if err != nil {
		return fail("reading the state after", err)
	}
	impact := changes.Compare(was, now)
	d.Impact = &impact

	if mode != changes.FourEyes {
		var cr changes.Request
		if !direct {
			cr, err = s.changes.Create(in, d)
			if err == nil {
				err = errors.Join(s.changes.Supersede(in, cr.Kind, cr.TargetID, cr.ID), s.changes.Stamp(in, cr))
			}
		}
		if err == nil {
			err = errors.Join(s.keepVersion(in, g.kind, d.TargetID, d.After, rec.body.Bytes(), cr.ID, session.UserID), rp.keepAll(cr.ID))
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			return fail("applying", err)
		}
		s.committed(ctx)
		if !direct && (mode == changes.Off || mode == changes.Bootstrap) {
			s.record(ctx, changeEvent("change_request.apply", cr)) // no second person saw it (§13.1)
		}
		if mode == changes.Emergency {
			e := changeEvent("change_request.emergency", cr)
			if number != "" {
				e.Details["change_number"] = number
			}
			s.record(ctx, e)
			s.tell(ctx, s.holders(ctx, "changes.approve", session.UserID), notify.Notice{
				Kind:     notify.ChangeRequestPending,
				Title:    session.DisplayName + " made an emergency change",
				Body:     changeSummary(cr) + " It applied at once and needs your review within a day. " + cr.Reason,
				Link:     "/admin/changes",
				Severity: "warning",
			})
		}
		rec.copyTo(w)
		return true
	}

	// Tried and found good: undo it, and keep the request for a second person.
	if err := tx.Rollback(ctx); err != nil {
		return fail("undoing the trial", err)
	}
	d.TargetID = segment(path, g.target) // a new object's id from the trial names nothing
	cr, err := s.changes.Create(ctx, d)
	if err == nil {
		err = s.changes.StampProposed(ctx, cr)
	}
	if err != nil {
		return fail("storing the request", err)
	}
	s.record(ctx, changeEvent("change_request.propose", cr))
	asks := ticketing.ChangeRequest
	if ticketing.Exempt(cr.Kind) {
		asks = ""
	}
	s.tell(ctx, s.holders(ctx, "changes.approve", session.UserID), notify.Notice{
		Kind:  notify.ChangeRequestPending,
		Title: session.DisplayName + " proposed a change",
		Asks:  asks,
		Body:  changeSummary(cr) + " " + cr.Reason,
		Link:  "/admin/changes",
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"change_request": s.changeRow(ctx, cr)})
	return true
}

// afterOf returns the object with the change in place, and its id: for a
// new object both come from the operation's answer.
func (s *Server) afterOf(ctx context.Context, rp replay, g governedOp, path string, body []byte, rec *recorded, target string) (json.RawMessage, string) {
	if g.view != nil {
		return s.viewOf(ctx, rp, g, path, body), target
	}
	var made map[string]any
	if rec.body.Len() == 0 || json.Unmarshal(rec.body.Bytes(), &made) != nil {
		return nil, target
	}
	key := cmp.Or(g.key, "id")
	id, _ := made[key].(string)
	return json.RawMessage(rec.body.Bytes()), id
}

// committed brings what the server keeps in memory up to date after a
// change applied inside a transaction (D-201).
func (s *Server) committed(ctx context.Context) {
	if s.status != nil {
		s.status.Forget()
	}
	if err := s.settings.Load(ctx); err != nil {
		// The timed reload picks it up within seconds.
		slog.ErrorContext(ctx, "settings not reloaded after a change", "event", "changes.settings_reload_failed", "error", err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client went away: nothing to do
}

func changeEvent(action string, cr changes.Request) audit.Event {
	return audit.Event{Action: action, TargetType: "change_request", TargetID: cr.ID, Outcome: audit.Success,
		Details: map[string]any{"kind": cr.Kind, "target": cr.TargetID, "operation": cr.Operation, "mode": string(cr.Mode)}}
}

// changeSummary says what a request changes in words: "It changes a policy."
func changeSummary(cr changes.Request) string {
	verb, object := changes.InWords(cr.Kind, cr.Method, cr.TargetID)
	return "It " + verb + "s " + object + "."
}

// changeViewer is what the caller may do with change requests, worked out
// once for a page of them.
type changeViewer struct {
	me            identity.Session
	approves      bool // holds changes.approve for the whole organisation
	bootstrapOver bool
}

func (s *Server) changeViewer(ctx context.Context) changeViewer {
	v := changeViewer{}
	v.me, _ = currentSession(ctx)
	if s.roles != nil {
		if held, err := s.roles.Effective(ctx, v.me.UserID, v.me.Admin()); err == nil {
			v.approves = held.Authorize("changes.approve", roles.Resource{}).Allowed
		}
	}
	if st, err := s.changes.BootstrapOver(ctx); err == nil {
		v.bootstrapOver = st
	}
	return v
}

// changeRow is one request as the API shows it to the caller.
func (s *Server) changeRow(ctx context.Context, cr changes.Request) ChangeRequest {
	return s.changeViewer(ctx).row(cr)
}

func (v changeViewer) row(cr changes.Request) ChangeRequest {
	out := ChangeRequest{
		Kind: cr.Kind, TargetId: cr.TargetID, Operation: strings.ToLower(cr.Operation[:1]) + cr.Operation[1:],
		Method: cr.Method, Path: cr.Path, Reason: cr.Reason, Status: ChangeRequestStatus(cr.Status), Mode: ChangeRequestMode(cr.Mode),
		Stale: cr.StaleReason != "", StaleReason: cr.StaleReason, CreatedAt: cr.CreatedAt, ExpiresAt: cr.ExpiresAt,
		DecidedAt: cr.DecidedAt, DecisionComment: cr.DecisionComment, AppliedAt: cr.AppliedAt,
		CanWithdraw: cr.Status == changes.Pending && cr.AuthorID == v.me.UserID,
		NeedsReview: cr.NeedsReview(v.bootstrapOver), ReviewedAt: cr.ReviewedAt, ReviewComment: cr.ReviewComment, TicketRef: optional(cr.TicketRef),
	}
	_ = out.Id.Scan(cr.ID) // ids come from the database
	ref := func(id, name string) *NamedRef {
		if id == "" {
			return nil
		}
		r := &NamedRef{Name: name}
		_ = r.Id.Scan(id)
		return r
	}
	out.Author, out.DecidedBy, out.ReviewedBy = ref(cr.AuthorID, cr.Author), ref(cr.DecidedByID, cr.DecidedBy), ref(cr.ReviewedByID, cr.ReviewedBy)
	body := cr.Body
	if cr.Kind == "settings" || cr.Kind == "config_import" {
		body = maskSensitive(body)
	}
	for raw, into := range map[*json.RawMessage]*any{&body: &out.Body, &cr.Before: &out.Before, &cr.After: &out.After} {
		if len(*raw) > 0 {
			_ = json.Unmarshal(*raw, into) // stored as JSON
		}
	}
	if cr.Impact != nil {
		raw, _ := json.Marshal(cr.Impact) // the same shape, field for field
		out.Impact = &ChangeImpact{}
		_ = json.Unmarshal(raw, out.Impact)
	}
	notMine := cr.AuthorID != v.me.UserID
	out.CanDecide = v.approves && notMine && cr.Status == changes.Pending && cr.ExpiresAt.After(time.Now())
	out.CanReview = v.approves && notMine && out.NeedsReview
	return out
}

// maskSensitive hides the values of sensitive settings in a stored settings
// change, and all those filled in for an import, as every other view of them
// does (spec §5.7).
func maskSensitive(body []byte) []byte {
	var in map[string]any
	if json.Unmarshal(body, &in) != nil {
		return nil
	}
	if values, ok := in["values"].(map[string]any); ok {
		for key := range values {
			values[key] = "masked"
		}
	}
	changes, _ := in["changes"].([]any)
	for _, e := range changes {
		c, _ := e.(map[string]any)
		key, _ := c["key"].(string)
		if def, ok := registry.Lookup(key); !ok || def.Sensitive {
			if _, has := c["value"]; has {
				c["value"] = "masked"
			}
		}
	}
	out, _ := json.Marshal(in) // maps of JSON values always marshal
	return out
}

func changeRefusal(err error) (refused, bool) {
	p, ok := errors.AsType[*changes.Problem](err)
	if !ok {
		return refused{}, false
	}
	status := map[string]int{"not_found": http.StatusNotFound, "decided": http.StatusConflict, "stale": http.StatusConflict,
		"own_change": http.StatusForbidden, "forbidden": http.StatusForbidden, "reason_required": http.StatusUnprocessableEntity,
		"invalid": http.StatusUnprocessableEntity}[p.Code]
	if status == 0 {
		return refused{}, false
	}
	return refused{status: status, body: Error{Error: p.Code, Message: p.Message}}, true
}

func (r refused) VisitListChangeRequestsResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitGetChangeRequestResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitApproveChangeRequestResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitRejectChangeRequestResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitWithdrawChangeRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitReviewChangeRequestResponse(w http.ResponseWriter) error   { return r.write(w) }

// readsEveryChange reports whether the caller reads policies everywhere,
// and so every change request; anyone else sees their own.
func (s *Server) readsEveryChange(ctx context.Context) (identity.Session, bool, error) {
	me, held, err := s.actor(ctx)
	return me, err == nil && held.Authorize("policies.read", roles.Resource{}).Allowed, err
}

// ListChangeRequests lists a queue of change requests.
func (s *Server) ListChangeRequests(ctx context.Context, request ListChangeRequestsRequestObject) (ListChangeRequestsResponseObject, error) {
	me, everywhere, err := s.readsEveryChange(ctx)
	if err != nil {
		return nil, err
	}
	var f changes.Filter
	if request.Params.Status != nil {
		f.Status = string(*request.Params.Status)
	}
	queue := ListChangeRequestsParamsQueueAwaiting
	if request.Params.Queue != nil {
		queue = *request.Params.Queue
	}
	switch {
	case queue == ListChangeRequestsParamsQueueMine || !everywhere:
		f.Author = me.UserID
	case queue == ListChangeRequestsParamsQueueAwaiting:
		f.NotAuthor, f.Status = me.UserID, changes.Pending
	case queue == ListChangeRequestsParamsQueueReview:
		f.NeedsReview = true
	}
	list, err := s.changes.List(ctx, f, 200)
	if err != nil {
		return nil, err
	}
	viewer := s.changeViewer(ctx)
	out := make([]ChangeRequest, 0, len(list))
	for _, cr := range list {
		out = append(out, viewer.row(cr))
	}
	return ListChangeRequests200JSONResponse{ChangeRequests: out}, withTickets(ctx, s, ticketing.ChangeRequest, out, changeTicket)
}

// GetChangeRequest shows one change request.
func (s *Server) GetChangeRequest(ctx context.Context, request GetChangeRequestRequestObject) (GetChangeRequestResponseObject, error) {
	me, everywhere, err := s.readsEveryChange(ctx)
	if err != nil {
		return nil, err
	}
	cr, err := s.changes.Get(ctx, request.Change.String())
	if err == nil && !everywhere && cr.AuthorID != me.UserID {
		err = changes.ErrNotFound // not theirs to know of
	}
	if r, ok := changeRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	row, err := withTicket(ctx, s, ticketing.ChangeRequest, s.changeRow(ctx, cr), changeTicket)
	return GetChangeRequest200JSONResponse(row), err
}

// WithdrawChangeRequest takes back the caller's own pending request.
func (s *Server) WithdrawChangeRequest(ctx context.Context, request WithdrawChangeRequestRequestObject) (WithdrawChangeRequestResponseObject, error) {
	me, _ := currentSession(ctx)
	id := request.Change.String()
	err := s.changes.Withdraw(ctx, id, me.UserID)
	if r, ok := changeRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	cr, err := s.changes.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	s.record(ctx, changeEvent("change_request.withdraw", cr))
	return WithdrawChangeRequest200JSONResponse(s.changeRow(ctx, cr)), nil
}

// RejectChangeRequest turns a pending request down.
func (s *Server) RejectChangeRequest(ctx context.Context, request RejectChangeRequestRequestObject) (RejectChangeRequestResponseObject, error) {
	me, _ := currentSession(ctx)
	id := request.Change.String()
	if no, err := s.inTicket(ctx, ticketing.ChangeRequest, id); no != nil || err != nil {
		return no, err
	}
	comment, err := changes.CheckText("a comment for the author", request.Body.Comment, true)
	if r, ok := changeRefusal(err); ok {
		return r, nil
	}
	cr, no, err := s.rejectChange(ctx, id, me.UserID, comment)
	if no != nil || err != nil {
		return no, err
	}
	return RejectChangeRequest200JSONResponse(s.changeRow(ctx, cr)), nil
}

func (s *Server) rejectChange(ctx context.Context, id, by, comment string) (changes.Request, *refused, error) {
	err := s.changes.InTx(ctx, func(ctx context.Context) error {
		open, err := s.changes.Open(ctx, id, by)
		if p, ok := errors.AsType[*changes.Problem](err); err != nil && (!ok || p.Code != "stale") {
			return err // a stale request can still be turned down
		}
		return s.changes.Decide(ctx, open, changes.Rejected, by, comment, "", nil)
	})
	if r, ok := changeRefusal(err); ok {
		return changes.Request{}, &r, nil
	}
	if err != nil {
		return changes.Request{}, nil, err
	}
	cr, err := s.changes.Get(ctx, id)
	if err != nil {
		return cr, nil, err
	}
	s.record(ctx, changeEvent("change_request.reject", cr))
	s.tellAuthor(ctx, cr, "Your change was rejected", "warning")
	return cr, nil, nil
}

// ReviewChangeRequest records a second person's look at a change that
// applied without one.
func (s *Server) ReviewChangeRequest(ctx context.Context, request ReviewChangeRequestRequestObject) (ReviewChangeRequestResponseObject, error) {
	me, _ := currentSession(ctx)
	id := request.Change.String()
	comment := ""
	if request.Body != nil && request.Body.Comment != nil {
		comment = *request.Body.Comment
	}
	comment, err := changes.CheckText("a comment", comment, false)
	if err == nil {
		err = s.changes.Review(ctx, id, me.UserID, comment)
	}
	if r, ok := changeRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	cr, err := s.changes.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	s.record(ctx, changeEvent("change_request.review", cr))
	return ReviewChangeRequest200JSONResponse(s.changeRow(ctx, cr)), nil
}

// ApproveChangeRequest applies a pending request in its author's name.
func (s *Server) ApproveChangeRequest(ctx context.Context, request ApproveChangeRequestRequestObject) (ApproveChangeRequestResponseObject, error) {
	me, _ := currentSession(ctx)
	id := request.Change.String()
	comment := ""
	if request.Body != nil && request.Body.Comment != nil {
		comment = *request.Body.Comment
	}
	comment, err := changes.CheckText("a comment", comment, false)
	if r, ok := changeRefusal(err); ok {
		return r, nil
	}
	if no, err := s.inTicket(ctx, ticketing.ChangeRequest, id); no != nil || err != nil {
		return no, err
	}
	cr, no, err := s.applyChange(ctx, id, me.UserID, comment)
	if no != nil || err != nil {
		return no, err
	}
	return ApproveChangeRequest200JSONResponse(s.changeRow(ctx, cr)), nil
}

// applyChange approves a pending request as by, and applies it.
func (s *Server) applyChange(ctx context.Context, id, by, comment string) (changes.Request, *refused, error) {
	// stale is set when the request can no longer apply as written. That is
	// stored after the transaction is undone, and answered with 409.
	var stale string
	var refusal json.RawMessage
	err := s.changes.InTx(ctx, func(in context.Context) error {
		cr, err := s.changes.Open(in, id, by)
		if err != nil {
			return err
		}
		g, known := governedOperations[cr.Operation]
		name, status, login, err := s.changes.Author(in, cr.AuthorID)
		switch {
		case errors.Is(err, changes.ErrNotFound) || err == nil && status != "active":
			stale = "Its author's account is no longer active."
		case err != nil:
			return err
		case !known:
			stale = "This version of Iglu no longer has the operation it runs."
		}
		if stale == "" {
			self, err := s.forSelf(in, cr, by)
			if err != nil {
				return err
			}
			if self {
				return &changes.Problem{Code: "own_change", Message: "You cannot approve a role for yourself. Another approver has to."}
			}
		}
		if stale != "" {
			return errStale
		}
		// In the author's name, with the roles they could switch on: they
		// proposed it with the role active, and an approval may take
		// longer than an activation lasts (D-202).
		rp := replay{session: identity.Session{UserID: cr.AuthorID, DisplayName: name, Email: login,
			AuthProvider: identity.Provider(cr.AuthorProvider), AuthenticatedAt: time.Now()}, later: new([]func(string) error)}
		as := roles.AsActivated(in)
		path := cr.Path
		if u, err := url.ParseRequestURI(cr.Path); err == nil {
			path = u.Path
		}
		if now := s.viewOf(as, rp, g, path, cr.Body); changedSince(cr.Before, cr.After, now) {
			stale = "What it changes has changed since it was proposed."
			return errStale
		}
		rec := s.run(as, rp, cr.Method, cr.Path, cr.Body)
		if !rec.ok() {
			stale, refusal = "Iglu now refuses this change.", json.RawMessage(rec.body.Bytes())
			var e Error
			if json.Unmarshal(refusal, &e) == nil && e.Message != "" {
				stale += " " + e.Message
			}
			return errStale
		}
		after, target := s.afterOf(as, rp, g, path, cr.Body, rec, cr.TargetID)
		// An import has no object of its own to look at before it runs: its
		// answer lists what it did, and that has to be what was approved.
		if cr.Kind == "config_import" && !sameJSON(cr.After, after) {
			stale = "The import would no longer do what was proposed."
			return errStale
		}
		if err := s.changes.Decide(in, cr, changes.Applied, by, comment, target, after); err != nil {
			return err
		}
		cr.TargetID = target
		if err := errors.Join(s.changes.Stamp(in, cr), s.keepVersion(in, cr.Kind, target, after, rec.body.Bytes(), cr.ID, cr.AuthorID), rp.keepAll(cr.ID)); err != nil {
			return err
		}
		s.record(in, changeEvent("change_request.approve", cr))
		return nil
	})
	if errors.Is(err, errStale) {
		if err := s.changes.MarkStale(ctx, id, stale); err != nil {
			return changes.Request{}, nil, err
		}
		r := refused{status: http.StatusConflict, body: Error{Error: "stale", Message: "This change request is stale. " + stale + " Its author has to withdraw it and propose the change again."}}
		if len(refusal) > 0 {
			var detail any
			_ = json.Unmarshal(refusal, &detail) // our own error body
			r.details = map[string]any{"refusal": detail}
		}
		if cr, err := s.changes.Get(ctx, id); err == nil {
			s.tellAuthor(ctx, cr, "Your change can no longer be applied", "warning")
		}
		return changes.Request{}, &r, nil
	}
	if r, ok := changeRefusal(err); ok {
		return changes.Request{}, &r, nil
	}
	if err != nil {
		return changes.Request{}, nil, err
	}
	s.committed(ctx)
	cr, err := s.changes.Get(ctx, id)
	if err != nil {
		return cr, nil, err
	}
	s.tellAuthor(ctx, cr, "Your change was approved and applied", "")
	return cr, nil, nil
}

// errStale leaves applyChange's transaction when the request
// cannot apply as written.
var errStale = errors.New("api: the change request is stale")

// forSelf reports whether a request gives a role to the person userID,
// directly or through a group they belong to, or brings them into a group
// that has one: by a Microsoft group link, by nesting a group they are in, or
// by adding them (spec §4.1: "The approver must not be the beneficiary").
func (s *Server) forSelf(ctx context.Context, cr changes.Request, userID string) (bool, error) {
	var in struct {
		PrincipalType string   `json:"principal_type"`
		PrincipalID   string   `json:"principal_id"`
		Provider      string   `json:"provider"`
		Ref           string   `json:"ref"`
		Parents       []string `json:"parents"`
		Users         []string `json:"users"`
		Format        string   `json:"format"`
		Text          string   `json:"text"`
		Apply         bool     `json:"apply"`
	}
	if json.Unmarshal(cr.Body, &in) != nil {
		return false, nil
	}
	var user, group pgtype.UUID
	if user.Scan(userID) != nil {
		return false, nil
	}
	q := store.New(s.export.Pool)
	// counts says whether the approver already counts in a group for roles.
	counts := func(id pgtype.UUID) (bool, error) {
		g, err := q.IgluGroupForRoles(ctx, store.IgluGroupForRolesParams{Giver: user, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil // the replay refuses a group that is gone
		}
		return g.GiverIn, err
	}
	if cr.Operation == "CreateRoleAssignment" {
		switch in.PrincipalType {
		case "user":
			return strings.EqualFold(in.PrincipalID, userID), nil
		case "entra_group":
			return q.HoldsEntraGroup(ctx, store.HoldsEntraGroupParams{UserID: user, GroupID: in.PrincipalID})
		case "iglu_group":
			if group.Scan(in.PrincipalID) != nil {
				return false, nil
			}
			return counts(group)
		}
		return false, nil
	}

	path, err := url.Parse(cr.Path)
	if err != nil || group.Scan(segment(path.Path, 4)) != nil {
		return false, nil //nolint:nilerr // not a change to one group
	}
	// joins are the groups the approver would start to count in.
	var joins []pgtype.UUID
	in4, err := counts(group)
	if err != nil {
		return false, err
	}
	switch cr.Operation {
	case "AddGroupLink":
		if !in4 && in.Provider == "microsoft" { // only Microsoft links give roles
			held, err := q.HoldsEntraGroup(ctx, store.HoldsEntraGroupParams{UserID: user, GroupID: in.Ref})
			if err != nil {
				return false, err
			}
			if held {
				joins = []pgtype.UUID{group}
			}
		}
	case "ChangeGroup":
		if in4 {
			above, err := q.GroupsAbove(ctx, []pgtype.UUID{group})
			if err != nil {
				return false, err
			}
			for _, p := range in.Parents {
				var id pgtype.UUID
				if id.Scan(p) == nil && !slices.Contains(above, id.String()) {
					joins = append(joins, id)
				}
			}
		}
	case "AddGroupMembers":
		if !in4 && slices.ContainsFunc(in.Users, func(u string) bool { return strings.EqualFold(u, userID) }) {
			joins = []pgtype.UUID{group}
		}
	case "ImportGroupMembers":
		if !in4 && in.Apply {
			rows, _, err := s.groups.Import(ctx, group.String(), userID, in.Format, in.Text, nil, false)
			var problem *groups.Problem
			if errors.As(err, &problem) {
				return false, nil // the replay refuses it too
			} else if err != nil {
				return false, err
			}
			if slices.ContainsFunc(rows, func(r groups.ImportRow) bool { return r.Status == "ok" && r.User.ID == userID }) {
				joins = []pgtype.UUID{group}
			}
		}
	}
	if len(joins) == 0 {
		return false, nil
	}
	given, err := q.RolesGivenToGroupsOrAbove(ctx, store.RolesGivenToGroupsOrAboveParams{Groups: joins, At: pgtype.Timestamptz{Time: time.Now(), Valid: true}})
	return len(given) > 0, err
}

// changedSince reports whether someone else changed what a request changes:
// the parts of the object that differ between before and after no longer
// hold their before value. The rest of the object may have moved on.
func changedSince(before, after, now json.RawMessage) bool {
	var b, a, n any
	_ = json.Unmarshal(before, &b) // empty: no object, which is nil
	_ = json.Unmarshal(after, &a)
	_ = json.Unmarshal(now, &n)
	bm, bok := b.(map[string]any)
	am, aok := a.(map[string]any)
	nm, nok := n.(map[string]any)
	if !bok || !aok || !nok {
		return !reflect.DeepEqual(b, n)
	}
	for key, was := range bm {
		if !reflect.DeepEqual(was, am[key]) && !reflect.DeepEqual(was, nm[key]) {
			return true
		}
	}
	for key := range am {
		if _, had := bm[key]; !had {
			if _, has := nm[key]; has {
				return true
			}
		}
	}
	return false
}

// tellAuthor tells a request's author what became of it.
func (s *Server) tellAuthor(ctx context.Context, cr changes.Request, title, severity string) {
	if cr.AuthorID == "" {
		return
	}
	n := notify.Notice{Kind: notify.ChangeRequestDecided, Title: title, Body: changeSummary(cr), Link: "/admin/changes", Severity: severity}
	switch {
	case cr.StaleReason != "" && cr.Status == changes.Pending:
		n.Body += " " + cr.StaleReason + " Withdraw it and propose the change again."
	case cr.DecisionComment != "":
		n.Body += " " + cr.DecidedBy + " wrote: " + cr.DecisionComment
	}
	s.tell(ctx, []string{cr.AuthorID}, n)
}

// isAdmin reports whether the session holds the built-in admin role for the
// whole organisation: emergency changes are theirs alone (spec §13.1).
func (s *Server) isAdmin(ctx context.Context, session identity.Session) (bool, error) {
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return false, err
	}
	return globalAdmin(held), nil
}

// globalAdmin says whether the built-in admin role for the whole organisation
// is among what is held, which an emergency change needs (spec §13.1).
func globalAdmin(held roles.Permissions) bool {
	return slices.ContainsFunc(held.Grants, func(g roles.Grant) bool { return g.Role == "admin" && g.Scope.Type == roles.ScopeGlobal })
}
