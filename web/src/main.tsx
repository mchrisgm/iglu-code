import { UserFirstDayPage } from './pages/FirstDay'
import { UpdateToast } from './components'
import '@fontsource-variable/ibm-plex-sans'
import './styles/tokens.css'
import './styles/base.css'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Route, Routes } from 'react-router'
import { Admins } from './pages/Admins'
import { Assignments } from './pages/Assignments'
import { CheckAccess } from './pages/CheckAccess'
import { DesignSystem } from './pages/DesignSystem'
import { GiveRolePage } from './pages/GiveRole'
import { GroupPage, Groups } from './pages/Groups'
import { GroupQuotasPage } from './pages/GroupQuotas'
import { MockSignIn } from './pages/MockSignIn'
import { BreakGlass } from './pages/BreakGlass'
import { NotFound } from './pages/NotFound'
import { Notifications } from './pages/Notifications'
import { Decide } from './pages/Decide'
import { Reviews } from './pages/Reviews'
import { AccessReviewPage, AccessReviews } from './pages/AccessReviews'
import { BarrierPage, Barriers } from './pages/Barriers'
import { Profile } from './pages/Profile'
import { Learn } from './pages/Learn'
import { SearchPage } from './pages/SearchPage'
import { MyData } from './pages/MyData'
import { AdminPrivacy } from './pages/AdminPrivacy'
import { RoleEditorPage } from './pages/RoleEditor'
import { RolePage, Roles } from './pages/Roles'
import { Policies, PolicyPage } from './pages/Policies'
import { ChangeRequestPage, ChangeRequests } from './pages/ChangeRequests'
import { HistoryPage } from './pages/History'
import { DataSourcePage, DataSources } from './pages/DataSources'
import { DataAccessReport } from './pages/DataAccessReport'
import { LearningReport } from './pages/LearningReport'
import { TutorialEditor } from './pages/TutorialEditor'
import { TutorialLibrary } from './pages/TutorialLibrary'
import { EgressSetPage, EgressSets } from './pages/EgressSets'
import { CABundlePage, CABundles } from './pages/CABundles'
import { SecretPage, Secrets } from './pages/Secrets'
import { SetupWizard } from './pages/SetupWizard'
import { StatusAdmin } from './pages/StatusAdmin'
import { Operations } from './pages/Operations'
import { PackageProfilePage, PackageProfiles } from './pages/PackageProfiles'
import { AIProviderPage, AIProviders } from './pages/AIProviders'
import { PendingUserPage, PendingUsers } from './pages/PendingUsers'
import { AIUsage } from './pages/AIUsage'
import { CodeQualityProfilePage, CodeQualityProfiles } from './pages/CodeQualityProfiles'
import { RuntimeReport } from './pages/RuntimeReport'
import { CodeQualityReport } from './pages/CodeQualityReport'
import { AdminDownloads, DLPPatternPage } from './pages/AdminDownloads'
import { DownloadApprovalPage, DownloadApprovals, MyDownloads } from './pages/Downloads'
import { Runtimes } from './pages/Runtimes'
import { Templates } from './pages/Templates'
import { PackageRegistries, PackageRegistryPage } from './pages/PackageRegistries'
import { OverridePage, Overrides } from './pages/Overrides'
import { Audit } from './pages/Audit'
import { Live } from './pages/Live'
import { Capacity } from './pages/Capacity'
import { Cluster } from './pages/Cluster'
import { SystemStatus } from './pages/SystemStatus'
import { Settings } from './pages/Settings'
import { Dashboard } from './pages/Dashboard'
import { IglooPage } from './pages/IglooPage'
import { AdminHosting } from './pages/AdminHosting'
import { SiteNotFound } from './pages/SiteNotFound'
import { SitePage } from './pages/SitePage'
import { Shell } from './pages/Shell'
import { SignIn } from './pages/SignIn'
import { Users } from './pages/Users'
import { NewProject, ProjectPage, Projects } from './pages/Projects'
import { NamingRulePage, NamingRules, RepoLocationPage, RepoLocations, RepoTemplatePage, RepoTemplates } from './pages/RepoCatalog'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <BrowserRouter>
      <Routes>
        <Route path="/sign-in" element={<SignIn />} />
        <Route path="/mock/sign-in" element={<MockSignIn />} />
        <Route path="/break-glass" element={<BreakGlass />} />
        <Route path="/design-system" element={<DesignSystem />} />
        <Route path="/sites/not-found" element={<SiteNotFound />} />
        <Route element={<Shell />}>
          <Route index element={<Dashboard />} />
          <Route path="igloos/:id" element={<IglooPage />} />
          <Route path="sites/:id" element={<SitePage />} />
          <Route path="projects" element={<Projects />} />
          <Route path="projects/new" element={<NewProject />} />
          <Route path="projects/:id" element={<ProjectPage />} />
          <Route path="profile" element={<Profile />} />
          <Route path="learn" element={<Learn />} />
          <Route path="search" element={<SearchPage />} />
          <Route path="my-data" element={<MyData />} />
          <Route path="admin/privacy" element={<AdminPrivacy />} />
          <Route path="requests" element={<Decide />} />
          <Route path="reviews" element={<Reviews />} />
          <Route path="downloads" element={<MyDownloads />} />
          <Route path="approvals/downloads" element={<DownloadApprovals />} />
          <Route path="approvals/downloads/:id" element={<DownloadApprovalPage />} />
          <Route path="notifications" element={<Notifications />} />
          <Route path="admin/roles" element={<Roles />} />
          <Route path="admin/roles/new" element={<RoleEditorPage />} />
          <Route path="admin/roles/:id" element={<RolePage />} />
          <Route path="admin/roles/:id/history" element={<HistoryPage kind="role" />} />
          <Route path="admin/roles/:id/edit" element={<RoleEditorPage />} />
          <Route path="admin/assignments" element={<Assignments />} />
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
          <Route path="admin/operations" element={<Operations />} />
          <Route path="admin/ca-bundles/:id" element={<CABundlePage />} />
          <Route path="admin/secrets" element={<Secrets />} />
          <Route path="admin/secrets/:id" element={<SecretPage />} />
          <Route path="admin/ca-bundles/:id/history" element={<HistoryPage kind="ca_bundle" />} />
          <Route path="admin/package-profiles" element={<PackageProfiles />} />
          <Route path="admin/package-profiles/:id" element={<PackageProfilePage />} />
          <Route path="admin/package-profiles/:id/history" element={<HistoryPage kind="package_profile" />} />
          <Route path="admin/templates" element={<Templates />} />
          <Route path="admin/runtimes" element={<Runtimes />} />
          <Route path="admin/code-quality" element={<CodeQualityProfiles />} />
          <Route path="admin/code-quality/report" element={<CodeQualityReport />} />
          <Route path="admin/code-quality/:id" element={<CodeQualityProfilePage />} />
          <Route path="admin/code-quality/:id/history" element={<HistoryPage kind="code_quality_profile" />} />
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
          <Route path="admin/repo-templates" element={<RepoTemplates />} />
          <Route path="admin/repo-templates/:id" element={<RepoTemplatePage />} />
          <Route path="admin/repo-templates/:id/history" element={<HistoryPage kind="repo_template" />} />
          <Route path="admin/overrides" element={<Overrides />} />
          <Route path="admin/overrides/:user" element={<OverridePage />} />
          <Route path="admin/overrides/:user/history" element={<HistoryPage kind="override" />} />
          <Route path="admin/audit" element={<Audit />} />
          <Route path="admin/system" element={<SystemStatus />} />
          <Route path="admin/live" element={<Live />} />
          <Route path="admin/capacity" element={<Capacity />} />
          <Route path="admin/cluster" element={<Cluster />} />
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
    </BrowserRouter>
  </StrictMode>,
)
