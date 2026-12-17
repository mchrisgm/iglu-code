import { Fragment, useId, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { ApiError, getJSON, type PermissionCategory, type Role } from '../api/client'
import { EmptyState, ErrorState, Skeleton } from '../components'
import { permissionGroups, summary } from './roleView'
import './shell.css'
import { useLoad } from './useLoad'

/** What to show when roles cannot be loaded: the server's reason for a refusal, a retry for anything else. */
function Failed({ error, retry }: { error: ApiError; retry: () => void }) {
  if (error.status === 403) {
    return <ErrorState title="You don’t have access to roles">{error.detail || 'Reading roles needs the roles.read permission.'}</ErrorState>
  }
  return (
    <ErrorState title="Unable to load roles" onRetry={retry}>
      Check your connection and try again.
    </ErrorState>
  )
}

const allRoles = (
  <Link to="/admin/roles" className="page__back">
    All roles
  </Link>
)

/** Admin → Roles & admins: every role and how much it gives (spec §4.1, §29). */
export function Roles() {
  const roles = useLoad(() => getJSON<{ roles: Role[] }>('/api/admin/roles'))
  return (
    <main className="page">
      <h1>Roles &amp; admins</h1>
      <p className="page__hint">A role is a set of permissions. Roles can inherit from other roles.</p>
      {roles.status === 'loading' && <Skeleton label="Loading roles" lines={6} />}
      {roles.status === 'error' && <Failed error={roles.error} retry={roles.retry} />}
      {roles.status === 'ready' && (
        <ul className="rows" aria-label="Roles" data-tour="roles-list">
          {roles.data.roles.map((role) => (
            <li key={role.id}>
              <div className="rows__title">
                <Link to={`/admin/roles/${role.id}`}>
                  <code>{role.name}</code>
                </Link>
              </div>
              {role.description && <p>{role.description}</p>}
              <div className="rows__meta">
                <span>{role.builtin ? 'Built-in' : 'Custom'}</span>
                {role.parents.length > 0 && <span>Inherits from {role.parents.map((p) => p.name).join(', ')}</span>}
                <span>{summary(role)}</span>
              </div>
            </li>
          ))}
        </ul>
      )}
    </main>
  )
}

/** One role's page. Keyed by id, so going from a role to its parent loads the parent. */
export function RolePage() {
  const { id = '' } = useParams()
  return <RoleDetail key={id} id={id} />
}

function RoleDetail({ id }: { id: string }) {
  const loaded = useLoad(() =>
    Promise.all([
      getJSON<Role>(`/api/admin/roles/${encodeURIComponent(id)}`),
      getJSON<{ categories: PermissionCategory[] }>('/api/admin/permissions'),
    ]),
  )
  if (loaded.status !== 'ready') {
    // The server answers 404 for an unknown id and 422 for one that is not an id at all.
    const missing = loaded.status === 'error' && (loaded.error.status === 404 || loaded.error.status === 422)
    return (
      <main className="page">
        {allRoles}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the role" lines={6} />
        ) : missing ? (
          <EmptyState title="No such role" action={allRoles}>
            It may have been deleted, or the link may be wrong.
          </EmptyState>
        ) : (
          <Failed error={loaded.error} retry={loaded.retry} />
        )}
      </main>
    )
  }
  const [role, { categories }] = loaded.data
  return (
    <main className="page">
      {allRoles}
      <h1>
        <code>{role.name}</code>
      </h1>
      {role.description && <p>{role.description}</p>}
      <dl className="facts" data-tour="role-facts">
        <dt>Kind</dt>
        <dd>{role.builtin ? 'Built-in. Its own permissions and parents cannot be changed.' : 'Custom'}</dd>
        <dt>Inherits from</dt>
        <dd>
          {role.parents.length === 0
            ? 'No other role'
            : role.parents.map((parent, i) => (
                <Fragment key={parent.id}>
                  {i > 0 && ', '}
                  <Link to={`/admin/roles/${parent.id}`}>
                    <code>{parent.name}</code>
                  </Link>
                </Fragment>
              ))}
        </dd>
        <dt>Gives</dt>
        <dd>{summary(role)}</dd>
      </dl>
      <section aria-labelledby="permissions-heading" data-tour="role-permissions">
        <h2 id="permissions-heading">Permissions</h2>
        {role.effective.length === 0 ? (
          <EmptyState title="This role gives nothing yet">Add permissions to it, or have it inherit from another role.</EmptyState>
        ) : (
          permissionGroups(categories, role).map((group) => (
            <Group key={group.category} title={group.category}>
              {group.rows.map((row) => (
                <li key={row.name} className="rows__split">
                  <div>
                    <code>{row.name}</code>
                    {row.description && <span className="rows__source">{row.description}</span>}
                  </div>
                  <span className="rows__source">{row.source}</span>
                </li>
              ))}
            </Group>
          ))
        )}
      </section>
    </main>
  )
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  const id = useId()
  return (
    <>
      <h3 id={id}>{title}</h3>
      <ul className="rows" aria-labelledby={id}>
        {children}
      </ul>
    </>
  )
}
