# Threat model

What Iglu protects, from whom, how, and what is left over. To report a weakness, see [SECURITY.md](../SECURITY.md).

## What Iglu protects

| Asset | Where it lives | Why it matters |
|---|---|---|
| Source code and work files | Igloo disks and backups; git hosts | The firm's intellectual property |
| Firm data reached from igloos | Databases, APIs and network drives; copies people make in igloos | Client, trading and personal data |
| Credentials | The secrets store, Iglu's memory, igloo tmpfs; sealed tokens in Postgres | Each opens another system |
| The policy itself: groups, policies, roles, grants | Postgres | Whoever changes it decides what everyone may reach |
| The audit log | Postgres, and archives on disk | It is the evidence when something went wrong |
| Personal data about users | Postgres | Privacy law, and people's trust |
| The Proxmox cluster | The nodes, reached with Iglu's API token and `iglu-hostd` | It runs everything |

## Trust boundaries

```mermaid
flowchart LR
    subgraph A["People's browsers: not trusted"]
        browser["Browser"]
    end
    subgraph B["Iglu host: trusted"]
        proxy["Reverse proxy"]
        iglu["iglu-server and Postgres"]
    end
    subgraph C["Igloos: not trusted"]
        igloo["Igloo"]
    end
    subgraph D["Cluster management: trusted"]
        pve["Proxmox API and iglu-hostd"]
    end
    subgraph E["Systems Iglu uses: trusted for their own data"]
        idp["Entra ID, the firm's OpenID Connect provider, GitHub, Azure DevOps, the secrets store, databases"]
    end
    internet["The internet: hostile"]
    browser -->|"1"| proxy --> iglu
    igloo -->|"2"| iglu
    iglu -->|"3"| pve
    iglu -->|"4"| idp
    igloo -.->|"5, only through Iglu's proxy or gateway"| internet
```

1. **Browser to Iglu.** Everything a browser sends is checked again on the server. Workspaces
   and hosted sites have hosts of their own, so nothing in them can act as Iglu's own page.
2. **Igloo to Iglu.** The person in an igloo may be root there, and may run any code, so
   everything from an igloo, its agent included, is treated as coming from that person. Igloos
   reach a separate listener that does very little.
3. **Iglu to the cluster.** Iglu holds a token that changes only its own pool and reads the
   nodes, and a client certificate for `iglu-hostd`, which does a fixed list of things.
4. **Iglu to the firm's systems.** Iglu trusts Entra, the firm's OpenID Connect provider and
   GitHub about who someone is and which groups they are in, and the secrets store (Azure Key
   Vault, HashiCorp Vault or OpenBao) for secrets.
5. **Igloo to everything else.** Closed, apart from what policy opens.

## Who might attack

| Attacker | What they have | What they want |
|---|---|---|
| **A curious or careless user** | A normal account and an igloo | More than their policy gives: other people's work, a data source, open internet |
| **A malicious insider** | The same, with root in their igloo and time | To take data out, or to hide what they did |
| **Code in an igloo** | Whatever a dependency, a notebook, an extension or an AI assistant can do as the user | Credentials, a way out, a way to the next igloo |
| **An outsider with a stolen session or laptop** | A user's or an admin's browser | Lasting access, before anyone notices |
| **A rogue or tricked admin** | Admin permissions | To give access to themselves or a friend |
| **Someone on the firm's network** | A route to Iglu, a node or a hosted site, and no account | A listener that answers without a sign-in |
| **A compromised upstream** | A package, a runtime, a template image, an extension | To run code in every igloo |

Out of scope: someone who already controls the Proxmox nodes, the Iglu host or the Entra
tenant. Each of those can do everything Iglu can.

## Threats and what stops them

### Getting in as someone else

- **Sign-in** is OpenID Connect with PKCE against one Entra tenant or one provider of the firm's
  own, or GitHub limited to one organisation. Accounts are never matched by e-mail or name:
  invitations are claimed by Entra object ID or SCIM record, by a strict rule (the firm's tenant, or
  an address that the directory has or the provider marks as verified, in the firm's domains), or by
  a GitHub login an admin typed.
- **The firm's own provider** is trusted for what it signs with its published keys, about its own
  issuer and Iglu's client only. An account is its issuer and `sub`, so another provider that uses
  the same `sub` opens nothing, and changing the issuer cuts the old accounts off.
- **The provider's SCIM requests** need a token that an admin made, for one provider and at most a year, good from chosen addresses if they set them. Iglu keeps its hash only. Such a
  token writes the records of people and groups and nothing else, but whoever has it can put a person into any group of the provider, and so give them the roles of that group. So the token belongs
  in the provider's own secret store; each change it makes is audited with the token and the address, and a revoked token is refused at once. A record never makes an account.
  It can also shut people out: whoever has the token can suspend everybody at once. Iglu does not hold that back, because a leaver must be out at once, but it
  tells the admins when many go together, deletes nothing for two weeks, and the break-glass account does not depend on the directory.
- **Changing the company sign-in** moves the source of every admin right, so whoever can do it could make a provider of their own decide who is an admin. It needs a sign-in from the last
  few minutes, a passed test with their own account there, enough admins afterwards and, with change approval on, a second person. Everybody who manages roles is told, and every admin session ends.
- **Sessions** are `HttpOnly`, `Secure` cookies for the main host only, and end after an idle
  time and a lifetime. Iglu keeps asking the provider whether the account still exists, and
  ends the sessions of people who were disabled.
- **Sensitive actions** need a sign-in from the last ten minutes, so a session left open on a
  desk cannot change policy or give out roles.
- **Guessing and flooding:** a limit per address on every request, and a tighter one on
  sign-in. `X-Forwarded-For` counts only when it comes from a proxy listed in
  `system.trusted_proxy_cidrs`.
- **A computer signed in with the `iglu` command** holds a token that lists the person's igloos,
  starts one and opens tunnels, and does nothing else. It needs a code approved in the browser,
  lasts 12 hours, and is renewed for up to 30 days with a token that works once: using a copy
  ends the sign-in.
  The approval page names the computer and asks people to refuse a code they did not ask for.
- **An AI assistant that a person connected** ([Iglu for AI assistants](admin/mcp.md)) acts as them,
  and text it reads can talk it into calling a tool. Policy decides how far that goes, and it is off
  until an admin allows it. At `read` and `actions` no tool runs a command or returns a file, and an
  action needs a preview first. At `full` it can do what the person can, so what limits it is their
  own policies. Their admin roles count only if they ticked that, and rest once an admin session would
  have ended. It cannot sign in, add a key or approve another assistant, which would outlive it.
- **A page that asks to connect an assistant** can be opened by anyone who gets a person to follow a
  link. The page names who asks and where the answer goes, says that the name cannot be checked, and
  gives nothing before **Connect**. The answer goes only to an address the assistant registered, over
  HTTPS or to a program on the person's own computer. The code in it works once, for a minute, and
  only for whoever started the request (PKCE).
- **An SSH key on a profile** opens its owner's igloos and nothing else in Iglu. Adding one needs
  a recent sign-in, it expires within a year, and Iglu checks it every 5 seconds while a
  connection is open. The key itself stops at Iglu's gateway, which signs in to the igloo with
  one made for that connection.
- **The break-glass account** is off until someone with a shell on the host turns it on for a
  set time. Using it is loud: a red bar, a notice to every admin, and audit events.

### Into an Iglu at home

[Home mode](admin/home.md) has no accounts. Whoever is in is the owner, who may do everything, so all of the protection is in who gets in.

- **The passcode** is taken from private networks only, unless the owner allows others. Each address a proxy
  names has to be private too, or a tunnel to the internet that runs on the server would make every visitor look local.
  Iglu keeps a bcrypt hash and takes 30 wrong passcodes an hour, from all addresses together. After that only
  devices that are already known get in. Every attempt is in the audit log, and a new device makes a notice.
- **The first start** lets whoever reaches it set Iglu up, so it answers private networks only, is gone for good
  once it was used, and asks for a code where `IGLU_SETUP_CODE` is set. A page on the internet cannot reach it by pointing its own
  name at the home network (DNS rebinding), because it answers to addresses and names that belong to a home, and to no others.
- **A company cannot be made a home**, nor the other way round: only the first start on an unused database decides that,
  an import refuses it, and a server whose settings and installation disagree does not start.
- **An igloo's page cannot act as the owner.** Each app and site has a port of its own, and to a browser that is another origin. Cookies are the
  exception: a browser sends them to every port of a host. So Iglu takes its own out of what it passes to an igloo and out of what an igloo
  sets, names each port's cookie apart, and accepts a change only from a page on its own origin.
- **HTTPS at home** comes from a certificate authority that Iglu makes and each device is told to trust. It can vouch only for names that exist
  in home networks, for private addresses and for the addresses that this Iglu was opened at. So whoever steals its key cannot
  read what a device says to anybody else.
- **A backup of Iglu** holds every secret, so it is encrypted before it touches a disk or the network, and its passphrase is never logged or shown again. Making one in the
  browser takes the owner's session, and a new passphrase also takes the passcode. A backup is put back only into a database nobody has used, from the home network and with the
  setup code where there is one. The file is read as data: rows for tables that Iglu knows, never a statement. It is checked to the last byte before anything changes.
- **Proxmox's own certificate** is trusted by its fingerprint, which the owner confirms before the token is sent. Later
  connections accept what that Proxmox's own certificate authority signed, and nothing else.

### Getting more than policy allows

- Every request goes through one function, `authorize()`, which also checks information
  barriers. It refuses when it cannot work out the answer.
- **Admins cannot raise themselves.** Nobody can give a role with a permission they lack, give
  themselves a role, or approve a change they made or gain from. The last admins cannot be
  removed.
- **Two people** are needed for changes that open something ([change
  approval](admin/change-approval.md)), and an emergency change is reviewed afterwards.
- **Access wears off:** time-limited memberships, roles, grants and overrides end on their
  date, and [access reviews](admin/change-approval.md#access-reviews) ask whether the rest is
  still needed.
- **Information barriers** keep two sides apart in search, sharing, approvals, projects and
  hosted sites ([barriers](admin/barriers.md)).

- **Looking into someone's igloo** is read only, whether its owner shares it or support staff look in.
  Support access needs a reason, ends within two hours and is told to the owner. Opening the
  workspace needs a second admin ([sharing and support access](admin/sharing.md)).

### From one igloo to another, to Iglu or to the cluster

- Igloos are unprivileged containers or virtual machines in their own network. The Proxmox firewall drops traffic
  between them, and allows only Iglu's listener, the DNS resolver and the igloo gateway. Iglu tries
  at each start whether that firewall works, and stops an igloo without it.
- The internal listener asks for the igloo's own token on a call from the igloo's own address,
  limits how often each igloo may call, and never returns anything about another igloo.
- The agent takes calls only from Iglu, with a token and a fresh timestamp. Iglu checks the
  certificate the agent named when it enrolled.
- One call hands the agent a program to run: a job (§23). Whoever controls Iglu can therefore
  run a program in an igloo as `dev`, which is what its owner can do there anyway, and never as
  root. Only the igloo's owner can make or start a job; an administrator can cancel one. It is
  a program and a list of arguments that no shell reads, checked by Iglu and again by the
  agent, in a unit with a time and a memory limit. The audit log names each program and run.
- `iglu-hostd` accepts only mutual TLS from Iglu's own certificate, only its fixed actions, and
  only paths under `/srv/iglu/drives/`.
- Iglu's Proxmox role holds the rights that one pool of igloos needs and no more
  ([Proxmox](admin/proxmox.md#create-the-api-token)).

### Taking data out

- **Network:** the egress proxy lets an igloo reach only the hosts its policy names, and refuses
  names that resolve to internal addresses. The gateway opens a path only to the databases an
  igloo has attached. Every decision is recorded.
- **Files:** downloads can be off, or need approval, with an automatic check for secrets and
  personal data before anyone is asked ([downloads](admin/downloads.md)).
- **Data sources:** access is per person, for a time, on conditions such as the hours or that
  the igloo has no open internet; people ask for it with a reason, and owners see who has it.
- **Hosted sites** answer only on the firm's network and only to their audience; everyone else
  gets the same "not found" as for a site that does not exist.
- **Git:** pushes go only where policy allows, and hooks look for secrets first.
- **Tunnels to a laptop** ([the iglu command](admin/command-line.md)) can carry anything, so
  they are off unless policy turns them on and lets files be downloaded without approval. They
  reach the person's own igloos only. Iglu checks each one every 5 seconds, and records who
  opened it and how much went through.
- **AI assistants that work in Iglu** send what they read to the AI service they use, at `full` also
  files and the output of commands. It is off unless policy turns it on. Files, commands and logs stay
  shut to them where files may not be downloaded without approval, and secrets are masked.
- **SSH from a laptop** ([local editors](admin/local-editor.md)) can carry anything too, so it is
  off unless policy turns it on and lets files go both ways without approval, and each igloo
  has a switch of its own. The checks are those of tunnels. Igloos take SSH from Iglu alone.

- **Someone who takes more than usual** raises an [alert](admin/alerts.md): over 5 GB in an hour, or many
  times what that person moves in a busy hour, to the outside or from confidential data. Nobody can
  see or close an alert about themselves.
- **Synced settings and dotfiles** ([settings sync](admin/settings-sync.md)) come from an igloo or a
  repository, so another igloo treats them as its owner's input. File names and sizes are checked on
  both sides, extensions pass the new igloo's own policy, and a dotfiles script runs as `dev`. The
  Profile page offers downloads only where the person may download files.

### Stealing credentials

- Secret values stay in the secrets store. Iglu passes them on and never writes them to its
  database or its logs; live logs mask the values an igloo was given.
- Iglu's own account at the store only reads, and in HashiCorp Vault or OpenBao only below one
  path. Its token goes to the store's address alone, over https; a redirect is not followed.
- Tokens from Microsoft and GitHub, and the keys Iglu made itself, are sealed with AES-256-GCM.
  The key is not in the database, so a copy of the database is not enough.
- In an igloo, credentials live in memory (`/run`), are short-lived where the system allows it,
  and go when access ends. Git gets a token for one repository at a time, through a helper.
- Iglu's own identities at GitHub and Azure DevOps only protect the branches of new repositories.
  Their keys stay in the secrets store, or in a file on the Iglu host, and never reach an
  igloo. On GitHub each use takes a one-hour token for a single repository.

### Code the firm did not write

- Runtimes are accepted only with the checksum, and the signature where upstream publishes one,
  that Iglu expects, are scanned, and then come only from Iglu's own store.
- Templates are versioned and scanned. A blocked version makes no new igloos, and an igloo
  still on it is saved and stopped after a time to move off it.
- A [team template](admin/team-templates.md) is one person's igloo in many people's hands. Iglu cleans a copy that can
  reach nothing but Iglu, makes the template from a second copy, scans it, and asks an owner of every group
  that gets it. The scanners parse a person's files, so they run in a sandbox on the node.
- Packages can come only from the firm's own mirrors: Iglu writes the package managers'
  settings, and refuses the public registries at the network unless a policy opens them.
- A repository's own file can run commands in the igloos made from it, so it counts only when the
  person's policy allows it and an administrator listed the repository; the list starts empty. What
  it asks for is held to the person's policies, and the dialog shows its commands before anything runs.
  Iglu sends the igloo a step's number and the file's SHA-256, never a command, and a clone with another
  file refuses the step.
- Everything Iglu unpacks is checked entry by entry: no absolute paths, no `..`, no links that
  leave the folder, and limits on the number of files, their size and how far they expand.
- Text people write is turned into HTML on the server through an allowlist (status posts), or
  shown as text and safe links only (tutorials, help, notes). Pictures are encoded again.
- Iglu's own dependencies are pinned and checked by `make audit` on every pull request.

### Hiding what happened

- The audit log can only be added to: a trigger refuses changes, and each event carries the
  hash of the one before it. Iglu checks the chain every night, and `iglu-admin verify-audit`
  checks it from the host.
- Exporting the log, reading someone's workspace log or recorded commands, and exporting an
  igloo for an investigation each need a reason and are recorded themselves.
- Alerts are recorded too, with each step someone takes on them, and rules change only under
  [change approval](admin/change-approval.md).
- A decision taken from a [ticket](admin/ticketing.md) is recorded as that person's, with the ticket's number.
- When someone is erased, the key to their name in the log is destroyed. The log still verifies.

### Stopping the service

- Limits per person, per team and for the cluster keep one user from taking everything, with a
  queue when it is full ([capacity](admin/capacity.md)).
- An igloo's connections and bandwidth through the proxy are capped.
- Igloos that mine or reach mining pools raise an [alert](admin/alerts.md), and the latter are quarantined.
- [Freeze and emergency stop](admin/operations.md) act in one step, and can be used from the
  host when the web app cannot.

## Security checklist

Each point Iglu has to meet, where it is met, and a test that fails when it stops being met.
A test checks that the tests named here exist.

| Point | Where | Test |
|---|---|---|
| Secrets come from the environment or the secrets store; stored tokens are sealed and their key can be changed | `internal/keyring`, `internal/secrets` | `TestAKVStoresTokenGoesToNoOtherAddress`, `TestSignInStoresTheRefreshTokenSealed`, `TestRotateKeysSealsEverythingTheOldKeySealed`, `TestEveryBinaryColumnIsRotatedOrIsNotSealed` |
| Security headers on every answer, and a limit on request bodies | `internal/api/middleware.go` | `TestEveryResponseCarriesTheSecurityHeaders`, `TestBodyLimitRejectsMoreThanOneMegabyte` |
| An ID token counts only with the right signature, issuer, client and nonce, and never signed with the client secret or not at all; a test sign-in signs nobody in | `internal/openid`, `internal/api/signintest.go` | `TestExchangeRefusesATokenThatDoesNotCheckOut`, `TestDiscoveryIsCheckedBeforeItIsUsed`, `TestATestSignInCannotBecomeASignIn`, `TestAFreshOIDCSignInNeedsAuthTime` |
| Admin rights come only from the company sign-in; changing it is guarded, ends every admin session and can be undone from the host | `internal/roles/switch.go`, `internal/api/companysignin.go`, `cmd/iglu-admin/company.go` | `TestRolesFollowTheCompanySignIn`, `TestSwitchingTheCompanySignInIsGuarded`, `TestCompanyProviderIsTheWayBack` |
| The provider's directory opens to its token only, at once shut when that is revoked; a record stays with the account it was first matched to, and nobody gets the groups of a name used again | `internal/scim`, `internal/api/scim.go` | `TestATokenOpensTheDirectoryAndNothingElseDoes`, `TestARecordIsBoundForGood`, `TestAnotherProviderStartsWithNothing`, `TestWhereGroupsComeFromIsGuarded`, `TestAdminsLetAProviderPushItsDirectory` |
| A leaver of the directory is out at once and stays out; no admin, other account or invitation lets them back in, and it lets nobody in whom an admin suspended | `internal/scim/leavers.go`, `internal/pending/claim.go` | `TestTheDirectorySuspendsALeaverAtOnce`, `TestNeitherSignalUndoesTheOther`, `TestALeaverDoesNotStartANewAccount`, `TestOnlyPeopleOfTheDirectory`, `TestInvitationsGoByTheDirectory` |
| `X-Forwarded-For` counts only from a listed proxy | `internal/api/clientip.go` | `TestClientIP`, `TestServerLimitsByTheForwardedClientBehindATrustedProxy` |
| Text people write becomes HTML through an allowlist; pictures are encoded again | `internal/status/markdown.go`, `internal/learning/images.go` | `TestMarkdownIsSanitised`, `TestAnUploadIsDrawnAgain`, `TestTutorialImagesAreUploadedCheckedAndServedSafely` |
| Archives are checked entry by entry | `internal/projects/archive.go`, `internal/agent/work.go`, `internal/configio/bundle.go`, `internal/downloads/inspect.go` | `TestRestoreRefusesUnsafeArchives`, `TestInitRepoRefusesStartersThatLeadOutside`, `TestChecksReachIntoNestedArchivesAndOfficeFiles` |
| Rate limits per address, on sign-in, per igloo, and on egress connections | `internal/api/clientip.go`, `internal/internalapi`, `internal/egress/limits.go` | `TestServerAnswers429InTheErrorShapeWithRetryAfter`, `TestLinkStartSharesTheSignInLimit`, `TestEachIglooAddressIsRateLimited`, `TestAnIglooHasAConnectionLimit` |
| Workspaces and sites have their own origins and cookies | `internal/workspace`, `internal/hosting/edge.go` | `TestEachAppHasItsOwnHostTicketAndCookie`, `TestOpeningTakesATicketToTheWorkspaceAndSetsItsCookie` |
| Commands are fixed argument lists; paths, names and addresses are checked | `internal/agent`, `internal/hostd` | `TestCloneRequestsAreChecked`, `TestMountSourceRefusesWhatCouldEscapeOrInjectOptions`, `TestBindDrivesRefusesWhatItCannotCheck` |
| Jobs are the owner's alone, run as `dev`, and no shell reads their arguments | `internal/jobs`, `internal/agent/jobs.go`, `internal/api/jobs.go` | `TestAJobIsHeldToThePoliciesAndToItsForm`, `TestAJobRunsAsDevInItsOwnUnitAndItsEndIsReported`, `TestAJobIsRefusedWhereItCannotRun`, `TestAnAdminCancelsAJobButDoesNotRunOrReadIt` |
| People see their own usage, owners their teams', and finance what its role reaches; amounts and top-ups are never decided by who asks | `internal/api/usage.go`, `internal/metering` | `TestUsageShowsEachPersonWhatTheyMaySee`, `TestBudgetsAreSetByFinanceAndReadByOwners`, `TestATopUpIsDecidedBySomeoneElse`, `TestRatesGoThroughChangeApproval` |
| Recorded commands are read only by command auditors, with a reason that is audited first; secrets are hidden before they are stored, and an igloo cannot flood them | `internal/commandaudit`, `internal/agent/commands.go`, `internal/api/commandaudit.go` | `TestOnlyCommandAuditorsReadCommandsAndSayWhy`, `TestEveryReadIsAuditedFirst`, `TestAReportIsStoredOnceRedactedAgain`, `TestReportsThatAreRefused`, `TestAnExportHoldsCommandsOnlyWithAnAuditorsYes` |
| A shared igloo shows its work folder only, never credential files, follows no link, and records each file before it is shown | `internal/sharing`, `internal/agent/shared.go`, `internal/api/sharing.go` | `TestASharedViewShowsTheWorkFolderOnly`, `TestHidden`, `TestAShareHoldsToTheRulesOfToday`, `TestAnIglooIsSharedReadOnly` |
| Support access is reasoned, timed and told to the owner; the workspace needs a second admin | `internal/api/sharing.go`, `internal/workspace` | `TestSupportAccessToFilesIsTimedAndTold`, `TestSupportAccessToAWorkspaceNeedsASecondAdmin`, `TestSupportOpensAWorkspaceOnlyWhileItMay` |
| A copy or a transferred igloo has an agent identity of its own, and nothing of the igloo it came from: no secrets, data sources, shares, sites or running jobs | `internal/igloos/duplicate.go`, `internal/igloos/transfer.go`, `internal/agent/enrol.go` | `TestARunningIglooIsCopiedFromASnapshotAndGoesOnRunning`, `TestAnAcceptedIglooIsSavedAndChangesHandsWithoutWhatWasItsOwners` |
| A team template carries nothing of its author's keys, sign-ins or history, and nothing deleted can be read from its disk | `internal/agent/sanitise.go`, `internal/igloos/publish.go` | `TestSanitiseRemovesThePersonAndWritesTheNewKey`, `TestSanitiseRefusesWhatItCannotClean`, `TestAnIglooBecomesATeamTemplateOnceItsGroupsOwnerApproves` |
| Only members of its groups who may use the official template use a team template, nobody approves their own, and a barrier hides it | `internal/igloos/teamuse.go`, `internal/igloos/teamtemplates.go` | `TestATeamTemplateIsForMembersOfItsGroupsWhoMayUseItsBase`, `TestTheNextVersionIsApprovedByEveryGroupThatHasTheTemplate`, `TestABarrierKeepsATeamTemplateOnItsSide`, `TestABarrierHidesATeamTemplateBeforeAndAfterItsApproval` |
| A scan of a person's files on a node writes only its cache and follows no link out of the disk | `internal/hostd/scan.go` | `TestScanTemplateRunsTheScannersInASandboxAndListsThePackages`, `TestScanTemplateNeverFollowsALinkOutOfTheDisk` |
| A work folder leaves whole only where plain downloads are on, checked file by file, after an approver read the list or with a reason that the owner reads | `internal/downloads/work.go`, `internal/api/export.go` | `TestAnExportPacksTheWorkFolderForAnApprover`, `TestAnAgentCannotTalkItsWayPastTheLimits`, `TestAnExportNeedsPlainDownloadsAndARunningIgloo`, `TestStaffDoNotApproveTheirOwnExport`, `TestStaffExportSomeonesWorkWithAReason` |
| Only an admin exports or imports a whole igloo, and an imported container or virtual machine starts only without mounts, devices and other options an igloo never has | `internal/api/fullexport.go`, `internal/igloos/export.go` | `TestAnAdminExportsAnIglooAndImportsItForSomeoneElse`, `TestAnImportedContainerHasOnlyWhatDockerNeeds`, `TestAnImportedVirtualMachineReachesNothingOfItsNode` |
| The agent checks the address, the token and the time of each call; Iglu checks its certificate | `internal/agent`, `internal/agentapi` | `TestAuthorizeChecksAddressTokenAndTime`, `TestIgluCallsTheAgentThroughThePinnedCertificate` |
| Iglu refuses to start without HTTPS and a workspace domain; development mode shows a red bar | `cmd/iglu-server/main.go` | `TestLoadConfigChecksTheBaseURL`, `TestWorkspaceConfigNeedsADomainOutsideDevelopment` |
| When a check cannot be made, the answer is no | `internal/roles`, `internal/entitlements` | `TestAnAdminAccountRuleThatCannotBeReadMatchesNobody`, `TestSessionLimitsFailWhenRolesCannotBeRead`, `TestAScopeIgluDoesNotUnderstandMatchesNothing` |
| Nobody approves their own request, or a change they gain from | `internal/changes`, `internal/api/changes.go` | `TestNobodyApprovesTheirOwnChange`, `TestNobodyApprovesTheirWayIntoAGroupWithARole` |
| Log reading, investigation exports, break-glass and emergency changes are reasoned, limited in time and audited | `internal/api/workspacelogs.go`, `internal/forensics`, `internal/identity/breakglass.go` | `TestWorkspaceLogsAreASessionWithAReason`, `TestSecurityWritesASignedForensicBundleOfAQuarantinedIgloo`, `TestAnAdminMakesAnEmergencyChangeThatAnotherReviews` |
| Accounts are never matched by e-mail or name | `internal/identity`, `internal/pending/claim.go` | `TestSignInNeverLinksAccountsByEmail`, `TestTheFirstSignInClaimsTheInvitation` |
| Nobody gives more than they hold, and the last admins stay | `internal/roles` | `TestAssignRefusesWhatTheSpecRefuses`, `TestNobodyCanAssignBeyondTheirOwnScope`, `TestAnAdminTakesARoleAwayButNotFromTheLastAdmins`, `TestAGroupChangeCannotTakeTheAdminRoleFromTheLastAdmins` |
| Hosted sites answer only their audience, on the internal listener | `internal/hosting/edge.go` | `TestTheEdgeLetsInOnlyTheAudience` |
| An edit in the configuration repository reaches Iglu only as an import two people approve, and its token goes nowhere else | `internal/configio/git.go`, `internal/configio/githost.go` | `TestAnEditInGitComesBackAsAnApprovedImport`, `TestCompareNeverWritesOverAnEdit`, `TestARepositoryIgluCannotUseSaysWhy` |
| Configuration bundles hold no secrets, are signed, and are imported by two people | `internal/configio` | `TestCataloguesExportByIDWithoutSecretsOrDisks`, `TestAnExportIsASignedBundleOfOneFilePerObject`, `TestAnImportIsOneChangeRequestThatPutsTheBundleBack` |
| Every check on another person also checks barriers | `internal/barriers`, `internal/api` | `TestEveryCheckOnAnotherPersonAlsoChecksBarriers`, `TestSearchFindsOnlyWhatTheCallerMaySee` |
| Destroying a person's key hides them in the audit log and leaves the chain whole | `internal/audit` | `TestShreddingKeepsTheChainButHidesThePerson` |
| Agent and `iglu-hostd` updates run only with a valid Ed25519 signature of the pinned release key, and a rollout stops when updated agents fail | `internal/release`, `internal/hostd/update.go`, `internal/igloos/agentrollout.go` | `TestInstallTakesOnlyWhatWasSigned`, `TestUpdateTakesOnlyASignedHostd`, `TestOnlyProgramsSignedWithTheReleaseKeyAreOffered`, `TestAnAgentRolloutPausesWhenNewAgentsDoNotWork` |
| Runtimes need the right checksum, and come only from Iglu's store | `internal/runtimes` | `TestImportKeepsOnlyAVerifiedArtifact`, `TestOnlyPublishedUnblockedArtifactsAreServed` |
| The installed app keeps only static files, and forgets them at sign-out | `web/src/pwa.ts` | `web/e2e/pwa.spec.ts` |
| Editor extensions ask through the browser, never through the agent's socket | `internal/agent/editor.go`, `clients/` | `TestEditorsReadWhatIgluSentOnTheSocketAndKeepWorkingCounts` |
| Data credentials come only from the broker, into memory; `iglu-hostd` takes only Iglu's certificate and its own folders | `internal/datasources/broker.go`, `internal/hostd` | `TestTheDataBrokerChecksEverythingAgainAndAuditsEachIssue`, `TestSecretsNeverReachADisk`, `TestOnlyIglusClientCertificateGetsIn` |
| Log streams are checked per source, and injected secrets are masked | `internal/api/live.go`, `internal/agent/logs.go` | `TestLogPagesNeedTheirPermission`, `TestTheConsoleFollowsLogsItsViewerMayRead`, `TestLogStreamReadsAnAllowedUnitAndMasksSecrets` |
| The `iglu` command's tokens open tunnels to their owner's igloos and nothing else, and renewing with a used token ends the sign-in | `internal/clitoken`, `internal/tunnel` | `TestACLITokenOpensOnlyItsOwnOperations`, `TestATunnelNeedsWhatTheOwnerAndTheIglooAllow`, `TestARefreshTokenUsedTwiceEndsTheSignIn` |
| Iglu protects branches with its own identity, on the one new repository, and says when it could not | `internal/source/protect.go`, `internal/projects/protect.go` | `TestGitHubAppProtectsTheDefaultBranch`, `TestAzureIdentityProtectsTheBranch`, `TestANewRepositorysBranchIsProtectedAfterItsFirstCommit` |
| An AI assistant gets the tools policy allows, acts only on a preview that is still true, once, and is told no names of other people or files | `internal/api/mcp.go`, `internal/api/mcptools.go` | `TestMcpNeedsItsScopeAndTheLevelOfThePolicy`, `TestAnMcpActionNeedsItsPreviewConfirmed`, `TestAnMcpActionStaysWithinThePersonsPolicies`, `TestMcpToolsKeepSecretsAndLogsBack` |
| An assistant is connected by its person alone, with the rights they ticked, and its tokens open `/mcp` and nothing else | `internal/api/assistants.go`, `internal/clitoken/assistants.go` | `TestAnAssistantConnectsWithTheAddressAlone`, `TestWhatAPersonIsAskedToConnect`, `TestTheMcpAddressTakesAssistantsTokensOnly`, `TestACodeIsForOneRequestAndOneUse` |
| An assistant works in an igloo as its user, inside the home folder, and only where files may be downloaded | `internal/api/mcpcode.go`, `internal/agent/assist.go` | `TestAnAssistantCodesInItsPersonsIgloo`, `TestAnAssistantChangesFilesAsDevCould`, `TestAnAssistantsCommandIsStoppedAndFrozen` |
| `call_operation` has its person's rights, needs a preview for a change, and leaves out what would outlive the connection | `internal/api/mcpops.go` | `TestEveryOperationIsOfferedToAssistantsOrKept`, `TestAnAssistantUsesTheRestOfIgluAsItsPerson`, `TestAnAssistantAdministersWithItsPersonsAccess` |
| An SSH connection needs a live key, its owner's own igloo, its switch and the policy, and forwards only ports policy allows | `internal/sshgate`, `internal/tunnel/ssh.go`, `internal/agent/ssh.go` | `TestWhoIsNotLetIn`, `TestAnOpenConnectionIsCut`, `TestOnlyTheIgloosOwnPortsAreForwarded`, `TestTheSSHPortOpensWithTheLocalEditor` |
| Synced settings are encrypted, go only to their owner's igloos, and carry no other file; a dotfiles script runs as `dev` and is stopped after 5 minutes | `internal/igloos/personal.go`, `internal/agent/personal.go` | `TestExportRefusesRatherThanLeavesOut`, `TestImportWritesOnlyEditorSettings`, `TestExtensionsArePutInAsTheIgloosPolicyAllows`, `TestDotfilesStopsAScriptThatHangs`, `TestEditorSettingsOnProfile` |
| Nobody sees a Windows igloo's password: it is new at each start, sealed in the database, and used only by the desktop of the igloo's owner, or of support staff while they may | `internal/igloos/desktop.go`, `internal/desktop` | `TestAWindowsIglooGetsAPasswordNobodySees`, `TestEveryStartGivesTheDesktopANewPassword`, `TestADesktopIsForItsOwner` |
| Policy decides what a desktop lets in and out, and an open one is cut when that changes | `internal/desktop/desktop.go`, `internal/guac` | `TestThePoliciesDecideWhatADesktopMayDo`, `TestTheClipboardAndFilesStayShut`, `TestFilesGoThroughTheRulesAndDoNotStay`, `TestAnOpenDesktopIsCut` |
| A desktop that must be recorded is, or it closes; only command auditors play recordings, with a reason that is audited first | `internal/desktop/desktop.go`, `internal/desktop/recordings.go` | `TestADesktopEndsWhenItsRecordingStops`, `TestEachReadOfARecordingIsAuditedFirst` |
| A guest in someone's igloo does no more than the owner invited them to and the owner's policies allow at that moment, and is out when either ends | `internal/collab`, `internal/workspace` | `TestAGuestHoldsTheirRoleOnlyWhileTheyAreIn`, `TestTheOwnersPoliciesHoldAtEveryCheck`, `TestAGuestOpensWhatTheirInvitationGives`, `TestSweepEndsWhatIsOver` |
| A guest who watches changes nothing: in VS Code the owner's editor refuses it, in JupyterLab Iglu's proxy does, and the desktop takes no input | `deploy/template/collab/guard.js`, `internal/workspace/jupyter.go`, `internal/guac/relay.go` | `TestWhatAGuestSendsToASharedDocument`, `TestWhatAGuestMayDoInJupyterLab`, `TestAGuestJoinsTheOwnersDesktop`, `TestOthersJoinADesktop` |
| A guest who may not run code gets no script into a notebook, where it would run in the owner's browser: they put in no results, not through the file either | `internal/agent/jupyter/iglu_jupyter.py`, `internal/workspace/jupyter.go` | `test_a_guest_puts_in_no_result`, `test_a_changed_file_brings_no_result_into_a_trusted_cell`, `TestWhatAGuestSendsToASharedDocument` |
| A guest's editor runs inside the igloo and reaches nothing there but its own folder and the shared session | `internal/agent/guests.go`, `internal/agent/sandbox_linux.go` | `TestAGuestsEditorReachesOnlyItsOwn`, `TestAGuestsEditorNeedsAUserOfItsOwn`, `TestTheRelaySaysWhoIsWhoAndKeepsTheTokens` |
| An igloo reaches the collaboration server only while someone is invited into it | `internal/egress` | `TestTheIglooIsFoundByItsActiveAddress`, `TestTheCollaborationServerMayBeOnIglusOwnHost` |
| A repository sets igloos up only where the policy and the administrator's list allow it, asks for no more than the person may have, and runs only the steps of the file the person was shown | `internal/api/reposetup.go`, `internal/repoconfig`, `internal/agent/setup.go` | `TestARepositorysFileIsCheckedAgainstWhatThePersonMayHave`, `TestAnIglooIsSetUpFromTheFileThePersonAgreedTo`, `TestASetupStepComesFromTheCloneAndOnlyFromTheFileIgluChecked`, `TestTheRepositorysVariablesReachDevsShellsAndNoOneElses` |
| Only a pull request its reviewer can see opens in an igloo, a fork's only where the administrator allows it and never with its own setup, no git hook of its own runs while Iglu fetches it, and no work that is not pushed is deleted with it | `internal/igloos/pr.go`, `internal/api/pulls.go`, `internal/agent/pr.go` | `TestForPRSaysWhatToClone`, `TestAPullRequestOpensInASmallerIglooOfItsOwn`, `TestAStoppedPullRequestIglooIsDeletedOnlyWhenNothingIsLost`, `TestAPullRequestIsCheckedOutAndUpdated` |
| A webhook proves itself, and only makes Iglu look a pull request up | `internal/api/webhooks.go` | `TestAWebhookProvesItselfAndOnlyNamesThePullRequest` |
| A ticket's decision is refused when it comes from the people in the request, across a barrier or from nobody the tool names, and a ticketing webhook only makes Iglu read the ticket sooner | `internal/ticketing/decide.go`, `internal/api/ticketdecide.go` | `TestNobodyDecidesTheirOwnRequestInItsTicket`, `TestWhoseDecisionInATicketCounts`, `TestWhatRulesOutAnApproverRulesThemOutInTickets`, `TestTicketingWebhooksProveThemselves` |
| Nothing in a request adds to a ticket's template or becomes markup there | `internal/ticketing/mappings.go`, `internal/ticketing/tools.go` | `TestTemplatesAreFilledWithoutLettingARequestAddToThem`, `TestTextBecomesWhatTheAPITakes` |
| A problem report holds only what its sender was shown, about their own igloo, and helpdesk across a barrier does not see it | `internal/problems`, `internal/api/problems.go` | `TestAProblemReportShowsWhatItSends`, `TestALineOfDiagnosticsStaysOneLine`, `TestABarrierHidesProblemReports` |
| The first start is for the home network, for whoever has the code, and for one time; nothing else is served until it is finished | `internal/api/firststart.go`, `internal/home/near.go`, `cmd/iglu-server/firststart.go` | `TestAServerThatIsNotSetUpServesTheFirstStartOnly`, `TestTheFirstStartIsForTheHomeNetworkAlone`, `TestTheFirstStartAsksForItsCode`, `TestTheFirstStartIsGoneOnceIgluIsSetUp`, `TestAConfiguredServerNeverServesTheFirstStart` |
| A home's passcode is taken near home only and runs out of tries; nobody but the owner is ever let in, and a company has none | `internal/home`, `internal/api/home.go` | `TestAPasscodeIsTakenFromTheHomeNetworkOnly`, `TestARequestThatAProxyForwardsIsAsFarAsTheFarthestItNames`, `TestThePasscodeOpensIgluAndWrongOnesRunOut`, `TestAHomeStaysOne`, `TestACompanyHasNoHome`, `TestAHomeAndACompanyDoNotMix` |
| An app or site at home is on an origin of its own, and gets none of Iglu's cookies | `internal/homeports`, `internal/workspace`, `internal/hosting` | `TestAPortAnswersForWhatHasIt`, `TestAnAppAtHomeIsOnAPortOfItsOwn`, `TestASiteAtHomeIsOnAPortOfItsOwn`, `TestABrowserForgetsWhatThePlaceBeforeStored` |
| The certificate authority of a home vouches for that home only, and HTTPS alone is switched on only over HTTPS | `internal/home/https.go`, `internal/api/homehttps.go` | `TestAHomeVouchesForItselfAndNobodyElse`, `TestTheOwnerSetsUpHTTPS`, `TestPortsLeaveForHTTPSOnceTheOwnerWantsNothingElse` |
| A backup opens with its passphrase only, is read as data, and changes nothing unless all of it fits | `internal/backup`, `internal/store/beside.go`, `cmd/iglu-server/restore.go` | `TestABackupPutsEverythingBack`, `TestAFileThatIsNoBackupIsRefused`, `TestADamagedBackupChangesNothing`, `TestAHomeComesBackFromItsBackup`, `TestTheOwnerSetsUpBackups` |
| On a server that the installer set up, igloos reach the internet through Iglu, and neither the home network nor Proxmox | `scripts/install-home.sh`, `deploy/igloo-gateway.nft` | `make test-proxmox-home` |
| A Proxmox certificate that no authority signed is used only after somebody confirmed its fingerprint | `internal/proxmox/look.go` | `TestALookAtANewServerAsksForItsCertificateToBeTrustedFirst` |
| Dependencies are pinned and checked | `go.sum`, `web/package-lock.json` | `make audit`, on every pull request |

Builds are reproducible (`-trimpath`, no C code). Releases of the `iglu` command carry a
signed list of checksums ([versions](admin/command-line.md#versions)).

## What is left over

These risks are known and accepted, or need the firm to do something:

| Risk | What helps |
|---|---|
| **A forwarded port trusts the whole laptop.** Any program on it can use the port, and `iglu forward` passes bytes on without reading them, as `ssh -L` does, so a web page could reach an app that ignores the host name it is asked for. `iglu up` refuses other websites' requests | Prefer `iglu up` for web apps; close the command when done |
| **An allowed host can carry data out.** The proxy sees host names, not contents | Keep egress sets short; use mirrors; watch the traffic counts |
| **DNS queries can carry data out** a little at a time | A resolver that answers only what igloos need |
| **Alerts notice, and mostly do not stop.** A rule looks once a minute, and someone patient stays under its limits | Keep the hard controls; let a rule quarantine or freeze where being wrong is cheap |
| **What people can see, they can copy**, by clipboard, typing or a phone | Limit who can open the data at all |
| **Files are kept back from a share by name.** A password inside `notes.md` is shown to whoever the igloo is shared with | [Secret scanning](admin/secret-scanning.md); leave `sharing.share_view` off where it matters |
| **What somebody put on an igloo's disk goes along** when it is copied, transferred or exported: a key they made, a password in a notebook. A team template is cleaned first, but only of what usual programs keep | The dialogs say so. Keep credentials in [Secrets](admin/secrets.md), which Iglu never writes to the disk |
| **The scan does not read the Git history** of an exported work folder | [Secret scanning](admin/secret-scanning.md) before each commit; `features.export` left `off` where it matters |
| **An imported disk is trusted.** Iglu checks the container around it, not the programs on it, and they run as the new owner | Import only files whose origin you know ([imports](admin/exports.md#import)) |
| **Controls inside the igloo can be worked around** by the person in it: extensions, git hooks, the terminal switch, [command audit](admin/command-audit.md) | They are marked *advisory* in the [README](../README.md#hard-and-advisory-controls); use push protection at the git host as the hard control |
| **Containers share the node's kernel.** A kernel flaw could let an igloo reach its node | Patch nodes often ([README](../README.md#patching-proxmox-nodes)); do not allow Docker or administrator rights where they are not needed; give work that needs both a [virtual machine](admin/vm-igloos.md) |
| **Containers with a graphics card also share its driver**, a large piece of the node's kernel that they call directly, and on a shared card its memory without any wall between them | Share cards only among people who may see each other's work; give the others a slice, or a virtual machine with a whole card ([graphics cards](admin/gpu.md)); update the driver as you do the kernel |
| **Whoever has a virtual machine with a whole card controls that card**, its firmware included, and the next igloo gets the same card | Give whole cards to people you trust ([graphics cards](admin/gpu.md#what-is-different-for-an-igloo-with-a-gpu)) |
| **The saved memory of a virtual machine holds secrets.** With `saving.vm_ram_snapshots` on, whatever its programs had in memory lies on the igloo storage until the save point goes | It is off by default; turn it on only on encrypted storage ([virtual machine igloos](admin/vm-igloos.md#saving-with-programs-running)) |
| **`guacd` reads what a hostile igloo sends**, in C code that has had holes before, and it knows the password of each desktop it opens | It runs as Iglu's user with a read-only disk and no rights of its own, and listens on loopback only. Keep it up to date ([Windows igloos](admin/windows-igloos.md#2-run-guacd)) |
| **An administrator in a Windows igloo can read every credential in it** | Service accounts are not attached there, also not after the rights are taken away or in a copy of its disk (`TestAFormerAdministratorIsRemembered`). Leave `features.sudo` off for Windows where data sources matter |
| **A Linux virtual machine igloo signs in to its network drives itself**, so whoever becomes root in it reads that password | A shared account's drive is never attached where the person has, or had, administrator rights (`TestAVirtualMachineConnectsItsOwnDrives`). A person's own sign-in is theirs to know |
| **A network drive opens its whole file server to a Windows igloo**, as far as its service account's rights go | A source that allows only some folders is refused there. Give each source an account that can read or write only what the source is for |
| **A recorded desktop shows whatever was on the screen**, private things too | Only command auditors play it, with an audited reason; keep recordings no longer than you need ([recording](admin/windows-igloos.md#recording)) |
| **A Windows igloo is scanned less well.** The scan knows the programs, not the holes in Windows itself | Rebuild the template after Microsoft's monthly updates; let Iglu install them in the igloos |
| **A virtual machine's backup holds its agent's credentials**, which a container's leaves out | They end at the igloo's next start and work from no other igloo; encrypt the backups |
| **A guest with a terminal, or who runs notebook cells, is as powerful in the igloo as its owner**, and can read its secrets and data there | Leave `collab.pair_terminal` off, or allow it where every guest may see what the igloo holds ([live collaboration](admin/collaboration.md#what-guests-can-do)) |
| **A guest who works along can put code into a file that the owner then runs**, as any colleague who commits to a repository can | Invite people to pair whom you would let push; let others watch |
| **Hidden files are hidden by name** from guests too | As for shares, above |
| **Cells that a guest runs in JupyterLab run as the owner**, and no log says who ran them | The audit log says who had JupyterLab open, and as what |
| **Admins of the systems around Iglu** (Proxmox, the host, Entra, the secrets store) can bypass it | Keep them few, separate and audited there |
| **The audit chain shows tampering but cannot undo it.** Someone who controls the database could cut off its end and rebuild | Archive it to storage that cannot be rewritten ([audit](admin/audit.md)) |
| **The event of work outside Iglu's database can be lost**, such as a repository made at GitHub or an export, if Iglu stops right after it. Changes inside it are saved together with their event | The provider's own audit log has the repository; the event is written within the same request (D-971) |
| **The GitHub App's private key can administer every repository the app is installed on**, and the Azure DevOps identity can change policies where it is allowed to | Install the app only where Iglu makes repositories; allow the identity *Edit policies* and *Read* only; keep both in the secrets store |
| **Whoever can change a trusted repository can run commands in its users' igloos**, with those people's access inside them | Trust few repositories, with a protected main branch ([repository setup](admin/repo-setup.md)) |
| **A pull request igloo runs code that nobody has reviewed yet**, with its owner's access inside the igloo; with forks allowed, that of people outside the firm | Leave `source.allow_fork_prs` off, or allow it where pull request igloos reach little. Iglu never runs a fork's setup steps ([pull request igloos](admin/pr-environments.md)) |
| **Repository administrators can remove branch protection** at the provider, and Iglu does not put it back | Let few people administer repositories; use an organisation ruleset for what must always hold |
| **Backups hold everything.** Whoever has the database, `IGLU_ENC_KEYS` and the backup key has it all | Keep the three apart ([platform backups](admin/platform-backups.md)) |
| **Encryption at rest protects disks that are off.** Root on a running node reads every igloo on it, and a check trusts what the node says about itself | Keep the nodes' administrators few; bind disk keys to the TPM ([encryption at rest](admin/storage-encryption.md)) |
| **Where tickets decide, the ticketing tool's admins can approve anything there.** Iglu refuses the people in a request, but believes the tool about who approved | Let few people administer it; keep the kinds of request that matter most decided in Iglu ([ticketing](admin/ticketing.md#who-decides)) |
| **Tickets leave Iglu.** Reasons and names of data sources go into a tool with its own readers and its own retention | Map only the fields the process needs; restrict who reads the table or the project |
| **Iglu's Proxmox token can delete or restore everything on the backup, archive and export storages**, because Proxmox asks for that right to plan a backup and once a container is gone, and an archive is an igloo's only copy | Use each for nothing else, and sync them to a second storage that the token cannot reach ([backups](admin/backups.md), [the archive](admin/archive.md), [exports](admin/exports.md#set-up-the-storage)) |
| **Iglu's Proxmox token can read the configuration of every guest and the firewall rules of the nodes**, without passwords and keys, because Proxmox shows a node's size only with the right to audit it | Keep secrets out of guests' descriptions; use a cluster for Iglu alone if that is too much ([Proxmox](admin/proxmox.md#create-the-api-token)) |
| **An Iglu at home speaks plain HTTP until HTTPS is set up**, so a device in the same network that can listen in on another's traffic could read the passcode and the session. Until then an igloo's page can also sign the browser out, by setting a cookie of Iglu's to nonsense | **Home settings → Secure connection**, then **Use HTTPS only**; keep guests and gadgets in a network of their own |
| **The certificate of a home is downloaded over plain HTTP**, before there is anything to check it with. Somebody who changes traffic in the network at that moment could hand out another | Do it in your own network, and compare the fingerprint if in doubt |
| **Whoever holds a device that entered the passcode is the owner of an Iglu at home**, for 180 days after its last use | Lock your devices; **Home settings → Passcode & devices** signs a lost one out |
| **The keys of an Iglu at home lie on the same computer as its database**, so whoever has the whole disk has the secrets in it | Encrypt the server's disk; keep a copy of `enc-keys` apart from the copies of the database, or make [backups](admin/home.md#backups), which are encrypted |
| **Whoever has a backup of Iglu and its passphrase has every secret in it**, and can try passphrases on a stolen file for as long as they like. Each try costs a second and 256 MB | Use a long passphrase that you use nowhere else, and keep it apart from the file |
| **While Iglu is down nobody can sign in, and igloos lose the proxy** | Run [two or more servers](admin/high-availability.md), monitor them, and test restoring them |
