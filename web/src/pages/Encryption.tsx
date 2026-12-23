import { useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { itemFacts, itemTitle, stateBadge, summary, type EncryptionStatus } from './encryptionView'
import { useLoad } from './useLoad'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const at = '/api/admin/storage-encryption'

/** Settings → Encryption & storage: whether what Iglu keeps is encrypted at rest (spec §18). */
export function Encryption({ canCheck }: { canCheck: boolean }) {
  const loaded = useLoad(() => getJSON<EncryptionStatus>(at))
  const [checked, setChecked] = useState<EncryptionStatus>()
  const [checking, setChecking] = useState(false)
  const [error, setError] = useState<ApiError>()
  const check = () => {
    setChecking(true)
    setError(undefined)
    sendJSON<EncryptionStatus>('POST', `${at}/check`)
      .then(setChecked, (e: unknown) => setError(e instanceof ApiError ? e : new ApiError(0)))
      .finally(() => setChecking(false))
  }
  const now = checked ?? (loaded.status === 'ready' ? loaded.data : undefined)

  return (
    <section className="transfer__part" aria-labelledby="encryption-title" data-tour="encryption-status">
      <div className="settings__heading">
        <h3 id="encryption-title">Encryption status</h3>
        {now && <StatusBadge tone={now.encrypted ? 'success' : 'danger'}>{now.encrypted ? 'Encrypted' : 'Not all encrypted'}</StatusBadge>}
      </div>
      {loaded.status === 'loading' && <Skeleton label="Loading the encryption status" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the encryption status" onRetry={loaded.retry}>
          {loaded.error.detail || 'Check your connection and try again.'}
        </ErrorState>
      )}
      {now && (
        <>
          <p className="settings__help">
            {summary(now)}{' '}
            {now.required
              ? 'Encrypted storage is required, so igloos are only put on storage found encrypted in the last 7 days.'
              : 'Encrypted storage is not required, so igloos are put on any storage.'}
          </p>
          {now.required && now.problems.length > 0 && (
            <div className="notice notice--error" role="alert">
              <p>Iglu will not start again until this is solved:</p>
              <ul>
                {now.problems.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            </div>
          )}
          <ul className="rows encryption__items" aria-label="What should be encrypted" data-tour="encryption-items">
            {now.items.map((i) => {
              const badge = stateBadge(i.state)
              return (
                <li key={`${i.kind} ${i.name} ${i.where}`} className="rows__split">
                  <div className="rows__grow">
                    <div className="rows__title">
                      <span>{itemTitle(i)}</span>
                    </div>
                    <div className="rows__meta">
                      {itemFacts(i).map((f) => (
                        <span key={f} className="rows__long">
                          {f}
                        </span>
                      ))}
                      {i.checked_at && (
                        <span>
                          Checked <Time at={i.checked_at}>{when(new Date(i.checked_at))}</Time>
                        </span>
                      )}
                    </div>
                  </div>
                  <StatusBadge tone={badge.tone}>{badge.text}</StatusBadge>
                </li>
              )
            })}
          </ul>
          <div className="settings__heading">
            <p className="settings__help" role="status">
              {checked && 'Checked. '}
              {now.checked_at ? (
                <>
                  Last check: <Time at={now.checked_at}>{when(new Date(now.checked_at))}</Time>
                </>
              ) : (
                'No check has run yet.'
              )}
            </p>
            {canCheck && (
              <Button onClick={check} disabled={checking} data-tour="encryption-check">
                {checking ? 'Checking' : 'Check now'}
              </Button>
            )}
          </div>
          {now.failed.length > 0 && (
            <div className="notice notice--error" role="alert">
              <p>These nodes did not answer:</p>
              <ul>
                {now.failed.map((f) => (
                  <li key={f.node}>
                    {f.node}: {f.reason}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {error && (
            <p className="notice notice--error" role="alert">
              {error.detail || 'The check did not run. Check your connection and try again.'}
            </p>
          )}
          <p className="settings__help">
            A host without iglu-hostd is checked by hand: run <code>check-storage-encryption.sh</code> on it and give what it prints to{' '}
            <code>iglu-admin storage import-check</code>.
          </p>
        </>
      )}
    </section>
  )
}
