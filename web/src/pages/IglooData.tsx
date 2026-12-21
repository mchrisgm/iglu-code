import { useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Card, EmptyState, ErrorState, Select, Skeleton, StatusBadge } from '../components'
import { attachable, modeText, statusLabel, statusTone, viaText, type Attachment, type MySource } from './iglooDataView'
import { useLoad } from './useLoad'

type Request = components['schemas']['DataAccessRequest']
type Loaded = { attachments: Attachment[]; pending: Request[]; sources?: MySource[] }

/** Why an attach was refused, in words, with the conditions still unmet (spec §8.3). */
function refusal(e: unknown): string {
  if (!(e instanceof ApiError)) return 'Unable to attach. Check your connection and try again.'
  const unmet = Array.isArray(e.details.unmet) ? (e.details.unmet as string[]) : []
  return [e.detail || 'Unable to attach.', ...unmet].join(' ')
}

/**
 * The igloo's data sources (spec §8.6): what is attached and why, what is
 * waiting on an approval, and, for its owner, a choice of what else to attach.
 */
export function IglooData({ id, owner }: { id: string; owner: boolean }) {
  const loaded = useLoad<Loaded>(async () => {
    const [mine, sources] = await Promise.all([
      getJSON<Omit<Loaded, 'sources'>>(`/api/igloos/${id}/data`),
      owner ? getJSON<{ sources: MySource[] }>('/api/data-sources').then((r) => r.sources) : undefined,
    ])
    return { ...mine, sources }
  })
  let body
  if (loaded.status === 'loading') body = <Skeleton label="Loading the igloo’s data" lines={3} />
  else if (loaded.status === 'error')
    body = (
      <ErrorState title="Can’t load the igloo’s data" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  else body = <DataBody id={id} data={loaded.data} reload={loaded.retry} />
  return (
    <Card title="Data" className="igloo-page__data" data-tour="igloo-data">
      {body}
    </Card>
  )
}

function DataBody({ id, data, reload }: { id: string; data: Loaded; reload: () => void }) {
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const detach = (a: Attachment) => {
    setBusy(a.source)
    setError('')
    sendJSON('DELETE', `/api/igloos/${id}/data/${a.source}`).then(reload, () => {
      setError(`Unable to detach ${a.name}. Check your connection and try again.`)
      setBusy('')
    })
  }
  const choices = data.sources ? attachable(data.sources, data.attachments.map((a) => a.source)) : []
  return (
    <>
      {data.attachments.length === 0 ? (
        <EmptyState title="No data attached">{data.sources ? 'Attach a data source your policies allow below.' : 'Its owner attaches data sources here.'}</EmptyState>
      ) : (
        <ul className="data-list" aria-label="Attached data">
          {data.attachments.map((a) => (
            <li key={a.source} className="data-list__item">
              <div className="data-list__head">
                <strong>{a.name}</strong>
                <span className={a.environment === 'prod' ? 'env env--prod' : 'env'}>{a.environment.toUpperCase()}</span>
                <StatusBadge tone={statusTone(a.status)}>{statusLabel[a.status]}</StatusBadge>
              </div>
              <p className="igloo-page__muted">{[modeText(a.mode), viaText(a)].join(' · ')}</p>
              {a.reason && <p className="igloo-page__muted">{a.reason}</p>}
              <Button variant="ghost" loading={busy === a.source} onClick={() => detach(a)} aria-label={`Detach ${a.name}`}>
                Detach
              </Button>
            </li>
          ))}
        </ul>
      )}
      {data.pending.length > 0 && (
        <p className="igloo-page__muted" data-tour="igloo-data-pending">
          Waiting for approval: {data.pending.map((r) => r.source_name).join(', ')}. It is attached here once approved.
        </p>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {data.sources && <AttachForm id={id} choices={choices} attached={reload} />}
    </>
  )
}

function AttachForm({ id, choices, attached }: { id: string; choices: ReturnType<typeof attachable>; attached: () => void }) {
  const [slug, setSlug] = useState(choices[0]?.slug ?? '')
  const [mode, setMode] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState('')
  if (choices.length === 0) return <p className="igloo-page__muted">Nothing else your policies let you attach without asking.</p>
  const chosen = choices.find((c) => c.slug === slug) ?? choices[0]
  const pickedMode = chosen.modes.find((m) => m === mode) ?? chosen.modes[chosen.modes.length - 1]
  const attach = (e: React.FormEvent) => {
    e.preventDefault()
    setSending(true)
    setError('')
    sendJSON('POST', `/api/igloos/${id}/data`, { source: chosen.slug, mode: pickedMode }).then(attached, (err) => {
      setError(refusal(err))
      setSending(false)
    })
  }
  return (
    <form className="data-attach" onSubmit={attach} data-tour="igloo-data-attach">
      <Select label="Data source" value={chosen.slug} onChange={(e) => setSlug(e.target.value)} error={error || undefined}>
        {choices.map((c) => (
          <option key={c.slug} value={c.slug}>
            {c.name}
          </option>
        ))}
      </Select>
      <Select label="Access" value={pickedMode} onChange={(e) => setMode(e.target.value)}>
        {chosen.modes.map((m) => (
          <option key={m} value={m}>
            {modeText(m)}
          </option>
        ))}
      </Select>
      <Button type="submit" loading={sending}>
        Attach
      </Button>
    </form>
  )
}
