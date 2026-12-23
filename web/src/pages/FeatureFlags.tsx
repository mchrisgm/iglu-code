import { useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Checkbox, ErrorState, Skeleton, Time } from '../components'
import { dateFormat } from '../time'
import type { FeatureFlag } from './upgradeView'
import { useLoad } from './useLoad'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const channels = ['stable', 'preview'] as const

/** Admin → Upgrades → Features by release channel (spec §15.4): what the people of each channel can have. */
export function FeatureFlags() {
  const loaded = useLoad(() => getJSON<FeatureFlag[]>('/api/admin/feature-flags'))
  const [changed, setChanged] = useState<Record<string, FeatureFlag>>({})
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const set = (f: FeatureFlag, channel: (typeof channels)[number], on: boolean) => {
    setBusy(f.field)
    setError('')
    setNotice('')
    sendJSON<FeatureFlag>('PUT', `/api/admin/feature-flags/${encodeURIComponent(f.field)}`, { stable: f.stable, preview: f.preview, [channel]: on })
      .then(
        (saved) => {
          setChanged((all) => ({ ...all, [saved.field]: saved }))
          setNotice(`${saved.label} is ${on ? 'on' : 'off'} for the ${channel} channel.`)
        },
        (e: unknown) => setError((e instanceof ApiError && e.detail) || 'Unable to save. Check your connection and try again.'),
      )
      .finally(() => setBusy(''))
  }

  return (
    <section aria-labelledby="feature-flags" data-tour="upgrades-flags">
      <h2 id="feature-flags">Features by release channel</h2>
      <p className="page__hint">
        A policy puts its groups on the stable or the preview channel (Policies → Release channel). A feature that is off for a channel is off for everyone on it, whatever their
        policies say. On means that policies decide.
      </p>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <p role="status" className={notice ? 'notice' : 'visually-hidden'}>
        {notice}
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading the features" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the features" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <ul className="rows" aria-label="Features by release channel">
          {loaded.data
            .map((f) => changed[f.field] ?? f)
            .map((f) => (
              <li key={f.field} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{f.label}</span>
                  </div>
                  <div className="rows__meta">{f.help}</div>
                  {f.updated_at && (
                    <div className="rows__meta">
                      <span>
                        Set <Time at={f.updated_at}>{dateTime.format(new Date(f.updated_at))}</Time>
                        {f.updated_by && ` by ${f.updated_by}`}
                      </span>
                    </div>
                  )}
                </div>
                <div className="page__actions">
                  {channels.map((channel) => (
                    <Checkbox
                      key={channel}
                      label={channel === 'stable' ? 'Stable' : 'Preview'}
                      aria-label={`${channel === 'stable' ? 'Stable' : 'Preview'}: ${f.label}`}
                      checked={f[channel]}
                      disabled={busy !== ''}
                      onChange={(e) => set(f, channel, e.target.checked)}
                    />
                  ))}
                </div>
              </li>
            ))}
        </ul>
      )}
    </section>
  )
}
