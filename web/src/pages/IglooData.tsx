import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { copyText } from '../clipboard'
import type { components } from '../api/schema'
import { Button, Card, EmptyState, ErrorState, Select, Skeleton, StatusBadge } from '../components'
import { useAtHome } from './atHome'
import { AskForData } from './AskForData'
import { askable, attachable, modeStrength, modeText, mountLine, statusLabel, statusTone, testLine, viaText, waitsForRestart, type Attachment, type DataTest, type MySource, lockedBy, optionFor, type GateTutorial } from './iglooDataView'
import type { WorkspaceKind } from './iglooView'
import { Locked } from './Locked'
import { useLoad } from './useLoad'
import { Nudge } from './Nudge'

type Snippet = Attachment['snippets'][number]
type Request = components['schemas']['DataAccessRequest']
type Loaded = { attachments: Attachment[]; pending: Request[]; sources?: MySource[]; tutorials?: GateTutorial[] }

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
export function IglooData({ id, kind, owner, running, ask, onAsked }: { id: string; kind: WorkspaceKind; owner: boolean; running: boolean; ask?: string; onAsked?: () => void }) {
  const loaded = useLoad<Loaded>(async () => {
    const [mine, sources] = await Promise.all([
      getJSON<Omit<Loaded, 'sources'>>(`/api/igloos/${id}/data`),
      owner ? getJSON<{ sources: MySource[]; tutorials: GateTutorial[] }>('/api/data-sources') : undefined,
    ])
    return { ...mine, sources: sources?.sources, tutorials: sources?.tutorials }
  })
  // Held here: a reload remounts the body.
  const [justAttached, setJustAttached] = useState('')
  let body
  if (loaded.status === 'loading') body = <Skeleton label="Loading the igloo’s data" lines={3} />
  else if (loaded.status === 'error')
    body = (
      <ErrorState title="Can’t load the igloo’s data" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  else body = <DataBody id={id} kind={kind} data={loaded.data} reload={loaded.retry} running={running} justAttached={justAttached} setJustAttached={setJustAttached} ask={ask} onAsked={onAsked} />
  return (
    <Card title="Data" className="igloo-page__data" data-tour="igloo-data">
      <Nudge feature="data" tutorial="query-demo-data" />
      {body}
    </Card>
  )
}

type BodyProps = { id: string; kind: WorkspaceKind; data: Loaded; reload: () => void; running: boolean; justAttached: string; setJustAttached: (slug: string) => void; ask?: string; onAsked?: () => void }

function DataBody({ id, kind, data, reload, running, justAttached, setJustAttached, ask, onAsked }: BodyProps) {
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  // An editor's Request access link (spec §12.20) opens the request for its source.
  const linked = data.sources?.find((s) => s.slug === ask && askable(s).length > 0)
  const [asking, setAsking] = useState<MySource | undefined>(linked)
  const [denied] = useState(ask && !linked ? ask : '')
  useEffect(() => {
    if (denied) onAsked?.()
  }, [])
  const [asked, setAsked] = useState('')
  const [restarting, setRestarting] = useState(false)
  const restart = () => {
    setRestarting(true)
    setError('')
    sendJSON('POST', `/api/igloos/${id}/restart`).then(
      () => {
        setRestarting(false)
        setJustAttached('')
        setAsked('Restarting. Its drives appear when it is running again.')
      },
      (e: unknown) => {
        setRestarting(false)
        setError((e instanceof ApiError && e.detail) || 'Unable to restart. Check your connection and try again.')
      },
    )
  }
  const detach = (a: Attachment) => {
    setBusy(a.source)
    setError('')
    sendJSON('DELETE', `/api/igloos/${id}/data/${a.source}`).then(reload, () => {
      setError(`Unable to detach ${a.name}. Check your connection and try again.`)
      setBusy('')
    })
  }
  const atHome = useAtHome()
  const choices = data.sources ? attachable(data.sources, data.attachments.map((a) => a.source)) : []
  return (
    <div className="data-body">
      {data.attachments.length === 0 ? (
        <EmptyState title="No data attached">{!data.sources ? 'Its owner attaches data sources here.' : atHome ? <AddOneFirst any={data.sources.length > 0} /> : 'Attach a data source your policies allow below.'}</EmptyState>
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
              {modeStrength(a.type, a.auth_mode, a.mode, kind) && <p className="igloo-page__muted">{modeStrength(a.type, a.auth_mode, a.mode, kind)}</p>}
              {mountLine(a, kind) && <p className="igloo-page__muted">{mountLine(a, kind)}</p>}
              {a.reason && <p className="igloo-page__muted">{a.reason}</p>}
              {running && data.sources && waitsForRestart(a, data.sources, justAttached, kind) && (
                <Button loading={restarting} onClick={restart} aria-label={`Restart now to get ${a.name}`} data-tour="igloo-data-restart">
                  Restart now
                </Button>
              )}
              {a.status === 'attached' && a.snippets.length > 0 && <CopySnippet attachment={a} />}
              {running && data.sources && a.status === 'attached' && <TestFromIgloo id={id} attachment={a} />}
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
      {denied && (
        <p className="notice notice--error" role="alert">
          You can’t ask for access to {denied} from this igloo.
        </p>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {data.sources && (
        <AttachForm
          id={id}
          choices={choices}
          sources={data.sources}
          tutorials={data.tutorials ?? []}
          attached={(slug) => {
            setJustAttached(slug)
            reload()
          }}
        />
      )}
      {data.sources?.some((s) => s.needs_microsoft) && (
        <p className="igloo-page__muted" data-tour="igloo-data-needs-microsoft">
          Needs a Microsoft account, so it can’t be attached here: {data.sources.filter((s) => s.needs_microsoft).map((s) => s.name).join(', ')}.
        </p>
      )}
      {!atHome && data.sources && <AskList sources={data.sources.filter((s) => askable(s).length > 0)} onAsk={setAsking} />}
      {asked && (
        <p className="notice" role="status">
          {asked}
        </p>
      )}
      {asking && (
        <AskForData
          source={asking}
          igloos={[id]}
          onClose={() => {
            setAsking(undefined)
            onAsked?.()
          }}
          onDone={() => {
            onAsked?.()
            setAsked(`Request for ${asking.name} sent. It is attached here once approved.`)
            setAsking(undefined)
            reload()
          }}
        />
      )}
    </div>
  )
}

/** Copy snippet (spec §8.4): ways to use the source, without its secrets. */
function CopySnippet({ attachment }: { attachment: Attachment }) {
  const [copied, setCopied] = useState('')
  const [shown, setShown] = useState<Snippet>()
  const copy = (s: Snippet) => {
    setCopied('')
    setShown(undefined)
    copyText(s.code).then(
      () => setCopied(s.label),
      () => setShown(s),
    )
  }
  return (
    <details data-tour="igloo-data-snippet">
      <summary>Copy snippet</summary>
      <ul className="data-list" aria-label={`Snippets for ${attachment.name}`}>
        {attachment.snippets.map((s) => (
          <li key={s.label}>
            <Button variant="ghost" onClick={() => copy(s)}>
              {s.label}
            </Button>
          </li>
        ))}
      </ul>
      {copied && (
        <p className="notice" role="status">
          Copied {copied}.
        </p>
      )}
      {shown && (
        <>
          <p role="alert">Your browser did not allow copying. Select the text below.</p>
          <pre style={{ overflowX: 'auto' }}>{shown.code}</pre>
        </>
      )}
    </details>
  )
}

/** Test from the igloo (spec §8.4), with what it found. */
function TestFromIgloo({ id, attachment }: { id: string; attachment: Attachment }) {
  const [sending, setSending] = useState(false)
  const [result, setResult] = useState<{ ok: boolean; text: string }>()
  const test = () => {
    setSending(true)
    setResult(undefined)
    sendJSON<DataTest>('POST', `/api/igloos/${id}/data/${attachment.source}/test`).then(
      (t) => {
        setSending(false)
        setResult({ ok: t.ok, text: testLine(t) })
      },
      (e: unknown) => {
        setSending(false)
        setResult({ ok: false, text: (e instanceof ApiError && e.detail) || 'Unable to test. Check your connection and try again.' })
      },
    )
  }
  return (
    <>
      <Button variant="ghost" loading={sending} onClick={test} aria-label={`Test ${attachment.name} from the igloo`} data-tour="igloo-data-test">
        Test
      </Button>
      {result && (
        <p className={result.ok ? 'notice' : 'notice notice--error'} role="status">
          {result.text}
        </p>
      )}
    </>
  )
}

/** At home the owner adds the sources too. */
const AddOneFirst = ({ any }: { any: boolean }) =>
  any ? (
    'Attach one below.'
  ) : (
    <>
      Add your NAS, a database or an online service under <Link to="/admin/data-sources">Data sources</Link>. Then you can attach it to any igloo.
    </>
  )

/** Sources that need an approval, each with a way to ask for it (spec §8.4). */
function AskList({ sources, onAsk }: { sources: MySource[]; onAsk: (s: MySource) => void }) {
  if (sources.length === 0) return null
  return (
    <div className="data-ask" data-tour="igloo-data-ask">
      <h3>Needs approval</h3>
      <ul className="data-list">
        {sources.map((s) => (
          <li key={s.slug} className="data-list__item">
            <div className="data-list__head">
              <strong>{s.name}</strong>
              <span className={s.environment === 'prod' ? 'env env--prod' : 'env'}>{s.environment.toUpperCase()}</span>
            </div>
            {s.description && <p className="igloo-page__muted">{s.description}</p>}
            <Button variant="ghost" onClick={() => onAsk(s)} aria-label={`Ask for access to ${s.name}`}>
              Ask for access
            </Button>
          </li>
        ))}
      </ul>
    </div>
  )
}

function AttachForm({ id, choices, sources, tutorials, attached }: { id: string; choices: ReturnType<typeof attachable>; sources: MySource[]; tutorials: GateTutorial[]; attached: (slug: string) => void }) {
  const atHome = useAtHome()
  const [slug, setSlug] = useState(choices[0]?.slug ?? '')
  const [mode, setMode] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState('')
  if (choices.length === 0) return <p className="igloo-page__muted">{atHome ? 'Nothing else to attach.' : 'Nothing else your policies let you attach without asking.'}</p>
  const chosen = choices.find((c) => c.slug === slug) ?? choices[0]
  const pickedMode = chosen.modes.find((m) => m === mode) ?? chosen.modes[chosen.modes.length - 1]
  // An option already open wins; otherwise say what would open the one there is.
  const source = sources.find((s) => s.slug === chosen.slug)
  const option = source && optionFor(source, pickedMode, (o) => lockedBy(o.conditions, tutorials).length === 0)
  const attach = (e: React.FormEvent) => {
    e.preventDefault()
    setSending(true)
    setError('')
    sendJSON('POST', `/api/igloos/${id}/data`, { source: chosen.slug, mode: pickedMode }).then(() => attached(chosen.slug), (err) => {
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
      {option && <Locked tutorials={lockedBy(option.conditions, tutorials)} />}
      <Button type="submit" loading={sending}>
        Attach
      </Button>
    </form>
  )
}
