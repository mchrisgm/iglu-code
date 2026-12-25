import { Suspense, useEffect, useId, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useSearchParams } from 'react-router'
import { ApiError, deleteJSON, getJSON, postJSON, sendOnce, tagSource, type Me } from '../api/client'
import type { components } from '../api/schema'
import { Icon, Time, Button, ButtonLink, Card, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { useAtHome } from './atHome'
import { MonthSoFar } from './MonthSoFar'
import type { PickedRepo } from './Repositories'
import { page } from '../page'
import { ExportIgloo } from './Export'
import { OfferDialog, Offers, Transfer } from './Transfer'
import type { PickedPR } from './prView'
import { PRBadge, PRNotice } from './PullRequest'
import { GettingStarted } from './Onboarding'
import { byProject, type Project } from './projectView'
import { SavedDefinitions } from './SavedDefinitions'
import { SavePoints, Unsaved, useUnsaved } from './SavePoints'
import { archiveEndsSoon, archiveText, chipReach, pendingItems, sectionsOf, vulnText, actions, appName, blockedText, editorAction, editorActionOpen, editorActionRefused, type EditorAction, badgeOf, hostDown, keepsPrograms, kindName, lifetimeOver, lifetimeText, moveName, policyText, practiceText, repoText, sizeText, startLabel, statusLabel, underReview, waitText, type Igloo, pollEvery } from './iglooView'
import { decidable, type ReviewItem } from './reviewView'
import { cloneProgress } from './newIglooView'

type UnsavedRepo = components['schemas']['UnsavedRepo']
type SavePoint = components['schemas']['SavePoint']
import './dashboard.css'
import { dayText } from './pendingView'
import { keptAwake, type Site } from './hostingView'
import { going, type Job } from './jobsView'
import { quickStarts, stepIgloos, type QuickStart } from './onboardingView'
import { dateFormat } from '../time'

// Large dialogs load when first opened, as pages do.
const Duplicate = page(() => import('./Duplicate'), 'Duplicate')
const NewIgloo = page(() => import('./NewIgloo'), 'NewIgloo')
const SaveAsTemplate = page(() => import('./SaveAsTemplate'), 'SaveAsTemplate')

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const clock = dateFormat({ timeStyle: 'short' })

/** The signed-in person's igloos as cards, kept current while any is busy (spec §29). */
export function Dashboard() {
  const me = useOutletContext<Me>()
  const [igloos, setIgloos] = useState<Igloo[]>()
  const [failed, setFailed] = useState(false)
  const [said, setSaid] = useState('')
  const [making, setMaking] = useState<QuickStart | true>()
  const [first, setFirst] = useState<components['schemas']['Onboarding']>()
  useEffect(() => {
    // Without it the quick starts keep their usual order.
    getJSON<components['schemas']['Onboarding']>('/api/me/onboarding').then(setFirst, () => undefined)
  }, [])
  const known = useRef(new Map<string, Igloo['status']>())
  const [projects, setProjects] = useState<Project[]>()
  // An editor's deep link (spec §12.20) opens one dialog once; the address is cleared so a reload does not.
  const [params, setParams] = useSearchParams()
  const [deep] = useState(() => editorAction(params))
  useEffect(() => {
    if (deep) setParams({}, { replace: true })
  }, [])
  // The palette's New igloo (spec §29.2) arrives as navigation state, cleared so a reload does not open it again.
  const [picked, setPicked] = useState<{ repo?: PickedRepo; pr?: PickedPR }>()
  const { state } = useLocation()
  const navigate = useNavigate()
  useEffect(() => {
    const asked = state as { newIgloo?: boolean; repo?: PickedRepo; pr?: PickedPR } | null
    if (asked?.newIgloo) {
      setPicked({ repo: asked.repo, pr: asked.pr })
      setMaking(true)
      navigate('.', { replace: true, state: null })
    }
  }, [state])

  const load = () =>
    getJSON<{ igloos: Igloo[] }>('/api/igloos').then(
      ({ igloos }) => {
        // Say each status change once, for people who cannot see the badge change.
        const changes = igloos.filter((i) => known.current.has(i.id) && known.current.get(i.id) !== i.status)
        if (changes.length > 0) setSaid(changes.map((i) => `${i.name} is ${statusLabel(i.status).toLowerCase()}.`).join(' '))
        known.current = new Map(igloos.map((i) => [i.id, i.status]))
        setIgloos(igloos)
        setFailed(false)
      },
      () => setFailed(true),
    )

  useEffect(() => {
    load()
  }, [])
  const every = pollEvery(igloos ?? [])
  useEffect(() => {
    const timer = setInterval(load, every)
    return () => clearInterval(timer)
  }, [every])

  // Igloos need a Proxmox server, which a home's first start can leave for later (home spec §45.3).
  const [unconnected, setUnconnected] = useState(false)
  const none = igloos?.length === 0
  useEffect(() => {
    // Without an answer the dashboard stays as it is, and making an igloo says what is wrong.
    if (me.home && none) getJSON<components['schemas']['HomeSettings']>('/api/home').then((h) => setUnconnected(!h.proxmox.connected), () => undefined)
  }, [me.home, none])
  const noServer = none && unconnected

  // Cards group by project (spec §10.1) once any igloo is in one; without the names they stay one list.
  const inProjects = igloos?.some((i) => i.project_id) ?? false
  useEffect(() => {
    if (inProjects && !projects) getJSON<{ projects: Project[] }>('/api/projects').then((p) => setProjects(p.projects), () => setProjects([]))
  }, [inProjects])

  // The igloo whose Duplicate dialog is open: from its card, or from a notice about its request (spec §25.1).
  const [copying, setCopying] = useState<Igloo>()
  const wanted = params.get('duplicate')
  useEffect(() => {
    if (!wanted || !igloos) return
    setCopying(igloos.find((i) => i.id === wanted))
    setParams({}, { replace: true })
  }, [wanted, igloos])

  // Transfers (spec §25.2): the igloo being offered, and the offer opened from the list, a notice or My approvals.
  const [giving, setGiving] = useState<Igloo>()
  const [offer, setOffer] = useState<string>()
  const [offersTurn, setOffersTurn] = useState(0)
  const offersChanged = () => {
    setOffersTurn((n) => n + 1)
    load()
  }
  const linked = params.get('transfer')
  useEffect(() => {
    if (!linked) return
    setOffer(linked)
    setParams({}, { replace: true })
  }, [linked])

  // The checklist's Finish asks that igloo's card for its dialog.
  const [finishAsked, setFinishAsked] = useState<string>()
  const step = stepIgloos(igloos ?? [], (s) => actions(s))

  const changed = (one: Igloo) => {
    known.current.set(one.id, one.status)
    setIgloos((all) => all?.map((i) => (i.id === one.id ? { sites: i.sites, data: i.data, template_vulnerabilities: i.template_vulnerabilities, ...one } : i)))
  }

  const [reviewsDue, setReviewsDue] = useState<string[]>([])
  useEffect(() => {
    if (me.review_items === 0) return
    getJSON<{ items: ReviewItem[] }>('/api/reviews/mine').then(
      ({ items }) => setReviewsDue(items.filter((i) => decidable(i) && !i.decision).map((i) => i.due_at)),
      () => undefined, // the Reviews page says what went wrong
    )
  }, [me.review_items])
  const pending = pendingItems(me.approvals, reviewsDue, new Date())

  const newButton = (
    <Button variant="primary" icon="plus" onClick={() => setMaking(true)} data-tour="new-igloo">
      New igloo
    </Button>
  )

  return (
    <main className="page">
      <div className="dashboard__head">
        <h1>Dashboard</h1>
        {igloos && igloos.length > 0 && newButton}
      </div>
      <p className="visually-hidden" role="status">
        {said}
      </p>
      {me.access_starts_on && (
        <section className="notice" aria-labelledby="starts-heading" data-tour="access-starts">
          <h2 id="starts-heading">Your Iglu access starts on {dayText(me.access_starts_on)}</h2>
          {me.welcome_note && <p>{me.welcome_note}</p>}
          <p>Until then you can read the Learn pages. Your groups and their access arrive on that day.</p>
        </section>
      )}
      {pending.length > 0 && (
        <ul className="dashboard__pending" aria-label="Waiting for you" data-tour="dashboard-pending">
          {pending.map((w) => (
            <li key={w.to}>
              <Link to={w.to}>{w.text}</Link>
            </li>
          ))}
        </ul>
      )}
      {!me.home && <Offers me={me.id} turn={offersTurn} onOpen={setOffer} onArrived={load} />}
      <MonthSoFar />
      {igloos && !noServer && (
        <div className="dashboard__quick" role="group" aria-label="Quick start" data-tour="quick-start">
          <span className="rows__meta">Quick start:</span>
          {quickStarts(first?.persona ?? '').map((q) => (
            <Button key={q.id} onClick={() => setMaking(q.id)} data-tour={`quick-start-${q.id}`}>
              {q.label}
            </Button>
          ))}
          {first?.pull_requests && (
            <Link to="/repos" className="btn btn--secondary" data-tour="quick-start-pr">
              Open a PR to review
            </Link>
          )}
        </div>
      )}
      <GettingStarted onNewIgloo={() => setMaking(true)} firstIgloo={step.first?.id} openIgloo={step.open?.id} onFinish={step.finish && (() => setFinishAsked(step.finish?.id))} />
      {!igloos ? (
        failed ? (
          <ErrorState title="Can’t load your igloos" onRetry={load}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading your igloos" />
        )
      ) : noServer ? (
        <EmptyState
          title="Connect your Proxmox server"
          action={
            <Link to="/home-settings/proxmox" className="btn btn--primary" data-tour="connect-proxmox">
              Connect Proxmox
            </Link>
          }
        >
          Igloos are your workspaces, and they run on it. You can make the first one as soon as it is connected.
        </EmptyState>
      ) : igloos.length === 0 ? (
        <EmptyState title="No igloos yet" action={newButton}>
          You’re signed in as {me.display_name}. An igloo is your own workspace, with your repositories and tools in it.
        </EmptyState>
      ) : (
        <div data-tour="igloo-cards">
          {byProject(igloos, projects ?? []).map((g) => (
            <section key={g.project?.id ?? ''} aria-label={g.project ? `Project ${g.project.name}` : 'Your igloos'} className="dashboard__group">
              {g.project ? (
                <h2>
                  <Link to={`/projects/${g.project.id}`} data-tour="dashboard-project">
                    {g.project.name}
                  </Link>
                </h2>
              ) : (
                <h2 className={projects?.length ? undefined : 'visually-hidden'}>{projects?.length ? 'Other igloos' : 'Your igloos'}</h2>
              )}
              {sectionsOf(g.igloos).map((s) => (
                <div key={s.name} className="dashboard__section">
                  <h3 className="dashboard__state">{s.name}</h3>
                  <ul className="igloos" aria-label={`${s.name} ${g.project ? `igloos in ${g.project.name}` : 'igloos'}`}>
                    {s.igloos.map((i) => (
                      <li key={i.id}>
                        <IglooCard
                          igloo={i}
                          movedFrom={igloos.find((o) => o.id === i.moved_from)}
                          taken={igloos.map((o) => o.name)}
                          onChanged={changed}
                          onMoved={() => load()}
                          onDuplicate={() => setCopying(i)}
                          onTransfer={() => setGiving(i)}
                          askFinish={finishAsked === i.id}
                          onFinishAsked={() => setFinishAsked(undefined)}
                          deepLink={deep?.igloo === i.id ? deep.action : undefined}
                        />
                      </li>
                    ))}
                  </ul>
                </div>
              ))}
            </section>
          ))}
        </div>
      )}
      <SavedDefinitions onProvisioned={load} />
      <Suspense fallback={null}>
        {making && <NewIgloo start={making === true ? undefined : making} taken={igloos?.map((i) => i.name) ?? []} repo={picked?.repo} pr={picked?.pr} onClose={() => (setMaking(undefined), setPicked(undefined))} onCreated={() => load()} />}
        {copying && <Duplicate igloo={copying} taken={igloos?.map((i) => i.name)} onClose={() => setCopying(undefined)} onCreated={() => load()} />}
      </Suspense>
      {giving && <Transfer igloo={giving} onClose={() => setGiving(undefined)} onChanged={offersChanged} />}
      {offer && <OfferDialog key={offer} id={offer} me={me.id} onClose={() => setOffer(undefined)} onChanged={offersChanged} />}
    </main>
  )
}

type Action = 'start' | 'stop' | 'restart' | 'patch' | 'refresh-secrets' | 'cancel-wait'

type CardProps = {
  igloo: Igloo
  /** The igloo whose work folder was copied into this one, while it exists. */
  movedFrom?: Igloo
  /** Every name the person's igloos use, for the name a move suggests. */
  taken: string[]
  onChanged: (i: Igloo) => void
  onMoved: () => void
  onDuplicate: () => void
  onTransfer: () => void
  /** The dialog an editor's deep link asks this card to open. */
  deepLink?: EditorAction
  /** The checklist asked for this card's Finish dialog. */
  askFinish?: boolean
  onFinishAsked: () => void
}

function IglooCard({ igloo, movedFrom, taken, onChanged, onMoved, onDuplicate, onTransfer, deepLink, askFinish, onFinishAsked }: CardProps) {
  const atHome = useAtHome()
  const [doing, setDoing] = useState<Action>()
  const [problem, setProblem] = useState('')
  const [done, setDone] = useState('')
  const [deleting, setDeleting] = useState(false)
  const [finishing, setFinishing] = useState(false)
  const [points, setPoints] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [publishing, setPublishing] = useState(false)
  const [resetting, setResetting] = useState(false)
  const [editing, setEditing] = useState(false)
  const [moving, setMoving] = useState(false)
  const [deletingOld, setDeletingOld] = useState(false)
  const [waiting, setWaiting] = useState<string[]>([])
  const [staying, setStaying] = useState(false)
  const can = actions(igloo.status, !!igloo.waiting)
  const size = sizeText(igloo.settings)
  const chosenSecrets = igloo.settings['secrets.secret_names']
  const hasSecrets = Array.isArray(chosenSecrets) && chosenSecrets.length > 0
  const [fromEditor, setFromEditor] = useState(false)

  useEffect(() => {
    if (!deepLink) return
    if (!editorActionOpen(deepLink, can)) {
      setProblem(editorActionRefused(deepLink, igloo.name, igloo.status))
      return
    }
    setFromEditor(true)
    if (deepLink === 'finish') setFinishing(true)
    else if (deepLink === 'settings') setEditing(true)
    else setPoints(true)
  }, [])
  useEffect(() => {
    if (!askFinish) return
    setFinishing(true)
    onFinishAsked()
  }, [askFinish])
  // What the deep-linked dialog sends is audited as coming from the editor, until it closes.
  const open = fromEditor && (finishing || editing || points)
  useEffect(() => (open ? tagSource('editor') : undefined), [open])
  useEffect(() => {
    if (fromEditor && !open) setFromEditor(false)
  }, [open])

  const act = (what: Action) => {
    setDoing(what)
    setProblem('')
    setDone('')
    setWaiting([])
    postJSON<Igloo>(`/api/igloos/${igloo.id}/${what}`).then(
      (i) => {
        setDoing(undefined)
        if (what === 'refresh-secrets') setDone('Secrets refreshed. New terminals get the new values.')
        onChanged(i)
      },
      (e: ApiError) => {
        setDoing(undefined)
        setProblem(e.detail || `Unable to ${what === 'refresh-secrets' ? 'refresh the secrets of' : what} ${igloo.name}. Check your connection and try again.`)
      },
    )
  }

  // Takes back a Finish that waits for the igloo's jobs (spec §12.8).
  const stay = () => {
    setStaying(true)
    setProblem('')
    deleteJSON<Igloo>(`/api/igloos/${igloo.id}/finish-after-jobs`)
      .then(onChanged, (e: ApiError) => setProblem(e.detail || `Unable to keep ${igloo.name} running. Check your connection and try again.`))
      .finally(() => setStaying(false))
  }

  return (
    <Card
      className="igloo"
      title={
        <Link to={`/igloos/${igloo.id}`} data-tour="igloo-details">
          {igloo.name}
        </Link>
      }
      aside={
        <>
          {igloo.pr && <PRBadge pr={igloo.pr} />}
          {igloo.practice && <StatusBadge tone="info">Practice</StatusBadge>}
          {igloo.workspace_kind !== 'lxc' && <StatusBadge tone="neutral">{kindName[igloo.workspace_kind]}</StatusBadge>}
          <StatusBadge tone={badgeOf(igloo).tone}>{badgeOf(igloo).label}</StatusBadge>
        </>
      }
      data-tour="igloo-card"
    >
      {igloo.description && <p className="igloo__description">{igloo.description}</p>}
      {igloo.practice && (
        <p className="igloo__description" data-tour="igloo-practice">
          {practiceText(igloo.practice.deletes_at, new Date())}
        </p>
      )}
      <dl className="igloo__facts">
        <dt>Template</dt>
        <dd className="igloo__template">
          {igloo.template_id} {igloo.template_version}
          {igloo.template_update && <StatusBadge tone="info">{`Update available: ${igloo.template_update}`}</StatusBadge>}
          {igloo.template_vulnerabilities && (
            <span className="igloo__vuln" data-tour="igloo-vulnerabilities">
              <span className="igloo__dot" aria-hidden="true" />
              {vulnText(igloo.template_vulnerabilities)}
            </span>
          )}
          {igloo.template_deprecated && <StatusBadge tone="neutral">Template version deprecated</StatusBadge>}
        </dd>
        <dt>Repositories</dt>
        <dd>{repoText(igloo.repos)}</dd>
        {!atHome && igloo.policy_versions.length > 0 && (
          <>
            <dt>Policies</dt>
            <dd data-tour="igloo-policies">{policyText(igloo.policy_versions)}</dd>
          </>
        )}
        {size && (
          <>
            <dt>Size</dt>
            <dd>{size}</dd>
          </>
        )}
        <dt>Lifetime</dt>
        <dd title={`Made ${when(new Date(igloo.created_at))}`}>{lifetimeText(igloo.created_at, igloo.settings, new Date())}</dd>
        {igloo.status === 'running' && igloo.idle_stop_at && (
          <>
            <dt>Idle stop</dt>
            <dd data-tour="igloo-idle-stop">
              Stops at <Time at={igloo.idle_stop_at} exact>{clock(igloo.idle_stop_at)}</Time> unless you use it
            </dd>
          </>
        )}
        {!!igloo.jobs_running && (
          <>
            <dt>Jobs</dt>
            <dd data-tour="igloo-card-jobs">
              <Link to={`/igloos/${igloo.id}?tab=jobs`}>{igloo.jobs_running} running or waiting</Link>
            </dd>
          </>
        )}
        {!!igloo.data?.length && (
          <>
            <dt>Data</dt>
            <dd className="igloo__chips" data-tour="igloo-card-data">
              {igloo.data.map((slug) => (
                <Link key={slug} to={`/igloos/${igloo.id}?tab=data`} className="igloo__chip">
                  <Icon name="database" /> {slug}
                </Link>
              ))}
            </dd>
          </>
        )}
        {!!igloo.sites?.length && (
          <>
            <dt>Sites</dt>
            <dd className="igloo__chips" data-tour="igloo-card-sites">
              {igloo.sites.map((v) => (
                <a key={v.id} href={v.address} target="_blank" rel="noreferrer" className="igloo__chip">
                  <Icon name={v.exposure === 'private' && !v.include_collaborators ? 'lock' : 'open'} />
                  <span className={`igloo__dot igloo__dot--${v.state === 'live' ? 'up' : 'down'}`} aria-hidden="true" />
                  {v.name}
                  <span className="visually-hidden">
                    , {chipReach(v)}, {v.state}
                  </span>
                </a>
              ))}
            </dd>
          </>
        )}
      </dl>
      {igloo.archive && (
        <p className={archiveEndsSoon(igloo.archive, new Date()) ? 'notice' : 'igloo__description'} data-tour="igloo-archive">
          {archiveText(igloo.archive, lifetimeOver(igloo.created_at, igloo.settings, new Date()))}
        </p>
      )}
      {igloo.template_blocked_until && (
        <p className="notice notice--error" data-tour="igloo-template-blocked">
          {blockedText(igloo.template_blocked_until, new Date(), igloo.status === 'archived')}
        </p>
      )}
      {movedFrom && movedFrom.status !== 'deleting' && (
        <div className="notice igloo__waiting" data-tour="igloo-moved">
          <p>
            Your work was copied from {movedFrom.name}. Check it, then delete {movedFrom.name}.
          </p>
          <Button onClick={() => setDeletingOld(true)} data-tour="igloo-delete-old">
            Delete {movedFrom.name}
          </Button>
        </div>
      )}
      {igloo.host_unavailable && (
        <p className="notice notice--error" data-tour="igloo-host-unavailable">
          {hostDown}
        </p>
      )}
      {igloo.status === 'quarantined' ? (
        <p className="notice notice--error" data-tour="igloo-under-review">
          {underReview}
        </p>
      ) : (igloo.status_detail || igloo.error) && (
        <p className={igloo.error ? 'notice notice--error' : 'igloo__detail'}>{igloo.error || `${igloo.status_detail}…`}</p>
      )}
      {igloo.status === 'cloning' && cloneProgress(igloo.status_detail) !== undefined && (
        <progress className="reviews__bar" max={100} value={cloneProgress(igloo.status_detail)} aria-label={`Clone progress of ${igloo.name}`} />
      )}
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
      {done && (
        <p className="igloo__detail" role="status">
          {done}
        </p>
      )}
      {igloo.waiting && (
        <div className="notice igloo__waiting" role="status" data-tour="igloo-waiting">
          <p>
            {igloo.waiting.reason} {waitText(igloo.waiting.position, igloo.waiting.until)}
          </p>
          <Button loading={doing === 'cancel-wait'} onClick={() => act('cancel-wait')} data-tour="igloo-cancel-wait">
            {igloo.waiting.action === 'create' ? 'Cancel' : 'Stop waiting'}
          </Button>
        </div>
      )}
      <PRNotice igloo={igloo} owner onChanged={onChanged} onDelete={can.remove ? () => setDeleting(true) : undefined} />
      {igloo.finish_after_jobs && (
        <div className="notice igloo__waiting" role="status" data-tour="igloo-finish-after-jobs">
          <p>Finishes work once its jobs have ended.</p>
          <Button loading={staying} onClick={stay}>
            Keep it running
          </Button>
        </div>
      )}
      {waiting.length > 0 && igloo.status === 'running' && (
        <div className="notice igloo__waiting" role="status" data-tour="igloo-restart-needed">
          <p>Settings saved. {waiting.length === 1 ? 'One change waits' : `${waiting.length} changes wait`} for a restart.</p>
          <Button loading={doing === 'restart'} onClick={() => act('restart')} data-tour="igloo-restart">
            Restart now
          </Button>
        </div>
      )}
      <div className="igloo__actions">
        {can.start && (
          <Button variant="primary" icon="play" loading={doing === 'start'} onClick={() => act('start')} data-tour="igloo-start">
            {startLabel(igloo.status)}
          </Button>
        )}
        {can.retry && (
          <Button variant="primary" loading={doing === 'stop'} onClick={() => act('stop')} data-tour="igloo-retry">
            Retry
          </Button>
        )}
        {can.open && (
          <ButtonLink
            variant="primary"
            icon="open"
            href={`/api/igloos/${igloo.id}/open`}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`Open ${igloo.name} in ${appName(igloo.apps[0]?.app ?? 'vscode')} in a new tab`}
            data-tour="igloo-open"
          >
            Open
          </ButtonLink>
        )}
        {can.open && igloo.apps.length > 1 && (
          <details className="igloo__apps" data-tour="igloo-open-apps">
            <summary className="btn btn--ghost">Other apps</summary>
            <ul aria-label={`Other apps in ${igloo.name}`}>
              {igloo.apps.slice(1).map((a) => (
                <li key={a.app}>
                  <a href={`/api/igloos/${igloo.id}/open?app=${a.app}`} target="_blank" rel="noopener noreferrer">
                    {appName(a.app)}
                    {a.state === 'down' && <span className="igloo__app-down"> (not running)</span>}
                  </a>
                </li>
              ))}
            </ul>
          </details>
        )}
        {igloo.status === 'running' && igloo.settings['features.file_download'] === 'approval' && (
          <Link to={`/igloos/${igloo.id}?tab=downloads`} className="btn btn--ghost" aria-label={`Downloads from ${igloo.name}`} data-tour="igloo-downloads-link">
            Downloads
          </Link>
        )}
        {can.finish && (
          <Button icon="check" onClick={() => setFinishing(true)} data-tour="igloo-finish">
            Finish work
          </Button>
        )}
        {can.stop && (
          <Button icon="stop" loading={doing === 'stop'} onClick={() => act('stop')} data-tour="igloo-stop">
            Stop
          </Button>
        )}
        {['running', 'stopped', 'saved'].includes(igloo.status) && igloo.template_update && (
          <Button variant="ghost" onClick={() => setMoving(true)} data-tour="igloo-move">
            Move to new version
          </Button>
        )}
        {can.edit && (
          <Button variant="ghost" onClick={() => setEditing(true)} data-tour="igloo-edit">
            Edit settings
          </Button>
        )}
        {can.savePoints && (
          <Button variant="ghost" onClick={() => setPoints(true)} data-tour="igloo-save-points">
            Save points
          </Button>
        )}
        {can.retry && !igloo.practice && (
          <Button variant="ghost" onClick={() => setPoints(true)} data-tour="igloo-backups">
            Backups
          </Button>
        )}
        {(igloo.status === 'running' || can.savePoints || can.remove) && (
          <details className="igloo__apps" data-tour="igloo-more">
            <summary className="btn btn--ghost" aria-label={`More actions for ${igloo.name}`}>
              More
            </summary>
            <div className="igloo__more" onClick={(e) => e.currentTarget.closest('details')?.removeAttribute('open')}>
              {igloo.status === 'running' && (
                <Button variant="ghost" loading={doing === 'patch'} onClick={() => act('patch')} data-tour="igloo-patch">
                  Patch now
                </Button>
              )}
              {can.stop && hasSecrets && (
                <Button variant="ghost" loading={doing === 'refresh-secrets'} onClick={() => act('refresh-secrets')} data-tour="igloo-refresh-secrets">
                  Refresh secrets
                </Button>
              )}
              {can.savePoints && !igloo.practice && (
                <Button variant="ghost" onClick={onDuplicate} data-tour="igloo-duplicate">
                  Duplicate
                </Button>
              )}
              {can.savePoints && !igloo.practice && (
                <Button variant="ghost" onClick={() => setExporting(true)} data-tour="igloo-export">
                  Export
                </Button>
              )}
              {!atHome && can.savePoints && !igloo.practice && igloo.workspace_kind !== 'vm_linux' && (
                <Button variant="ghost" onClick={() => setPublishing(true)} data-tour="igloo-save-as-template">
                  Save as team template
                </Button>
              )}
              {!atHome && (can.savePoints || igloo.status === 'archived') && !igloo.practice && (
                <Button variant="ghost" onClick={onTransfer} data-tour="igloo-transfer">
                  Transfer
                </Button>
              )}
              {can.savePoints && (
                <Button variant="ghost" onClick={() => (setResetting(true), setPoints(true))} data-tour="igloo-reset">
                  Reset
                </Button>
              )}
              {can.remove && (
                <Button variant="ghost" onClick={() => setDeleting(true)} data-tour="igloo-delete">
                  Delete
                </Button>
              )}
            </div>
          </details>
        )}
      </div>
      <Suspense fallback={null}>
        {editing && (
          <NewIgloo
            editing={igloo}
            onClose={() => setEditing(false)}
            onSaved={(i, restart) => {
              setWaiting(restart)
              onChanged(i)
            }}
          />
        )}
        {publishing && <SaveAsTemplate igloo={igloo} onClose={() => setPublishing(false)} />}
      </Suspense>
      {exporting && <ExportIgloo igloo={igloo} onClose={() => setExporting(false)} />}
      {points && (
        <SavePoints
          igloo={igloo}
          reset={resetting}
          onClose={() => (setPoints(false), setResetting(false))}
          onChanged={(i) => {
            setPoints(false)
            setResetting(false)
            onChanged(i)
          }}
          onCreated={() => {
            setPoints(false)
            onMoved() // the new igloo joins the list
          }}
        />
      )}
      {finishing && (
        <FinishWork
          igloo={igloo}
          onClose={() => setFinishing(false)}
          onFinished={(i) => {
            setFinishing(false)
            onChanged(i)
          }}
        />
      )}
      {moving && (
        <MoveIgloo
          igloo={igloo}
          taken={taken}
          onClose={() => setMoving(false)}
          onMoved={() => {
            setMoving(false)
            onMoved()
          }}
        />
      )}
      {deletingOld && movedFrom && (
        <DeleteIgloo
          igloo={movedFrom}
          onClose={() => setDeletingOld(false)}
          onDeleted={(i) => {
            setDeletingOld(false)
            onChanged(i)
          }}
        />
      )}
      {deleting && (
        <DeleteIgloo
          igloo={igloo}
          onClose={() => setDeleting(false)}
          onDeleted={(i) => {
            setDeleting(false)
            onChanged(i) // deleting: the card goes when the next refresh no longer lists it
          }}
        />
      )}
    </Card>
  )
}

/**
 * Move to new template (spec §12.7): a new igloo from the newer version with
 * the same settings, into which Iglu copies the work folder.
 */
function MoveIgloo({ igloo, taken, onClose, onMoved }: { igloo: Igloo; taken: string[]; onClose: () => void; onMoved: () => void }) {
  const [name, setName] = useState(() => moveName(igloo.name, taken))
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const [send] = useState(sendOnce)
  const move = () => {
    setSending(true)
    setProblem('')
    send<Igloo>('POST', `/api/igloos/${igloo.id}/move`, { name: name.trim() }).then(onMoved, (e: ApiError) => {
      setSending(false)
      setProblem(e.detail || 'Unable to move it. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Move ${igloo.name} to ${igloo.template_id} ${igloo.template_update}?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={sending} disabled={name.trim() === ''} onClick={move} data-tour="igloo-move-confirm">
            Move
          </Button>
        </>
      }
    >
      <p>
        Iglu makes a new igloo from the newer version with the same settings, and copies your work folder into it, repositories included. Tools you installed and
        files outside the work folder don’t move.
      </p>
      <p>
        {igloo.status === 'running'
          ? `Keep ${igloo.name} running until the copy is done: changes you make meanwhile may be left behind.`
          : `Iglu starts ${igloo.name} only to copy its work folder, then stops it again.`}{' '}
        {igloo.name} stays as it is until you delete it.
      </p>
      <TextField label="Name of the new igloo" value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" spellCheck={false} />
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}

/** Deleting cannot be undone, so the person types the igloo's name (spec §12.6). */
function DeleteIgloo({ igloo, onClose, onDeleted }: { igloo: Igloo; onClose: () => void; onDeleted: (i: Igloo) => void }) {
  const [typed, setTyped] = useState('')
  const [unsaved] = useUnsaved(igloo)
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const remove = () => {
    setSending(true)
    setProblem('')
    deleteJSON<Igloo>(`/api/igloos/${igloo.id}?confirm=${encodeURIComponent(typed)}`).then(onDeleted, (e: ApiError) => {
      setSending(false)
      setProblem(e.detail || 'Unable to delete it. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Delete ${igloo.name}?`}
      footer={
        <>
          <Button onClick={onClose}>Keep it</Button>
          <Button variant="danger" loading={sending} disabled={typed !== igloo.name} onClick={remove} data-tour="igloo-delete-confirm">
            Delete igloo
          </Button>
        </>
      }
    >
      <p>{igloo.archive ? 'Its archive is' : 'Its disk, every save point and all its backups are'} deleted. Work not pushed to a repository is lost, and this cannot be undone.</p>
      <Unsaved repos={unsaved} advice="Deleting the igloo loses it. Push it first if you want to keep it." />
      <TextField label={`Type ${igloo.name} to confirm`} value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" spellCheck={false} />
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}

/**
 * Finish work saves a running igloo and stops it (spec §12.8). It warns
 * first about repositories holding work on no remote, and asks which save
 * point to replace when the igloo keeps as many as its policy allows.
 */
function FinishWork({ igloo, onClose, onFinished }: { igloo: Igloo; onClose: () => void; onFinished: (i: Igloo) => void }) {
  const [unsaved, setUnsaved] = useUnsaved(igloo)
  const [note, setNote] = useState('')
  const [full, setFull] = useState<SavePoint[]>()
  const [replace, setReplace] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const [awake, setAwake] = useState<string[]>([])
  const [jobs, setJobs] = useState<string[]>([])
  const [jobsThen, setJobsThen] = useState<'wait' | 'cancel'>('wait')
  useEffect(() => {
    // Only a warning: an igloo whose sites cannot be read finishes without it.
    getJSON<{ sites: Site[] }>(`/api/igloos/${igloo.id}/sites`).then(({ sites }) => setAwake(keptAwake(sites)), () => undefined)
    // The server refuses without an answer about the jobs, so asking now only saves that trip.
    getJSON<{ jobs: Job[] }>(`/api/igloos/${igloo.id}/jobs`).then(({ jobs }) => setJobs(jobs.filter((j) => going(j.last_run?.status)).map((j) => j.name)), () => undefined)
  }, [igloo.id])
  const [send] = useState(sendOnce)

  const finish = () => {
    setSending(true)
    setProblem('')
    const body = { note: note.trim() || undefined, save_anyway: (unsaved?.length ?? 0) > 0, replace: replace || undefined, jobs: jobs.length > 0 ? jobsThen : undefined }
    send<Igloo>('POST', `/api/igloos/${igloo.id}/finish`, body).then(onFinished, (e: ApiError) => {
      setSending(false)
      if (e.code === 'unsaved_work' && Array.isArray(e.details.repos)) {
        setUnsaved(e.details.repos as UnsavedRepo[])
        return
      }
      if (e.code === 'jobs_running' && Array.isArray(e.details.jobs)) {
        setJobs((e.details.jobs as { name: string }[]).map((j) => j.name))
        return
      }
      if (e.code === 'save_points_full') {
        getJSON<{ save_points: SavePoint[] }>(`/api/igloos/${igloo.id}/save-points`).then(
          ({ save_points }) => {
            const named = save_points.filter((p) => p.kind === 'save')
            setFull(named)
            setReplace(named[0]?.name ?? '')
          },
          () => setProblem(e.detail),
        )
        return
      }
      setProblem(e.detail || `Unable to finish work on ${igloo.name}. Check your connection and try again.`)
    })
  }

  const warn = (unsaved?.length ?? 0) > 0
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Finish work on ${igloo.name}?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={sending} disabled={!unsaved || (full && !replace)} onClick={finish} data-tour="igloo-finish-confirm">
            {jobs.length > 0 && jobsThen === 'wait' ? 'Finish when they end' : full ? 'Replace and finish' : warn ? 'Save anyway' : jobs.length > 0 ? 'Cancel jobs and finish' : 'Finish work'}
          </Button>
        </>
      }
    >
      <p>
        {keepsPrograms(igloo)
          ? 'Your files, installed tools and running programs are saved. The igloo uses no processors or memory until you resume it, and the programs then go on where they were. Connections they had to other systems are cut.'
          : 'Your files and installed tools are saved. Running programs stop, and the igloo uses no processors or memory until you resume it.'}
      </p>
      {awake.length > 0 && (
        <p className="notice" role="status">
          {awake.length === 1 ? 'This site keeps' : 'These sites keep'} the igloo awake and will go to sleep: {awake.join(', ')}.
        </p>
      )}
      {jobs.length > 0 && <RunningJobs names={jobs} then={jobsThen} onChange={setJobsThen} />}
      <Unsaved repos={unsaved} advice="A save point lives only on this server and is not a backup. Push your work first, or save anyway." />
      <TextField label="Note" help="Shown beside the save point. Optional." value={note} maxLength={200} onChange={(e) => setNote(e.target.value)} />
      {full &&
        (full.length > 0 ? (
          <Select
            label="Save point to replace"
            help="This igloo keeps as many named save points as your policy allows."
            value={replace}
            onChange={(e) => setReplace(e.target.value)}
            data-tour="igloo-finish-replace"
          >
            {full.map((p) => (
              <option key={p.name} value={p.name}>
                {p.note ? `${p.name} (${p.note})` : p.name}
              </option>
            ))}
          </Select>
        ) : (
          <p className="notice notice--error" role="alert">
            This igloo keeps no named save points to replace. Ask an admin about your save point limit.
          </p>
        ))}
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}

/** What Finish does about the jobs in its way (spec §12.8). */
function RunningJobs({ names, then, onChange }: { names: string[]; then: 'wait' | 'cancel'; onChange: (then: 'wait' | 'cancel') => void }) {
  const id = useId()
  const choices = [
    ['wait', 'Keep running until the jobs finish', 'The igloo is then saved and stopped by itself.'],
    ['cancel', 'Cancel the jobs and finish now', 'Their programs are stopped. Files they have written are saved.'],
  ] as const
  return (
    <fieldset className="finish__jobs" data-tour="igloo-finish-jobs">
      <legend>
        {names.length === 1 ? 'A job is running or waiting' : `${names.length} jobs are running or waiting`}: {names.join(', ')}
      </legend>
      {choices.map(([value, label, note]) => (
        <div className="check" key={value}>
          <input id={`${id}-${value}`} type="radio" className="check__box" name={id} checked={then === value} onChange={() => onChange(value)} aria-describedby={`${id}-${value}-note`} />
          <label className="check__label" htmlFor={`${id}-${value}`}>
            {label}
          </label>
          <p id={`${id}-${value}-note`} className="check__note">
            {note}
          </p>
        </div>
      ))}
    </fieldset>
  )
}
