import { useState } from 'react'
import { Link, Navigate, useNavigate, useParams } from 'react-router'
import { getJSON, type SettingCategory, type SettingDefinition, type SettingValue } from '../api/client'
import { Button, Checkbox, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { found, otherScopes, settingsHome, showValue } from './settingsView'
import './shell.css'
import { useLoad } from './useLoad'

const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })
const restart = { igloo: 'Applies when an igloo restarts', server: 'Applies when the server restarts' }

type Loaded = { categories: SettingCategory[]; registry: SettingDefinition[]; values: SettingValue[] }

/** Admin → Settings: every setting, by category, with the value in force (spec §5.7). */
export function Settings() {
  const { category } = useParams()
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [changed, setChanged] = useState(false)
  const [fourEyes, setFourEyes] = useState(false)
  const loaded = useLoad<Loaded>(async () => {
    const [{ categories, settings: registry }, { settings: values }] = await Promise.all([
      getJSON<{ categories: SettingCategory[]; settings: SettingDefinition[] }>('/api/admin/settings/registry'),
      getJSON<{ settings: SettingValue[] }>('/api/admin/settings'),
    ])
    return { categories, registry, values }
  })

  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        <h1>Settings</h1>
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

  const { categories, registry, values } = loaded.data
  const current = categories.find((c) => c.id === category)
  if (!current) return <Navigate to={`/admin/settings/${settingsHome(categories, registry)}`} replace />
  const search = q.trim()
  const shown = found(registry, values, categories, { category: current.id, q, changed, fourEyes })
  const valueOf = (key: string) => values.find((v) => v.key === key)
  const count = (id: string) => registry.filter((d) => d.category === id).length
  const narrowed = changed || fourEyes

  return (
    <main className="page page--wide">
      <div className="page__section-header">
        <h1>Settings</h1>
      </div>
      <p className="page__hint">How Iglu runs for everyone. Each setting shows the value in force.</p>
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
          <h2>{search ? `Settings matching “${search}”` : current.name}</h2>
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
                    </dl>
                    <div className="rows__meta">
                      <code>{d.key}</code>
                      {search && <span>{categories.find((c) => c.id === d.category)?.name}</span>}
                      {v?.updated_at && (
                        <span>
                          {v.updated_by ? `Changed by ${v.updated_by} on ` : 'Set at first start on '}
                          <time dateTime={v.updated_at}>{date.format(new Date(v.updated_at))}</time>
                        </span>
                      )}
                    </div>
                  </li>
                )
              })}
            </ul>
          )}
        </section>
      </div>
    </main>
  )
}
