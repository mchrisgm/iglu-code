import { useState } from 'react'
import { ApiError, getJSON, postJSON, sendJSON, type IglooDefinition } from '../api/client'
import { Button } from '../components'
import { leftOut, type Made } from './definitionsView'
import { useLoad } from './useLoad'

/** The person's saved igloo definitions (spec §13.4): imported, not built, until they provision one. Shows nothing when there are none. */
export function SavedDefinitions({ onProvisioned }: { onProvisioned: () => void }) {
  const loaded = useLoad(() => getJSON<{ definitions: IglooDefinition[] }>('/api/me/igloo-definitions'))
  const [doing, setDoing] = useState<string>()
  const [problem, setProblem] = useState<{ id: string; text: string }>()
  const [missing, setMissing] = useState<string[]>([])
  if (loaded.status === 'loading') return null
  if (loaded.status === 'error')
    return (
      <p className="notice notice--error">
        Unable to load your saved definitions. <Button variant="ghost" onClick={loaded.retry}>Try again</Button>
      </p>
    )
  const definitions = loaded.data.definitions
  const notice = missing.length > 0 && (
    <div className="notice notice--error" role="alert">
      {missing.map((line) => (
        <p key={line}>{line}</p>
      ))}
    </div>
  )
  if (definitions.length === 0) return notice || null
  const act = (d: IglooDefinition, what: 'provision' | 'delete') => {
    setDoing(d.id)
    setProblem(undefined)
    const path = `/api/me/igloo-definitions/${d.id}`
    ;(what === 'provision' ? postJSON<Made>(`${path}/provision`) : sendJSON<Made | undefined>('DELETE', path)).then(
      (made) => {
        setMissing(leftOut(made))
        setDoing(undefined)
        loaded.retry()
        if (what === 'provision') onProvisioned()
      },
      (e: unknown) => {
        setDoing(undefined)
        setProblem({ id: d.id, text: e instanceof ApiError && e.detail ? e.detail : `Unable to ${what} ${d.name}. Check your connection and try again.` })
      },
    )
  }
  return (
    <section aria-labelledby="definitions-heading" data-tour="saved-definitions">
      <h2 id="definitions-heading">Saved definitions</h2>
      {notice}
      <p className="settings__help">Igloos imported but not built yet. Provisioning checks each against what you may use today.</p>
      <ul className="rows" aria-label="Saved definitions">
        {definitions.map((d) => (
          <li key={d.id}>
            <div className="rows__split">
              <div>
                <div className="rows__title">
                  <span>{d.name}</span>
                </div>
                <div className="rows__meta">
                  <span>{d.template_id ? `Template ${d.template_id}` : 'No template named'}</span>
                  {d.description && <span>{d.description}</span>}
                  {d.sites.length > 0 && <span>Sites: {d.sites.map((s) => s.name).join(', ')}</span>}
                  {d.jobs.length > 0 && <span>Jobs, switched off: {d.jobs.map((j) => j.name).join(', ')}</span>}
                </div>
              </div>
              <div className="page__actions">
                <Button variant="primary" loading={doing === d.id} disabled={doing !== undefined} onClick={() => act(d, 'provision')} aria-label={`Provision ${d.name}`}>
                  Provision
                </Button>
                <Button variant="ghost" disabled={doing !== undefined} onClick={() => act(d, 'delete')} aria-label={`Delete the definition ${d.name}`}>
                  Delete
                </Button>
              </div>
            </div>
            {problem?.id === d.id && (
              <p className="notice notice--error" role="alert">
                {problem.text}
              </p>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}
