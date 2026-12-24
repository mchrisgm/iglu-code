import { EditGroup, EndGroupThing, LinkGroup } from './GroupEdit'
import { GroupOnboarding } from './GroupOnboarding'
import { Fragment, useState } from 'react'
import { Link, useNavigate, useOutletContext, useParams } from 'react-router'
import { getJSON, type Group, type GroupDetail, type GroupLink, type GroupMember, type Me, type NamedRef, type PendingMember } from '../api/client'
import { Button, ButtonLink, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { AddPeople, InviteByEmail, RemoveMember, RemovePending } from './GroupMembers'
import { GroupPolicies } from './GroupPolicies'
import { addedText, groupMatches, linkName, memberCount, memberSources } from './groupView'
import './shell.css'
import { useGroups } from './useGroups'
import { useLoad } from './useLoad'
import { dayText } from './pendingView'
import { ObjectTabs } from './History'
import { Nudge } from './Nudge'

const back = (
  <Link to="/admin/groups" className="page__back">
    All groups
  </Link>
)

/** Group links, separated by commas, or the words for none. */
function GroupLinks({ refs, none }: { refs: NamedRef[]; none: string }) {
  if (refs.length === 0) return <>{none}</>
  return (
    <>
      {refs.map((g, i) => (
        <Fragment key={g.id}>
          {i > 0 && ', '}
          <Link to={`/admin/groups/${g.id}`}>{g.name}</Link>
        </Fragment>
      ))}
    </>
  )
}

/** Admin → Groups: Iglu's own groups, nested, with their owners (spec §5.1). */
export function Groups() {
  const loaded = useLoad(() => getJSON<{ groups: Group[] }>('/api/admin/groups'))
  const [q, setQ] = useState('')
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const [making, setMaking] = useState(false)
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Groups</h1>
        {me.permissions.includes('groups.manage') && (
          <Button variant="primary" onClick={() => setMaking(true)} data-tour="groups-new">
            New group
          </Button>
        )}
      </div>
      <p className="page__hint">Iglu’s own groups. A group’s members include those of the groups nested under it.</p>
      <Nudge feature="groups" tutorial="group-and-policies" />
      {loaded.status === 'loading' && <Skeleton label="Loading groups" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to groups">{loaded.error.detail || 'Reading them needs the groups.read permission, or owning a group.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load groups" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' && (
        <GroupList groups={loaded.data.groups} q={q} setQ={setQ} />
      )}
      {making && (
        <EditGroup
          groups={loaded.status === 'ready' ? loaded.data.groups : []}
          me={{ id: me.id, name: me.display_name }}
          canOverride={me.permissions.includes('barriers.manage')}
          onClose={() => setMaking(false)}
          onSaved={(g) => navigate(`/admin/groups/${g.id}`)}
        />
      )}
    </main>
  )
}

function GroupList({ groups, q, setQ }: { groups: Group[]; q: string; setQ: (q: string) => void }) {
  if (groups.length === 0) return <EmptyState title="No groups you can see">Groups you own, or that your role covers, appear here.</EmptyState>
  const shown = groups.filter((g) => groupMatches(g, q))
  return (
    <>
      <div className="filters" role="search">
        <TextField
          label="Search groups"
          type="search"
          placeholder="Name or cost centre"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          autoComplete="off"
          spellCheck={false}
          maxLength={80}
          data-tour="groups-search"
        />
      </div>
      {shown.length === 0 ? (
        <EmptyState title={`No groups match “${q.trim()}”`}>Check the spelling, or search for part of the name or cost centre.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Groups" data-tour="groups-list">
          {shown.map((g) => (
            <li key={g.id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <Link to={`/admin/groups/${g.id}`}>{g.name}</Link>
                  {g.builtin && <StatusBadge tone="neutral">Built-in</StatusBadge>}
                </div>
                <div className="rows__meta">
                  {g.member_count !== undefined && <span>{memberCount(g.member_count, g.pending_count ?? 0)}</span>}
                  {g.cost_centre && <span>Cost centre {g.cost_centre}</span>}
                  {g.parents.length > 0 && <span>Under {g.parents.map((p) => p.name).join(', ')}</span>}
                  {g.children.length > 0 && <span>{g.children.length === 1 ? '1 group below' : `${g.children.length} groups below`}</span>}
                  {g.owners.length > 0 && <span>Owned by {g.owners.map((o) => o.name).join(', ')}</span>}
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}

/** Admin → Groups → a group: where it sits, who owns it, what it is linked to and who is in it, and how (spec §5.1). */
export function GroupPage() {
  const { id = '' } = useParams()
  // A link to another group keeps this route, so a key makes it load afresh.
  return <GroupView key={id} id={id} />
}

function GroupView({ id }: { id: string }) {
  const me = useOutletContext<Me>()
  const [adding, setAdding] = useState(false)
  const [inviting, setInviting] = useState(false)
  const [removing, setRemoving] = useState<GroupMember>()
  const [uninviting, setUninviting] = useState<PendingMember>()
  const [done, setDone] = useState<string>()
  const [editing, setEditing] = useState<'details' | 'link' | 'delete'>()
  const [unlinking, setUnlinking] = useState<GroupLink>()
  const navigate = useNavigate()
  const { groups = [] } = useGroups(me)
  const loaded = useLoad(() =>
    Promise.all([getJSON<GroupDetail>(`/api/admin/groups/${id}`), getJSON<{ members: GroupMember[]; pending: PendingMember[] }>(`/api/admin/groups/${id}/members`)]),
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the group" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="There is no such group">It may have been deleted. Go back to all groups to find it.</ErrorState>
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to this group">{loaded.error.detail || 'Reading it needs the groups.read permission for it, or owning it.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the group" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const [group, { members, pending }] = loaded.data
  // Owners and people who may set others up invite by email (spec §4.2); the server checks again.
  const canInvite = !group.builtin && (group.can_manage_members || me.permissions.includes('users.preprovision'))
  // The server checks each change against the group's own part of the organisation.
  const canManage = !group.builtin && me.permissions.includes('groups.manage')
  const canOverride = me.permissions.includes('barriers.manage')
  const now = new Date()
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{group.name}</h1>
        {canManage && (
          <div className="page__actions">
            <Button onClick={() => setEditing('details')} data-tour="group-edit">
              Edit
            </Button>
            <Button onClick={() => setEditing('link')} data-tour="group-link">
              Link a group
            </Button>
            <Button onClick={() => setEditing('delete')} data-tour="group-delete">
              Delete
            </Button>
          </div>
        )}
      </div>
      <ObjectTabs kind="group" id={group.id} current="details" />
      {group.description && <p>{group.description}</p>}
      <dl className="facts" data-tour="group-facts">
        <dt>Kind</dt>
        <dd>{group.builtin ? 'Built-in. It holds every person and cannot be changed.' : 'Made in Iglu'}</dd>
        <dt>Cost centre</dt>
        <dd>{group.cost_centre || 'None'}</dd>
        <dt>Owners</dt>
        <dd>{group.owners.length === 0 ? 'None' : group.owners.map((o) => o.name).join(', ')}</dd>
        <dt>Under</dt>
        <dd>
          <GroupLinks refs={group.parents} none="No other group" />
        </dd>
        <dt>Groups below</dt>
        <dd>
          <GroupLinks refs={group.children} none="None" />
        </dd>
        <dt>Linked to</dt>
        <dd>
          {group.links.length === 0
            ? 'Nothing outside Iglu'
            : group.links.map((l) => (
                <div key={`${l.provider}/${l.ref}`}>
                  {linkName(l)}{' '}
                  {canManage && (
                    <Button variant="ghost" onClick={() => setUnlinking(l)} aria-label={`Unlink ${linkName(l)}`}>
                      Unlink
                    </Button>
                  )}
                </div>
              ))}
        </dd>
      </dl>
      <section aria-labelledby="members-heading" data-tour="group-members">
        <div className="page__section-header">
          <h2 id="members-heading">Members</h2>
          <div className="page__actions">
            {!group.builtin && members.length + pending.length > 0 && (
              <ButtonLink href={`/api/admin/groups/${group.id}/members?format=csv`} download variant="ghost" data-tour="group-members-csv">
                Download CSV
              </ButtonLink>
            )}
            {canInvite && (
              <Button onClick={() => setInviting(true)} data-tour="group-invite">
                Invite by email
              </Button>
            )}
            {group.can_manage_members && (
              <Button onClick={() => setAdding(true)} data-tour="group-add">
                Add people
              </Button>
            )}
          </div>
        </div>
        {!group.builtin && members.length + pending.length > 0 && <p className="page__hint">{memberCount(members.length + pending.length, pending.length)}</p>}
        {done && (
          <p className="notice" role="status">
            {done}
          </p>
        )}
        {group.builtin ? (
          <p className="page__hint">Everyone who signs in to Iglu is a member. They are not listed.</p>
        ) : members.length === 0 && pending.length === 0 ? (
          <EmptyState title="Nobody is in this group yet">People added here, or who are in a linked Entra group, GitHub team or OpenID Connect group, appear here, and so do the members of the groups below.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Members">
            {members.map((m) => (
              <li key={m.user.id} className="rows__split">
                <div className="rows__grow">
                  <span>{m.user.name}</span>
                  <div className="rows__meta">
                    {memberSources(m, now).map((source) => (
                      <span key={source}>{source}</span>
                    ))}
                  </div>
                </div>
                {group.can_manage_members && m.direct && (
                  <Button variant="ghost" onClick={() => setRemoving(m)} aria-label={`Remove ${m.user.name}`}>
                    Remove
                  </Button>
                )}
              </li>
            ))}
            {pending.map((p) => (
              <li key={p.id} className="rows__split" data-tour="group-pending">
                <div className="rows__grow">
                  <span className="rows__wrap">{p.display_name || p.email}</span>
                  <div className="rows__meta">
                    <StatusBadge tone="running">Not signed in yet</StatusBadge>
                    {p.display_name && <span className="rows__wrap">{p.email}</span>}
                    {p.active_from && <span>Starts {dayText(p.active_from)}</span>}
                  </div>
                </div>
                {canInvite && (
                  <Button variant="ghost" onClick={() => setUninviting(p)} aria-label={`Remove ${p.display_name || p.email}`}>
                    Remove
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>
      <GroupOnboarding group={group} onChanged={loaded.retry} />
      <GroupPolicies group={group} />
      {editing === 'details' && (
        <EditGroup
          group={group}
          groups={groups}
          me={{ id: me.id, name: me.display_name }}
          canOverride={canOverride}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined)
            loaded.retry()
          }}
        />
      )}
      {editing === 'link' && (
        <LinkGroup
          group={group}
          canOverride={canOverride}
          onClose={() => setEditing(undefined)}
          onLinked={(link) => {
            setEditing(undefined)
            setDone(`Linked to ${linkName(link)}.`)
            loaded.retry()
          }}
        />
      )}
      {(editing === 'delete' || unlinking) && (
        <EndGroupThing
          group={group}
          link={unlinking}
          onClose={() => {
            setEditing(undefined)
            setUnlinking(undefined)
          }}
          onEnded={() => {
            if (!unlinking) return navigate('/admin/groups')
            setDone(`Unlinked ${linkName(unlinking)}.`)
            setUnlinking(undefined)
            loaded.retry()
          }}
        />
      )}
      {inviting && (
        <InviteByEmail
          group={group}
          onClose={() => setInviting(false)}
          onInvited={(email) => {
            setInviting(false)
            setDone(`Invited ${email}. They join the group when they first sign in.`)
            loaded.retry()
          }}
        />
      )}
      {adding && (
        <AddPeople
          group={group}
          canOverride={canOverride}
          onClose={() => setAdding(false)}
          onAdded={(added, invited) => {
            setAdding(false)
            setDone(addedText(added, invited))
            loaded.retry()
          }}
        />
      )}
      {uninviting && (
        <RemovePending
          group={group}
          person={uninviting}
          onClose={() => setUninviting(undefined)}
          onRemoved={() => {
            setDone(`Removed ${uninviting.display_name || uninviting.email}.`)
            setUninviting(undefined)
            loaded.retry()
          }}
        />
      )}
      {removing && (
        <RemoveMember
          group={group}
          member={removing}
          onClose={() => setRemoving(undefined)}
          onRemoved={() => {
            setDone(`Removed ${removing.user.name}.`)
            setRemoving(undefined)
            loaded.retry()
          }}
        />
      )}
    </main>
  )
}
