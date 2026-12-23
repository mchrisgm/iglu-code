import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Icon } from '../components'
import { emitTutorialEvent, onTutorialEvent } from './tutorialBus'
import { announce, completes, inline, placeOf, stepText, waits, type Tutorial, type TutorialProgress, type TutorialStep } from './tutorialView'
import { StepVideo } from './StepVideo'
import { blocks } from './onboardingView'
import './tutorial.css'

type Player = {
  /** The tutorial being taken, by id, if any. */
  active?: string
  /** Starts (or resumes) a tutorial; restart begins it again. */
  start: (id: string, restart?: boolean) => void
}

const PlayerContext = createContext<Player>({ start: () => undefined })

/** Lets any page start a tutorial (the Learn page, nudges, help). */
export const useTutorialPlayer = () => useContext(PlayerContext)

const KEY = 'iglu.tutorial'

/**
 * The tutorial player (spec §29.3): a side panel, a bottom sheet at 360 px,
 * that walks the person through the real interface. The tutorial being taken
 * is kept in this browser so it survives moving between pages and reloads;
 * where the person is in it is kept on the server.
 */
export function TutorialProvider({ children }: { children: ReactNode }) {
  const [active, setActive] = useState<string | undefined>(() => localStorage.getItem(KEY) ?? undefined)
  const [restart, setRestart] = useState(false)
  const start = useCallback((id: string, again = false) => {
    localStorage.setItem(KEY, id)
    setRestart(again)
    setActive(id)
  }, [])
  const close = useCallback(() => {
    localStorage.removeItem(KEY)
    setActive(undefined)
  }, [])
  const { pathname } = useLocation()
  useEffect(() => emitTutorialEvent({ event: 'page.opened', data: { route: pathname } }), [pathname])
  return (
    <PlayerContext.Provider value={{ active, start }}>
      {children}
      {active && <TutorialPanel key={active + String(restart)} id={active} restart={restart} onClose={close} />}
    </PlayerContext.Provider>
  )
}

type Loaded = { tutorial: Tutorial; place: number }
type Result = { score: number; passed: boolean }

function TutorialPanel({ id, restart, onClose }: { id: string; restart: boolean; onClose: () => void }) {
  const [loaded, setLoaded] = useState<Loaded>()
  const [failed, setFailed] = useState('')
  const [paused, setPaused] = useState(false)
  const [result, setResult] = useState<Result>()
  const [answer, setAnswer] = useState<number>()
  const [saving, setSaving] = useState(false)
  const navigate = useNavigate()
  const { pathname } = useLocation()

  useEffect(() => {
    let live = true
    const begin = restart ? sendJSON('PUT', `/api/tutorials/${id}/progress`, { step: 0, restart: true }) : Promise.resolve()
    begin
      .then(() => getJSON<Tutorial>(`/api/tutorials/${id}`))
      .then(
        (tutorial) => live && setLoaded({ tutorial, place: placeOf(tutorial) }),
        () => live && setFailed('This tutorial is not available to you right now.'),
      )
    return () => {
      live = false
    }
  }, [id, restart])

  // One save after the other, each with every answer so far: the server keeps
  // what comes last, and a save that failed is made good by the next.
  const saves = useRef<Promise<unknown>>(Promise.resolve())
  const given = useRef<Record<string, number>>({})
  const save = useCallback(
    ({ answers, ...body }: { step: number; answers?: Record<string, number>; completed?: boolean; restart?: boolean }) => {
      given.current = body.restart ? {} : { ...given.current, ...answers }
      const all = { ...body, answers: given.current }
      const saved = saves.current.then(() => sendJSON<TutorialProgress>('PUT', `/api/tutorials/${id}/progress`, all))
      saves.current = saved.catch(() => undefined)
      return saved
    },
    [id],
  )

  // Move to a step and remember it, or finish after the last one.
  const go = useCallback(
    (place: number, answers?: Record<string, number>) => {
      if (!loaded) return
      const steps = loaded.tutorial.step_list
      setAnswer(undefined)
      if (place >= steps.length) {
        setSaving(true)
        save({ step: steps[steps.length - 1].index, answers, completed: true }).then(
          (p) => setResult({ score: p.score ?? 100, passed: p.passed_version === loaded.tutorial.version }),
          () => setFailed('Your progress could not be saved. Check your connection and try again.'),
        ).finally(() => setSaving(false))
        return
      }
      setLoaded({ ...loaded, place })
      save({ step: steps[place].index, answers }).catch(() => undefined)
    },
    [loaded, save],
  )

  // A step that waits for an event completes when it happens.
  const current = loaded && !result ? loaded.tutorial.step_list[loaded.place] : undefined
  useEffect(() => {
    if (!current || !loaded) return
    return onTutorialEvent((e) => {
      if (completes(current, e)) go(loaded.place + 1)
    })
  }, [current, loaded, go])

  useActivity(Boolean(current))

  if (failed && !loaded) {
    return (
      <aside className="tutorial" aria-label="Tutorial" data-tour="tutorial-panel">
        <p role="alert">{failed}</p>
        <Button onClick={onClose}>Close</Button>
      </aside>
    )
  }
  if (!loaded) return null
  const { tutorial, place } = loaded
  const steps = tutorial.step_list

  if (paused) {
    return (
      <button type="button" className="tutorial-chip" onClick={() => setPaused(false)} data-tour="tutorial-resume">
        <Icon name="play" /> Resume “{tutorial.title}”
      </button>
    )
  }

  if (result) {
    return (
      <aside className="tutorial" aria-label="Tutorial" data-tour="tutorial-panel">
        <h2 className="tutorial__title">{tutorial.title}</h2>
        <p role="status" data-tour="tutorial-result">
          {tutorial.quizzes === 0
            ? 'Done. Well done!'
            : !result.passed
              ? `${result.score}%: you need ${tutorial.pass_mark}% to pass. You can try again.`
              : result.score >= tutorial.pass_mark
                ? `Passed with ${result.score}%.`
                : `${result.score}% this time. Your earlier pass still counts.`}
        </p>
        <div className="tutorial__actions">
          {!result.passed && tutorial.quizzes > 0 && (
            <Button
              onClick={() =>
                save({ step: steps[0].index, restart: true }).then(
                  () => (setResult(undefined), setLoaded({ tutorial, place: 0 })),
                  () => setFailed('Your progress could not be saved. Check your connection and try again.'),
                )
              }
              data-tour="tutorial-retry"
            >
              Try again
            </Button>
          )}
          <Button variant="primary" onClick={onClose} data-tour="tutorial-done">
            Close
          </Button>
        </div>
      </aside>
    )
  }

  const step = steps[place]
  return (
    <>
      <Spotlight target={step.target} />
      <aside className="tutorial" aria-label="Tutorial" data-tour="tutorial-panel">
        <p className="tutorial__eyebrow">
          {tutorial.title} · {stepText(place, steps.length)}
        </p>
        <ol className="tutorial__dots" aria-hidden="true">
          {steps.map((s, i) => (
            <li key={s.index} className={i < place ? 'is-done' : i === place ? 'is-current' : ''} />
          ))}
        </ol>
        <p className="visually-hidden" aria-live="polite">
          {announce(tutorial, place)}
        </p>
        <h2 className="tutorial__title">{step.title}</h2>
        {step.body && <Markdown className="tutorial__body" md={step.body} />}
        {step.image && <img className="tutorial__image" src={`/api/tutorial-images/${step.image}`} alt={step.image_alt ?? ''} />}
        {step.video && <StepVideo src={step.video} caption={step.video_caption} />}
        {step.where && <p className="tutorial__where">Look at {step.where}.</p>}
        {tutorial.practice && place === 0 && <Practice tutorial={tutorial.id} />}
        <BackToStep step={step} pathname={pathname} onBack={() => step.route && navigate(step.route)} />
        {step.quiz && (
          <fieldset className="tutorial__quiz" data-tour="tutorial-quiz">
            <legend>{step.quiz.question}</legend>
            {step.quiz.options.map((o, i) => (
              <label key={o}>
                <input type="radio" name={`quiz-${step.index}`} checked={answer === i} onChange={() => setAnswer(i)} /> {o}
              </label>
            ))}
          </fieldset>
        )}
        {step.complete_when && <p className="tutorial__waiting">This step completes when you have done it.</p>}
        {failed && <p role="alert">{failed}</p>}
        <div className="tutorial__actions">
          <Button variant="ghost" onClick={() => go(place - 1)} disabled={place === 0} data-tour="tutorial-back">
            Back
          </Button>
          {step.quiz ? (
            <Button variant="primary" loading={saving} disabled={answer === undefined} onClick={() => go(place + 1, { [step.index]: answer! })} data-tour="tutorial-answer">
              Answer
            </Button>
          ) : waits(step) ? (
            <Button onClick={() => go(place + 1)} data-tour="tutorial-skip">
              Skip step
            </Button>
          ) : (
            <Button variant="primary" loading={saving} onClick={() => go(place + 1)} data-tour="tutorial-next">
              {place === steps.length - 1 ? 'Finish' : 'Next'}
            </Button>
          )}
        </div>
        <div className="tutorial__actions tutorial__actions--quiet">
          <Button variant="ghost" onClick={() => setPaused(true)} data-tour="tutorial-pause">
            Pause
          </Button>
          <Button variant="ghost" onClick={onClose} data-tour="tutorial-exit">
            Exit
          </Button>
        </div>
      </aside>
    </>
  )
}

/** "Use a practice igloo" (spec §29.3): a throwaway igloo to follow the tutorial in. */
function Practice({ tutorial }: { tutorial: string }) {
  const [asking, setAsking] = useState(false)
  const [said, setSaid] = useState('')
  if (said) {
    return (
      <p className="tutorial__practice" role="status" data-tour="tutorial-practice-status">
        {said}
      </p>
    )
  }
  const ask = () => {
    setAsking(true)
    sendJSON<{ name: string }>('POST', '/api/practice-igloo', { tutorial_id: tutorial }).then(
      (ig) => setSaid(`Your practice igloo, ${ig.name}, is on your Dashboard. It counts against none of your limits and is deleted 24 hours after it was made.`),
      (e: unknown) => setSaid(e instanceof ApiError && e.detail ? e.detail : 'Unable to make a practice igloo. Check your connection and try again.'),
    ).finally(() => setAsking(false))
  }
  return (
    <div className="tutorial__practice">
      <p>Follow along in a small practice igloo, so nothing touches your real work.</p>
      <Button loading={asking} onClick={ask} data-tour="tutorial-practice">
        Use a practice igloo
      </Button>
    </div>
  )
}

/** The markdown of step bodies and the user guide, as text: paragraphs and lists, never HTML. */
export function Markdown({ md, className }: { md: string; className: string }) {
  return (
    <div className={className}>
      {blocks(md).map((b, i) => {
        const List = b.list === 'steps' ? 'ol' : 'ul'
        return b.list ? (
          <List key={i}>
            {b.items.map((item, j) => (
              <li key={j}>
                <InlineText text={item} />
              </li>
            ))}
          </List>
        ) : (
          <p key={i}>
            <InlineText text={b.items[0]} />
          </p>
        )
      })}
    </div>
  )
}

/** Text with the **bold**, `code` and links of tutorials and release notes, never as HTML. */
export function InlineText({ text }: { text: string }) {
  return inline(text).map((p, i) =>
    p.href?.startsWith('/') ? (
      <Link key={i} to={p.href}>
        {p.text}
      </Link>
    ) : p.href ? (
      <a key={i} href={p.href} target="_blank" rel="noreferrer">
        {p.text}
      </a>
    ) : p.strong ? (
      <strong key={i}>{p.text}</strong>
    ) : p.code ? (
      <code key={i}>{p.text}</code>
    ) : (
      <span key={i}>{p.text}</span>
    ),
  )
}

/** Offers the way back when the step's element is on another page. */
function BackToStep({ step, pathname, onBack }: { step: TutorialStep; pathname: string; onBack: () => void }) {
  const found = useTarget(step.target)
  if (!step.target || found) return null
  if (step.route && step.route !== pathname) {
    return (
      <Button onClick={onBack} data-tour="tutorial-take-back">
        Take me back to this step
      </Button>
    )
  }
  return <p className="tutorial__where">It isn’t on screen yet. It may appear once the step before is done.</p>
}

/** The element a step points at, found again as the page changes. */
function useTarget(target?: string): Element | undefined {
  const [el, setEl] = useState<Element>()
  useEffect(() => {
    if (!target) return setEl(undefined)
    const find = () => setEl(document.querySelector(`[data-tour="${CSS.escape(target)}"]`) ?? undefined)
    find()
    const watch = new MutationObserver(find)
    watch.observe(document.body, { childList: true, subtree: true })
    return () => watch.disconnect()
  }, [target])
  return el
}

/**
 * The ring around the step's element. It never blocks the page: the person
 * uses the real interface while it shows, and the panel names the element in
 * words, so the ring is never the only cue.
 */
function Spotlight({ target }: { target?: string }) {
  const el = useTarget(target)
  const [box, setBox] = useState<DOMRect>()
  const scrolled = useRef<Element>(undefined)
  useEffect(() => {
    if (!el) return setBox(undefined)
    if (scrolled.current !== el) {
      scrolled.current = el
      const still = matchMedia('(prefers-reduced-motion: reduce)').matches
      el.scrollIntoView({ block: 'center', behavior: still ? 'auto' : 'smooth' })
    }
    let frame = 0
    const measure = () => {
      setBox(el.getBoundingClientRect())
      frame = requestAnimationFrame(measure)
    }
    measure()
    return () => cancelAnimationFrame(frame)
  }, [el])
  if (!box || box.width === 0) return null
  return <div className="tutorial-spot" aria-hidden="true" style={{ top: box.top - 4, left: box.left - 4, width: box.width + 8, height: box.height + 8 }} />
}

/**
 * The person's own server actions while a tutorial runs (spec §29.3): the
 * live connection's activity topic, turned into tutorial events. Without a
 * live connection, steps that wait for one can still be skipped.
 */
function useActivity(on: boolean) {
  useEffect(() => {
    if (!on) return
    let stopped = false
    let socket: WebSocket | undefined
    let timer: ReturnType<typeof setTimeout> | undefined
    const open = (retry: number) => {
      socket = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/live`)
      socket.onopen = () => socket?.send(JSON.stringify({ type: 'subscribe', topics: ['activity'] }))
      socket.onmessage = (m: MessageEvent<string>) => {
        const { type, data } = JSON.parse(m.data) as { type: string; data: { event: string; target_type: string; target_id: string } }
        if (type === 'activity') emitTutorialEvent({ event: data.event, data: { target_type: data.target_type, target_id: data.target_id } })
      }
      socket.onclose = (e) => {
        if (stopped || e.code === 1008) return
        timer = setTimeout(() => open(retry + 1), Math.min(30000, 1000 * 2 ** retry))
      }
    }
    open(0)
    return () => {
      stopped = true
      clearTimeout(timer)
      socket?.close()
    }
  }, [on])
}
