import { UpdateToast } from './components'
import '@fontsource-variable/ibm-plex-sans'
import './styles/tokens.css'
import './styles/base.css'
import { StrictMode, Suspense } from 'react'
import { page } from './page'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, Route, Routes } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { ErrorState, Skeleton } from './components'
import { MockSignIn } from './pages/MockSignIn'
import { BreakGlass } from './pages/BreakGlass'
import { NotFound } from './pages/NotFound'
import { Dashboard } from './pages/Dashboard'
import { SiteNotFound } from './pages/SiteNotFound'
import { Shell } from './pages/Shell'
import { SignIn } from './pages/SignIn'

// Pages load when first opened, so the first visit fetches only the shell.
const DesignSystem = page(() => import('./pages/DesignSystem'), 'DesignSystem')
const ReposPage = page(() => import('./pages/ReposPage'), 'ReposPage')
const SharedPage = page(() => import('./pages/SharedPage'), 'SharedPage')
const UserFirstDayPage = page(() => import('./pages/FirstDay'), 'UserFirstDayPage')
const Admins = page(() => import('./pages/Admins'), 'Admins')
const Assignments = page(() => import('./pages/Assignments'), 'Assignments')
const CheckAccess = page(() => import('./pages/CheckAccess'), 'CheckAccess')
const GiveRolePage = page(() => import('./pages/GiveRole'), 'GiveRolePage')
const GroupPage = page(() => import('./pages/Groups'), 'GroupPage')
const Groups = page(() => import('./pages/Groups'), 'Groups')
const GroupQuotasPage = page(() => import('./pages/GroupQuotas'), 'GroupQuotasPage')
const Notifications = page(() => import('./pages/Notifications'), 'Notifications')
const Decide = page(() => import('./pages/Decide'), 'Decide')
const Problems = page(() => import('./pages/Problems'), 'Problems')
const ProblemPage = page(() => import('./pages/Problems'), 'ProblemPage')
const TeamTemplates = page(() => import('./pages/TeamTemplates'), 'TeamTemplates')
const Reviews = page(() => import('./pages/Reviews'), 'Reviews')
const AccessReviewPage = page(() => import('./pages/AccessReviews'), 'AccessReviewPage')
const AccessReviews = page(() => import('./pages/AccessReviews'), 'AccessReviews')
const BarrierPage = page(() => import('./pages/Barriers'), 'BarrierPage')
const Barriers = page(() => import('./pages/Barriers'), 'Barriers')
const Profile = page(() => import('./pages/Profile'), 'Profile')
const Learn = page(() => import('./pages/Learn'), 'Learn')
const SearchPage = page(() => import('./pages/SearchPage'), 'SearchPage')
const MyData = page(() => import('./pages/MyData'), 'MyData')
const CommandAudit = page(() => import('./pages/CommandAudit'), 'CommandAudit')
const AdminPrivacy = page(() => import('./pages/AdminPrivacy'), 'AdminPrivacy')
const RoleEditorPage = page(() => import('./pages/RoleEditor'), 'RoleEditorPage')
const RolePage = page(() => import('./pages/Roles'), 'RolePage')
const Roles = page(() => import('./pages/Roles'), 'Roles')
const Policies = page(() => import('./pages/Policies'), 'Policies')
const PolicyPage = page(() => import('./pages/Policies'), 'PolicyPage')
const ChangeRequestPage = page(() => import('./pages/ChangeRequests'), 'ChangeRequestPage')
const ChangeRequests = page(() => import('./pages/ChangeRequests'), 'ChangeRequests')
const HistoryPage = page(() => import('./pages/History'), 'HistoryPage')
const DataSourcePage = page(() => import('./pages/DataSources'), 'DataSourcePage')
const DataSources = page(() => import('./pages/DataSources'), 'DataSources')
const DataAccessReport = page(() => import('./pages/DataAccessReport'), 'DataAccessReport')
const LearningReport = page(() => import('./pages/LearningReport'), 'LearningReport')
const TutorialEditor = page(() => import('./pages/TutorialEditor'), 'TutorialEditor')
const TutorialLibrary = page(() => import('./pages/TutorialLibrary'), 'TutorialLibrary')
const EgressSetPage = page(() => import('./pages/EgressSets'), 'EgressSetPage')
const EgressSets = page(() => import('./pages/EgressSets'), 'EgressSets')
const CABundlePage = page(() => import('./pages/CABundles'), 'CABundlePage')
const CABundles = page(() => import('./pages/CABundles'), 'CABundles')
const SecretPage = page(() => import('./pages/Secrets'), 'SecretPage')
const Secrets = page(() => import('./pages/Secrets'), 'Secrets')
const FirstStart = page(() => import('./pages/FirstStart'), 'FirstStart')
const Https = page(() => import('./pages/HomeHttps'), 'Https')
const HomeSettings = page(() => import('./pages/HomeSettings'), 'HomeSettings')
const SetupWizard = page(() => import('./pages/SetupWizard'), 'SetupWizard')
const SharedViewer = page(() => import('./pages/SharedViewer'), 'SharedViewer')
const StatusAdmin = page(() => import('./pages/StatusAdmin'), 'StatusAdmin')
const Operations = page(() => import('./pages/Operations'), 'Operations')
const PackageProfilePage = page(() => import('./pages/PackageProfiles'), 'PackageProfilePage')
const PackageProfiles = page(() => import('./pages/PackageProfiles'), 'PackageProfiles')
const AIProviderPage = page(() => import('./pages/AIProviders'), 'AIProviderPage')
const Integrations = page(() => import('./pages/Integrations'), 'Integrations')
const TicketConnectionPage = page(() => import('./pages/TicketConnection'), 'TicketConnectionPage')
const MockDirectory = page(() => import('./pages/MockDirectory'), 'MockDirectory')
const MockTickets = page(() => import('./pages/MockTickets'), 'MockTickets')
const TicketMappingPage = page(() => import('./pages/TicketMapping'), 'TicketMappingPage')
const AIProviders = page(() => import('./pages/AIProviders'), 'AIProviders')
const PendingUserPage = page(() => import('./pages/PendingUsers'), 'PendingUserPage')
const PendingUsers = page(() => import('./pages/PendingUsers'), 'PendingUsers')
const AdminUsage = page(() => import('./pages/AdminUsage'), 'AdminUsage')
const UsageRatesPage = page(() => import('./pages/AdminUsage'), 'UsageRatesPage')
const Budgets = page(() => import('./pages/Budgets'), 'Budgets')
const GroupBudgetPage = page(() => import('./pages/Budgets'), 'GroupBudgetPage')
const MyUsagePage = page(() => import('./pages/Usage'), 'MyUsagePage')
const AIUsage = page(() => import('./pages/AIUsage'), 'AIUsage')
const CodeQualityProfilePage = page(() => import('./pages/CodeQualityProfiles'), 'CodeQualityProfilePage')
const CodeQualityProfiles = page(() => import('./pages/CodeQualityProfiles'), 'CodeQualityProfiles')
const RuntimeReport = page(() => import('./pages/RuntimeReport'), 'RuntimeReport')
const CodeQualityReport = page(() => import('./pages/CodeQualityReport'), 'CodeQualityReport')
const AdminDownloads = page(() => import('./pages/AdminDownloads'), 'AdminDownloads')
const DLPPatternPage = page(() => import('./pages/AdminDownloads'), 'DLPPatternPage')
const Approvals = page(() => import('./pages/Approvals'), 'Approvals')
const DownloadApprovalPage = page(() => import('./pages/Downloads'), 'DownloadApprovalPage')
const DownloadApprovals = page(() => import('./pages/Downloads'), 'DownloadApprovals')
const MyDownloads = page(() => import('./pages/Downloads'), 'MyDownloads')
const Desktop = page(() => import('./pages/Desktop'), 'Desktop')
const Connect = page(() => import('./pages/Connect'), 'Connect')
const Device = page(() => import('./pages/Device'), 'Device')
const Runtimes = page(() => import('./pages/Runtimes'), 'Runtimes')
const Templates = page(() => import('./pages/Templates'), 'Templates')
const PackageRegistries = page(() => import('./pages/PackageRegistries'), 'PackageRegistries')
const PackageRegistryPage = page(() => import('./pages/PackageRegistries'), 'PackageRegistryPage')
const OverridePage = page(() => import('./pages/Overrides'), 'OverridePage')
const Overrides = page(() => import('./pages/Overrides'), 'Overrides')
const Audit = page(() => import('./pages/Audit'), 'Audit')
const Alerts = page(() => import('./pages/Alerts'), 'Alerts')
const AlertPageView = page(() => import('./pages/Alerts'), 'AlertPageView')
const AlertRules = page(() => import('./pages/AlertRules'), 'AlertRules')
const AlertRulePage = page(() => import('./pages/AlertRules'), 'AlertRulePage')
const Live = page(() => import('./pages/Live'), 'Live')
const Capacity = page(() => import('./pages/Capacity'), 'Capacity')
const Cluster = page(() => import('./pages/Cluster'), 'Cluster')
const Exports = page(() => import('./pages/Exports'), 'Exports')
const AdminBackups = page(() => import('./pages/AdminBackups'), 'AdminBackups')
const Upgrades = page(() => import('./pages/Upgrades'), 'Upgrades')
const SystemStatus = page(() => import('./pages/SystemStatus'), 'SystemStatus')
const Settings = page(() => import('./pages/Settings'), 'Settings')
const IglooPage = page(() => import('./pages/IglooPage'), 'IglooPage')
const AdminHosting = page(() => import('./pages/AdminHosting'), 'AdminHosting')
const MyJobs = page(() => import('./pages/Jobs'), 'MyJobs')
const SessionPage = page(() => import('./pages/SessionPage'), 'SessionPage')
const SitePage = page(() => import('./pages/SitePage'), 'SitePage')
const Users = page(() => import('./pages/Users'), 'Users')
const NewProject = page(() => import('./pages/Projects'), 'NewProject')
const ProjectPage = page(() => import('./pages/Projects'), 'ProjectPage')
const Projects = page(() => import('./pages/Projects'), 'Projects')
const NamingRulePage = page(() => import('./pages/RepoCatalog'), 'NamingRulePage')
const NamingRules = page(() => import('./pages/RepoCatalog'), 'NamingRules')
const BranchProtectionPage = page(() => import('./pages/RepoCatalog'), 'BranchProtectionPage')
const BranchProtections = page(() => import('./pages/RepoCatalog'), 'BranchProtections')
const RepoLocationPage = page(() => import('./pages/RepoCatalog'), 'RepoLocationPage')
const RepoLocations = page(() => import('./pages/RepoCatalog'), 'RepoLocations')
const RepoTemplatePage = page(() => import('./pages/RepoCatalog'), 'RepoTemplatePage')
const RepoTemplates = page(() => import('./pages/RepoCatalog'), 'RepoTemplates')

// One catch-all route on a data router, which useBlocker needs; the routes are below.
function App() {
  return (
    <>
    <Routes>
      <Route path="/sign-in" element={<SignIn />} />
      <Route path="/mock/sign-in" element={<MockSignIn />} />
      <Route path="/break-glass" element={<BreakGlass />} />
      <Route path="/https" element={<Suspense fallback={<Skeleton label="Opening the page" />}><Https /></Suspense>} />
      <Route
        path="/set-up/:page?"
        element={
          <Suspense>
            <FirstStart />
          </Suspense>
        }
      />
      <Route path="/design-system" element={<Suspense fallback={<Skeleton label="Opening the design system" />}><DesignSystem /></Suspense>} />
      <Route path="/sites/not-found" element={<SiteNotFound />} />
      <Route path="/desktop/:id" element={<Suspense fallback={<Skeleton label="Opening the desktop" />}><Desktop /></Suspense>} />
      <Route element={<Shell />}>
        <Route index element={<Dashboard />} />
        <Route path="igloos/:id" element={<IglooPage />} />
        <Route path="sites/:id" element={<SitePage />} />
        <Route path="sessions/:id" element={<SessionPage />} />
        <Route path="jobs" element={<MyJobs />} />
        <Route path="usage" element={<MyUsagePage />} />
        <Route path="projects" element={<Projects />} />
        <Route path="repos" element={<ReposPage />} />
        <Route path="team-templates" element={<TeamTemplates />} />
        <Route path="shared" element={<SharedPage />} />
        <Route path="shared/:view" element={<SharedViewer />} />
        <Route path="projects/new" element={<NewProject />} />
        <Route path="projects/:id" element={<ProjectPage />} />
        <Route path="profile" element={<Profile />} />
        <Route path="home-settings/:section?" element={<HomeSettings />} />
        <Route path="device" element={<Device />} />
        <Route path="connect" element={<Connect />} />
        <Route path="learn" element={<Learn />} />
        <Route path="learn/:id" element={<Learn />} />
        <Route path="search" element={<SearchPage />} />
        <Route path="my-data" element={<MyData />} />
        <Route path="admin/privacy" element={<AdminPrivacy />} />
        <Route path="admin/command-audit" element={<CommandAudit />} />
        <Route path="requests" element={<Decide />} />
        <Route path="reviews" element={<Reviews />} />
        <Route path="downloads" element={<MyDownloads />} />
        <Route path="approvals" element={<Approvals />} />
        <Route path="approvals/downloads" element={<DownloadApprovals />} />
        <Route path="approvals/downloads/:id" element={<DownloadApprovalPage />} />
        <Route path="notifications" element={<Notifications />} />
        <Route path="admin/roles" element={<Roles />} />
        <Route path="admin/roles/new" element={<RoleEditorPage />} />
        <Route path="admin/roles/:id" element={<RolePage />} />
        <Route path="admin/roles/:id/history" element={<HistoryPage kind="role" />} />
        <Route path="admin/roles/:id/edit" element={<RoleEditorPage />} />
        <Route path="admin/assignments" element={<Assignments />} />
        <Route path="admin/assignments/:id/history" element={<HistoryPage kind="role_assignment" />} />
        <Route path="admin/admins" element={<Admins />} />
        <Route path="admin/check-access" element={<CheckAccess />} />
        <Route path="admin/users" element={<Users />} />
        <Route path="admin/users/pending" element={<PendingUsers />} />
        <Route path="admin/users/pending/:id" element={<PendingUserPage />} />
        <Route path="admin/users/:id/first-day" element={<UserFirstDayPage />} />
        <Route path="admin/groups" element={<Groups />} />
        <Route path="admin/groups/:id" element={<GroupPage />} />
        <Route path="admin/groups/:id/history" element={<HistoryPage kind="group" />} />
        <Route path="admin/groups/:id/quotas" element={<GroupQuotasPage />} />
        <Route path="admin/groups/:id/quotas/changes" element={<HistoryPage kind="group_quota" />} />
        <Route path="admin/groups/:id/budget" element={<GroupBudgetPage />} />
        <Route path="admin/groups/:id/budget/history" element={<HistoryPage kind="budget" />} />
        <Route path="admin/usage" element={<AdminUsage />} />
        <Route path="admin/usage/rates" element={<UsageRatesPage />} />
        <Route path="admin/usage/rates/:id/history" element={<HistoryPage kind="usage_rates" />} />
        <Route path="admin/budgets" element={<Budgets />} />
        <Route path="admin/groups/:id/policies/history" element={<HistoryPage kind="group_policies" />} />
        <Route path="admin/policies" element={<Policies />} />
        <Route path="admin/policies/:id" element={<PolicyPage />} />
        <Route path="admin/policies/:id/history" element={<HistoryPage kind="policy" />} />
        <Route path="admin/changes" element={<ChangeRequests />} />
        <Route path="admin/access-reviews" element={<AccessReviews />} />
        <Route path="admin/access-reviews/:id" element={<AccessReviewPage />} />
        <Route path="admin/barriers" element={<Barriers />} />
        <Route path="admin/barriers/:id" element={<BarrierPage />} />
        <Route path="admin/barriers/:id/history" element={<HistoryPage kind="barrier" />} />
        <Route path="admin/changes/:id" element={<ChangeRequestPage />} />
        <Route path="admin/data-sources" element={<DataSources />} />
        <Route path="admin/data-sources/report" element={<DataAccessReport />} />
        <Route path="admin/learning" element={<LearningReport />} />
        <Route path="admin/learning/tutorials" element={<TutorialLibrary />} />
        <Route path="admin/learning/tutorials/new" element={<TutorialEditor />} />
        <Route path="admin/learning/tutorials/:id" element={<TutorialEditor />} />
        <Route path="admin/learning/tutorials/:id/history" element={<HistoryPage kind="tutorial" />} />
        <Route path="admin/data-sources/:slug" element={<DataSourcePage />} />
        <Route path="admin/data-sources/:slug/history" element={<HistoryPage kind="data_source" />} />
        <Route path="admin/egress-sets" element={<EgressSets />} />
        <Route path="admin/egress-sets/:id" element={<EgressSetPage />} />
        <Route path="admin/egress-sets/:id/history" element={<HistoryPage kind="egress_set" />} />
        <Route path="admin/package-registries" element={<PackageRegistries />} />
        <Route path="admin/package-registries/:id" element={<PackageRegistryPage />} />
        <Route path="admin/package-registries/:id/history" element={<HistoryPage kind="package_registry" />} />
        <Route path="admin/ca-bundles" element={<CABundles />} />
        <Route path="admin/status" element={<StatusAdmin />} />
        <Route path="admin/status/:id/history" element={<HistoryPage kind="status_component" />} />
        <Route path="admin/operations" element={<Operations />} />
        <Route path="admin/ca-bundles/:id" element={<CABundlePage />} />
        <Route path="admin/secrets" element={<Secrets />} />
        <Route path="admin/secrets/:id" element={<SecretPage />} />
        <Route path="admin/secrets/:id/history" element={<HistoryPage kind="secret" />} />
        <Route path="admin/ca-bundles/:id/history" element={<HistoryPage kind="ca_bundle" />} />
        <Route path="admin/package-profiles" element={<PackageProfiles />} />
        <Route path="admin/package-profiles/:id" element={<PackageProfilePage />} />
        <Route path="admin/package-profiles/:id/history" element={<HistoryPage kind="package_profile" />} />
        <Route path="admin/templates" element={<Templates />} />
        <Route path="admin/templates/:id/history" element={<HistoryPage kind="template_version" />} />
        <Route path="admin/runtimes" element={<Runtimes />} />
        <Route path="admin/runtimes/:id/history" element={<HistoryPage kind="runtime_version" />} />
        <Route path="admin/code-quality" element={<CodeQualityProfiles />} />
        <Route path="admin/code-quality/report" element={<CodeQualityReport />} />
        <Route path="admin/code-quality/:id" element={<CodeQualityProfilePage />} />
        <Route path="admin/code-quality/:id/history" element={<HistoryPage kind="code_quality_profile" />} />
        <Route path="mock/scim" element={<MockDirectory />} />
        <Route path="mock/tickets" element={<MockTickets />} />
        <Route path="admin/integrations" element={<Integrations />} />
        <Route path="admin/integrations/mappings/:kind" element={<TicketMappingPage />} />
        <Route path="admin/integrations/mappings/:id/history" element={<HistoryPage kind="ticket_mapping" />} />
        <Route path="admin/integrations/:id" element={<TicketConnectionPage />} />
        <Route path="admin/integrations/:id/history" element={<HistoryPage kind="ticket_integration" />} />
        <Route path="admin/ai-providers" element={<AIProviders />} />
        <Route path="admin/ai-providers/usage" element={<AIUsage />} />
        <Route path="admin/ai-providers/:id" element={<AIProviderPage />} />
        <Route path="admin/ai-providers/:id/history" element={<HistoryPage kind="ai_provider" />} />
        <Route path="admin/downloads" element={<AdminDownloads />} />
        <Route path="admin/downloads/patterns/:id" element={<DLPPatternPage />} />
        <Route path="admin/downloads/patterns/:id/history" element={<HistoryPage kind="dlp_pattern" />} />
        <Route path="admin/runtimes/report" element={<RuntimeReport />} />
        <Route path="admin/naming-rules" element={<NamingRules />} />
        <Route path="admin/naming-rules/:id" element={<NamingRulePage />} />
        <Route path="admin/naming-rules/:id/history" element={<HistoryPage kind="naming_rule" />} />
        <Route path="admin/repo-locations" element={<RepoLocations />} />
        <Route path="admin/repo-locations/:id" element={<RepoLocationPage />} />
        <Route path="admin/repo-locations/:id/history" element={<HistoryPage kind="repo_location" />} />
        <Route path="admin/branch-protection" element={<BranchProtections />} />
        <Route path="admin/branch-protection/:id" element={<BranchProtectionPage />} />
        <Route path="admin/branch-protection/:id/history" element={<HistoryPage kind="branch_protection_profile" />} />
        <Route path="admin/repo-templates" element={<RepoTemplates />} />
        <Route path="admin/repo-templates/:id" element={<RepoTemplatePage />} />
        <Route path="admin/repo-templates/:id/history" element={<HistoryPage kind="repo_template" />} />
        <Route path="admin/overrides" element={<Overrides />} />
        <Route path="admin/overrides/:user" element={<OverridePage />} />
        <Route path="admin/overrides/:user/history" element={<HistoryPage kind="override" />} />
        <Route path="admin/audit" element={<Audit />} />
        <Route path="admin/system" element={<SystemStatus />} />
        <Route path="admin/upgrades" element={<Upgrades />} />
        <Route path="admin/live" element={<Live />} />
        <Route path="admin/problems" element={<Problems />} />
        <Route path="admin/problems/:id" element={<ProblemPage />} />
        <Route path="admin/alerts" element={<Alerts />} />
        <Route path="admin/alerts/rules" element={<AlertRules />} />
        <Route path="admin/alerts/rules/:id" element={<AlertRulePage />} />
        <Route path="admin/alerts/rules/:id/history" element={<HistoryPage kind="anomaly_rule" />} />
        <Route path="admin/alerts/:id" element={<AlertPageView />} />
        <Route path="admin/capacity" element={<Capacity />} />
        <Route path="admin/cluster" element={<Cluster />} />
        <Route path="admin/exports" element={<Exports />} />
        <Route path="admin/backups" element={<AdminBackups />} />
        <Route path="admin/hosting" element={<AdminHosting />} />
        <Route path="admin/setup" element={<SetupWizard />} />
        <Route path="admin/settings" element={<Settings />} />
        <Route path="admin/settings/:category" element={<Settings />} />
        <Route path="admin/settings/history/:key" element={<HistoryPage kind="setting" />} />
        <Route path="admin/assignments/new" element={<GiveRolePage />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
      <UpdateToast />
    </>
  )
}

// Shown instead of the router's own error page, which prints the stack.
const broken = (
  <main className="page">
    <ErrorState title="This page stopped working" onRetry={() => window.location.reload()}>
      Something in Iglu went wrong while showing it. Load it again, or go back to the page you came from.
    </ErrorState>
  </main>
)

const router = createBrowserRouter([{ path: '*', element: <App />, errorElement: broken }])

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <RouterProvider router={router} />
  </StrictMode>,
)
