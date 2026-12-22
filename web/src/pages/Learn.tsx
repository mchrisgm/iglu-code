import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { getJSON } from '../api/client'
import { Button, EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { Recommended, RequiredTraining } from './Onboarding'
import type { Onboarding } from './onboardingView'
import { useTutorialPlayer } from './TutorialPlayer'
import { progressText, workspaceText, type TutorialSummary, type WorkspaceTutorial } from './tutorialView'
import { useLoad } from './useLoad'
import './onboarding.css'

/**
 * The learning centre (spec §29.3): every tutorial offered to the person,
 * with where they are in each, under those recommended from their first-day
 * path.
 */
export function Learn() {
  const load = useLoad(() => getJSON<{ tutorials: TutorialSummary[]; workspace: WorkspaceTutorial[] }>('/api/tutorials'))
  const [mine, setMine] = useState<Pick<Onboarding, 'path' | 'required'>>({ path: [], required: [] })
  useEffect(() => {
    getJSON<Onboarding>('/api/me/onboarding').then(setMine, () => undefined) // the full list stands alone
  }, [])
  const { start, active } = useTutorialPlayer()
  // A link to one tutorial (the editors' Learn panel, spec §12.20) starts it.
  const { id } = useParams()
  const navigate = useNavigate()
  const linked = load.status === 'ready' ? load.data.tutorials.find((t) => t.id === id) : undefined
  useEffect(() => {
    if (!linked) return
    start(linked.id, linked.progress?.status === 'completed')
    void navigate('/learn', { replace: true }) // a reload does not start it again
  }, [linked, start, navigate])
  return (
    <main className="page">
      <h1>Learn</h1>
      <p className="notice">Short, hands-on tutorials that walk you through Iglu itself. Your place in each is saved, so you can stop and come back.</p>
      {load.status === 'error' ? (
        <ErrorState title="Can’t load your tutorials" onRetry={load.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : load.status !== 'ready' ? (
        <Skeleton label="Loading tutorials" />
      ) : load.data.tutorials.length === 0 ? (
        <EmptyState title="No tutorials for you yet">Tutorials appear here as your access grows.</EmptyState>
      ) : (
        <>
        <RequiredTraining required={mine.required ?? []} all />
        <Recommended path={mine.path ?? []} limit={5} />
        <h2>All your tutorials</h2>
        <ul className="rows" aria-label="Tutorials" data-tour="learn-tutorials">
          {load.data.tutorials.map((t) => {
            const state = progressText(t)
            const begun = t.progress?.version === t.version
            return (
              <li key={t.id} className="rows__split">
                <div>
                  <p className="rows__title">
                    {t.title}
                    {(state === 'Passed' || state === 'Done') && <StatusBadge tone="done">{state}</StatusBadge>}
                  </p>
                  {t.summary && <p className="rows__meta">{t.summary}</p>}
                  <p className="rows__meta">
                    <span>{state === 'Passed' || state === 'Done' ? `${t.duration_min} min` : state}</span>
                    {t.quizzes > 0 && <span>Has a quiz</span>}
                    {t.practice && <span>Can use a practice igloo</span>}
                  </p>
                </div>
                <Button
                  variant={begun ? 'secondary' : 'primary'}
                  disabled={active === t.id}
                  onClick={() => start(t.id, t.progress?.status === 'completed')}
                  data-tour={`learn-start-${t.id}`}
                >
                  {active === t.id ? 'In progress' : t.progress?.status === 'completed' && begun ? 'Take again' : begun ? 'Resume' : 'Start'}
                </Button>
              </li>
            )
          })}
        </ul>
        {load.data.workspace.length > 0 && <InYourIgloo workspace={load.data.workspace} />}
        </>
      )}
    </main>
  )
}

/** The tutorials inside the editors, with the steps the igloo's agent has reported. */
function InYourIgloo({ workspace }: { workspace: WorkspaceTutorial[] }) {
  return (
    <>
      <h2>In your igloo</h2>
      <p className="rows__meta">These run inside your editor. Steps tick here as you do them there.</p>
      <ul className="rows" aria-label="In your igloo" data-tour="learn-workspace">
        {workspace.map((w) => {
          const text = workspaceText(w)
          return (
            <li key={w.id}>
              <p className="rows__title">
                {w.title}
                {text.progress === 'Done' && <StatusBadge tone="done">Done</StatusBadge>}
              </p>
              <p className="rows__meta">
                {text.progress !== 'Done' && <span>{text.progress}</span>}
                <span>{text.opens}</span>
              </p>
              <ul className="workspace-steps" aria-label={`Steps of ${w.title}`}>
                {w.steps.map((s) => (
                  <li key={s.id} data-done={s.done}>
                    <span className="visually-hidden">{s.done ? 'Done: ' : 'Not done: '}</span>
                    {s.title}
                  </li>
                ))}
              </ul>
            </li>
          )
        })}
      </ul>
    </>
  )
}
