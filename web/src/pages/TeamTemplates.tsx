import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type TemplateStatus } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextArea, TextField, Time } from '../components'
import { dateFormat } from '../time'
import {
  agoing,
  cleanedText,
  madeBy,
  packageText,
  publishWord,
  statusesFor,
  waitingFor,
  type TeamTemplate,
  type TeamTemplateVersion,
  type TemplatePublish,
} from './teamTemplateView'
import './new-igloo.css'
import { statusLabel, statusTone } from './templateView'
import { VersionFindings } from './Templates'
import { Ticket } from './Ticket'
import { useLoad } from './useLoad'
import { useWatched } from './useWatched'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const day = dateFormat({ dateStyle: 'medium' }).format
const list = new Intl.ListFormat('en')
const said = (e: unknown, what: string) => (e instanceof ApiError && e.detail) || `Unable to ${what}. Check your connection and try again.`

type Acting = { template: TeamTemplate; version: TeamTemplateVersion; to: TemplateStatus | 'delete' }

/** Team templates (spec §12.16): those of one's groups, those being made, and the approval of one. */
export function TeamTemplates() {
  const [params, setParams] = useSearchParams()
  const open = params.get('publish')
  const loaded = useLoad(() => getJSON<{ templates: TeamTemplate[]; publishes: TemplatePublish[] }>('/api/team-templates'))
  const [editing, setEditing] = useState<TeamTemplate>()
  const [acting, setActing] = useState<Acting>()
  const shown = loaded.status === 'ready' ? loaded.data : undefined
  return (
    <main className="page">
      <h1>Team templates</h1>
      <p className="page__hint">
        Igloos that people saved for their teams, ready to start from in the new igloo dialog. To make one, stop or save an igloo and choose Save as team template under More.
      </p>
      {open && <Publish key={open} id={open} onClose={() => setParams({})} onChanged={loaded.refresh} />}
      {loaded.status === 'loading' && <Skeleton label="Loading team templates" lines={6} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load team templates" onRetry={loaded.retry}>
          {loaded.error.detail || 'Check your connection and try again.'}
        </ErrorState>
      )}
      {shown && shown.publishes.some((p) => p.id !== open) && (
        <section aria-labelledby="publishes" data-tour="team-template-publishes">
          <h2 id="publishes">Being made and lately done</h2>
          <ul className="rows" aria-label="Being made and lately done">
            {shown.publishes
              .filter((p) => p.id !== open)
              .map((p) => (
                <li key={p.id}>
                  <div className="rows__title">
                    <Link to={`/team-templates?publish=${p.id}`}>
                      {p.name}
                      {p.version ? ` ${p.version}` : p.next_version ? ', next version' : ''}
                    </Link>
                    <StatusBadge tone={publishWord[p.status].tone}>{publishWord[p.status].word}</StatusBadge>
                  </div>
                  <div className="rows__meta">
                    <span>
                      By {p.author} from {p.igloo}
                    </span>
                    <span>
                      <Time at={p.status_at}>{when(new Date(p.status_at))}</Time>
                    </span>
                    {p.may_decide && <strong>Needs your answer</strong>}
                  </div>
                </li>
              ))}
          </ul>
        </section>
      )}
      {shown && shown.templates.length === 0 && (
        <EmptyState title="No team templates yet">When someone shares one with a group of yours, it is here and in the new igloo dialog.</EmptyState>
      )}
      {shown?.templates.map((t) => (
        <section key={t.id} className="templates__group" aria-labelledby={`team-${t.id}`} data-tour="team-template">
          <div className="page__section-header">
            <h2 id={`team-${t.id}`}>{t.name}</h2>
            {t.may_manage && (
              <Button onClick={() => setEditing(t)} aria-label={`Edit ${t.name}`} data-tour="team-template-edit">
                Edit
              </Button>
            )}
          </div>
          <p className="rows__meta">
            <span>{t.group ? `Belongs to ${t.group.name}` : 'Its group was deleted'}</span>
            <span>{t.groups.length ? `Shared with ${list.format(t.groups.map((g) => g.name))}` : 'Shared with nobody'}</span>
            {!t.may_use && <span>You can’t make igloos from it now</span>}
          </p>
          {t.description && <p className="settings__help">{t.description}</p>}
          <ul className="rows" aria-label={`Versions of ${t.name}`}>
            {t.versions.map((v) => (
              <li key={v.version} className="templates__version">
                <div className="rows__title">
                  <strong>Version {v.version}</strong>
                  <StatusBadge tone={statusTone[v.status]}>{statusLabel[v.status]}</StatusBadge>
                </div>
                {v.origin.note && <p className="templates__note">{v.origin.note}</p>}
                <div className="rows__meta">
                  <span>{madeBy(v.origin)}</span>
                  <span>{day(new Date(v.built_at))}</span>
                  <span>{v.igloos === 1 ? '1 igloo' : `${v.igloos} igloos`}</span>
                  <span>Needs a disk of {v.origin.min_disk_gb} GB</span>
                </div>
                {v.origin.status_note && <p className="notice">{v.origin.status_note}</p>}
                <VersionFindings version={v} name={`${t.name} ${v.version}`} />
                {t.may_manage && (
                  <div className="page__actions" data-tour="team-template-actions">
                    {statusesFor(v).map((to) => (
                      <Button key={to} variant={to === 'blocked' ? 'danger' : 'secondary'} aria-label={`${verb[to]} ${t.name} ${v.version}`} onClick={() => setActing({ template: t, version: v, to })}>
                        {verb[to]}
                      </Button>
                    ))}
                    <Button variant="danger" aria-label={`Delete ${t.name} ${v.version}`} onClick={() => setActing({ template: t, version: v, to: 'delete' })}>
                      Delete
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        </section>
      ))}
      {editing && (
        <Edit
          template={editing}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined)
            loaded.refresh()
          }}
        />
      )}
      {acting && (
        <Act
          {...acting}
          onClose={() => setActing(undefined)}
          onDone={() => {
            setActing(undefined)
            loaded.refresh()
          }}
        />
      )}
    </main>
  )
}

const verb: Record<TemplateStatus | 'delete', string> = { current: 'Make current', deprecated: 'Deprecate', blocked: 'Block', delete: 'Delete' }
const effect: Record<TemplateStatus | 'delete', string> = {
  current: 'The warning on its igloos goes away, and it is offered again as usual.',
  deprecated: 'The owners of its igloos are asked to move to a newer version. New igloos can still be made from it.',
  blocked: 'No new igloos can be made from it. Its igloos get a warning, and are saved and stopped when the grace period ends. Only an admin can lift a block.',
  delete: 'No new igloos can be made from it. This can’t be undone.',
}

/** Confirms a change of one version's status, or its deletion. */
function Act({ template, version, to, onClose, onDone }: Acting & { onClose: () => void; onDone: () => void }) {
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const path = `/api/team-templates/${encodeURIComponent(template.id)}/versions/${encodeURIComponent(version.version)}`
  const act = () => {
    setSending(true)
    setProblem('')
    const sent = to === 'delete' ? sendJSON('DELETE', path) : sendJSON('PUT', `${path}/status`, { status: to })
    sent.then(onDone, (e: unknown) => {
      setSending(false)
      setProblem(said(e, to === 'delete' ? 'delete it' : 'change it'))
    })
  }
  const danger = to === 'blocked' || to === 'delete'
  return (
    <Dialog
      open
      onClose={onClose}
      title={`${verb[to]} ${template.name} ${version.version}?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant={danger ? 'danger' : 'primary'} loading={sending} onClick={act}>
            {verb[to]}
          </Button>
        </>
      }
    >
      <p>{effect[to]}</p>
      {version.igloos > 0 && (
        <p>
          {version.igloos === 1 ? '1 igloo was made from it' : `${version.igloos} igloos were made from it`}
          {to === 'delete' ? '. They keep working, but can’t be duplicated or transferred any more.' : '.'}
        </p>
      )}
      <Problem text={problem} />
    </Dialog>
  )
}

/** What a template is called and whom it stays shared with. More groups need a new template, which their owners approve. */
function Edit({ template, onClose, onSaved }: { template: TeamTemplate; onClose: () => void; onSaved: () => void }) {
  const [name, setName] = useState(template.name)
  const [description, setDescription] = useState(template.description)
  const [groups, setGroups] = useState(template.groups.map((g) => g.id))
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const save = () => {
    setSending(true)
    setProblem('')
    sendJSON('PATCH', `/api/team-templates/${encodeURIComponent(template.id)}`, { name: name.trim(), description: description.trim(), groups }).then(onSaved, (e: unknown) => {
      setSending(false)
      setProblem(said(e, 'save it'))
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Edit ${template.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={sending} disabled={!name.trim()} onClick={save}>
            Save changes
          </Button>
        </>
      }
    >
      <div className="new-igloo__group">
        <TextField label="Name" value={name} maxLength={40} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
        <TextArea label="Description" rows={2} value={description} maxLength={500} onChange={(e) => setDescription(e.target.value)} />
        <fieldset className="new-igloo__group">
          <legend>Shared with</legend>
          <p className="page__hint">Clear a group to stop sharing. To share it with another group, publish a new team template, which the owners of that group approve.</p>
          {template.groups.map((g) => (
            <Checkbox
              key={g.id}
              label={g.name}
              checked={groups.includes(g.id)}
              disabled={g.id === template.group?.id}
              note={g.id === template.group?.id ? 'It belongs to this group.' : undefined}
              onChange={(e) => setGroups(e.target.checked ? [...groups, g.id] : groups.filter((o) => o !== g.id))}
            />
          ))}
        </fieldset>
        <Problem text={problem} />
      </div>
    </Dialog>
  )
}

/** One publishing: how far it is, what its approvers look at, and their answer. */
function Publish({ id, onClose, onChanged }: { id: string; onClose: () => void; onChanged: () => void }) {
  const { data: p, error, reload } = useWatched<TemplatePublish>(`/api/template-publishes/${encodeURIComponent(id)}`, (d) => (d.status === 'waiting' ? 30_000 : agoing(d.status) ? 3_000 : 3_600_000))
  const status = p?.status
  const before = useRef(status)
  // The list below shows what this became.
  useEffect(() => {
    if (before.current && before.current !== status) onChanged()
    before.current = status
  }, [status])
  if (!p) {
    return error ? (
      <ErrorState title="Can’t show this team template" onRetry={error.status === 404 ? undefined : reload}>
        {error.status === 404 ? 'It was removed, or it isn’t yours to see.' : error.detail || 'Check your connection and try again.'}
      </ErrorState>
    ) : (
      <Skeleton label="Loading the team template" lines={6} />
    )
  }
  const word = publishWord[p.status]
  const [apt, python] = (['apt', 'python'] as const).map((from) => p.packages?.filter((c) => c.from === from) ?? [])
  return (
    <section className="new-igloo__group" aria-labelledby="publish" data-tour="team-template-publish">
      <div className="page__section-header">
        <h2 id="publish">
          {p.name}
          {p.version ? ` ${p.version}` : p.next_version ? ', next version' : ''}
        </h2>
        <span aria-live="polite">
          <StatusBadge tone={word.tone}>{word.word}</StatusBadge>
        </span>
      </div>
      {(p.detail || p.status === 'waiting') && <p className={p.status === 'failed' ? 'notice notice--error' : 'notice'}>{[waitingFor(p), p.detail].filter(Boolean).join(' ')}</p>}
      <Ticket ticket={p.ticket} />
      <dl className="facts">
        <dt>Made by</dt>
        <dd>
          {p.author}, from the igloo {p.igloo}, on {when(new Date(p.created_at))}
        </dd>
        <dt>Based on</dt>
        <dd>{p.based_on}</dd>
        {p.description && (
          <>
            <dt>Description</dt>
            <dd>{p.description}</dd>
          </>
        )}
        {p.note && (
          <>
            <dt>{p.next_version ? 'What is new' : 'What is in it'}</dt>
            <dd className="templates__note">{p.note}</dd>
          </>
        )}
        <dt>Belongs to</dt>
        <dd>{p.group ?? 'A group that was deleted'}</dd>
        <dt>Work folder</dt>
        <dd>{p.keep_work ? 'Kept, with the history of its clones' : 'Removed'}</dd>
        <dt>Shared with</dt>
        <dd>
          <ul className="rows" aria-label="Groups and their answers">
            {p.groups.map((g) => (
              <li key={g.name}>
                <div className="rows__title">
                  <span>{g.name}</span>
                  <StatusBadge tone={g.decision === 'approved' ? 'success' : g.decision === 'denied' ? 'danger' : 'neutral'}>
                    {g.decision === 'approved' ? 'Approved' : g.decision === 'denied' ? 'Denied' : 'No answer yet'}
                  </StatusBadge>
                </div>
                {(g.decided_by || g.reason) && (
                  <p className="settings__help">
                    {g.decided_by}
                    {g.decided_at && `, ${when(new Date(g.decided_at))}`}
                    {g.reason && `: “${g.reason}”`}
                  </p>
                )}
              </li>
            ))}
          </ul>
        </dd>
      </dl>
      {p.cleaned && (
        <section className="new-igloo__group" aria-labelledby="publish-cleaned" data-tour="team-template-cleaned">
          <h3 id="publish-cleaned">Removed from the copy</h3>
          {p.cleaned.length === 0 ? (
            <p className="page__hint">There was nothing personal to remove.</p>
          ) : (
            <ul className="templates__cves">
              {p.cleaned.map((c) => (
                <li key={c.kind}>{cleanedText(c)}</li>
              ))}
            </ul>
          )}
          <p className="page__hint">Iglu doesn’t look for passwords and keys in other files. {p.may_decide && `Ask ${p.author} if you are not sure what is in them.`}</p>
        </section>
      )}
      {(p.packages || p.scan_problem || p.vulnerabilities) && (
        <section className="new-igloo__group" aria-labelledby="publish-packages" data-tour="team-template-packages">
          <h3 id="publish-packages">Packages and scan</h3>
          {p.scan_problem ? <p className="notice notice--error">{p.scan_problem}</p> : p.vulnerabilities && <VersionFindings version={p} name={p.name} />}
          {p.packages?.length === 0 && <p className="page__hint">The same packages as {p.based_on}.</p>}
          {!p.packages && !p.scan_problem && <p className="page__hint">The packages could not be compared with those of {p.based_on}.</p>}
          {[
            ['System packages', apt] as const,
            ['Python packages', python] as const,
          ].map(
            ([title, changes]) =>
              changes.length > 0 && (
                <details key={title} className="templates__details" open={changes.length <= 8}>
                  <summary>
                    {title}: {changes.length === 1 ? '1 change' : `${changes.length} changes`}
                  </summary>
                  <ul className="templates__cves" aria-label={`${title} that changed`}>
                    {changes.map((c) => (
                      <li key={c.name}>{packageText(c)}</li>
                    ))}
                  </ul>
                </details>
              ),
          )}
        </section>
      )}
      {p.may_decide && !p.ticket?.decides && <Decide publish={p} onDone={() => (reload(), onChanged())} />}
      <div className="page__actions">
        {p.may_withdraw && <Withdraw publish={p} onDone={reload} />}
        <Button onClick={onClose}>Close</Button>
      </div>
    </section>
  )
}

/** The answer of a group's owner: a denial needs a reason, which the author reads. */
function Decide({ publish, onDone }: { publish: TemplatePublish; onDone: () => void }) {
  const [reason, setReason] = useState('')
  const [sending, setSending] = useState<'approve' | 'deny'>()
  const [problem, setProblem] = useState<{ reason?: string; other?: string }>({})
  const decide = (approve: boolean) => {
    if (!approve && !reason.trim()) return setProblem({ reason: `Say why, so that ${publish.author} knows what to change.` })
    setSending(approve ? 'approve' : 'deny')
    setProblem({})
    sendJSON('POST', `/api/template-publishes/${publish.id}/decision`, { approve, reason: reason.trim() }).then(onDone, (e: unknown) => {
      setSending(undefined)
      setProblem({ other: said(e, 'send your answer') })
    })
  }
  return (
    <section className="new-igloo__group" aria-labelledby="publish-decide" data-tour="team-template-decide">
      <h3 id="publish-decide">Your answer</h3>
      <TextArea
        label="Reason"
        help={`Needed to deny it. ${publish.author} reads it.`}
        error={problem.reason}
        rows={2}
        value={reason}
        maxLength={500}
        onChange={(e) => setReason(e.target.value)}
      />
      <Problem text={problem.other} />
      <div className="page__actions">
        <Button variant="primary" loading={sending === 'approve'} disabled={sending !== undefined} onClick={() => decide(true)} data-tour="team-template-approve">
          Approve
        </Button>
        <Button loading={sending === 'deny'} disabled={sending !== undefined} onClick={() => decide(false)} data-tour="team-template-deny">
          Deny
        </Button>
      </div>
    </section>
  )
}

function Withdraw({ publish, onDone }: { publish: TemplatePublish; onDone: () => void }) {
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const withdraw = () => {
    setSending(true)
    setProblem('')
    sendJSON('POST', `/api/template-publishes/${publish.id}/withdraw`).then(onDone, (e: unknown) => {
      setSending(false)
      setProblem(said(e, 'withdraw it'))
    })
  }
  return (
    <>
      <Problem text={problem} />
      <Button loading={sending} onClick={withdraw} data-tour="team-template-withdraw">
        Withdraw
      </Button>
    </>
  )
}

const Problem = ({ text }: { text?: string }) =>
  text ? (
    <p className="notice notice--error" role="alert">
      {text}
    </p>
  ) : null
