import { useState, type ReactNode } from 'react'
import { ApiError, sendJSON, type Group, type GroupDetail, type GroupLink, type NamedRef } from '../api/client'
import { Button, Dialog, Select, TextField } from '../components'
import { FindPerson } from './GiveRole'
import { linkName, reasonOK } from './groupView'
import { OidcGroupField } from './OidcGroup'
import { StepUp } from './StepUp'
import { useMicrosoft } from './useMicrosoft'

/** Sending one change to a group: busy, why it was refused, and whether a barrier or a sign-in stands in the way. */
function useSend() {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [blocked, setBlocked] = useState(false)
  const [askSignIn, setAskSignIn] = useState(false)
  const send = <T,>(change: Promise<T>, done: (answer: T) => void) => {
    setBusy(true)
    setFailed(undefined)
    change.then(done, (error: unknown) => {
      setBusy(false)
      const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
      if (code === 'step_up_required') return setAskSignIn(true)
      if (code === 'barrier_conflict') setBlocked(true)
      setFailed(detail || 'Unable to reach Iglu. Check your connection and try again.')
    })
  }
  return { busy, failed, blocked, askSignIn, send }
}

function Refused({ children }: { children?: string }) {
  if (!children) return null
  return (
    <p className="notice notice--error" role="alert">
      {children}
    </p>
  )
}

/** The reason someone who manages barriers gives to let a change past one (spec §5.9). */
function BarrierReason({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <TextField
      label="Reason for overriding the barrier"
      help="10 to 500 characters. It is audited, and these people can then share with neither side."
      value={value}
      maxLength={500}
      onChange={(e) => onChange(e.target.value)}
      data-tour="group-barrier-reason"
    />
  )
}

/** Names already chosen, each with a way to take it out. */
function Chosen({ label, refs, keep, onRemove, children }: { label: string; refs: NamedRef[]; keep?: boolean; onRemove: (id: string) => void; children: ReactNode }) {
  return (
    <div className="field">
      <span className="field__label">{label}</span>
      {refs.length > 0 && (
        <ul className="rows" aria-label={label}>
          {refs.map((r) => (
            <li key={r.id} className="rows__split">
              <span>{r.name}</span>
              <Button variant="ghost" disabled={keep && refs.length === 1} onClick={() => onRemove(r.id)} aria-label={`Take out ${r.name}`}>
                Take out
              </Button>
            </li>
          ))}
        </ul>
      )}
      {children}
    </div>
  )
}

/** Making a group, or changing its name, cost centre, owners and the groups it sits under (spec §5.1). */
export function EditGroup({
  group,
  groups,
  me,
  canOverride,
  onClose,
  onSaved,
}: {
  group?: GroupDetail
  groups: Group[]
  /** The first owner of a new group. */
  me: NamedRef
  canOverride: boolean
  onClose: () => void
  onSaved: (group: Group) => void
}) {
  const [name, setName] = useState(group?.name ?? '')
  const [description, setDescription] = useState(group?.description ?? '')
  const [costCentre, setCostCentre] = useState(group?.cost_centre ?? '')
  const [owners, setOwners] = useState<NamedRef[]>(group?.owners ?? [me])
  const [parents, setParents] = useState<NamedRef[]>(group?.parents ?? [])
  const [reason, setReason] = useState('')
  const { busy, failed, blocked, askSignIn, send } = useSend()
  if (askSignIn) return <StepUp open onClose={onClose} />
  const overriding = blocked && canOverride
  const free = groups.filter((g) => !g.builtin && g.id !== group?.id && !parents.some((p) => p.id === g.id))
  const save = () => {
    const body = {
      name: name.trim(),
      description: description.trim(),
      cost_centre: costCentre.trim(),
      owners: owners.map((o) => o.id),
      parents: parents.map((p) => p.id),
      barrier_override_reason: overriding ? reason.trim() : undefined,
    }
    if (group) send(sendJSON<Group>('PATCH', `/api/admin/groups/${group.id}`, { version: group.version, ...body }), onSaved)
    else send(sendJSON<Group>('POST', '/api/admin/groups', body), onSaved)
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={group ? `Edit ${group.name}` : 'New group'}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={busy} disabled={name.trim() === '' || (overriding && !reasonOK(reason))} onClick={save} data-tour="group-save">
            {overriding ? 'Override and save' : group ? 'Save' : 'Create group'}
          </Button>
        </>
      }
    >
      <TextField label="Name" value={name} maxLength={80} required autoComplete="off" onChange={(e) => setName(e.target.value)} data-tour="group-name" />
      <TextField label="Description" value={description} maxLength={500} onChange={(e) => setDescription(e.target.value)} />
      <TextField label="Cost centre" value={costCentre} maxLength={64} help="Optional. Roles limited to a cost centre reach the groups in it." onChange={(e) => setCostCentre(e.target.value)} />
      <Chosen label="Owners" refs={owners} keep onRemove={(id) => setOwners(owners.filter((o) => o.id !== id))}>
        <FindPerson
          label="Add an owner"
          help="Owners add and remove members, and decide what the group's members ask for. Search by name or sign-in name."
          tour="group-owner-search"
          onChoose={(p) => setOwners(owners.some((o) => o.id === p.id) ? owners : [...owners, { id: p.id, name: p.name }])}
        />
      </Chosen>
      <Chosen label="Sits under" refs={parents} onRemove={(id) => setParents(parents.filter((p) => p.id !== id))}>
        <Select
          label="Add a group above"
          value=""
          help="Members of this group also get what the groups above it give, and are held to their limits."
          onChange={(e) => {
            const g = free.find((x) => x.id === e.target.value)
            if (g) setParents([...parents, { id: g.id, name: g.name }])
          }}
          data-tour="group-parent"
        >
          <option value="">{free.length === 0 ? 'No other group' : 'Choose a group'}</option>
          {free.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </Select>
      </Chosen>
      <Refused>{failed}</Refused>
      {overriding && <BarrierReason value={reason} onChange={setReason} />}
    </Dialog>
  )
}

/** What names a provider's group, where to find it, and how long it may be. */
const linkFields = {
  microsoft: { label: 'Object ID', help: "On the group's page in the Entra admin center.", max: 64 },
  github: { label: 'Team ID', help: "The team's number, which GitHub's API gives as its id. Not its name.", max: 64 },
  oidc: {
    label: 'Group',
    help: 'Exactly as the provider sends it in tokens; capital letters count. Use the ID if the provider can send it: a new group could take the name of one that was deleted.',
    max: 256,
  },
} as const

/** Linking a group to a provider's group, whose members then count here (spec §5.1). */
export function LinkGroup({ group, canOverride, onClose, onLinked }: { group: GroupDetail; canOverride: boolean; onClose: () => void; onLinked: (link: GroupLink) => void }) {
  const microsoft = useMicrosoft()
  const [provider, setProvider] = useState<keyof typeof linkFields>(microsoft ? 'microsoft' : 'oidc')
  const [ref, setRef] = useState('')
  const [name, setName] = useState('')
  const [chosen, setChosen] = useState(false) // from the SCIM directory, which knows its name
  const [reason, setReason] = useState('')
  const { busy, failed, blocked, askSignIn, send } = useSend()
  if (askSignIn) return <StepUp open onClose={onClose} />
  const overriding = blocked && canOverride
  const field = linkFields[provider]
  const link = { provider, ref: ref.trim(), name: name.trim() }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Link ${group.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            loading={busy}
            disabled={link.ref === '' || (overriding && !reasonOK(reason))}
            onClick={() => send(sendJSON<void>('POST', `/api/admin/groups/${group.id}/external-links`, { ...link, barrier_override_reason: overriding ? reason.trim() : undefined }), () => onLinked(link))}
            data-tour="group-link-save"
          >
            {overriding ? 'Override and link' : 'Link'}
          </Button>
        </>
      }
    >
      <p>Whoever is in the linked group is a member here for as long as they are in it. Iglu looks again at each sign-in and every 15 minutes.</p>
      <Select label="Link to" value={provider} onChange={(e) => {
          setProvider(e.target.value as keyof typeof linkFields)
          setRef('')
          setName('')
          setChosen(false)
        }}>
        {microsoft && <option value="microsoft">An Entra group</option>}
        <option value="github">A GitHub team</option>
        <option value="oidc">An OpenID Connect group</option>
      </Select>
      {provider === 'oidc' ? (
        <OidcGroupField
          help={field.help}
          value={{ ref, name: chosen ? name : undefined }}
          onChange={(g) => {
            setRef(g.ref)
            setName(g.name ?? (chosen ? '' : name))
            setChosen(!!g.name)
          }}
        />
      ) : (
        <TextField
          label={field.label}
          value={ref}
          maxLength={field.max}
          required
          autoComplete="off"
          spellCheck={false}
          help={field.help}
          onChange={(e) => setRef(e.target.value)}
        />
      )}
      {!chosen && <TextField label="Name to show" value={name} maxLength={200} help="Optional. Iglu shows it in place of the ID." onChange={(e) => setName(e.target.value)} />}
      <Refused>{failed}</Refused>
      {overriding && <BarrierReason value={reason} onChange={setReason} />}
    </Dialog>
  )
}

/** Ending a link, or deleting the group: confirmed, because people lose what it gave them at once. */
export function EndGroupThing({ group, link, onClose, onEnded }: { group: GroupDetail; link?: GroupLink; onClose: () => void; onEnded: () => void }) {
  const { busy, failed, askSignIn, send } = useSend()
  if (askSignIn) return <StepUp open onClose={onClose} />
  const path = `/api/admin/groups/${group.id}`
  return (
    <Dialog
      open
      onClose={onClose}
      title={link ? `Unlink ${linkName(link)}?` : `Delete ${group.name}?`}
      footer={
        <>
          <Button onClick={onClose}>{link ? 'Keep the link' : 'Keep the group'}</Button>
          <Button variant="danger" loading={busy} onClick={() => send(sendJSON<void>('DELETE', link ? `${path}/external-links/${link.provider}/${encodeURIComponent(link.ref)}` : path), onEnded)}>
            {link ? 'Unlink' : 'Delete group'}
          </Button>
        </>
      }
    >
      <p>{link ? `People who are in ${group.name} only through it stop being members at once.` : 'Its members lose what the group gives them at once. Its owners and links go with it.'}</p>
      <Refused>{failed}</Refused>
    </Dialog>
  )
}
