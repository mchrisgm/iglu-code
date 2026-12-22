import { useState, type FormEvent } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Group, type Me, type SettingDefinition, type SettingGroupValue } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Select, Skeleton } from '../components'
import { groupValueWords, newPolicyName } from './policyView'
import { SettingControl } from './SettingControl'
import { parse, toInput, type Input } from './settingsEdit'
import { showValue } from './settingsView'
import { StepUp } from './StepUp'
import { useGroups } from './useGroups'
import { useLoad } from './useLoad'

/**
 * A setting's Per-group values (spec §5.7): the groups that set it through
 * their own policies, folded away until asked for. `keep` is the page's
 * unsaved work, kept across a sign-in.
 */
export function GroupValues({ def, keep }: { def: SettingDefinition; keep?: unknown }) {
  const [open, setOpen] = useState(false)
  return (
    <details className="settings__groups" onToggle={(e) => setOpen(e.currentTarget.open)} data-tour="settings-group-values">
      <summary>Per-group values</summary>
      {open && <GroupValueList def={def} keep={keep} />}
    </details>
  )
}

function GroupValueList({ def, keep }: { def: SettingDefinition; keep?: unknown }) {
  const me = useOutletContext<Me>()
  const { groups } = useGroups(me)
  const [adding, setAdding] = useState(false)
  const [notice, setNotice] = useState('')
  const loaded = useLoad(() => getJSON<{ values: SettingGroupValue[] }>(`/api/admin/settings/${encodeURIComponent(def.key)}/usage`))
  if (loaded.status === 'loading') return <Skeleton label={`Loading the per-group values of ${def.label}`} lines={2} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to load the per-group values" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  const rows = loaded.data.values
  const canAdd = me.permissions.includes('policies.propose')
  return (
    <>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {rows.length === 0 ? (
        <p className="settings__help">No group has its own value. Everyone gets the value above.</p>
      ) : (
        <ul className="rows" aria-label={`Per-group values of ${def.label}`}>
          {rows.map((r) => (
            <li key={`${r.group_id}/${r.policy_id}`}>
              <div className="rows__title">
                <Link to={`/admin/groups/${r.group_id}`}>{r.group}</Link>
                <strong>{showValue({ ...def, sensitive: false }, r.value)}</strong>
              </div>
              <div className="rows__meta">
                <span>
                  <Link to={`/admin/policies/${r.policy_id}`}>{groupValueWords(r)}</Link>
                </span>
              </div>
            </li>
          ))}
        </ul>
      )}
      {canAdd && (
        <Button aria-label={`Add a value of ${def.label} for a group`} onClick={() => setAdding(true)} data-tour="settings-add-group-value">
          Add a value for a group
        </Button>
      )}
      {adding && (
        <AddGroupValue
          def={def}
          groups={groups ?? []}
          held={rows}
          keep={keep}
          onClose={() => setAdding(false)}
          onSaved={(group) => {
            setAdding(false)
            setNotice(`${group} has its own value now. It is in force.`)
            loaded.retry()
          }}
        />
      )}
    </>
  )
}

type AddProps = { def: SettingDefinition; groups: Group[]; held: SettingGroupValue[]; keep?: unknown; onClose: () => void; onSaved: (group: string) => void }

/** Add a value for a group: change a policy of the group that sets it already, or make a small one and attach it. */
function AddGroupValue({ def, groups, held, keep, onClose, onSaved }: AddProps) {
  const [group, setGroup] = useState(groups[0]?.id ?? '')
  const [where, setWhere] = useState(() => held.find((r) => r.group_id === group)?.policy_id ?? '')
  const [input, setInput] = useState<Input>(() => toInput(def, held.find((r) => r.policy_id === where && r.group_id === group)?.value ?? def.default))
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const own = held.filter((r) => r.group_id === group)
  const name = groups.find((g) => g.id === group)?.name ?? ''
  const pick = (nextGroup: string, nextWhere: string) => {
    const row = held.find((r) => r.group_id === nextGroup && r.policy_id === nextWhere)
    setGroup(nextGroup)
    setWhere(nextWhere)
    setInput(toInput(def, row?.value ?? def.default))
    setProblem('')
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const parsed = parse(def, input)
    if ('problem' in parsed) return setProblem(parsed.problem)
    const row = own.find((r) => r.policy_id === where)
    setBusy(true)
    setError(undefined)
    sendJSON('POST', `/api/admin/settings/${encodeURIComponent(def.key)}/group-values`, {
      group,
      value: parsed.value,
      ...(row && { policy: row.policy_id, version: row.version }),
    }).then(
      () => onSaved(name),
      (e: unknown) => {
        setBusy(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') setAskSignIn(true)
        else setError(failure)
      },
    )
  }
  return (
    <>
      <Dialog
        open
        onClose={onClose}
        title={`${def.label}: a value for a group`}
        footer={
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="primary" type="submit" form="add-group-value" loading={busy} disabled={!group}>
              Save value
            </Button>
          </>
        }
      >
        {groups.length === 0 ? (
          <EmptyState title="No groups to pick">Make a group first, or ask for the groups.read permission.</EmptyState>
        ) : (
          <form id="add-group-value" className="page__form" onSubmit={submit} noValidate>
            {error && (
              <p className="notice notice--error" role="alert">
                {error.detail || 'Unable to save the value. Check your connection and try again.'}
              </p>
            )}
            <Select label="Group" value={group} onChange={(e) => pick(e.target.value, held.find((r) => r.group_id === e.target.value)?.policy_id ?? '')}>
              {groups.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </Select>
            <Select
              label="Kept in"
              value={where}
              onChange={(e) => pick(group, e.target.value)}
              help="The value goes in a policy on the group. It reaches the group’s members and the members of every group below it."
            >
              {own.map((r) => (
                <option key={r.policy_id} value={r.policy_id}>
                  {r.policy} (sets it now)
                </option>
              ))}
              <option value="">A new policy: {newPolicyName(name, def.label)}</option>
            </Select>
            <SettingControl
              def={{ ...def, sensitive: false }}
              input={input}
              problem={problem}
              onInput={(next) => {
                setInput(next)
                setProblem('')
              }}
            />
          </form>
        )}
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={keep} />
    </>
  )
}
