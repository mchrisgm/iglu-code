import { useEffect, useState } from 'react'
import { ApiError, getJSON, postJSON, sendJSON, type AdoPushLink } from '../api/client'
import { Button, Dialog, ErrorState, Skeleton, Time } from '../components'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const dateOnly = dateFormat({ dateStyle: 'medium' })

type Notice = { tone: 'ok' | 'error'; text: string }

/**
 * Pushing to Azure DevOps from igloos (spec §10, D-169 5c). It needs the
 * person's consent to Iglu's push app, which only people allowed to push
 * are offered; everyone else's Azure DevOps access stays read-only.
 */
export function AdoPush({ notice }: { notice?: Notice }) {
  const link = useLoad(() => getJSON<AdoPushLink>('/api/me/azure-devops-push'))
  const [starting, setStarting] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [unlinking, setUnlinking] = useState(false)

  if (link.status === 'ready') {
    const { available, allowed, linked } = link.data
    if (!notice && (!available || (!allowed && !linked))) return null
  }

  const start = () => {
    setStarting(true)
    setFailed(undefined)
    postJSON<{ location: string }>('/api/me/azure-devops-push').then(
      ({ location }) => window.location.assign(location),
      (error) => {
        setStarting(false)
        setFailed(
          error instanceof ApiError && error.status === 429
            ? 'Too many attempts. Wait a minute and try again.'
            : 'Unable to start. Check your connection and try again.',
        )
      },
    )
  }

  return (
    <section aria-labelledby="ado-push-heading" data-tour="profile-ado-push">
      <h2 id="ado-push-heading">Pushing to Azure DevOps</h2>
      <p className="page__hint">
        Igloos clone and fetch from Azure DevOps as you. To push from them too, allow Iglu’s push app at Microsoft once. You can stop it here at any time.
      </p>
      {link.status === 'ready' && link.data.available && link.data.manage_wanted && !link.data.manage && (
        <p className="page__hint">
          {link.data.linked
            ? 'To make new Azure DevOps repositories from Iglu, link it again.'
            : 'Allowing it also lets Iglu make new Azure DevOps repositories as you.'}
        </p>
      )}
      {notice && (
        <p className={notice.tone === 'error' ? 'notice notice--error' : 'notice'} role={notice.tone === 'error' ? 'alert' : 'status'}>
          {notice.text}
        </p>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      {link.status === 'loading' && <Skeleton label="Loading whether igloos can push" lines={1} />}
      {link.status === 'error' && (
        <ErrorState title="Can’t load whether igloos can push" onRetry={link.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {link.status === 'ready' && link.data.available && (
        <ul className="rows" aria-labelledby="ado-push-heading">
          <li className="rows__split">
            <div>
              <div className="rows__title">Azure DevOps</div>
              <div className="rows__meta">
                {link.data.linked && link.data.linked_at ? (
                  <span>
                    Pushing allowed since <Time at={link.data.linked_at}>{dateOnly.format(new Date(link.data.linked_at))}</Time>
                  </span>
                ) : (
                  <span>Igloos can clone and fetch, but not push.</span>
                )}
              </div>
            </div>
            {link.data.linked ? (
              <div className="save-point__actions">
                {link.data.manage_wanted && !link.data.manage && (
                  <Button onClick={start} loading={starting} data-tour="ado-push-allow-button">
                    Link again
                  </Button>
                )}
                <Button onClick={() => setUnlinking(true)} data-tour="ado-push-stop-button">
                  Stop pushing
                </Button>
              </div>
            ) : (
              link.data.allowed && (
                <Button onClick={start} loading={starting} data-tour="ado-push-allow-button">
                  Allow pushing
                </Button>
              )
            )}
          </li>
        </ul>
      )}
      <StopDialog open={unlinking} onClose={() => setUnlinking(false)} />
    </section>
  )
}

function StopDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [state, setState] = useState<'idle' | 'working' | 'failed'>('idle')
  useEffect(() => {
    if (open) setState('idle')
  }, [open])

  const stop = () => {
    setState('working')
    sendJSON('DELETE', '/api/me/azure-devops-push').then(
      () => window.location.assign('/profile?push_unlinked=1'),
      () => setState('failed'),
    )
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Stop pushing to Azure DevOps?"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={stop} loading={state === 'working'} data-tour="ado-push-stop-confirm">
            Stop pushing
          </Button>
        </>
      }
    >
      <p>Igloos will no longer be able to push to Azure DevOps as you. They can still clone and fetch. You can allow pushing again later.</p>
      {state === 'failed' && (
        <p className="notice notice--error" role="alert">
          Unable to stop pushing. Check your connection and try again.
        </p>
      )}
    </Dialog>
  )
}
