import { Fragment } from 'react'
import { Link, useParams } from 'react-router'
import { getJSON, type FirstDay } from '../api/client'
import { EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { briefValue, personaText } from './pendingView'
import { useLoad } from './useLoad'

/** What a person sees on their first day (spec §4.2): persona, welcome, tutorial path and what they may use. */
export function FirstDayPreview({ path }: { path: string }) {
  const loaded = useLoad(() => getJSON<FirstDay>(path))
  if (loaded.status === 'loading') return <Skeleton label="Loading the preview" lines={6} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to load the preview" onRetry={loaded.retry}>
        {loaded.error.status === 403 ? loaded.error.detail || 'You may not see this person.' : 'Check your connection and try again.'}
      </ErrorState>
    )
  const day = loaded.data
  return (
    <>
      <dl className="facts" data-tour="first-day-preview">
        <dt>Persona</dt>
        <dd>
          {day.persona ? `${personaText[day.persona]}, from ${day.persona_from === 'invitation' ? 'their invitation' : day.persona_from === 'user' ? 'their profile' : day.persona_from}` : 'Asked on their first day'}
        </dd>
        <dt>Guided tour</dt>
        <dd>{day.tour_mandatory ? 'Required by one of their groups' : 'Optional'}</dd>
      </dl>
      <section aria-labelledby="welcome-heading">
        <h3 id="welcome-heading">Welcome screen</h3>
        {day.welcome.length === 0 && !day.welcome_note ? (
          <p className="page__hint">No welcome message or note. They see the standard welcome.</p>
        ) : (
          <ul className="rows">
            {day.welcome.map((w) => (
              <li key={w.group_id}>
                <span>{w.message}</span>
                <div className="rows__meta">From {w.group_name}</div>
              </li>
            ))}
            {day.welcome_note && (
              <li>
                <span>{day.welcome_note}</span>
                <div className="rows__meta">Personal note</div>
              </li>
            )}
          </ul>
        )}
      </section>
      <section aria-labelledby="path-heading">
        <h3 id="path-heading">Tutorial path</h3>
        {day.tutorials.length === 0 ? (
          <EmptyState title="No tutorials pinned">Their groups pin none yet. Required training and tutorials for what they may use join the path with the learning centre.</EmptyState>
        ) : (
          <ol className="rows">
            {day.tutorials.map((t) => (
              <li key={t.id}>
                <div className="rows__title">
                  <span>{t.title}</span>
                  <StatusBadge tone={t.included ? 'info' : 'neutral'}>{t.included ? 'Included' : 'Skipped'}</StatusBadge>
                </div>
                <div className="rows__meta">
                  <span>{t.reason}</span>
                  {t.due_days !== undefined && <span>{t.due_days === 1 ? 'Due 1 day' : `Due ${t.due_days} days`} after their first sign-in</span>}
                </div>
                {t.steps.length > 0 && (
                  <ol aria-label={`Steps of ${t.title}`}>
                    {t.steps.map((s, i) => (
                      <li key={i}>
                        {s.title}: {s.included ? 'included' : `skipped. ${s.reason}`}
                      </li>
                    ))}
                  </ol>
                )}
              </li>
            ))}
          </ol>
        )}
      </section>
      <details>
        <summary>What they may use ({day.entitlements.fields.length} settings)</summary>
        <dl className="facts">
          {day.entitlements.fields.map((f) => (
            <Fragment key={f.key}>
              <dt>{f.key}</dt>
              <dd>{briefValue(f.value)}</dd>
            </Fragment>
          ))}
        </dl>
      </details>
    </>
  )
}

/** Admin → Users → a person → First day: the same preview for someone already in Iglu. */
export function UserFirstDayPage() {
  const { id = '' } = useParams()
  return (
    <main className="page">
      <Link to="/admin/users" className="page__back">
        All users
      </Link>
      <h1>First day</h1>
      <p className="page__hint">What this person’s welcome screen and first-day path show them.</p>
      <FirstDayPreview path={`/api/admin/users/${id}/first-day`} />
    </main>
  )
}
