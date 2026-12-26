package api

import (
	"context"
	"errors"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"log/slog"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// adminOperations names the permission each /api/admin operation needs. The
// guard checks it before the handler runs, and refuses an admin operation
// that is not listed here, so a new admin route is closed until someone
// decides who may use it (spec §4.1: routes never check roles by name).
// alsoAllowed names a second permission that admits an operation, where the
// spec opens it to roles that do not share one: quarantine is for security,
// helpdesk or admin (§15.2), and helpdesk holds igloos.control.
var alsoAllowed = map[string]roles.Permission{
	"QuarantineIgloo":      "igloos.control",
	"QuarantineUserIgloos": "igloos.control",
	"ListQuarantined":      "igloos.control",
	"ListUsageRates":       "rates.propose", // who sets rates may read them
	"GetBudget":            "usage.read_all",
	"SearchScimGroups":     "roles.assign", // its picker is for both
}

var adminOperations = map[string]roles.Permission{ //nolint:gosec // G101: operation names such as ExportCatalogSecret, not credentials
	"GetHome":               "settings.manage",
	"GetHomeFeatures":       "settings.manage",
	"SetHomeFeatures":       "settings.manage",
	"SetHomePasscode":       "settings.manage",
	"GetHomeBackup":         "settings.manage",
	"SetHomeBackup":         "settings.manage",
	"ListHomeLostIgloos":    "settings.manage",
	"RestoreHomeLostIgloos": "settings.manage",
	"DownloadHomeBackup":    "settings.manage",
	"GetHomeHttps":          "settings.manage",
	"MakeHomeHttps":         "settings.manage",
	"SetHomeHttps":          "settings.manage",
	"LookAtHomeProxmox":     "settings.manage",
	"SetHomeProxmox":        "settings.manage",
	"SetHomeGithub":         "settings.manage",
	"RemoveHomeGithub":      "settings.manage",
	"ListAuditEvents":       "audit.read",
	"ExportAuditEvents":     "audit.export",
	"VerifyAuditChain":      "audit.read",
	"ListCommandEvents":     "command_audit.read",
	"ListCommandIgloos":     "command_audit.read",
	"ListDesktopRecordings": "command_audit.read",
	"PlayDesktopRecording":  "command_audit.read",
	"ListCommandRequests":   "command_audit.read",
	"DecideCommandRequest":  "command_audit.read",
	"ListRoles":             "roles.read",
	"GetRole":               "roles.read",
	"ListPermissions":       "roles.read",
	"CreateRole":            "roles.manage",
	"ChangeRole":            "roles.manage",
	"GetRoleImpact":         "roles.manage",
	"DeleteRole":            "roles.manage",

	"ListRoleAssignments":  "roles.read",
	"CreateRoleAssignment": "roles.assign",
	"DeleteRoleAssignment": "roles.assign",
	// Check access needs to find a person too, so reading roles is enough.
	"FindPeopleForRoles": "roles.read",
	"GetRoleMapStatus":   "roles.read",

	"ListAdmins":        "roles.read",
	"ListAdminWarnings": "roles.read",
	"GetSystemStatus":   "system.read",
	"GetLiveSnapshot":   "ops.live.view",
	"GetLiveSocket":     "ops.live.view",
	"GetLiveStream":     "ops.live.view",
	"SendIglooMessage":  "igloos.control",
	// Building a person's saved igloo for them (spec §13.4).
	"ListUserIglooDefinitions":     "igloos.control",
	"ProvisionUserIglooDefinition": "igloos.control",
	"StreamWorkspaceLogs":          "ops.logs.read_workspace",
	"StreamIglooStats":             "ops.live.view",
	"GetCapacity":                  "ops.live.view",
	"CancelQueuedIgloo":            "ops.queue.manage",
	"PromoteQueuedIgloo":           "ops.queue.manage",
	"GetIglooProcesses":            "ops.logs.read_workspace",
	"GetIglooLiveDetail":           "ops.live.view",
	"GetIglooPorts":                "ops.live.view",
	"ListPlatformLogs":             "ops.logs.read",
	"ListEgressLogs":               "ops.logs.read",
	"ListDataLogs":                 "ops.logs.read",
	"ListEdgeLogs":                 "ops.logs.read",
	"ListAuditLogLines":            "audit.read",
	// Orphan containers are the cluster's business, not a person's.
	"ListIglooOrphans":      "cluster.manage",
	"ListClusterNodes":      "ops.live.view",
	"ListGpus":              "ops.live.view",
	"ChangeGpu":             "cluster.manage",
	"ChangeClusterNode":     "cluster.manage",
	"DrainClusterNode":      "cluster.manage",
	"ReturnClusterNode":     "cluster.manage",
	"ListClusterNodeIgloos": "cluster.manage",
	"RecoverClusterNode":    "cluster.manage",
	"RecoverIgloo":          "cluster.manage",
	"GetBackupCoverage":     "backups.manage",
	"StartRestoreDrill":     "backups.manage",
	"GetDrTargets":          "backups.manage",
	"SetDrTargets":          "settings.manage",
	"GetUpgradeCheck":       "upgrades.manage",
	"ListFeatureFlags":      "upgrades.manage",
	"SetFeatureFlag":        "upgrades.manage",
	"ListAgentRollouts":     "upgrades.manage",
	"StartAgentRollout":     "upgrades.manage",
	"PauseAgentRollout":     "upgrades.manage",
	"ResumeAgentRollout":    "upgrades.manage",
	// Signing someone out everywhere is part of what users.suspend allows.
	"RevokeAdminSessions": "users.suspend",
	"ListUsers":           "users.read",
	"SignOutUser":         "users.suspend",
	"SuspendUser":         "users.suspend",
	"ReinstateUser":       "users.suspend",
	"MergeUser":           "users.merge",
	"UnlinkUserIdentity":  "users.merge", // it is what a merge may need first
	"CheckAccess":         "roles.read",

	"GetSettingsRegistry": "system.read",
	"ListPolicyFields":    "policies.read",
	"ListSettings":        "system.read",
	"GetSystemSettings":   "system.read",
	"ChangeSettings":      "settings.manage",

	"ListGroups":            "groups.read",
	"GetGroup":              "groups.read",
	"ListGroupMembers":      "groups.read",
	"CreateGroup":           "groups.manage",
	"ChangeGroup":           "groups.manage",
	"DeleteGroup":           "groups.manage",
	"AddGroupMembers":       "groups.members.manage",
	"ImportGroupMembers":    "groups.members.manage",
	"RemoveGroupMember":     "groups.members.manage",
	"SetGroupOwners":        "groups.manage",
	"GetGroupQuotas":        "groups.read",
	"PutGroupQuotas":        "groups.manage",
	"ListGroupQuotas":       "groups.read",
	"ListGroupIgloos":       "groups.read",
	"GetGroupQuotaHistory":  "groups.read",
	"AskToFinishGroupIgloo": "groups.manage",
	"SaveStopGroupIgloo":    "groups.manage",
	"AddGroupLink":          "groups.manage",
	"RemoveGroupLink":       "groups.manage",

	// A policy is the same wherever it is attached, so reading one needs
	// policies.read anywhere and writing one needs policies.propose for the
	// whole organisation; attaching is checked against the group.
	"ListPolicies":                "policies.read",
	"GetPolicy":                   "policies.read",
	"CreatePolicy":                "policies.propose",
	"ChangePolicy":                "policies.propose",
	"DeletePolicy":                "policies.propose",
	"ListGroupPolicies":           "policies.read",
	"GetGroupEffectiveSettings":   "policies.read",
	"AttachGroupPolicy":           "policies.propose",
	"SetGroupPolicies":            "policies.propose",
	"DetachGroupPolicy":           "policies.propose",
	"GetSettingUsage":             "policies.read",
	"ListOverrides":               "policies.read",
	"GetOverride":                 "policies.read",
	"PutOverride":                 "policies.propose",
	"SetStatusOverride":           "status.manage",
	"ListStatusOverrides":         "status.manage",
	"ListStatusIncidents":         "status.manage",
	"ListAdminFreezes":            "ops.freeze",
	"CreateFreeze":                "ops.freeze",
	"LiftFreeze":                  "ops.freeze",
	"ListEmergencyStops":          "ops.emergency_stop",
	"PreviewEmergencyStop":        "ops.emergency_stop",
	"CreateEmergencyStop":         "ops.emergency_stop",
	"GetEmergencyStop":            "ops.emergency_stop",
	"RestoreEmergencyStopNetwork": "ops.emergency_stop",
	"ListQuarantined":             "igloos.quarantine",
	"QuarantineIgloo":             "igloos.quarantine",
	"QuarantineUserIgloos":        "igloos.quarantine",
	"ReleaseIgloo":                "igloos.quarantine",
	"ExportForensicBundle":        "forensics.export",
	"ListIglooFiles":              "forensics.export",
	"ReadIglooFile":               "forensics.export",
	"DestroyIgloo":                "igloos.quarantine",
	"SetQuotaExclusion":           "igloos.quarantine",
	"OfferTransferAsAdmin":        "igloos.transfer_any",
	"ExportIglooAsAdmin":          "igloos.support_access",
	"ExportFullIgloo":             "igloos.export_any",
	"ListIglooExports":            "igloos.export_any",
	"ImportIglooExport":           "igloos.export_any",
	"DeleteIglooExport":           "igloos.export_any",
	"SetLegalHold":                "igloos.legal_hold",
	"RemoveLegalHold":             "igloos.legal_hold",
	"StartSupportAccess":          "igloos.support_access",
	"ListProblemReports":          "igloos.support_access",
	"GetProblemReport":            "igloos.support_access",
	"CloseProblemReport":          "igloos.support_access",
	"CreateStatusIncident":        "status.manage",
	"ChangeStatusIncident":        "status.manage",
	"ClearStatusOverride":         "status.manage",
	"DeleteOverride":              "policies.propose",
	"SetGroupValue":               "policies.propose",
	"ListAdminSites":              "hosting.read_all",
	"NarrowSite":                  "hosting.revoke_any",
	"AdminRevokeSite":             "hosting.revoke_any",
	"SuspendSite":                 "hosting.revoke_any",
	"UnsuspendSite":               "hosting.revoke_any",
	"InspectSite":                 "hosting.inspect",
	"ListSiteNames":               "hosting.names.manage",
	"ReserveSiteName":             "hosting.names.manage",
	"ReleaseSiteName":             "hosting.names.manage",

	// Whoever reads policies reads the changes proposed to them; everyone
	// else with an admin screen sees and withdraws their own. Approving is
	// for the whole organisation only.
	"ListChangeRequests":    "policies.read",
	"GetChangeRequest":      "policies.read",
	"WithdrawChangeRequest": "policies.read",
	"ApproveChangeRequest":  "changes.approve",
	"RejectChangeRequest":   "changes.approve",
	"ReviewChangeRequest":   "changes.approve",
	// History is shown only with the right to see the object as well, and a
	// roll back is sent to the object's change route, which checks its own
	// permission (D-207).
	"ListObjectVersions":    "policies.read",
	"GetObjectVersion":      "policies.read",
	"RollBackObjectVersion": "policies.read",

	"ListAccessReviews":             "reviews.manage",
	"CreateAccessReview":            "reviews.manage",
	"GetAccessReview":               "reviews.manage",
	"GetAccessReviewReport":         "reviews.manage",
	"ExportConfig":                  "config.export",
	"ValidateConfigImport":          "config.import",
	"ValidateStarterSet":            "config.import",
	"GetSetup":                      "settings.manage",
	"SetSetupStep":                  "settings.manage",
	"TestWebZone":                   "settings.manage",
	"GetCompanySignIn":              "settings.manage",
	"GetSignInTest":                 "system.read",
	"GetScimDirectory":              "system.read",
	"SearchScimGroups":              "groups.manage",
	"CreateScimToken":               "settings.manage",
	"RevokeScimToken":               "settings.manage",
	"StartSignInTest":               "settings.manage",
	"ImportConfig":                  "config.import",
	"GetConfigBackups":              "config.export",
	"GetStorageEncryption":          "system.read",
	"CheckStorageEncryption":        "settings.manage",
	"GetConfigGit":                  "config.export",
	"ProposeConfigFromGit":          "config.import",
	"ExportSettingsCategory":        "config.export",
	"ExportPolicy":                  "config.export",
	"ExportGroup":                   "config.export",
	"ExportRole":                    "config.export",
	"ExportRoleAssignments":         "config.export",
	"ExportEgressSet":               "config.export",
	"ExportDataSource":              "config.export",
	"ExportPackageRegistry":         "config.export",
	"ExportPackageProfile":          "config.export",
	"ExportCABundle":                "config.export",
	"ExportCodeQualityProfile":      "config.export",
	"ExportAIProvider":              "config.export",
	"ExportDLPPattern":              "config.export",
	"ExportCatalogSecret":           "config.export",
	"ExportTemplate":                "config.export",
	"ExportAccessReview":            "config.export",
	"ExportNamingRule":              "config.export",
	"ExportBranchProtectionProfile": "config.export",
	"ExportRepoLocation":            "config.export",
	"ExportRepoTemplate":            "config.export",
	"ExportTutorial":                "config.export",
	"ExportPendingUser":             "config.export",

	// Policy editors choose egress sets, which hold only domain names.
	"ListBarrierCrossings":          "barriers.cross_approve",
	"ExportBarrierCrossings":        "barriers.cross_approve",
	"DecideBarrierCrossing":         "barriers.cross_approve",
	"CreateBarrierCrossing":         "barriers.manage",
	"ListBarriers":                  "barriers.manage",
	"GetBarrier":                    "barriers.manage",
	"GetBarrierMembers":             "barriers.manage",
	"ListBarrierSuspensions":        "barriers.manage",
	"ListBarrierEvents":             "barriers.manage",
	"CreateBarrier":                 "barriers.manage",
	"ChangeBarrier":                 "barriers.manage",
	"ListEgressSets":                "policies.read",
	"GetEgressSet":                  "policies.read",
	"CreateEgressSet":               "catalog.egress.manage",
	"ChangeEgressSet":               "catalog.egress.manage",
	"DeleteEgressSet":               "catalog.egress.manage",
	"ListNamingRules":               "policies.read",
	"GetNamingRule":                 "policies.read",
	"CreateNamingRule":              "catalog.projects.manage",
	"ChangeNamingRule":              "catalog.projects.manage",
	"DeleteNamingRule":              "catalog.projects.manage",
	"ListBranchProtectionProfiles":  "policies.read",
	"GetBranchProtectionProfile":    "policies.read",
	"CreateBranchProtectionProfile": "catalog.projects.manage",
	"ChangeBranchProtectionProfile": "catalog.projects.manage",
	"DeleteBranchProtectionProfile": "catalog.projects.manage",
	"ListRepoLocations":             "policies.read",
	"GetRepoLocation":               "policies.read",
	"CreateRepoLocation":            "catalog.projects.manage",
	"ChangeRepoLocation":            "catalog.projects.manage",
	"DeleteRepoLocation":            "catalog.projects.manage",
	"ListRepoTemplates":             "policies.read",
	"GetRepoTemplate":               "policies.read",
	"CreateRepoTemplate":            "catalog.projects.manage",
	"ChangeRepoTemplate":            "catalog.projects.manage",
	"DeleteRepoTemplate":            "catalog.projects.manage",
	"UploadRepoTemplateArchive":     "catalog.projects.manage",

	// Policy editors choose templates; a version's row holds no key.
	"ListTemplates":                "policies.read",
	"SetTemplateStatus":            "catalog.templates.manage",
	"DeleteAnyTeamTemplateVersion": "catalog.templates.manage",

	// Policy editors choose runtime versions; a row holds checksums, not artifacts.
	"ListRuntimes":         "policies.read",
	"SetRuntimeStatus":     "settings.manage",
	"ImportRuntime":        "settings.manage",
	"AddRuntimeMetadata":   "settings.manage",
	"CheckRuntimeUpdates":  "settings.manage",
	"GetRuntimeReport":     "igloos.read_all",
	"GetCodeQualityReport": "igloos.read_all",
	"GetDownloadReport":    "igloos.read_all",
	"ListRuntimeRollouts":  "policies.read",
	"PauseRuntimeRollout":  "settings.manage",
	"ResumeRuntimeRollout": "settings.manage",

	// Registries hold addresses and the names of secrets, never secrets.
	"ListPackageRegistries": "policies.read",
	"GetPackageRegistry":    "policies.read",
	"CreatePackageRegistry": "catalog.registries.manage",
	"ChangePackageRegistry": "catalog.registries.manage",
	"DeletePackageRegistry": "catalog.registries.manage",
	"TestPackageRegistry":   "catalog.registries.manage",
	"TestDataSource":        "catalog.data.manage",
	"ListCABundles":         "policies.read",
	"GetCABundle":           "policies.read",
	"CreateCABundle":        "catalog.registries.manage",
	"ChangeCABundle":        "catalog.registries.manage",
	"DeleteCABundle":        "catalog.registries.manage",
	"ListCatalogSecrets":    "policies.read",
	"GetCatalogSecret":      "policies.read",
	"CreateCatalogSecret":   "catalog.secrets.manage",
	"ChangeCatalogSecret":   "catalog.secrets.manage",
	"DeleteCatalogSecret":   "catalog.secrets.manage",

	// Data sources hold addresses and the names of secrets, never secrets;
	// policy editors name them in data access rules (spec §8.3).
	"ListDataSources":          "policies.read",
	"GetDataSource":            "policies.read",
	"CreateDataSource":         "catalog.data.manage",
	"ChangeDataSource":         "catalog.data.manage",
	"DeleteDataSource":         "catalog.data.manage",
	"GetDataAccessReport":      "data.report.read",
	"ListPackageProfiles":      "policies.read",
	"GetPackageProfile":        "policies.read",
	"GetPackageProfileFiles":   "policies.read",
	"CreatePackageProfile":     "catalog.registries.manage",
	"ChangePackageProfile":     "catalog.registries.manage",
	"DeletePackageProfile":     "catalog.registries.manage",
	"ListCodeQualityProfiles":  "policies.read",
	"GetCodeQualityProfile":    "policies.read",
	"CreateCodeQualityProfile": "settings.manage",
	"ChangeCodeQualityProfile": "settings.manage",
	"ListAIProviders":          "policies.read",
	"GetAIProvider":            "policies.read",
	"GetAIUsage":               "igloos.read_all",
	"GetChargeback":            "usage.read_all",
	"ListUsageRates":           "usage.read_all",
	"AddUsageRates":            "rates.propose",
	"RemoveUsageRates":         "rates.propose",
	"ListBudgets":              "budgets.manage",
	"GetBudget":                "budgets.manage",
	"PutBudget":                "budgets.manage",
	"AskBudgetTopUp":           "budgets.manage",
	"DecideBudgetTopUp":        "budgets.manage",
	"ListPendingUsers":         "users.preprovision",
	"GetPendingUser":           "users.preprovision",
	"PreviewPendingFirstDay":   "users.preprovision",
	"PreviewUserFirstDay":      "users.read",
	"ExportPersonalData":       "privacy.manage",
	"AskForCommands":           "privacy.manage",
	"GetCommandRequest":        "privacy.manage",
	"CheckErasure":             "privacy.manage",
	"ErasePerson":              "privacy.manage",
	"ListErasures":             "privacy.manage",
	"ListPurgeRuns":            "privacy.manage",
	"CreatePendingUser":        "users.preprovision",
	"ChangePendingUser":        "users.preprovision",
	"RevokePendingUser":        "users.preprovision",
	"LookUpPendingUser":        "users.preprovision",
	"MessagePendingUserTicket": "users.preprovision",
	"InvitePendingMember":      "users.preprovision",
	"RemovePendingMember":      "users.preprovision",
	"ImportPendingUsers":       "users.preprovision",
	"CreateAIProvider":         "catalog.ai.manage",
	"ChangeAIProvider":         "catalog.ai.manage",
	"ListTicketConnections":    "integrations.manage",
	"GetTicketConnection":      "integrations.manage",
	"CreateTicketConnection":   "integrations.manage",
	"ChangeTicketConnection":   "integrations.manage",
	"TestTicketConnection":     "integrations.manage",
	"ListTicketRetryQueue":     "integrations.manage",
	"RetryTicket":              "integrations.manage",
	"ListTicketMappings":       "integrations.manage",
	"GetTicketMapping":         "integrations.manage",
	"PutTicketMapping":         "integrations.manage",
	"PreviewTicketMapping":     "integrations.manage",
	"GetLearningReport":        "learning.report",
	"ListAdminTutorials":       "learning.manage",
	"PreviewTutorial":          "learning.manage",
	"GetAdminTutorial":         "learning.manage",
	"CreateTutorial":           "learning.manage",
	"UploadTutorialImage":      "learning.manage",
	"ChangeTutorial":           "learning.manage",
	"DeleteTutorial":           "learning.manage",
	"ListDLPPatterns":          "policies.read",
	"GetDLPPattern":            "policies.read",
	"CreateDLPPattern":         "catalog.dlp.manage",
	"ChangeDLPPattern":         "catalog.dlp.manage",
	"ListAlerts":               "alerts.read",
	"GetAlert":                 "alerts.read",
	"ListAlertAssignees":       "alerts.manage",
	"AcknowledgeAlert":         "alerts.manage",
	"AssignAlert":              "alerts.manage",
	"ResolveAlert":             "alerts.manage",
	"MarkAlertFalsePositive":   "alerts.manage",
	"ListAnomalyRules":         "alerts.read",
	"GetAnomalyRule":           "alerts.read",
	"CreateAnomalyRule":        "alerts.manage",
	"ChangeAnomalyRule":        "alerts.manage",
	"DeleteAnomalyRule":        "alerts.manage",
	"ExportAnomalyRule":        "config.export",
	"ExportTicketConnection":   "config.export",
	"ExportTicketMapping":      "config.export",
}

// reachLists are the lists that show each caller what their role reaches,
// so holding the permission for any part of the organisation opens them.
// Setting definitions are the same for everyone and hold no values. A new
// group is nowhere until its body says where, so CreateGroup checks that itself.
// A policy holds the same values wherever it is attached.
var reachLists = map[string]bool{"SearchScimGroups": true, "ListUsers": true, "ListPolicyFields": true, "GetSettingsRegistry": true, "ListGroups": true, "CreateGroup": true,
	"ListPolicies": true, "GetPolicy": true, "ListEgressSets": true, "GetEgressSet": true,
	"ListPackageRegistries": true, "GetPackageRegistry": true, "ListCABundles": true, "GetCABundle": true,
	"ListCatalogSecrets": true, "GetCatalogSecret": true,
	"ListDataSources": true, "GetDataSource": true,
	"ListTemplates": true, "ListRuntimes": true, "GetRuntimeReport": true, "ListRuntimeRollouts": true,
	"ListPackageProfiles": true, "GetPackageProfile": true, "GetPackageProfileFiles": true,
	"ListCodeQualityProfiles": true, "GetCodeQualityProfile": true, "ListAIProviders": true, "GetLearningReport": true, "GetAIProvider": true, "GetAIUsage": true, "GetChargeback": true, "ListUsageRates": true, "ListBudgets": true, "ListPendingUsers": true, "GetPendingUser": true, "PreviewPendingFirstDay": true, "CreatePendingUser": true, "ChangePendingUser": true, "RevokePendingUser": true, "LookUpPendingUser": true, "MessagePendingUserTicket": true, "ImportPendingUsers": true, "GetCodeQualityReport": true, "GetDownloadReport": true, "ListDLPPatterns": true, "GetDLPPattern": true, "ListAnomalyRules": true, "GetAnomalyRule": true,
	"ListChangeRequests": true, "GetChangeRequest": true, "WithdrawChangeRequest": true,
	"ListObjectVersions": true, "GetObjectVersion": true, "RollBackObjectVersion": true,
	"GetLiveSnapshot": true, "GetLiveSocket": true, "GetLiveStream": true, "StreamIglooStats": true,
	// One igloo's lines need its owner in reach; everyone's the whole organisation.
	"ListPlatformLogs": true, "ListEgressLogs": true, "ListDataLogs": true, "ListEdgeLogs": true,
	// Alerts show and take what the role covers.
	"ListAlerts": true, "GetAlert": true, "ListAlertAssignees": true, "AcknowledgeAlert": true, "AssignAlert": true, "ResolveAlert": true, "MarkAlertFalsePositive": true,
	// The drawer's row actions check the igloo's owner themselves.
	"GetIglooLiveDetail": true, "GetIglooPorts": true, "GetIglooProcesses": true, "StreamWorkspaceLogs": true, "SendIglooMessage": true,
	// Problem reports show those of the people the role reaches.
	"ListProblemReports": true, "GetProblemReport": true, "CloseProblemReport": true,
	// Capacity lists only the people the role reaches; queue actions check the igloo's owner.
	"GetCapacity": true, "CancelQueuedIgloo": true, "PromoteQueuedIgloo": true,
	"ExportConfig":           true,
	"ExportSettingsCategory": true, "ExportPolicy": true, "ExportGroup": true, "ExportRole": true, "ExportRoleAssignments": true, "ExportEgressSet": true, "ExportDataSource": true, "ExportPackageRegistry": true, "ExportPackageProfile": true, "ExportCABundle": true, "ExportCodeQualityProfile": true, "ExportAIProvider": true, "ExportDLPPattern": true, "ExportAnomalyRule": true, "ExportTicketConnection": true, "ExportTicketMapping": true, "ExportCatalogSecret": true, "ExportTemplate": true, "ExportAccessReview": true,
	"ExportNamingRule": true, "ExportBranchProtectionProfile": true, "ExportRepoLocation": true, "ExportRepoTemplate": true, "ExportTutorial": true, "ExportPendingUser": true, "ListAdminSites": true}

// barrierLess are the operations on a person that only contain or take away:
// an information barrier does not stop someone from ending access.
var barrierLess = map[string]bool{
	"RevokeAdminSessions": true, "SignOutUser": true, "SuspendUser": true, "RemoveGroupMember": true,
	"QuarantineIgloo": true, "QuarantineUserIgloos": true, "SetLegalHold": true,
	"NarrowSite": true, "AdminRevokeSite": true, "SuspendSite": true,
}

// ownerOperations are what owning a group opens without any role (spec
// §5.1): seeing the group and the groups below it (false), and managing the
// members of a group the person owns themselves (true).
var ownerOperations = map[string]bool{
	"ListGroups": false, "GetGroup": false, "ListGroupMembers": false,
	"AddGroupMembers": true, "ImportGroupMembers": true, "RemoveGroupMember": true,
	// Owners invite people into their own group before they first sign in (spec §4.2).
	"InvitePendingMember": true, "RemovePendingMember": true,
	// Owners manage their team's quotas (spec §5.8), through change approval.
	"GetGroupQuotas": false, "PutGroupQuotas": true,
	"ListGroupIgloos": false, "GetGroupQuotaHistory": false, "AskToFinishGroupIgloo": true, "SaveStopGroupIgloo": true,
	// Owners see their team's budget and ask for a top-up (spec §14.4).
	"GetBudget": false, "AskBudgetTopUp": true,
	// Owners see their own group's tutorial completion (spec §29.3).
	"GetLearningReport": false,
}

// owns says whether owning groups opens the operation on the group (empty
// for the list) to the session. Like an admin role, it counts only in a
// session signed in with the company sign-in.
func (s *Server) owns(ctx context.Context, session identity.Session, operation, group string) (bool, error) {
	own, listed := ownerOperations[operation]
	if !listed || s.groups == nil || !session.Company {
		return false, nil
	}
	owned, visible, err := s.groups.OwnedBy(ctx, session.UserID)
	switch {
	case err != nil:
		return false, err
	case operation == "ListGroups":
		return len(visible) > 0, nil
	case operation == "GetLearningReport":
		return len(owned) > 0, nil
	case own:
		return owned[group], nil
	}
	return visible[group], nil
}

// admit decides whether the request may reach an admin operation. When it
// may not, admit has written the refusal and returns false.
func (s *Server) admit(ctx context.Context, w http.ResponseWriter, r *http.Request, operation string) bool {
	session, ok := currentSession(ctx)
	if !ok {
		WriteError(w, http.StatusUnauthorized, unauthenticated.Error, unauthenticated.Message, nil)
		return false
	}
	permission, listed := adminOperations[operation]
	if !listed || s.roles == nil {
		slog.ErrorContext(ctx, "admin operation refused: it names no permission", "event", "authz.no_permission_named", "operation", operation)
		WriteError(w, http.StatusForbidden, "forbidden", "Denied: this action is not open to anyone yet.", nil)
		return false
	}
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
		WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		return false
	}
	// An operation on a person ({user} in its path) is about their part of
	// the organisation, so a role limited to that part is enough for it.
	var on roles.Resource
	var person, what string       // whom the operation is about, for barrier_check
	var thing []barriers.Resource // and what of theirs, which a crossing may open
	if target := r.PathValue("user"); target != "" {
		person, what = target, "person"
		if on, err = s.roles.ResourceOf(ctx, target); err != nil {
			slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
			return false
		}
	}
	// An operation on an igloo ({igloo}) is about its owner's part.
	if target := r.PathValue("igloo"); target != "" && s.igloos != nil {
		ig, err := s.igloos.Get(ctx, target)
		if err == nil {
			person, what, thing = ig.OwnerID.String(), "igloo", []barriers.Resource{{Kind: barriers.Igloo, ID: ig.ID.String()}}
			on, err = s.roles.ResourceOf(ctx, person)
		}
		if err != nil && !errors.Is(err, igloos.ErrNotFound) {
			slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
			return false
		}
	}
	// And one on a site ({site}). Its handlers check no owner, so this is
	// the only scope check they get.
	if target := r.PathValue("site"); target != "" && s.hosting != nil {
		site, _, err := s.hosting.Get(ctx, target)
		if err == nil {
			person, what, thing = site.OwnerID.String(), "site", []barriers.Resource{{Kind: barriers.Site, ID: site.ID.String()}}
			on, err = s.roles.ResourceOf(ctx, person)
		}
		if err != nil && !errors.Is(err, hosting.ErrNotFound) {
			slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
			return false
		}
	}
	// The same for a group ({group}): its cost centre and itself. A group
	// that does not exist is nowhere, so only a role for the whole
	// organisation gets as far as being told so.
	var group string
	if target := r.PathValue("group"); target != "" && s.groups != nil {
		g, err := s.groups.Get(ctx, target)
		var none *groups.Problem
		switch {
		case err == nil:
			group = g.ID
			if on, err = s.roles.GroupResource(ctx, g.ID, g.CostCentre); err != nil {
				slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
				WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
				return false
			}
		case !errors.As(err, &none):
			slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
			return false
		}
	}
	decision := held.Authorize(permission, on)
	if also, ok := alsoAllowed[operation]; ok && !decision.Allowed {
		if d := held.Authorize(also, on); d.Allowed {
			decision = d
		}
	}
	if _, centres, groups := held.Reach(permission); reachLists[operation] && len(centres)+len(groups) > 0 {
		decision.Allowed = true
	}
	if !decision.Allowed {
		if decision.Allowed, err = s.owns(ctx, session, operation, group); err != nil {
			slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
			return false
		}
	}
	if !decision.Allowed {
		WriteError(w, http.StatusForbidden, "forbidden", decision.Why, nil)
		return false
	}
	// barrier_check of spec §5.9, after the permission: across a barrier the
	// thing is not there. Taking access away still works across one.
	if person != "" && !barrierLess[operation] {
		stop, err := s.barrierStop(ctx, session, person, barriers.Inspect, thing...)
		var unknown *groups.Problem // the handler answers for a person who does not exist
		if err != nil && !errors.As(err, &unknown) {
			slog.ErrorContext(ctx, "permission check failed", "event", "authz.check_failed", "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
			return false
		}
		if stop != nil {
			WriteError(w, http.StatusNotFound, "not_found", "There is no such "+what+".", nil)
			return false
		}
	}
	// Step-up (spec §4): a change needs a sign-in inside the window. It is
	// checked after the permission, so only someone who may make the change
	// is sent to sign in again. A session with no sign-in time counts as
	// older than any window (time.Since of the zero time is the maximum).
	// Check access is a question asked with POST, test connection a request
	// Iglu makes (of a registry or a data source), an export a read with a
	// selection, an import's validation a dry run, and the setup wizard's
	// web zone test and starter set a test and a dry run; none changes anything.
	// Test sign-in makes the admin sign in at the provider itself (extension spec §34.5).
	// Checking storage encryption asks the nodes (§18).
	// A message to an igloo's owner changes nothing of theirs (D-312).
	changes := r.Method != http.MethodGet && r.Method != http.MethodHead && operation != "CheckAccess" && operation != "PreviewTutorial" && operation != "TestPackageRegistry" && operation != "TestDataSource" &&
		operation != "ExportConfig" && operation != "ValidateConfigImport" && operation != "ProposeConfigFromGit" && operation != "TestWebZone" && operation != "StartSignInTest" && operation != "CheckStorageEncryption" && operation != "ValidateStarterSet" && operation != "SendIglooMessage"
	if changes && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		_ = stepUpRequired.write(w)
		return false
	}
	return true
}

// ListRoles lists every role (spec §4.1).
func (s *Server) ListRoles(ctx context.Context, _ ListRolesRequestObject) (ListRolesResponseObject, error) {
	listed, err := s.roles.Roles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Role, len(listed))
	for i, l := range listed {
		if out[i], err = role(l); err != nil {
			return nil, err
		}
	}
	return ListRoles200JSONResponse{Roles: out}, nil
}

// GetRole returns one role.
func (s *Server) GetRole(ctx context.Context, request GetRoleRequestObject) (GetRoleResponseObject, error) {
	// shortcut: reads every role to find one, as their inheritance needs
	// the whole set anyway; fine while roles number in the tens.
	listed, err := s.roles.Roles(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range listed {
		if l.ID == request.Id.String() {
			out, err := role(l)
			return GetRole200JSONResponse(out), err
		}
	}
	return GetRole404JSONResponse{Error: "not_found", Message: "There is no role with that id."}, nil
}

func role(l roles.Listed) (Role, error) {
	out := Role{
		Name: l.Role.Name, Description: l.Role.Description, Builtin: l.Role.Builtin, Version: l.Role.Version,
		Permissions: make([]string, len(l.Role.Permissions)), Parents: make([]RoleRef, len(l.Parents)),
		Effective: make([]EffectivePermission, len(l.Effective)),
	}
	if err := out.Id.UnmarshalText([]byte(l.ID)); err != nil {
		return Role{}, err
	}
	for i, p := range l.Role.Permissions {
		out.Permissions[i] = string(p)
	}
	for i, p := range l.Parents {
		out.Parents[i].Name = p.Name
		if err := out.Parents[i].Id.UnmarshalText([]byte(p.ID)); err != nil {
			return Role{}, err
		}
	}
	for i, e := range l.Effective {
		out.Effective[i] = EffectivePermission{Permission: string(e.Permission), From: e.From}
	}
	return out, nil
}

// ListPermissions returns the permission catalogue.
func (s *Server) ListPermissions(_ context.Context, _ ListPermissionsRequestObject) (ListPermissionsResponseObject, error) {
	categories := roles.Categories()
	out := make([]PermissionCategory, len(categories))
	for i, name := range categories {
		out[i].Name = name
	}
	for _, p := range roles.Catalogue() {
		for i := range out {
			if out[i].Name == p.Category {
				out[i].Permissions = append(out[i].Permissions, PermissionInfo{Name: string(p.Name), Description: p.Description, Scopeable: p.Scopeable})
			}
		}
	}
	return ListPermissions200JSONResponse{Categories: out}, nil
}

// refused answers a role operation with the refusal in err, if it is one.
type refused struct {
	status  int
	body    Error
	details map[string]any
}

// stepUpRequired sends the browser to sign in again (spec §4, step-up).
var stepUpRequired = refused{
	http.StatusForbidden, Error{Error: "step_up_required", Message: "Sign in again to confirm it's you, then try again."},
	map[string]any{"sign_in": "/auth/login/company?fresh=true"},
}

var refusals = map[string]refused{
	"invalid":    {status: http.StatusUnprocessableEntity, body: Error{Error: "invalid"}},
	"conflict":   {status: http.StatusConflict, body: Error{Error: "conflict"}},
	"escalation": {status: http.StatusForbidden, body: Error{Error: "forbidden"}},
	"not_found":  {status: http.StatusNotFound, body: Error{Error: "not_found"}},
	"builtin":    {status: http.StatusConflict, body: Error{Error: "builtin_role"}},
	"stale":      {status: http.StatusConflict, body: Error{Error: "stale"}},
	"in_use":     {status: http.StatusConflict, body: Error{Error: "in_use"}},
	"min_admins": {status: http.StatusConflict, body: Error{Error: "min_admins"}},
	"active":     {status: http.StatusConflict, body: Error{Error: "active"}},
}

// refusal turns a *roles.Problem into its answer. Any other error, and a
// problem with a code this table does not know, is the caller's to return.
func refusal(err error) (refused, bool) {
	problem, ok := errors.AsType[*roles.Problem](err)
	if !ok {
		return refused{}, false
	}
	r, ok := refusals[problem.Code]
	r.body.Message = problem.Message
	return r, ok
}

func (r refused) write(w http.ResponseWriter) error {
	WriteError(w, r.status, r.body.Error, r.body.Message, r.details)
	return nil
}

func (r refused) VisitCreateRoleResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitCheckAccessResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitListUsersResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r refused) VisitListSettingsResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitChangeSettingsResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitSetDrTargetsResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitSuspendUserResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitErasePersonResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitReinstateUserResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitMergeUserResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r refused) VisitUnlinkUserIdentityResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitActivateMyRoleResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitChangeRoleResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitDeleteRoleResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitGetRoleImpactResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitPreviewTutorialResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitCreateRoleAssignmentResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitDeleteRoleAssignmentResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// actor is the session of an admitted request and what it may do.
func (s *Server) actor(ctx context.Context) (identity.Session, roles.Permissions, error) {
	session, _ := currentSession(ctx) // the guard admitted it, so there is one
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	return session, held, err
}

// scopeOut is an assignment's scope as the API shows it.
func scopeOut(sc roles.Scope) AssignmentScope {
	out := AssignmentScope{Type: AssignmentScopeType(sc.Type)}
	switch sc.Type {
	case roles.ScopeCostCentres:
		out.Values = &sc.Values
	case roles.ScopeGroups:
		groups := make([]openapi_types.UUID, 0, len(sc.GroupIDs))
		for _, id := range sc.GroupIDs {
			var g openapi_types.UUID
			if g.UnmarshalText([]byte(id)) == nil {
				groups = append(groups, g)
			}
		}
		out.GroupIds, out.IncludeDescendants = &groups, &sc.IncludeDescendants
	}
	return out
}

// ids turns role ids from a request into the text the roles package takes.
func ids(in *[]openapi_types.UUID) *[]string {
	if in == nil {
		return nil
	}
	out := make([]string, len(*in))
	for i, id := range *in {
		out[i] = id.String()
	}
	return &out
}

// permissions does the same for permission names.
func permissions(in *[]string) *[]roles.Permission {
	if in == nil {
		return nil
	}
	out := make([]roles.Permission, len(*in))
	for i, p := range *in {
		out[i] = roles.Permission(p)
	}
	return &out
}

// CreateRole creates a custom role (spec §4.1).
func (s *Server) CreateRole(ctx context.Context, request CreateRoleRequestObject) (CreateRoleResponseObject, error) {
	_, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	draft := roles.Draft{Name: request.Body.Name}
	if request.Body.Description != nil {
		draft.Description = *request.Body.Description
	}
	if p := permissions(request.Body.Permissions); p != nil {
		draft.Permissions = *p
	}
	if p := ids(request.Body.Parents); p != nil {
		draft.Parents = *p
	}
	created, err := s.roles.Create(ctx, held, draft)
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "role.create", TargetType: "role", TargetID: created.ID, Outcome: audit.Success,
		Details: map[string]any{"name": created.Role.Name}})
	out, err := role(created)
	return CreateRole201JSONResponse(out), err
}

// ChangeRole changes a custom role (spec §4.1).
func (s *Server) ChangeRole(ctx context.Context, request ChangeRoleRequestObject) (ChangeRoleResponseObject, error) {
	_, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	changed, err := s.roles.Change(ctx, held, request.Id.String(), roles.Change{
		Version: request.Body.Version, Name: request.Body.Name, Description: request.Body.Description,
		Permissions: permissions(request.Body.Permissions), Parents: ids(request.Body.Parents),
	})
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "role.change", TargetType: "role", TargetID: changed.ID, Outcome: audit.Success,
		Details: map[string]any{"name": changed.Role.Name, "version": changed.Role.Version}})
	out, err := role(changed)
	return ChangeRole200JSONResponse(out), err
}

// GetRoleImpact previews a change to a custom role (spec §4.1).
func (s *Server) GetRoleImpact(ctx context.Context, request GetRoleImpactRequestObject) (GetRoleImpactResponseObject, error) {
	var own []roles.Permission
	var parents []string
	if p := permissions(request.Params.Permissions); p != nil {
		own = *p
	}
	if p := ids(request.Params.Parents); p != nil {
		parents = *p
	}
	if len(own) > 200 || len(parents) > 50 { // the limits in api/openapi.yaml
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Too many permissions or parents."}}, nil
	}
	impact, err := s.roles.Impact(ctx, request.Id.String(), own, parents)
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	// Never nil, so the lists are [] and not null in JSON.
	out := GetRoleImpact200JSONResponse{People: impact.People, Gained: []string{}, Lost: []string{}}
	for _, p := range impact.Gained {
		out.Gained = append(out.Gained, string(p))
	}
	for _, p := range impact.Lost {
		out.Lost = append(out.Lost, string(p))
	}
	return out, nil
}

// DeleteRole deletes a custom role (spec §4.1).
func (s *Server) DeleteRole(ctx context.Context, request DeleteRoleRequestObject) (DeleteRoleResponseObject, error) {
	err := s.roles.Delete(ctx, request.Id.String())
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "role.delete", TargetType: "role", TargetID: request.Id.String(), Outcome: audit.Success})
	return DeleteRole204Response{}, nil
}

// ListRoleAssignments lists every role assignment (spec §4.1).
func (s *Server) ListRoleAssignments(ctx context.Context, _ ListRoleAssignmentsRequestObject) (ListRoleAssignmentsResponseObject, error) {
	stored, err := s.roles.Assignments(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RoleAssignment, len(stored))
	for i, a := range stored {
		if out[i], err = assignment(a); err != nil {
			return nil, err
		}
	}
	return ListRoleAssignments200JSONResponse{Assignments: out}, nil
}

func assignment(a roles.Assignment) (RoleAssignment, error) {
	out := RoleAssignment{
		Role: RoleRef{Name: a.RoleName}, PrincipalType: a.PrincipalType, PrincipalId: a.PrincipalID, PrincipalName: a.PrincipalName,
		Scope: scopeOut(a.Scope), Eligible: a.Eligible, ExpiresAt: a.ExpiresAt,
		Reason: a.Reason, CreatedAt: a.CreatedAt, Status: RoleAssignmentStatus(a.Status),
	}
	if a.Eligible {
		out.MaxActivationHours = &a.MaxActivationHours
	}
	if a.CreatedBy != "" {
		out.CreatedBy = new(openapi_types.UUID)
		if err := out.CreatedBy.UnmarshalText([]byte(a.CreatedBy)); err != nil {
			return RoleAssignment{}, err
		}
	}
	if err := out.Id.UnmarshalText([]byte(a.ID)); err != nil {
		return RoleAssignment{}, err
	}
	return out, out.Role.Id.UnmarshalText([]byte(a.RoleID))
}

// CreateRoleAssignment gives a role (spec §4.1).
func (s *Server) CreateRoleAssignment(ctx context.Context, request CreateRoleAssignmentRequestObject) (CreateRoleAssignmentResponseObject, error) {
	if s.home != nil {
		return refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: onePerson}}, nil
	}
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	n := roles.NewAssignment{
		RoleID: request.Body.RoleId.String(), PrincipalType: request.Body.PrincipalType, PrincipalID: request.Body.PrincipalId,
		Scope: roles.Scope{Type: string(request.Body.Scope.Type)}, ExpiresAt: request.Body.ExpiresAt,
	}
	n.Scope.IncludeDescendants = deref(request.Body.Scope.IncludeDescendants)
	if request.Body.Scope.GroupIds != nil {
		n.Scope.GroupIDs = *ids(request.Body.Scope.GroupIds)
	}
	if request.Body.Scope.Values != nil {
		n.Scope.Values = *request.Body.Scope.Values
	}
	if request.Body.Reason != nil {
		n.Reason = *request.Body.Reason
	}
	n.Eligible, n.MaxActivationHours = deref(request.Body.Eligible), deref(request.Body.MaxActivationHours)
	created, err := s.roles.Assign(ctx, session.UserID, held, n)
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "role.assignment.create", TargetType: "role_assignment", TargetID: created.ID, Outcome: audit.Success,
		Details: map[string]any{"role": created.RoleName, "principal_type": created.PrincipalType, "principal_id": created.PrincipalID,
			"scope": created.Scope.String(), "eligible": created.Eligible}})
	out, err := assignment(created)
	return CreateRoleAssignment201JSONResponse(out), err
}

// DeleteRoleAssignment takes a role away (spec §4.1).
func (s *Server) DeleteRoleAssignment(ctx context.Context, request DeleteRoleAssignmentRequestObject) (DeleteRoleAssignmentResponseObject, error) {
	session, _ := currentSession(ctx) // the guard admitted it, so there is one
	err := s.roles.Unassign(ctx, session.UserID, request.Id.String())
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "role.assignment.delete", TargetType: "role_assignment", TargetID: request.Id.String(), Outcome: audit.Success})
	return DeleteRoleAssignment204Response{}, nil
}

// FindPeopleForRoles finds people a role can be given to (spec §4.1).
func (s *Server) FindPeopleForRoles(ctx context.Context, request FindPeopleForRolesRequestObject) (FindPeopleForRolesResponseObject, error) {
	out := FindPeopleForRoles200JSONResponse{People: []Person{}} // never null in JSON
	query := deref(request.Params.Q)
	if len(query) > 100 { // the limit in api/openapi.yaml; nobody's name is longer
		return out, nil
	}
	people, err := s.roles.People(ctx, query)
	if err != nil {
		return nil, err
	}
	session, _ := currentSession(ctx)
	for _, p := range people {
		// People across an information barrier are hidden (spec §5.9).
		if stop, err := s.barrierBetween(ctx, session, p.ID); err != nil {
			return nil, err
		} else if stop != nil {
			continue
		}
		person := Person{Name: p.Name, Login: p.Login}
		if err := person.Id.UnmarshalText([]byte(p.ID)); err != nil {
			return nil, err
		}
		out.People = append(out.People, person)
	}
	return out, nil
}

// GetRoleMapStatus says whether ROLE_MAP still matches what Iglu holds, for
// the banner on Roles & admins (spec §4.1).
func (s *Server) GetRoleMapStatus(ctx context.Context, _ GetRoleMapStatusRequestObject) (GetRoleMapStatusResponseObject, error) {
	differs, err := s.roles.RoleMapDiffers(ctx)
	if err != nil {
		return nil, err
	}
	return GetRoleMapStatus200JSONResponse{Differs: differs}, nil
}
