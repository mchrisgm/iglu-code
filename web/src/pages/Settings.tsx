import { Fragment, useState } from 'react'
import { Link, Navigate, useLocation, useNavigate, useOutletContext, useParams, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type EnvironmentSetting, type Me, type SettingCategory, type SettingDefinition, type SettingValue } from '../api/client'
import { Button, Checkbox, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { stepUp } from './roleDraft'
import { GroupValues } from './GroupValues'
import { ceilingOf, counted, EditSetting, newValue, ReviewChanges, type Confirmed } from './SettingsEdit'
import { draftKey, restored, withCeiling, withChange, type Change, type Draft } from './settingsEdit'
import { catalogueLinks, found, onSettings, otherScopes, settingsHome, showValue } from './settingsView'
import { historyPath } from './historyView'
import { ExportLinks } from './History'
import { TeamQuotas } from './GroupQuotas'
import { ConfigTransfer } from './ConfigTransfer'
import { Encryption } from './Encryption'
import { SignInTestPanel } from './SignInTest'
import { CompanySignInPanel } from './CompanySignIn'
import { ScimDirectoryPanel } from './ScimDirectory'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { NoAzureDevOps } from './useMicrosoft'
import { useLeaveGuard } from './useLeaveGuard'
import { Nudge } from './Nudge'
import { dateFormat } from '../time'

const date = dateFormat({ dateStyle: 'medium' })
const restart = { igloo: 'Applies when an igloo restarts', server: 'Applies when the server restarts' }

type Loaded = { categories: SettingCategory[]; registry: SettingDefinition[]; values: SettingValue[]; environment: EnvironmentSetting[] }

/** Admin → Settings: every setting, by category, with the value in force (spec §5.7). */
export function Settings() {
  const { category } = useParams()
  const navigate = useNavigate()
  // Search (spec §29.2) links to a setting as ?q=<key>.
  const [params] = useSearchParams()
  const [q, setQ] = useState(() => params.get('q') ?? '')
  const [changed, setChanged] = useState(false)
  const [fourEyes, setFourEyes] = useState(false)
  const me = useOutletContext<Me>()
  const { pathname } = useLocation()
  // Changes wait here until they are reviewed and saved together; a sign-in in between keeps them (D-053).
  const [back] = useState(() => stepUp.take(sessionStorage, pathname))
  const [changes, setChanges] = useState<Draft>()
  const [editing, setEditing] = useState<{ def: SettingDefinition; ceiling?: boolean }>()
  const [review, setReview] = useState<{ saving?: boolean; error?: ApiError; sure?: Confirmed }>()
  const [askSignIn, setAskSignIn] = useState(false)
  const [notice, setNotice] = useState(back ? 'You’re signed in again. Your changes are back: review them and save.' : '')
  const loaded = useLoad<Loaded>(async () => {
    const [{ categories, settings: registry }, { settings: values }, { settings: environment }] = await Promise.all([
      getJSON<{ categories: SettingCategory[]; settings: SettingDefinition[] }>('/api/admin/settings/registry'),
      getJSON<{ settings: SettingValue[] }>('/api/admin/settings'),
      getJSON<{ settings: EnvironmentSetting[] }>('/api/admin/settings/system'),
    ])
    return { categories, registry, values, environment }
  })
  const guard = useLeaveGuard(Object.keys(changes ?? (back as object | undefined) ?? {}).length > 0, onSettings)

  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        <h1>Settings</h1>
        {guard.dialog}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading settings" lines={6} />
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the settings">
            {loaded.error.detail || 'Reading them needs the system.read permission for the whole organisation.'}
          </ErrorState>
        ) : (
          <ErrorState title="Unable to load settings" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }

  const { categories, registry, values, environment } = loaded.data
  const current = categories.find((c) => c.id === category)
  if (!current) return <Navigate to={`/admin/settings/${settingsHome(categories, registry)}`} replace />
  const search = q.trim()
  const shown = found(registry, values, categories, { category: current.id, q, changed, fourEyes })
  const valueOf = (key: string) => values.find((v) => v.key === key)
  const count = (id: string) => registry.filter((d) => d.category === id).length
  const narrowed = changed || fourEyes
  const canEdit = me.permissions.includes('settings.manage')
  const readsPolicies = me.permissions.includes('policies.read')
  const draft = changes ?? restored(back, registry)
  const unsaved = Object.keys(draft).length
  const editingAt = editing && draftKey({ key: editing.def.key, reset: true, ...(editing.ceiling && { ceiling: true as const }) })
  const save = (sure: Confirmed) => {
    setReview({ saving: true, sure })
    sendJSON('PATCH', '/api/admin/settings', { changes: Object.values(draft), ...sure }).then(
      () => {
        setReview(undefined)
        setChanges({})
        setNotice(`${counted(unsaved, 'setting', 'settings')} changed. ${unsaved === 1 ? 'It is' : 'They are'} in force now.`)
        loaded.retry()
      },
      (e: unknown) => {
        const error = e instanceof ApiError ? e : new ApiError(0)
        if (error.code === 'step_up_required') {
          setReview(undefined)
          setAskSignIn(true)
        } else setReview({ error, sure })
      },
    )
  }

  return (
    <main className="page page--wide">
      <div className="page__section-header">
        <h1>Settings</h1>
      </div>
      <p className="page__hint">How Iglu runs for everyone. Each setting shows the value in force.</p>
      <Nudge feature="settings" tutorial="per-group-setting" />
      <div className="filters" role="search">
        <TextField
          label="Search settings"
          type="search"
          placeholder="Name, key or description"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          autoComplete="off"
          spellCheck={false}
          maxLength={100}
          data-tour="settings-search"
        />
        <Checkbox label="Only changed" checked={changed} onChange={(e) => setChanged(e.target.checked)} />
        <Checkbox label="Only two-person approval" checked={fourEyes} onChange={(e) => setFourEyes(e.target.checked)} />
      </div>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <div className="settings">
        <Select label="Category" className="settings__pick" value={current.id} onChange={(e) => navigate(`/admin/settings/${e.target.value}`)}>
          {categories.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </Select>
        <nav className="settings__nav" aria-label="Setting categories" data-tour="settings-categories">
          <ul>
            {categories.map((c) => (
              <li key={c.id}>
                <Link to={`/admin/settings/${c.id}`} aria-current={c.id === current.id && !search ? 'page' : undefined}>
                  {c.name}
                  {count(c.id) > 0 && <span aria-hidden="true">{count(c.id)}</span>}
                </Link>
              </li>
            ))}
          </ul>
        </nav>
        <section className="settings__list">
          <div className="settings__heading">
            <h2>{search ? `Settings matching “${search}”` : current.name}</h2>
            {!search && me.permissions.includes('config.export') && <ExportLinks kind="settings" id={current.id} />}
          </div>
          {!search && catalogueLinks(current.id, me).length > 0 && (
            <p className="settings__help" data-tour="settings-catalogues">
              More in Admin:{' '}
              {catalogueLinks(current.id, me).map((s, i) => (
                <Fragment key={s.to}>
                  {i > 0 && ', '}
                  <Link to={s.to}>{s.name}</Link>
                </Fragment>
              ))}
            </p>
          )}
          {!search && current.id === 'config_export_import' && <ConfigTransfer me={me} categories={categories} />}
          {!search && !narrowed && current.id === 'encryption_storage' && <Encryption canCheck={canEdit} />}
          {!search && !narrowed && current.id === 'identity_sessions' && <SignInTestPanel canTest={canEdit} registry={registry} unsaved={unsaved > 0} />}
          {!search && !narrowed && current.id === 'identity_sessions' && <ScimDirectoryPanel canEdit={canEdit} />}
          {!search && !narrowed && current.id === 'identity_sessions' && canEdit && <CompanySignInPanel unsaved={unsaved > 0} />}
          {!search && !narrowed && current.id === 'source_control' && <NoAzureDevOps />}
          {!search && !narrowed && current.id === 'igloos_resources' && me.permissions.includes('groups.read') && <TeamQuotas />}
          {shown.length === 0 ? (
            search ? (
              <EmptyState title={`No settings match “${search}”`} action={<Button onClick={() => setQ('')}>Clear search</Button>}>
                {narrowed ? 'Check the spelling, or turn off the filters.' : 'Check the spelling, or search for part of a setting’s name or key.'}
              </EmptyState>
            ) : narrowed && count(current.id) > 0 ? (
              <EmptyState
                title={`No settings in ${current.name} pass the filters`}
                action={
                  <Button
                    onClick={() => {
                      setChanged(false)
                      setFourEyes(false)
                    }}
                  >
                    Show all
                  </Button>
                }
              >
                {changed ? 'Nothing here has been changed from its default.' : 'Nothing here needs a second person’s approval.'}
              </EmptyState>
            ) : (
              <EmptyState title={`No settings in ${current.name} yet`}>Settings appear here as the features they control are built.</EmptyState>
            )
          ) : (
            <ul className="rows" aria-label="Settings" data-tour="settings-list">
              {shown.map((d) => {
                const v = valueOf(d.key)
                const pending = draft[d.key]
                const pendingCeiling = draft[`${d.key}#ceiling`]
                const undo = (change: Change) => {
                  const { [draftKey(change)]: _, ...rest } = draft
                  setChanges(rest)
                }
                return (
                  <li key={d.key}>
                    <div className="rows__title">
                      <span>{d.label}</span>
                      {v?.changed && <StatusBadge tone="info">Changed</StatusBadge>}
                      {v?.differs_from_seed && <StatusBadge tone="info">Differs from environment seed</StatusBadge>}
                      {d.four_eyes && <StatusBadge tone="neutral">Two-person approval</StatusBadge>}
                      {d.restart !== 'none' && <StatusBadge tone="neutral">{restart[d.restart]}</StatusBadge>}
                      {otherScopes(d).map((scope) => (
                        <StatusBadge key={scope} tone="neutral">
                          {scope}
                        </StatusBadge>
                      ))}
                    </div>
                    <p className="settings__help">{d.help}</p>
                    <div className="settings__line">
                      <dl className="settings__values">
                        <div>
                          <dt>Value</dt>
                          <dd>{showValue(d, v?.value)}</dd>
                        </div>
                        {v?.changed && !d.sensitive && (
                          <div>
                            <dt>Default</dt>
                            <dd>{showValue(d, d.default)}</dd>
                          </div>
                        )}
                        {d.has_ceiling && (v?.ceiling != null || canEdit) && (
                          <div>
                            <dt>Ceiling</dt>
                            <dd>{ceilingOf(d, v)}</dd>
                          </div>
                        )}
                      </dl>
                      <div className="settings__actions">
                        <Link to={historyPath('setting', d.key)} className="btn btn--ghost" aria-label={`History of ${d.label}`} data-tour="settings-history">
                          History
                        </Link>
                      {canEdit && d.key === 'identity.company_provider' && <span className="settings__help">Changed under Company sign-in, in Identity &amp; sessions</span>}
                      {canEdit && d.key !== 'identity.company_provider' && (
                        <>
                          <Button aria-label={`Change ${d.label}`} onClick={() => setEditing({ def: d })}>
                            Change
                          </Button>
                          {d.has_ceiling && (
                            <Button aria-label={`Change the ceiling of ${d.label}`} onClick={() => setEditing({ def: d, ceiling: true })} data-tour="settings-ceiling">
                              {v?.ceiling == null ? 'Set ceiling' : 'Change ceiling'}
                            </Button>
                          )}
                        </>
                      )}
                      </div>
                    </div>
                    {pending && (
                      <p className="settings__pending">
                        <span>New value</span>
                        <strong>{newValue(d, pending)}</strong>
                        <StatusBadge tone="running">Not saved</StatusBadge>
                        <Button variant="ghost" aria-label={`Undo the change to ${d.label}`} onClick={() => undo(pending)}>
                          Undo
                        </Button>
                      </p>
                    )}
                    {pendingCeiling && (
                      <p className="settings__pending">
                        <span>New ceiling</span>
                        <strong>{newValue(d, pendingCeiling)}</strong>
                        <StatusBadge tone="running">Not saved</StatusBadge>
                        <Button variant="ghost" aria-label={`Undo the change to the ceiling of ${d.label}`} onClick={() => undo(pendingCeiling)}>
                          Undo
                        </Button>
                      </p>
                    )}
                    {readsPolicies && d.scopes.includes('policy') && <GroupValues def={d} keep={draft} />}
                    <div className="rows__meta">
                      <code>{d.key}</code>
                      {search && <span>{categories.find((c) => c.id === d.category)?.name}</span>}
                      {v?.updated_at && (
                        <span>
                          {v.updated_by ? `Changed by ${v.updated_by} on ` : 'Set at first start on '}
                          <Time at={v.updated_at}>{date.format(new Date(v.updated_at))}</Time>
                        </span>
                      )}
                    </div>
                  </li>
                )
              })}
            </ul>
          )}
          {current.id === 'system' && !search && !narrowed && (
            <>
              <h3>Set in the environment</h3>
              <p className="settings__help">
                Iglu reads these when it starts, before it can read its database. They are changed where Iglu is deployed, then Iglu is restarted. Their
                values are never shown.
              </p>
              <ul className="rows" aria-label="Environment values" data-tour="settings-environment">
                {environment.map((e) => (
                  <li key={e.name}>
                    <div className="rows__title">
                      <span>{e.label}</span>
                      {e.set && <StatusBadge tone="neutral">Set in environment</StatusBadge>}
                    </div>
                    <p className="settings__help">{e.help}</p>
                    <dl className="settings__values">
                      <div>
                        <dt>Value</dt>
                        <dd>{e.set ? 'Hidden' : 'Not set'}</dd>
                      </div>
                    </dl>
                    <div className="rows__meta">
                      <code>{e.name}</code>
                    </div>
                  </li>
                ))}
              </ul>
            </>
          )}
        </section>
      </div>
      {unsaved > 0 && (
        <div className="savebar" role="region" aria-label="Unsaved changes" data-tour="settings-unsaved">
          <span>{counted(unsaved, 'unsaved change', 'unsaved changes')}</span>
          <Button onClick={() => setChanges({})}>Discard</Button>
          <Button variant="primary" onClick={() => setReview({})}>
            Review changes
          </Button>
        </div>
      )}
      {editing && (
        <EditSetting
          key={editingAt}
          def={editing.def}
          ceiling={editing.ceiling}
          current={valueOf(editing.def.key)}
          pending={draft[editingAt!]}
          onClose={() => setEditing(undefined)}
          onChange={(change) => {
            const current = valueOf(editing.def.key)
            setChanges(change.ceiling ? withCeiling(draft, current, change) : withChange(draft, editing.def, current, change))
            setNotice('')
            setEditing(undefined)
          }}
        />
      )}
      {review && unsaved > 0 && (
        <ReviewChanges registry={registry} values={values} draft={draft} saving={!!review.saving} error={review.error} sure={review.sure} onClose={() => setReview(undefined)} onSave={save} />
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
      {guard.dialog}
    </main>
  )
}
