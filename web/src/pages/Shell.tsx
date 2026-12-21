import { useEffect, useState } from 'react'
import { Link, Outlet, useLocation, useNavigate } from 'react-router'
import { getJSON, post, type AdminWarning, type Me } from '../api/client'
import { Button, ErrorState, Icon, Logo, Skeleton } from '../components'
import { seesRequests } from './accessView'
import { ChangeReasonPrompt } from './ChangeReasonPrompt'
import { bellLabel, countText, unreadEvent } from './notificationView'
import { returnPath } from './roleDraft'
import { freezeText, type Freeze } from './operationsView'
import { bannerText, dotLabel, states, type StatusPage } from './statusView'
import './shell.css'
import { forgetOffline } from '../pwa'
import { useLoad } from './useLoad'

/**
 * The frame of every signed-in page. It asks the server who is signed in; the
 * server is the judge, so with no session it sends the browser to sign in.
 */
export function Shell() {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const me = useLoad(() => getJSON<Me>('/api/me'))
  const [signOutFailed, setSignOutFailed] = useState(false)
  const signedOut = me.status === 'error' && me.error.status === 401
  useEffect(() => {
    if (signedOut) navigate('/sign-in', { replace: true })
  }, [signedOut, navigate])

  // After signing in again for a change (step-up), go back to where it was asked for.
  const ready = me.status === 'ready'
  useEffect(() => {
    const back = ready && returnPath(sessionStorage)
    if (back) navigate(back, { replace: true })
  }, [ready, navigate])

  const status = useStatus(pathname, ready)
  const freezes = useFreezes(pathname, ready)

  const signOut = () =>
    post('/auth/logout').then(
      () => forgetOffline().then(() => navigate('/sign-in', { replace: true })),
      () => setSignOutFailed(true),
    )

  return (
    <>
      <header className="topbar">
        <Link to="/" className="topbar__home" aria-label="Iglu, go to the dashboard">
          <Logo title="" />
          <span className="topbar__name">Iglu</span>
        </Link>
        {me.status === 'ready' && (
          <nav aria-label="Main">
            <Link to="/projects" className="topbar__link" aria-current={pathname.startsWith('/projects') ? 'page' : undefined} data-tour="projects-link">
              Projects
            </Link>
            {seesRequests(me.data) && (
              <Link to="/requests" className="topbar__link" aria-current={pathname === '/requests' ? 'page' : undefined} data-tour="requests-link">
                Requests
              </Link>
            )}
            {me.data.review_items > 0 && (
              <Link to="/reviews" className="topbar__link" aria-current={pathname === '/reviews' ? 'page' : undefined} data-tour="reviews-link">
                Reviews
              </Link>
            )}
            {me.data.download_approvals > 0 && (
              <Link to="/approvals/downloads" className="topbar__link" aria-current={pathname.startsWith('/approvals/') ? 'page' : undefined} data-tour="approvals-link">
                Approvals
              </Link>
            )}
            {adminHome(me.data) && (
              <Link
                to={adminHome(me.data)!}
                className="topbar__link"
                aria-current={pathname.startsWith('/admin/') ? 'page' : undefined}
                data-tour="admin-link"
              >
                Admin
              </Link>
            )}
          </nav>
        )}
        {me.status === 'ready' && (
          <div className="topbar__user" data-tour="user-menu">
            <StatusDot status={status} />
            <Bell pathname={pathname} />
            <Link to="/profile" className="topbar__person" data-tour="profile-link">
              {me.data.display_name}
            </Link>
            <Button variant="ghost" className="topbar__button" onClick={signOut} data-tour="sign-out-button">
              Sign out
            </Button>
          </div>
        )}
      </header>
      {me.status === 'ready' && me.data.auth_provider === 'breakglass' && (
        <p className="glassbar" role="status" data-tour="break-glass-bar">
          <strong>Break-glass session</strong> Every admin has been told, and everything you do here is audited. It ends when the account’s time is
          over.
        </p>
      )}
      {me.status === 'ready' && me.data.permissions.length > 0 && me.data.auth_provider !== 'breakglass' && (
        <p className="adminbar" data-tour="admin-mode-bar">
          <strong>Admin mode</strong> This session holds admin permissions. It ends after at most 15 minutes without use.
        </p>
      )}
      {me.status === 'ready' && pathname.startsWith('/admin/') && adminHome(me.data) && (
        <nav className="sections" aria-label="Admin" data-tour="admin-sections">
          {adminSections
            .filter((section) => opens(me.data, section))
            .map((section) => (
              <Link key={section.to} to={section.to} aria-current={section === adminSection(pathname) ? 'page' : undefined}>
                {section.name}
              </Link>
            ))}
        </nav>
      )}
      {me.status === 'ready' && pathname.startsWith('/admin/') && me.data.permissions.includes('roles.read') && (
        <AdminWarnings pathname={pathname} canAssign={me.data.permissions.includes('roles.assign')} />
      )}
      {freezes.map((f) => (
        <p key={f.id} className="banner banner--info" role="status" data-tour="freeze-banner">
          <Icon name="alert" /> {freezeText(f)}
        </p>
      ))}
      {status && bannerText(status) && (
        <p className="banner" role="status" data-tour="status-incident-banner">
          <Icon name="alert" /> {bannerText(status)} <a href="/status">See the status page</a>
        </p>
      )}
      {signOutFailed && (
        <p className="banner" role="alert">
          Unable to sign out. Check your connection and try again.
        </p>
      )}
      {me.status === 'ready' ? (
        <>
          <Outlet context={me.data} />
          <ChangeReasonPrompt emergencyAllowed={me.data.emergency_changes} />
        </>
      ) : (
        <main className="page">
          {me.status === 'error' && !signedOut ? (
            <ErrorState title="Can’t reach Iglu" onRetry={me.retry}>
              Check your connection and try again.
            </ErrorState>
          ) : (
            <Skeleton label="Loading Iglu" />
          )}
        </main>
      )}
    </>
  )
}

/**
 * What the admin area warns about on every one of its pages (spec §4.1), asked
 * again on each page change so a fix clears it. A failed check shows nothing:
 * the pages themselves say when Iglu cannot be reached.
 */
function AdminWarnings({ pathname, canAssign }: { pathname: string; canAssign: boolean }) {
  const [warnings, setWarnings] = useState<AdminWarning[]>([])
  useEffect(() => {
    let live = true
    getJSON<{ warnings: AdminWarning[] }>('/api/admin/warnings').then(
      (got) => live && setWarnings(got.warnings),
      () => live && setWarnings([]),
    )
    return () => {
      live = false
    }
  }, [pathname])
  return warnings.map((w) => (
    <p key={w.code} className="banner" role="status" data-tour={`admin-warning-${w.code}`}>
      <Icon name="alert" /> {w.message}{' '}
      {w.code === 'few_admins' && canAssign && <Link to="/admin/assignments/new">Give the admin role</Link>}
    </p>
  ))
}

/**
 * The status page as /status.json gives it (spec §19.6), asked on every page
 * change and every minute once signed in. A failed ask keeps the last answer.
 */
function useStatus(pathname: string, ready: boolean) {
  const [status, setStatus] = useState<StatusPage>()
  useEffect(() => {
    if (!ready) return
    let live = true
    const ask = () =>
      getJSON<StatusPage>('/status.json').then(
        (got) => live && setStatus(got),
        () => undefined,
      )
    ask()
    const timer = window.setInterval(ask, 60_000)
    return () => {
      live = false
      window.clearInterval(timer)
    }
  }, [pathname, ready])
  return status
}

/** The freezes in force, for the banner (spec §15.1), asked like the status. */
function useFreezes(pathname: string, ready: boolean) {
  const [freezes, setFreezes] = useState<Freeze[]>([])
  useEffect(() => {
    if (!ready) return
    let live = true
    const ask = () =>
      getJSON<{ freezes: Freeze[] }>('/api/freezes').then(
        (got) => live && setFreezes(got.freezes.filter((f) => f.in_force)),
        () => undefined,
      )
    ask()
    const timer = window.setInterval(ask, 60_000)
    return () => {
      live = false
      window.clearInterval(timer)
    }
  }, [pathname, ready])
  return freezes
}

/** The coloured dot in the header, linking to the status page; it says the state in words unless all works. */
function StatusDot({ status }: { status?: StatusPage }) {
  if (!status) return null
  return (
    <a href="/status" className="topbar__status" aria-label={dotLabel(status.status)} title={dotLabel(status.status)} data-tour="status-dot">
      <span className={`topbar__dot topbar__dot--${status.status}`} aria-hidden="true" />
      {status.status !== 'operational' && (
        <span className="topbar__status-word" aria-hidden="true">
          {states[status.status].word}
        </span>
      )}
    </a>
  )
}

/**
 * The bell with the unread count (spec §22). It asks again on every page
 * change and every minute, and hears at once when the Notifications page marks
 * notices read.
 */
function Bell({ pathname }: { pathname: string }) {
  const [unread, setUnread] = useState(0)
  useEffect(() => {
    let live = true
    const ask = () =>
      getJSON<{ unread: number }>('/api/notifications?limit=1').then(
        (page) => live && setUnread(page.unread),
        () => undefined, // keep the last count; the next ask may work
      )
    ask()
    const timer = window.setInterval(ask, 60_000)
    return () => {
      live = false
      window.clearInterval(timer)
    }
  }, [pathname])
  useEffect(() => {
    const heard = (e: Event) => setUnread((e as CustomEvent<number>).detail)
    window.addEventListener(unreadEvent, heard)
    return () => window.removeEventListener(unreadEvent, heard)
  }, [])
  return (
    <Link to="/notifications" className="topbar__bell" aria-label={bellLabel(unread)} aria-current={pathname === '/notifications' ? 'page' : undefined} data-tour="notifications-bell">
      <Icon name="bell" />
      {unread > 0 && (
        <span className="topbar__count" aria-hidden="true">
          {countText(unread)}
        </span>
      )}
    </Link>
  )
}

/** The parts of the admin area, each with the permission that opens it and where its pages live. */
const adminSections = [
  { name: 'Roles & admins', to: '/admin/roles', needs: 'roles.read', under: '/admin/' },
  { name: 'Users', to: '/admin/users', needs: 'users.read', under: '/admin/users' },
  { name: 'Groups', to: '/admin/groups', needs: 'groups.read', under: '/admin/groups' },
  { name: 'Policies', to: '/admin/policies', needs: 'policies.read', under: '/admin/policies' },
  { name: 'Data sources', to: '/admin/data-sources', needs: 'policies.read', under: '/admin/data-sources' },
  { name: 'Egress sets', to: '/admin/egress-sets', needs: 'policies.read', under: '/admin/egress-sets' },
  { name: 'Package registries', to: '/admin/package-registries', needs: 'policies.read', under: '/admin/package-registries' },
  { name: 'Registry profiles', to: '/admin/package-profiles', needs: 'policies.read', under: '/admin/package-profiles' },
  { name: 'CA bundles', to: '/admin/ca-bundles', needs: 'policies.read', under: '/admin/ca-bundles' },
  { name: 'Secrets', to: '/admin/secrets', needs: 'policies.read', under: '/admin/secrets' },
  { name: 'Templates', to: '/admin/templates', needs: 'policies.read', under: '/admin/templates' },
  { name: 'Runtimes', to: '/admin/runtimes', needs: 'policies.read', under: '/admin/runtimes' },
  { name: 'Code quality', to: '/admin/code-quality', needs: 'policies.read', under: '/admin/code-quality' },
  { name: 'AI providers', to: '/admin/ai-providers', needs: 'policies.read', under: '/admin/ai-providers' },
  { name: 'Naming rules', to: '/admin/naming-rules', needs: 'policies.read', under: '/admin/naming-rules' },
  { name: 'Repository locations', to: '/admin/repo-locations', needs: 'policies.read', under: '/admin/repo-locations' },
  { name: 'Repository templates', to: '/admin/repo-templates', needs: 'policies.read', under: '/admin/repo-templates' },
  { name: 'Downloads', to: '/admin/downloads', needs: 'policies.read', under: '/admin/downloads' },
  { name: 'Overrides', to: '/admin/overrides', needs: 'policies.read', under: '/admin/overrides' },
  { name: 'Change requests', to: '/admin/changes', needs: 'policies.read', under: '/admin/changes' },
  { name: 'Access reviews', to: '/admin/access-reviews', needs: 'reviews.manage', under: '/admin/access-reviews' },
  { name: 'Barriers & crossings', to: '/admin/barriers', needs: 'barriers.manage', under: '/admin/barriers' },
  { name: 'Settings', to: '/admin/settings', needs: 'system.read', under: '/admin/settings' },
  { name: 'Live', to: '/admin/live', needs: 'ops.live.view', under: '/admin/live' },
  { name: 'Capacity', to: '/admin/capacity', needs: 'ops.live.view', under: '/admin/capacity' },
  { name: 'Cluster', to: '/admin/cluster', needs: 'ops.live.view', under: '/admin/cluster' },
  { name: 'Hosting', to: '/admin/hosting', needs: 'hosting.read_all', under: '/admin/hosting' },
  { name: 'System status', to: '/admin/system', needs: 'system.read', under: '/admin/system' },
  { name: 'Status page', to: '/admin/status', needs: 'status.manage', under: '/admin/status' },
  { name: 'Operations', to: '/admin/operations', needs: 'ops.freeze', under: '/admin/operations' },
  { name: 'Audit log', to: '/admin/audit', needs: 'audit.read', under: '/admin/audit' },
  { name: 'Privacy', to: '/admin/privacy', needs: 'privacy.manage', under: '/admin/privacy' },
]

/** The part a page belongs to: the longest match, so the pages about roles are whatever is not another part's. */
const adminSection = (pathname: string) =>
  adminSections.filter((section) => pathname.startsWith(section.under)).sort((a, b) => b.under.length - a.under.length)[0]

/** Whether this person can read a part of the admin area: its permission, for Groups owning a group (spec §5.1), for barriers approving crossings (§5.9), for Operations any of its permissions (§15). */
const opens = (me: Me, section: (typeof adminSections)[number]) =>
  me.permissions.includes(section.needs) ||
  (section.needs === 'groups.read' && me.owns_groups) ||
  (section.needs === 'barriers.manage' && me.permissions.includes('barriers.cross_approve')) ||
  (section.needs === 'ops.freeze' && ['ops.emergency_stop', 'igloos.quarantine', 'igloos.control'].some((p) => me.permissions.includes(p)))

/** Where the Admin link leads: the first part of the admin area this person can read, if any. */
const adminHome = (me: Me): string | undefined => adminSections.find((section) => opens(me, section))?.to
