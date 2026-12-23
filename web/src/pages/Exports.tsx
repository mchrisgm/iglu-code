import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON, sendOnce } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextArea, TextField, Time } from '../components'
import { dateFormat } from '../time'
import { deletable, deleteText, exportName, importable, importProblem, statuses, type IglooExport, type IglooExports, type TemplateVersion } from './exportsView'
import { bytesText } from './iglooPageView'
import type { Igloo } from './iglooView'
import { PersonPicker } from './PersonPicker'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import './new-igloo.css'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** Admin → Exports: whole igloos on the export storage, to import for someone or to delete (spec §25.3). */
export function Exports() {
  const loaded = useLoad(() => getJSON<IglooExports>('/api/admin/exports'))
  const [importing, setImporting] = useState<IglooExport>()
  const [deleting, setDeleting] = useState<IglooExport>()
  const [notice, setNotice] = useState('')
  const [signIn, setSignIn] = useState(false)
  const data = loaded.status === 'ready' ? loaded.data : undefined
  const making = !!data?.exports.some((e) => e.status === 'making')
  useEffect(() => {
    if (!making) return
    const timer = setInterval(loaded.refresh, 3000)
    return () => clearInterval(timer)
  }, [making])
  return (
    <main className="page">
      <h1>Exports</h1>
      <p className="page__hint">
        Whole igloos on the export storage. Export one from its details under <Link to="/admin/live">Live</Link>. An import makes a new igloo from it for whoever you choose.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading exports" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to exports">{loaded.error.detail || 'Reading them needs igloos.export_any.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load exports" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {data?.problem && (
        <p className="notice" data-tour="exports-problem">
          {data.problem} <Link to="/admin/settings">Open Settings</Link>
        </p>
      )}
      {data && data.unreachable_nodes.length > 0 && (
        <p className="notice notice--error" role="alert">
          Exports could not be listed through {data.unreachable_nodes.join(', ')}, so some may be missing here.
        </p>
      )}
      {data && data.exports.length === 0 && !data.problem && <EmptyState title="No exports yet">Igloos that you export appear here, and so do files put on {data.storage} another way.</EmptyState>}
      {data && data.exports.length > 0 && (
        <ul className="rows" aria-label="Exports" data-tour="exports-list">
          {data.exports.map((e) => (
            <Row key={e.id ?? `${e.node} ${e.file}`} item={e} onImport={() => setImporting(e)} onDelete={() => setDeleting(e)} />
          ))}
        </ul>
      )}
      {importing && (
        <ImportIgloo
          item={importing}
          onClose={() => setImporting(undefined)}
          onStepUp={() => setSignIn(true)}
          onImported={(said) => {
            setImporting(undefined)
            setNotice(said)
          }}
        />
      )}
      {deleting && (
        <DeleteExport
          item={deleting}
          onClose={() => setDeleting(undefined)}
          onStepUp={() => setSignIn(true)}
          onDeleted={() => {
            setDeleting(undefined)
            setNotice(`The export of ${exportName(deleting)} is deleted.`)
            loaded.refresh()
          }}
        />
      )}
      {signIn && <StepUp open onClose={() => setSignIn(false)} />}
    </main>
  )
}

function Row({ item: e, onImport, onDelete }: { item: IglooExport; onImport: () => void; onDelete: () => void }) {
  const at = <Time at={e.at}>{when(new Date(e.at))}</Time>
  return (
    <li className="rows__split">
      <div className="rows__grow">
        <div className="rows__title">
          <span className="rows__wrap">
            {exportName(e)}
            {e.owner && ` · ${e.owner.name}`}
          </span>
          <StatusBadge tone={statuses[e.status].tone}>{statuses[e.status].word}</StatusBadge>
        </div>
        <div className="rows__meta">
          {e.id ? (
            <span>
              Exported{e.by && ` by ${e.by.name}`}, {at}
            </span>
          ) : (
            <span>Made {at}, not by this Iglu</span>
          )}
          {e.template && <span>{e.template}</span>}
          {!!e.disk_gb && <span>{e.disk_gb} GB disk</span>}
          {e.bytes > 0 && <span>{bytesText(e.bytes)} file</span>}
        </div>
        {e.reason && <p className="settings__help">“{e.reason}”</p>}
        {!e.id && e.note && <p className="settings__help rows__wrap">{e.note}</p>}
        {e.problem && <p className="notice notice--error">{e.problem}</p>}
      </div>
      <div className="page__actions">
        {importable(e) && (
          <Button onClick={onImport} aria-label={`Import ${exportName(e)}`} data-tour="export-import">
            Import
          </Button>
        )}
        {deletable(e) && (
          <Button variant="ghost" onClick={onDelete} aria-label={`Delete the export of ${exportName(e)}`} data-tour="export-delete">
            Delete
          </Button>
        )}
      </div>
    </li>
  )
}

/** Makes a new igloo from an export, for whoever the admin chooses. */
function ImportIgloo({ item: e, onClose, onStepUp, onImported }: { item: IglooExport; onClose: () => void; onStepUp: () => void; onImported: (said: string) => void }) {
  const [to, setTo] = useState<{ id: string; name: string }>()
  const [name, setName] = useState(e.igloo ?? '')
  const [reason, setReason] = useState('')
  const [template, setTemplate] = useState('')
  const [disk, setDisk] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState<{ name?: string; other?: string }>({})
  const [send] = useState(sendOnce)
  const foreign = e.status === 'found'
  const submit = (ev: FormEvent) => {
    ev.preventDefault()
    if (!to) return
    setSending(true)
    setProblem({})
    const [template_id, template_version] = template.split(' ')
    const body = { file: e.file, node: e.node, owner: to.id, name, reason: reason.trim(), ...(foreign && { template_id, template_version, disk_gb: disk ? Number(disk) : undefined }) }
    send<Igloo>('POST', '/api/admin/exports/import', body).then(
      (made) => onImported(`${made.name} is being made. It belongs to ${to.name}, who has been told.`),
      (err: ApiError) => {
        setSending(false)
        if (err.code === 'step_up_required') return onStepUp()
        setProblem(importProblem(err.code, err.detail, name, to.name))
      },
    )
  }
  return (
    <Dialog open onClose={onClose} title={`Import ${foreign ? 'a file' : e.igloo}`}>
      <form className="new-igloo__group" onSubmit={submit} data-tour="import-form">
        <p>
          A new igloo is made from {foreign ? <code className="rows__wrap">{e.file}</code> : `this export of ${e.igloo}`}, with everything on its disk. Its settings follow what the new owner may have, and it counts against their limits. Data sources, secrets and jobs do not come along.
        </p>
        {foreign && <p className="notice">This Iglu did not make the file. Import it only if you know where it comes from: what is on its disk runs as the new owner.</p>}
        <PersonPicker label="New owner" none="Choose a person" value={to?.id ?? ''} currentName={to?.name} onChange={(id, name) => setTo(id ? { id, name } : undefined)} />
        <TextField label="Name" value={name} onChange={(ev) => setName(ev.target.value)} error={problem.name} maxLength={64} autoComplete="off" spellCheck={false} required />
        {foreign && <Template value={template} onChange={setTemplate} />}
        {foreign && (
          <TextField
            label="Disk in GB (optional)"
            help="At least as large as the disk in the file. Left empty, the new owner’s usual size."
            type="number"
            inputMode="numeric"
            min={1}
            max={100000}
            value={disk}
            onChange={(ev) => setDisk(ev.target.value)}
          />
        )}
        <TextArea label="Reason" help={e.owner && e.owner.id !== to?.id ? `The new owner and ${e.owner.name} read it.` : 'The new owner reads it.'} rows={2} value={reason} maxLength={2000} required onChange={(ev) => setReason(ev.target.value)} />
        {problem.other && (
          <p className="notice notice--error" role="alert">
            {problem.other}
          </p>
        )}
        <div className="page__actions">
          <Button type="button" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" loading={sending} disabled={!to || !name || !reason.trim() || (foreign && !template)}>
            Import igloo
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

/** The template build that a file from elsewhere was made from. */
function Template({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const loaded = useLoad(() => getJSON<{ templates: TemplateVersion[] }>('/api/admin/templates'))
  return (
    <Select
      label="Template it was made from"
      help={loaded.status === 'error' ? 'Unable to list the templates. Close this and try again.' : 'Iglu reads the igloo’s apps and language versions from it.'}
      value={value}
      required
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">{loaded.status === 'loading' ? 'Loading templates' : 'Choose a template'}</option>
      {loaded.status === 'ready' &&
        loaded.data.templates
          .filter((t) => t.status !== 'blocked' && !t.team)
          .map((t) => (
            <option key={`${t.id} ${t.version}`} value={`${t.id} ${t.version}`}>
              {t.name} {t.version}
            </option>
          ))}
    </Select>
  )
}

function DeleteExport({ item, onClose, onStepUp, onDeleted }: { item: IglooExport; onClose: () => void; onStepUp: () => void; onDeleted: () => void }) {
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const remove = () => {
    setBusy(true)
    setProblem('')
    sendJSON('DELETE', `/api/admin/exports/${item.id}`).then(onDeleted, (err: ApiError) => {
      setBusy(false)
      if (err.code === 'step_up_required') return onStepUp()
      setProblem(err.detail || 'Unable to delete the export. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Delete the export of ${exportName(item)}?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" loading={busy} onClick={remove}>
            Delete export
          </Button>
        </>
      }
    >
      <p>{deleteText(item)}</p>
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}
