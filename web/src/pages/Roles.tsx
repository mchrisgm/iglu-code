import { Fragment, useId, useState, type ReactNode } from 'react'
import { Link, NavLink, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me, type PermissionCategory, type Role } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Icon, Skeleton } from '../components'
import { permissionGroups, summary } from './roleView'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { ObjectTabs } from './History'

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

/** The parts of Roles & admins: what a role gives, who was given it, the people who hold one, and what a person may do. */
export function RolesTabs() {
  // A hint for whoever runs the server; if it cannot be read, the pages work without it.
  const roleMap = useLoad(() => getJSON<{ differs: boolean }>('/api/admin/role-map'))
  return (
    <>
      {roleMap.status === 'ready' && roleMap.data.differs && (
        <p className="callout" data-tour="role-map-banner">
          <Icon name="alert" />
          <span>
            <strong>ROLE_MAP is out of date.</strong> It no longer matches the roles Entra groups hold here. The assignments in Iglu are the ones that count: ROLE_MAP is read only at the
            first start. To clear this notice, remove ROLE_MAP from the server’s environment and restart.
          </span>
        </p>
      )}
      <nav className="tabs" aria-label="Roles and admins" data-tour="roles-tabs">
        <NavLink to="/admin/roles" end>
          Roles
        </NavLink>
        <NavLink to="/admin/assignments" end>
          Assignments
        </NavLink>
        <NavLink to="/admin/admins" end>
          Admins
        </NavLink>
        <NavLink to="/admin/check-access" end>
          Check access
        </NavLink>
      </nav>
    </>
  )
}

/** Admin → Roles & admins: every role and how much it gives (spec §4.1, §29). */
export function Roles() {
  const roles = useLoad(() => getJSON<{ roles: Role[] }>('/api/admin/roles'))
  const me = useOutletContext<Me>()
  // What the page before this one did, such as deleting a role.
  const notice = (useLocation().state as { notice?: string } | null)?.notice
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Roles &amp; admins</h1>
        {me.permissions.includes('roles.manage') && (
          <Link to="/admin/roles/new" className="btn btn--primary" data-tour="new-role">
            New role
          </Link>
        )}
      </div>
      <RolesTabs />
      <p className="page__hint">A role is a set of permissions. Roles can inherit from other roles.</p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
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
  const me = useOutletContext<Me>()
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
      <div className="page__section-header">
        <h1>
          <code>{role.name}</code>
        </h1>
        {!role.builtin && me.permissions.includes('roles.manage') && (
          <div className="page__actions">
            <Link to={`/admin/roles/${role.id}/edit`} className="btn btn--secondary" data-tour="role-edit">
              Edit
            </Link>
            <DeleteRole role={role} />
          </div>
        )}
      </div>
      <ObjectTabs kind="role" id={role.id} current="details" />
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

/** Deleting cannot be undone, so it is confirmed, and the dialog says what is lost. */
function DeleteRole({ role }: { role: Role }) {
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)

  const remove = () => {
    setDeleting(true)
    setFailed(undefined)
    sendJSON<void>('DELETE', `/api/admin/roles/${role.id}`).then(
      () => navigate('/admin/roles', { state: { notice: `${role.name} deleted.` } }),
      (error: unknown) => {
        setDeleting(false)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') {
          setOpen(false)
          setAskSignIn(true)
        } else setFailed(detail || 'Unable to delete the role. Check your connection and try again.')
      },
    )
  }

  return (
    <>
      <Button variant="danger" onClick={() => setOpen(true)} data-tour="role-delete">
        Delete role
      </Button>
      <Dialog
        open={open}
        onClose={() => setOpen(false)}
        title={`Delete ${role.name}?`}
        footer={
          <>
            <Button onClick={() => setOpen(false)}>Keep it</Button>
            <Button variant="danger" loading={deleting} onClick={remove}>
              Delete role
            </Button>
          </>
        }
      >
        <p>The role and its list of permissions are removed. This cannot be undone. A role that is still assigned, or that another role inherits from, is not deleted.</p>
        {failed && (
          <p className="notice notice--error" role="alert">
            {failed}
          </p>
        )}
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </>
  )
}
