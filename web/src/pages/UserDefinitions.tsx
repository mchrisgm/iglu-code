import { useState } from 'react'
import { ApiError, getJSON, postJSON, type AdminUser, type IglooDefinition } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton } from '../components'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

type Made = { sites_not_hosted?: { name: string; message: string }[] }

/** Builds one of a person's saved igloos for them, within what they may use (spec §13.4). */
export function UserDefinitions({ user, onClose, onDone }: { user: AdminUser; onClose: () => void; onDone: (text: string) => void }) {
  const path = `/api/admin/users/${user.id}/igloo-definitions`
  const loaded = useLoad(() => getJSON<{ definitions: IglooDefinition[] }>(path))
  const [doing, setDoing] = useState<string>()
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)

  const build = (d: IglooDefinition) => {
    setDoing(d.id)
    setFailed(undefined)
    postJSON<Made>(`${path}/${d.id}/provision`).then(
      (made) => {
        const missing = (made.sites_not_hosted ?? []).map((s) => ` The site ${s.name} was not hosted: ${s.message}`)
        onDone(`${d.name} is being built for ${user.name}.${missing.join('')}`)
      },
      (error: unknown) => {
        setDoing(undefined)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') setAskSignIn(true)
        else setFailed(detail || `Unable to build ${d.name}. Check your connection and try again.`)
      },
    )
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog open onClose={onClose} title={`Saved igloos of ${user.name}`} footer={<Button onClick={onClose}>Close</Button>}>
      <p>Imported, but not built yet. Building one uses their access and limits, not yours, and tells them.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading saved igloos" lines={2} />
      ) : loaded.status === 'error' ? (
        <ErrorState title="Unable to load their saved igloos" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : loaded.data.definitions.length === 0 ? (
        <EmptyState title="Nothing left to build">They may have built or deleted it already.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Saved igloos">
          {loaded.data.definitions.map((d) => (
            <li key={d.id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <span>{d.name}</span>
                </div>
                <div className="rows__meta">
                  <span>{d.template_id ? `Template ${d.template_id}` : 'No template named'}</span>
                  {d.description && <span>{d.description}</span>}
                </div>
              </div>
              <Button variant="primary" loading={doing === d.id} disabled={doing !== undefined} onClick={() => build(d)} aria-label={`Build ${d.name} for ${user.name}`} data-tour="users-build-saved">
                Build
              </Button>
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  )
}
