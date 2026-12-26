import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { getJSON, sendJSON } from '../api/client'
import { Button, Card, Dialog, ErrorState, Icon, Skeleton, StatusBadge } from '../components'
import { checklistShown, doneText, firstSection, helpAsked, paragraphs, stepText, stepTutorial, welcomeDue, type Help, type Onboarding } from './onboardingView'
import { helpEvent } from './Palette'
import { reportEvent } from './problemView'
import { ReportProblem } from './ReportProblem'
import { InlineText, useTutorialPlayer, Markdown } from './TutorialPlayer'
import { emitTutorialEvent } from './tutorialBus'
import { useLoad } from './useLoad'
import './onboarding.css'
import { timeZone } from '../time'

type Persona = 'developer' | 'analyst' | 'other'
const save = (body: { welcome?: 'done' | 'skipped' | 'pending'; persona?: Persona; checklist_dismissed?: boolean; whats_new_seen?: boolean }) =>
  sendJSON<Onboarding>('PUT', '/api/me/onboarding', body)

/** The persona question's answers (spec §4.2): who Iglu suggests tutorials for. */
const personas: { id: Persona; label: string }[] = [
  { id: 'developer', label: 'Write code' },
  { id: 'analyst', label: 'Analyse data' },
  { id: 'other', label: 'Just look around' },
]

/**
 * The welcome on first sign-in (spec §29.1): the organisation's message, then
 * the five-step welcome tour. Skippable unless the organisation makes the tour
 * mandatory; the help panel opens it again.
 */
export function Welcome({ again, home, onClosed }: { again: boolean; home: boolean; onClosed: () => void }) {
  const [state, setState] = useState<Onboarding>()
  const [failed, setFailed] = useState(false)
  const { start } = useTutorialPlayer()
  useEffect(() => {
    getJSON<Onboarding>('/api/me/onboarding').then(setState, () => undefined) // no welcome beats an error on every page
  }, [])
  const open = !!state && (again || welcomeDue(state))
  const mandatory = !!state && state.tour_mandatory && state.welcome !== 'done'
  // Asked once, unless an invitation or a group already says.
  const [persona, setPersona] = useState<Persona>()
  const asking = !!state && state.persona === ''

  const answer = (welcome: 'done' | 'skipped') =>
    save({ welcome, ...(asking && persona ? { persona } : {}) }).then(
      (got) => {
        setState(got)
        setFailed(false)
        onClosed()
        if (welcome === 'done') start('welcome', true)
      },
      () => setFailed(true),
    )
  // Skipping a welcome opened again from help changes nothing.
  const skip = () => (state?.welcome === 'pending' ? answer('skipped') : onClosed())
  const message = paragraphs(state?.welcome_message ?? '')

  return (
    <Dialog
      open={open}
      title="Welcome to Iglu"
      closable={!mandatory}
      onClose={() => !mandatory && skip()}
      onCancel={(e) => mandatory && e.preventDefault()}
      footer={
        <>
          {!mandatory && (
            <Button onClick={skip} data-tour="welcome-skip">
              Skip for now
            </Button>
          )}
          <Button variant="primary" icon="play" onClick={() => answer('done')} data-tour="welcome-tour">
            Take the tour
          </Button>
        </>
      }
    >
      <div className="welcome" data-tour="welcome">
        {message.length > 0 ? (
          message.map((p, i) => <p key={i}>{p}</p>)
        ) : (
          <p>Iglu gives you your own workspaces, called igloos, with your tools, your repositories and the data you may use, all in your browser.</p>
        )}
        {state?.group_welcomes.map((w) => (
          <section key={w.group_id} className="welcome__group" aria-label={`From ${w.group_name}`}>
            <p className="welcome__from">From {w.group_name}</p>
            {paragraphs(w.message).map((p, i) => (
              <p key={i}>{p}</p>
            ))}
          </section>
        ))}
        {state?.welcome_note && <p className="welcome__note">{state.welcome_note}</p>}
        {asking && (
          <fieldset className="welcome__persona" data-tour="welcome-persona">
            <legend>What will you mostly do? We’ll set up your dashboard and suggest tutorials to match.</legend>
            {personas.map((p) => (
              <label key={p.id}>
                <input type="radio" name="persona" checked={persona === p.id} onChange={() => setPersona(p.id)} /> {p.label}
              </label>
            ))}
          </fieldset>
        )}
        <p>A short tour shows you around in five steps: your dashboard, making an igloo, opening it, saving with Finish and {home ? 'your settings' : 'asking for access'}.</p>
        <p>{mandatory ? 'Your organisation asks everyone new to take it. You can pause it at any time.' : 'You can take it later from Help, the ? at the top.'}</p>
        {failed && (
          <p className="notice notice--error" role="alert">
            Couldn’t save your answer. Check your connection and try again.
          </p>
        )}
      </div>
    </Dialog>
  )
}

/**
 * The getting-started checklist on the Dashboard (spec §29.1), until every
 * step is done or the person hides it, with "What's new" after an upgrade.
 */
export function GettingStarted({ onNewIgloo, onFinish, firstIgloo, openIgloo }: {
  onNewIgloo: () => void
  /** Opens the Finish dialog of an igloo that has one. */
  onFinish?: () => void
  firstIgloo?: string
  openIgloo?: string
}) {
  const [state, setState] = useState<Onboarding>()
  const { start } = useTutorialPlayer()
  useEffect(() => {
    getJSON<Onboarding>('/api/me/onboarding').then(setState, () => undefined) // the Dashboard works without it
  }, [])
  if (!state) return null
  const dismiss = (body: { checklist_dismissed?: boolean; whats_new_seen?: boolean }) => save(body).then(setState, () => undefined)

  return (
    <>
      {state.whats_new.length > 0 && (
        <Card
          title="What’s new"
          className="whats-new"
          data-tour="whats-new"
          aside={
            <Button variant="ghost" onClick={() => dismiss({ whats_new_seen: true })} data-tour="whats-new-dismiss">
              Got it
            </Button>
          }
        >
          <ul className="whats-new__list">
            {state.whats_new.map((n) => (
              <li key={n.id}>
                <p className="whats-new__title">{n.title}</p>
                <p className="whats-new__body">
                  <InlineText text={n.body} />
                </p>
                {n.tutorial && (
                  <Button variant="ghost" onClick={() => start(n.tutorial!)} data-tour={`whats-new-show-${n.id}`}>
                    Show me
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </Card>
      )}
      {checklistShown(state) && (
        <Card
          title="Getting started"
          className="checklist"
          data-tour="getting-started"
          aside={
            <span className="checklist__aside">
              <span className="rows__meta">{doneText(state)}</span>
              <Button variant="ghost" onClick={() => dismiss({ checklist_dismissed: true })} data-tour="getting-started-dismiss">
                Hide
              </Button>
            </span>
          }
        >
          <ol className="checklist__steps">
            {state.steps.map((s) => (
              <li key={s.id} className={s.done ? 'checklist__step checklist__step--done' : 'checklist__step'} data-tour={`getting-started-${s.id}`}>
                <span className="checklist__mark" aria-hidden="true">
                  {s.done && <Icon name="check" />}
                </span>
                <span className="checklist__text">
                  {stepText[s.id]}
                  {s.done && <span className="visually-hidden"> (done)</span>}
                </span>
                {!s.done && (
                  <span className="checklist__actions">
                    {s.id === 'create' && (
                      <Button onClick={onNewIgloo} data-tour="getting-started-new-igloo">
                        New igloo
                      </Button>
                    )}
                    {s.id === 'open' && openIgloo && (
                      <a className="btn btn--secondary" href={`/api/igloos/${openIgloo}/open`} target="_blank" rel="noopener noreferrer" data-tour="getting-started-open-igloo">
                        Open your igloo
                      </a>
                    )}
                    {s.id === 'open' && !openIgloo && firstIgloo && (
                      <Link className="btn btn--secondary" to={`/igloos/${firstIgloo}`}>
                        Go to your igloo
                      </Link>
                    )}
                    {s.id === 'finish' && onFinish && (
                      <Button onClick={onFinish} data-tour="getting-started-finish-work">
                        Finish work
                      </Button>
                    )}
                    {s.id === 'finish' && !onFinish && firstIgloo && (
                      <Link className="btn btn--secondary" to={`/igloos/${firstIgloo}`}>
                        Go to your igloo
                      </Link>
                    )}
                    {s.id === 'sample' && (
                      <Link className="btn btn--secondary" to="/projects">
                        Go to Projects
                      </Link>
                    )}
                    {(s.id === 'site' || s.id === 'data') && firstIgloo && (
                      <Link className="btn btn--secondary" to={s.id === 'site' ? `/igloos/${firstIgloo}?tab=hosting` : `/igloos/${firstIgloo}`}>
                        Go to your igloo
                      </Link>
                    )}
                    {stepTutorial[s.id] && (
                      <Button variant="ghost" onClick={() => start(stepTutorial[s.id]!)}>
                        Show me
                      </Button>
                    )}
                  </span>
                )}
              </li>
            ))}
          </ol>
        </Card>
      )}
      <RequiredTraining required={state.required} all={false} />
      <Recommended path={state.path} limit={3} />
    </>
  )
}

const dateText = (iso: string) => new Date(iso).toLocaleDateString(undefined, { timeZone: timeZone(), day: 'numeric', month: 'long', year: 'numeric' })

/**
 * The training the person's policies require (spec §29.3), with due dates:
 * overdue first. With all, passes too, with when they lapse.
 */
export function RequiredTraining({ required, all }: { required: Onboarding['required']; all: boolean }) {
  const { start, active } = useTutorialPlayer()
  const shown = required.filter((r) => all || r.status !== 'passed').sort((a, b) => Number(b.status === 'overdue') - Number(a.status === 'overdue'))
  if (shown.length === 0) return null
  return (
    <Card title="Required training" className="required-training" data-tour="required-training">
      <ul className="rows">
        {shown.map((r) => (
          <li key={r.id} className="rows__split">
            <div>
              <p className="rows__title">
                {r.title}
                {r.status === 'overdue' && <StatusBadge tone="danger">Overdue</StatusBadge>}
                {r.status === 'passed' && <StatusBadge tone="done">Passed</StatusBadge>}
              </p>
              <p className="rows__meta">
                <span>{r.duration_min} min</span>
                <span>
                  {r.status === 'passed'
                    ? r.retake_at
                      ? `Retake by ${dateText(r.retake_at)}`
                      : `Passed ${dateText(r.due_at)}`
                    : `${r.status === 'overdue' ? 'Was due' : 'Due'} ${dateText(r.due_at)}`}
                </span>
              </p>
            </div>
            {r.status !== 'passed' && (
              <Button variant={r.status === 'overdue' ? 'primary' : 'secondary'} disabled={active === r.id} onClick={() => start(r.id, true)} data-tour={`required-start-${r.id}`}>
                {active === r.id ? 'In progress' : 'Start'}
              </Button>
            )}
          </li>
        ))}
      </ul>
    </Card>
  )
}

/**
 * Tutorials recommended from the person's first-day path (spec §29.3):
 * required ones first, then their groups' picks, then what they can use.
 */
export function Recommended({ path, limit }: { path: Onboarding['path']; limit: number }) {
  const { start, active } = useTutorialPlayer()
  if (path.length === 0) return null
  return (
    <Card title="Recommended for you" className="recommended" data-tour="recommended" aside={<Link to="/learn">All tutorials</Link>}>
      <ul className="rows">
        {path.slice(0, limit).map((t) => (
          <li key={t.id} className="rows__split">
            <div>
              <p className="rows__title">{t.title}</p>
              <p className="rows__meta">
                <span>{t.duration_min} min</span>
                <span>{t.reason}</span>
              </p>
            </div>
            <Button disabled={active === t.id} onClick={() => start(t.id)} data-tour={`recommended-start-${t.id}`}>
              {active === t.id ? 'In progress' : 'Start'}
            </Button>
          </li>
        ))}
      </ul>
    </Card>
  )
}

/**
 * The ? in the top bar (spec §29.1): the user guide's section about this page,
 * the other sections, the firm's support links and the welcome again.
 */
export function HelpButton({ pathname, home, onWelcome }: { pathname: string; home: boolean; onWelcome: () => void }) {
  const [open, setOpen] = useState(false)
  const [reporting, setReporting] = useState(false)
  const [section, setSection] = useState<string>()
  const [params, setParams] = useSearchParams()
  useEffect(() => {
    const rest = helpAsked(params)
    if (!rest) return
    setSection(undefined)
    setOpen(true)
    setParams(rest, { replace: true }) // a reload does not open it again
  }, [params, setParams])
  useEffect(() => {
    if (open) emitTutorialEvent({ event: 'help.opened' })
  }, [open])
  useEffect(() => {
    // Search opens help at the section chosen there.
    const asked = (e: Event) => {
      setSection((e as CustomEvent<string>).detail)
      setOpen(true)
    }
    const report = () => setReporting(true)
    window.addEventListener(helpEvent, asked)
    window.addEventListener(reportEvent, report)
    return () => {
      window.removeEventListener(helpEvent, asked)
      window.removeEventListener(reportEvent, report)
    }
  }, [])
  useEffect(() => {
    // "?" opens help from anywhere but a field being typed in (the guide's keyboard shortcuts).
    const key = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement
      if (e.key === '?' && !e.ctrlKey && !e.metaKey && !e.altKey && !t.closest('input, textarea, select, [contenteditable="true"]')) {
        setSection(undefined)
        setOpen(true)
      }
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [])
  return (
    <>
      <Button
        variant="ghost"
        icon="help"
        className="topbar__button"
        aria-label="Help"
        onClick={() => {
          setSection(undefined)
          setOpen(true)
        }}
        data-tour="help-button"
      />
      {open && (
        <HelpPanel
          pathname={pathname}
          section={section}
          onClose={() => setOpen(false)}
          onWelcome={onWelcome}
          // At home there is nobody to report to.
          onReport={home ? undefined : () => {
            setOpen(false)
            setReporting(true)
          }}
        />
      )}
      {reporting && <ReportProblem igloo={pathname.match(/^\/igloos\/([^/]+)$/)?.[1]} onClose={() => setReporting(false)} />}
    </>
  )
}

function HelpPanel({ pathname, section, onClose, onWelcome, onReport }: { pathname: string; section?: string; onClose: () => void; onWelcome: () => void; onReport?: () => void }) {
  const help = useLoad(() => getJSON<Help>(`/api/help?route=${encodeURIComponent(pathname)}`))
  const first = help.status === 'ready' ? (help.data.sections.find((s) => s.id === section) ?? firstSection(help.data)) : undefined
  return (
    <Dialog open title="Help" size="large" onClose={onClose}>
      <div className="help" data-tour="help-panel">
        {help.status === 'error' ? (
          <ErrorState title="Can’t load help" onRetry={help.retry}>
            Check your connection and try again.
          </ErrorState>
        ) : help.status !== 'ready' ? (
          <Skeleton label="Loading help" />
        ) : (
          <>
            {first && (
              <section aria-labelledby="help-first" data-tour="help-section">
                <h3 id="help-first" className="help__heading">
                  {first.title}
                  {first.id === help.data.section && <StatusBadge tone="info">This page</StatusBadge>}
                </h3>
                <Markdown className="help__body" md={first.body} />
              </section>
            )}
            <section aria-labelledby="help-more">
              <h3 id="help-more">More help</h3>
              {help.data.sections
                .filter((s) => s !== first)
                .map((s) => (
                  <details key={s.id} className="help__topic" data-tour={`help-topic-${s.id}`}>
                    <summary>{s.title}</summary>
                    <Markdown className="help__body" md={s.body} />
                  </details>
                ))}
            </section>
            <section aria-labelledby="help-links" className="help__links">
              <h3 id="help-links">Still stuck?</h3>
              <ul>
                <li>
                  <Link to="/learn" onClick={onClose} data-tour="help-learn">
                    Tutorials in Learn
                  </Link>
                </li>
                {onReport && (
                  <li>
                    <button type="button" className="link-button" onClick={onReport} data-tour="help-report">
                      Report a problem
                    </button>
                  </li>
                )}
                {help.data.support_url && (
                  <li>
                    <a href={help.data.support_url} target="_blank" rel="noreferrer" data-tour="help-support">
                      Firm support
                    </a>
                  </li>
                )}
                {help.data.help_links.map((l) => (
                  <li key={l.url + l.label}>
                    <a href={l.url} target="_blank" rel="noreferrer">
                      {l.label}
                    </a>
                  </li>
                ))}
              </ul>
              <div>
                <Button
                  onClick={() => {
                    onClose()
                    onWelcome()
                  }}
                  data-tour="help-welcome"
                >
                  Show the welcome again
                </Button>
              </div>
            </section>
          </>
        )}
      </div>
    </Dialog>
  )
}
