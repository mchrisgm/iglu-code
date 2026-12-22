import { useState, type FormEvent } from 'react'
import { Link, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type GroupDetail } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, LineChart, Skeleton, StatusBadge, TextField } from '../components'
import { ObjectTabs } from './History'
import {
  fill,
  idleText,
  limits,
  limitsSummary,
  nearlyFull,
  parseLimit,
  useText,
  type GroupQuota,
  type LimitKey,
  type QuotaLimits,
  type QuotaUsagePoint,
  type TeamIgloo,
  type TeamIgloos,
} from './quotaView'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { timeZone } from '../time'

type Loaded = [GroupDetail, GroupQuota, { points: QuotaUsagePoint[] }, TeamIgloos]

/** Admin → Groups → a group → Quotas: pooled limits with use now and over 30 days, and the team's running igloos (spec §5.8). */
export function GroupQuotasPage() {
  const { id = '' } = useParams()
  return <GroupQuotasView key={id} id={id} />
}

function GroupQuotasView({ id }: { id: string }) {
  const [editing, setEditing] = useState(false)
  const [notice, setNotice] = useState('')
  const loaded = useLoad<Loaded>(() =>
    Promise.all([
      getJSON<GroupDetail>(`/api/admin/groups/${id}`),
      getJSON<GroupQuota>(`/api/admin/groups/${id}/quotas`),
      getJSON<{ points: QuotaUsagePoint[] }>(`/api/admin/groups/${id}/quotas/history`),
      getJSON<TeamIgloos>(`/api/admin/groups/${id}/igloos`),
    ]),
  )
  const back = (
    <Link to={`/admin/groups/${id}`} className="page__back">
      Back to the group
    </Link>
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the group’s quotas" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="There is no such group">It may have been deleted. Go back to all groups to find it.</ErrorState>
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to this group’s quotas">{loaded.error.detail || 'Reading them needs groups.read for the group, or owning it or a group above it.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the group’s quotas" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const [group, quota, { points }, team] = loaded.data
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{group.name}</h1>
        {quota.can_manage && (
          <Button onClick={() => setEditing(true)} data-tour="quotas-edit">
            Change quotas
          </Button>
        )}
      </div>
      <ObjectTabs kind="group" id={group.id} current="quotas" />
      <p className="page__hint">
        <Link to={`/admin/groups/${group.id}/quotas/changes`} data-tour="quota-changes">
          Changes to these quotas
        </Link>
      </p>
      <p className="page__hint">
        Pooled limits the team shares: igloos billed to {group.name} or a group below it count here, and against every group above. An igloo that does not fit waits
        for room.
      </p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <QuotaBars quota={quota} />
      <QuotaHistory quota={quota} points={points} />
      <TeamIgloosList groupId={group.id} team={team} onChanged={(said) => (setNotice(said), loaded.retry())} />
      {editing && (
        <EditQuotas
          quota={quota}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false)
            setNotice('Quotas saved.')
            loaded.retry()
          }}
        />
      )}
    </main>
  )
}

function QuotaBars({ quota }: { quota: GroupQuota }) {
  return (
    <section aria-labelledby="quota-now">
      <h2 id="quota-now">In use now</h2>
      {quota.version === 0 && <p className="page__hint">No pooled limits yet: the team’s use is shown, and nothing waits for room.</p>}
      <ul className="quota-bars" data-tour="quota-bars">
        {limits.map((l) => {
          const limit = quota[l.key]
          const used = l.used?.(quota.usage)
          const capped = limit !== null && limit !== undefined && used !== undefined
          const high = capped && nearlyFull(used, limit)
          return (
            <li key={l.key}>
              <span className="quota-bars__label">{l.label}</span>
              <span className="quota-bars__value">
                {useText(used, limit, l.unit)}
                {high && (
                  <>
                    {' '}
                    <StatusBadge tone="danger">Nearly full</StatusBadge>
                  </>
                )}
              </span>
              {capped && (
                <span
                  className="quota-bars__bar"
                  role="meter"
                  aria-label={l.label}
                  aria-valuemin={0}
                  aria-valuemax={limit}
                  aria-valuenow={used}
                  aria-valuetext={useText(used, limit, l.unit)}
                >
                  <span className={high ? 'quota-bars__fill quota-bars__fill--high' : 'quota-bars__fill'} style={{ width: `${fill(used, limit) * 100}%` }} />
                </span>
              )}
            </li>
          )
        })}
      </ul>
    </section>
  )
}

const day = (t: Date) => t.toLocaleString('en-GB', { timeZone: timeZone(), day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })

function QuotaHistory({ quota, points }: { quota: GroupQuota; points: QuotaUsagePoint[] }) {
  const charted = limits.filter((l) => l.used && quota[l.key] !== null && quota[l.key] !== undefined)
  return (
    <section aria-labelledby="quota-history" data-tour="quota-history">
      <h2 id="quota-history">Last 30 days</h2>
      {charted.length === 0 ? (
        <EmptyState title="No limits to chart">Set a limit and its use over the last 30 days appears here.</EmptyState>
      ) : points.length === 0 ? (
        <EmptyState title="No use recorded yet">Iglu records the team’s use every five minutes; the first hour appears soon.</EmptyState>
      ) : (
        <div className="quota-charts">
          {charted.map((l) => (
            <LineChart
              key={l.key}
              title={l.label}
              times={points.map((p) => p.at)}
              series={[{ name: 'Highest in the hour', values: points.map((p) => l.used!(p.usage)) }]}
              max={quota[l.key] ?? 0}
              format={(n) => useText(n, quota[l.key], l.unit)}
              formatTime={day}
            />
          ))}
        </div>
      )}
    </section>
  )
}

function TeamIgloosList({ groupId, team, onChanged }: { groupId: string; team: TeamIgloos; onChanged: (said: string) => void }) {
  const [busy, setBusy] = useState('')
  const [asking, setAsking] = useState<TeamIgloo>()
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const base = `/api/admin/groups/${groupId}/igloos`
  const saveStop = (t: TeamIgloo) => {
    setBusy(t.id)
    setError(undefined)
    sendJSON('POST', `${base}/${t.id}/save-stop`).then(
      () => (setBusy(''), onChanged(`${t.name} is saving and stopping. ${t.owner.name} has been told.`)),
      (e: unknown) => {
        setBusy('')
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') setAskSignIn(true)
        else setError(failure)
      },
    )
  }
  return (
    <section aria-labelledby="team-igloos" data-tour="team-igloos">
      <h2 id="team-igloos">Running igloos</h2>
      <p className="page__hint">
        Longest idle first.{' '}
        {team.can_stop_idle
          ? `Save & stop is offered for igloos idle over ${idleText(team.stop_after_minutes).replace('Idle ', '')}.`
          : 'An admin can let group owners save and stop idle igloos in Settings → Igloos & resources.'}
      </p>
      {error && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'That did not work. Check your connection and try again.'}
        </p>
      )}
      {team.igloos.length === 0 ? (
        <EmptyState title="No igloos running">Igloos billed to this group or a group below it appear here while they run.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Running igloos">
          {team.igloos.map((t) => (
            <li key={t.id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <span>{t.name}</span>
                  <StatusBadge tone={t.idle_minutes >= 5 ? 'neutral' : 'running'}>{idleText(t.idle_minutes)}</StatusBadge>
                </div>
                <div className="rows__meta">
                  <span>{t.owner.name}</span>
                  <span>
                    {t.cores} {t.cores === 1 ? 'core' : 'cores'} · {Number((t.memory_mb / 1024).toFixed(1))} GB memory
                  </span>
                </div>
              </div>
              {team.can_manage && (
                <div className="page__actions">
                  <Button variant="ghost" onClick={() => setAsking(t)} data-tour="team-ask">
                    Ask to finish
                  </Button>
                  {t.can_save_stop && (
                    <Button variant="ghost" loading={busy === t.id} onClick={() => saveStop(t)} data-tour="team-save-stop">
                      Save & stop
                    </Button>
                  )}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {asking && (
        <AskToFinish
          igloo={asking}
          path={`${base}/${asking.id}/ask-to-finish`}
          onClose={() => setAsking(undefined)}
          onSent={(delivered) => {
            setAsking(undefined)
            onChanged(delivered ? `Asked ${asking.owner.name} to finish in ${asking.name}.` : `${asking.owner.name} has muted these messages, so it was not delivered.`)
          }}
          onStepUp={() => (setAsking(undefined), setAskSignIn(true))}
        />
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </section>
  )
}

function AskToFinish({ igloo, path, onClose, onSent, onStepUp }: { igloo: TeamIgloo; path: string; onClose: () => void; onSent: (delivered: boolean) => void; onStepUp: () => void }) {
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const send = (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    sendJSON<{ delivered: boolean }>('POST', path, { note: note.trim() }).then(
      (r) => onSent(r.delivered),
      (e: unknown) => {
        setBusy(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') onStepUp()
        else setError(failure.detail || 'The message was not sent. Check your connection and try again.')
      },
    )
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Ask ${igloo.owner.name} to finish`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="ask-to-finish" loading={busy} data-tour="team-ask-send">
            Send
          </Button>
        </>
      }
    >
      <form id="ask-to-finish" onSubmit={send}>
        <p>
          They get an in-app message asking them to save their work in {igloo.name} and stop it, so the team has room. {idleText(igloo.idle_minutes)}.
        </p>
        <TextField label="Note (optional)" value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} placeholder="Month-end runs start at 6 pm." />
        {error && (
          <p className="notice notice--error" role="alert">
            {error}
          </p>
        )}
      </form>
    </Dialog>
  )
}

function EditQuotas({ quota, onClose, onSaved }: { quota: GroupQuota; onClose: () => void; onSaved: () => void }) {
  const [typed, setTyped] = useState<Record<LimitKey, string>>(
    () => Object.fromEntries(limits.map((l) => [l.key, quota[l.key] === null || quota[l.key] === undefined ? '' : String(quota[l.key])])) as Record<LimitKey, string>,
  )
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [askSignIn, setAskSignIn] = useState(false)
  const parsed = limits.map((l) => [l.key, parseLimit(typed[l.key])] as const)
  const wrong = parsed.filter(([, v]) => v === undefined).map(([k]) => k)
  const save = (e: FormEvent) => {
    e.preventDefault()
    if (wrong.length > 0) return
    const body: QuotaLimits & { version: number } = { version: quota.version }
    for (const [k, v] of parsed) body[k] = v
    setBusy(true)
    setError('')
    sendJSON('PUT', `/api/admin/groups/${quota.group.id}/quotas`, body).then(onSaved, (e: unknown) => {
      setBusy(false)
      const failure = e instanceof ApiError ? e : new ApiError(0)
      if (failure.code === 'step_up_required') setAskSignIn(true)
      else if (failure.code === 'stale') setError('Someone changed these quotas since you opened them. Close this and open it again to see theirs.')
      else setError(failure.detail || 'The quotas were not saved. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Quotas for ${quota.group.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="edit-quotas" loading={busy} disabled={wrong.length > 0} data-tour="quotas-save">
            Save
          </Button>
        </>
      }
    >
      <form id="edit-quotas" onSubmit={save} className="quota-form">
        <p className="page__hint">Leave a field empty for no pooled limit. Changes go through change approval.</p>
        {limits.map((l) => (
          <TextField
            key={l.key}
            label={`${l.label} (${l.unit})`}
            inputMode="numeric"
            value={typed[l.key]}
            onChange={(e) => setTyped({ ...typed, [l.key]: e.target.value })}
            error={wrong.includes(l.key) ? 'A whole number from 0 to 1,000,000, or empty' : undefined}
            help={l.used ? undefined : 'Kept now; counted once that feature lands.'}
          />
        ))}
        {error && (
          <p className="notice notice--error" role="alert">
            {error}
          </p>
        )}
      </form>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </Dialog>
  )
}

/** Settings → Igloos & resources → Team quotas: every group with pooled limits and what it uses now (spec §5.8). */
export function TeamQuotas() {
  const loaded = useLoad(() => getJSON<{ quotas: GroupQuota[] }>('/api/admin/quotas'))
  return (
    <section aria-labelledby="team-quotas" className="team-quotas" data-tour="team-quotas">
      <h3 id="team-quotas">Team quotas</h3>
      <p className="page__hint">
        Pooled limits are set on a group’s Quotas tab. <Link to="/admin/groups">Go to groups</Link>
      </p>
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading team quotas" lines={3} />
      ) : loaded.status === 'error' ? (
        <ErrorState title="Unable to load team quotas" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : loaded.data.quotas.length === 0 ? (
        <EmptyState title="No team quotas yet">Open a group and choose Quotas to give its team a pooled limit.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Team quotas">
          {loaded.data.quotas.map((q) => (
            <li key={q.group.id}>
              <Link to={`/admin/groups/${q.group.id}/quotas`} className="rows__title">
                {q.group.name}
              </Link>
              <p className="rows__meta">
                <span>{limitsSummary(q)}</span>
                {q.usage && <span>{useText(q.usage.running_cores, q.running_cores, 'cores')} running</span>}
              </p>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
