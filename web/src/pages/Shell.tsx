import { Suspense, useEffect, useState } from 'react'
import { setZone } from '../time'
import { Link, Navigate, Outlet, useLocation, useNavigate } from 'react-router'
import { HelpButton, Welcome } from './Onboarding'
import { Palette } from './Palette'
import { PageBoundary } from './PageBoundary'
import { InsecureBar } from './InsecureBar'
import { PickBanner } from './PickBanner'
import { TutorialProvider } from './TutorialPlayer'
import { getJSON, post, sessionEnded, type AdminWarning, type Me } from '../api/client'
import { Button, ErrorState, Icon, Logo, Skeleton } from '../components'
import { seesRequests } from './accessView'
import { adminHome, adminSection, adminSections, homeSections, opens } from './adminNav'
import { ChangeReasonPrompt } from './ChangeReasonPrompt'
import { bellLabel, countText, unreadEvent } from './notificationView'
import { returnPath, stepUp } from './roleDraft'
import { openOnce, setupWords, type SetupState } from './setupView'
import { freezeText, type Freeze } from './operationsView'
import { bannerText, dotLabel, states, type StatusPage } from './statusView'
import './shell.css'
import { forgetOffline } from '../pwa'
import { providerName } from './profileCopy'
import { useLoad } from './useLoad'

/**
 * The frame of every signed-in page. It asks the server who is signed in; the
 * server is the judge, so with no session it sends the browser to sign in.
 */
export function Shell() {
  const navigate = useNavigate()
  const { pathname, search } = useLocation()
  const me = useLoad(() => getJSON<Me>('/api/me'))
  // Before the pages render, so their first times are already in the firm's zone, and its own sign-in has its name.
  if (me.status === 'ready') {
    setZone(me.data.display_tz)
    providerName.oidc = me.data.oidc_name
  }
  const [signOutFailed, setSignOutFailed] = useState(false)
  const [welcomeAgain, setWelcomeAgain] = useState(false)
  const signedOut = me.status === 'error' && me.error.status === 401
  // The iglu command and AI assistants open these pages and wait for the answer. The last is where setting up HTTPS goes on.
  const waitedFor = ['/device', '/connect', '/home-settings/https'].includes(pathname)
  useEffect(() => {
    if (!signedOut) return
    // The browser may not be signed in yet: what they ask must survive the sign-in.
    if (waitedFor) stepUp.remember(sessionStorage, pathname + search, undefined)
    navigate('/sign-in', { replace: true })
  }, [signedOut, waitedFor, pathname, search, navigate])

  // After signing in again for a change (step-up), go back to where it was asked for.
  const ready = me.status === 'ready'
  useEffect(() => {
    const back = ready && returnPath(sessionStorage)
    if (back) navigate(back, { replace: true })
  }, [ready, navigate])

  // A session can end under an open page (15 minutes without use, for an admin). What was typed stays on the page.
  const [ended, setEnded] = useState(false)
  useEffect(() => {
    setEnded(false) // the new page asks the server again
    const heard = () => setEnded(true)
    window.addEventListener(sessionEnded, heard)
    return () => window.removeEventListener(sessionEnded, heard)
  }, [pathname])

  // One person at home: no other people, and settings in place of an admin area (home spec §44.3).
  const home = me.status === 'ready' && me.data.home
  const settings = pathname.startsWith('/home-settings')
  // Which links there are follows the features, which are switched there.
  useEffect(() => {
    if (home) me.refresh()
  }, [settings])

  const status = useStatus(pathname, ready)
  const freezes = useFreezes(pathname, ready)

  const signOut = () =>
    post('/auth/logout').then(
      () => forgetOffline().then(() => navigate('/sign-in', { replace: true, state: { unguarded: true } })),
      () => setSignOutFailed(true),
    )

  if (me.status === 'error' && me.error.code === 'not_set_up') return <Navigate to={`/set-up${window.location.hash}`} replace />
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
            <Link to="/repos" className="topbar__link" aria-current={pathname === '/repos' ? 'page' : undefined} data-tour="repos-link">
              Repos
            </Link>
            {me.data.jobs && (
              <Link to="/jobs" className="topbar__link" aria-current={pathname === '/jobs' ? 'page' : undefined} data-tour="jobs-link">
                Jobs
              </Link>
            )}
            {me.data.team_templates && (
              <Link to="/team-templates" className="topbar__link" aria-current={pathname === '/team-templates' ? 'page' : undefined} data-tour="team-templates-link">
                Team templates
              </Link>
            )}
            {!home && (
              <Link to="/shared" className="topbar__link" aria-current={pathname === '/shared' || pathname.startsWith('/shared/') ? 'page' : undefined} data-tour="shared-link">
                Shared with me
              </Link>
            )}
            <Link to="/usage" className="topbar__link" aria-current={pathname === '/usage' ? 'page' : undefined} data-tour="usage-link">
              Usage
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
            {me.data.approvals > 0 && (
              <Link to="/approvals" className="topbar__link" aria-current={pathname.startsWith('/approvals') ? 'page' : undefined} data-tour="approvals-link">
                Approvals
              </Link>
            )}
            {home && (
              <Link to="/home-settings" className="topbar__link" aria-current={settings || pathname.startsWith('/admin/') ? 'page' : undefined} data-tour="home-settings-link">
                Home settings
              </Link>
            )}
            {!home && adminHome(me.data) && (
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
            <Palette me={me.data} />
            <Link to="/learn" className="topbar__link" aria-current={pathname === '/learn' ? 'page' : undefined} data-tour="learn-link">
              Learn
            </Link>
            <StatusDot status={status} />
            <HelpButton pathname={pathname} home={me.data.home} onWelcome={() => setWelcomeAgain(true)} />
            <Bell pathname={pathname} />
            <Link to="/profile" className="topbar__person" data-tour="profile-link">
              {me.data.display_name}
            </Link>
            {!home && (
              <Button variant="ghost" className="topbar__button" onClick={signOut} data-tour="sign-out-button">
                Sign out
              </Button>
            )}
          </div>
        )}
      </header>
      {me.status === 'ready' && me.data.insecure_dev && <InsecureBar />}
      {me.status === 'ready' && me.data.auth_provider === 'breakglass' && (
        <p className="glassbar" role="status" data-tour="break-glass-bar">
          <strong>Break-glass session</strong> Every admin has been told, and everything you do here is audited. It ends when the account’s time is
          over.
        </p>
      )}
      {me.status === 'ready' && !home && me.data.permissions.length > 0 && me.data.auth_provider !== 'breakglass' && (
        <p className="adminbar" data-tour="admin-mode-bar">
          <strong>Admin mode</strong> This session holds admin permissions. It ends after at most 15 minutes without use.
        </p>
      )}
      {home && (settings || pathname.startsWith('/admin/')) && (
        <nav className="sections" aria-label="Home settings" data-tour="home-sections">
          {homeSections.map((s) => (
            <Link key={s.to} to={s.to} aria-current={pathname === s.to || (s.name === 'Advanced' && !settings) ? 'page' : undefined}>
              {s.name}
            </Link>
          ))}
        </nav>
      )}
      {me.status === 'ready' && !home && pathname.startsWith('/admin/') && adminHome(me.data) && (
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
      {me.status === 'ready' && !home && pathname.startsWith('/admin/') && me.data.permissions.includes('roles.read') && (
        <AdminWarnings pathname={pathname} canAssign={me.data.permissions.includes('roles.assign')} />
      )}
      {me.status === 'ready' && !home && pathname.startsWith('/admin/') && me.data.permissions.includes('settings.manage') && <SetupCard pathname={pathname} />}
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
      {ready && ended && (
        <p className="banner" role="alert" data-tour="session-ended">
          <Icon name="alert" /> Your session has ended, so nothing here can load or save.{' '}
          <Link to="/sign-in" onClick={() => stepUp.remember(sessionStorage, pathname + search, undefined)}>
            Sign in again
          </Link>
        </p>
      )}
      {signOutFailed && (
        <p className="banner" role="alert">
          Unable to sign out. Check your connection and try again.
        </p>
      )}
      {me.status === 'ready' ? (
        <>
          <TutorialProvider>
            <PickBanner />
            <PageBoundary at={pathname}>
              <Suspense fallback={<main className="page"><Skeleton label="Loading the page" /></main>}>
                <Outlet context={me.data} />
              </Suspense>
            </PageBoundary>
            {/* A newcomer's welcome waits for the next page, since its tour would lead away from the question. */}
            {(!waitedFor || welcomeAgain) && <Welcome again={welcomeAgain} home={me.data.home} onClosed={() => setWelcomeAgain(false)} />}
          </TutorialProvider>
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
 * "Setup: 6 of 8 done" on the admin pages until the first-run wizard is
 * finished (spec §29.3); on a fresh install it opens the wizard once.
 */
function SetupCard({ pathname }: { pathname: string }) {
  const navigate = useNavigate()
  const [setup, setSetup] = useState<SetupState>()
  useEffect(() => {
    if (pathname === '/admin/setup') return setSetup(undefined) // a step may be reopened there
    if (setup?.finished) return
    let live = true
    getJSON<SetupState>('/api/admin/setup').then(
      (got) => {
        if (!live) return
        setSetup(got)
        if (openOnce(got, localStorage)) navigate('/admin/setup')
      },
      () => live && setSetup(undefined),
    )
    return () => {
      live = false
    }
  }, [pathname, navigate])
  if (!setup || setup.finished) return null
  return (
    <p className="banner banner--info setup-card" role="status" data-tour="setup-card">
      <Icon name="info" /> {setupWords(setup)}. <Link to="/admin/setup">Continue setup</Link>
    </p>
  )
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
