import { useState } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me, type TemplateStatus, type TemplateVersion } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { ExportLinks } from './History'
import { historyPath } from './historyView'
import './shell.css'
import { StepUp } from './StepUp'
import { byTemplate, changesFrom, findings, serious, statusLabel, statusTone } from './templateView'
import { kindName } from './iglooView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const manage = 'catalog.templates.manage'
const day = dateFormat({ dateStyle: 'medium' }).format
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`
const verb: Record<TemplateStatus, string> = { current: 'Make current', deprecated: 'Deprecate', blocked: 'Block' }
const effect: Record<TemplateStatus, string> = {
  current: 'New igloos can be made from it again, and its igloos no longer carry a warning.',
  deprecated: 'Owners are warned to move off it. New igloos can still be made from it.',
  blocked: 'No new igloos can be made from it. Igloos built from it get a warning banner and are saved and stopped when the grace period ends.',
}

type Change = { version: TemplateVersion; to: TemplateStatus }

/** Admin → Templates: every built version, its status and its newest vulnerability scan (spec §12.7). */
export function Templates() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ templates: TemplateVersion[] }>('/api/admin/templates'))
  const canManage = me.permissions.includes(manage)
  const [change, setChange] = useState<Change>()
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const save = () => {
    if (!change) return
    const { version: v, to } = change
    setSaving(true)
    setError(undefined)
    sendJSON('PUT', `/api/admin/templates/${encodeURIComponent(v.id)}/versions/${encodeURIComponent(v.version)}/status`, { status: to }).then(
      () => {
        setSaving(false)
        setChange(undefined)
        loaded.retry()
      },
      (e: unknown) => {
        setSaving(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') {
          setChange(undefined)
          setAskSignIn(true)
        } else setError(failure.detail || 'Unable to change the status. Check your connection and try again.')
      },
    )
  }
  return (
    <main className="page">
      <h1>Templates</h1>
      <p className="page__hint">Each build of a template is a version. New igloos are made from the newest version unless it is blocked. Scans are imported from the Proxmox host.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading templates" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to templates">Reading them needs the policies.read permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load templates" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.templates.length === 0 ? (
          <EmptyState title="No templates yet">Build one on the Proxmox host with scripts/build-template.sh, then register it with iglu-admin template register. Virtual machines are built and registered with iglu-admin template build.</EmptyState>
        ) : (
          byTemplate(loaded.data.templates).map((t) => (
            <section key={t.id} className="templates__group" aria-labelledby={`template-${t.id}`} data-tour="templates-group">
              <h2 id={`template-${t.id}`}>{t.name}</h2>
              <p className="rows__meta">
                <span className="rows__source">{t.id}</span>
                <span>Flavour {t.flavour}</span>
                <span>{kindName[t.versions[0].kind]}</span>
              </p>
              {t.description && <p className="settings__help">{t.description}</p>}
              {me.permissions.includes('config.export') && <ExportLinks kind="templates" id={t.id} />}
              <ul className="rows" aria-label={`Versions of ${t.name}`} data-tour="templates-versions">
                {t.versions.map((v) => (
                  <li key={v.version} className="templates__version">
                    <div className="rows__title">
                      <strong>{v.version}</strong>
                      <StatusBadge tone={statusTone[v.status]}>{statusLabel[v.status]}</StatusBadge>
                    </div>
                    <div className="rows__meta">
                      <span>Built {day(new Date(v.built_at))}</span>
                      <span>
                        {v.kind === 'lxc' ? 'Container' : 'Virtual machine'} {v.vmid}
                      </span>
                      <span>{v.agent_version ? `Agent ${v.agent_version}` : 'Agent version not recorded'}</span>
                      {v.gpu_driver && <span>NVIDIA driver {v.gpu_driver}</span>}
                      <span>{counted(v.igloos, 'igloo', 'igloos')}</span>
                      {v.blocked_at && <span>Blocked since {day(new Date(v.blocked_at))}</span>}
                      <Link to={historyPath('template_version', `${t.id}@${v.version}`)}>History</Link>
                    </div>
                    <p className={serious(v) ? 'templates__findings templates__findings--serious' : 'templates__findings'}>
                      {findings(v)}
                      {v.scanned_at && v.vulnerabilities && (
                        <span className="settings__help">{` Scanned ${day(new Date(v.scanned_at))} with ${v.vulnerabilities.scanner}.`}</span>
                      )}
                    </p>
                    {v.vulnerabilities && v.vulnerabilities.top.length > 0 && (
                      <details className="templates__details" data-tour="templates-cves">
                        <summary>{`Worst ${counted(v.vulnerabilities.top.length, 'finding', 'findings')}`}</summary>
                        <ul className="templates__cves" aria-label={`Worst findings in ${t.name} ${v.version}`}>
                          {v.vulnerabilities.top.map((c) => (
                            <li key={`${c.id} ${c.package}`}>
                              <code>{c.id}</code> <span>{c.severity}</span>{' '}
                              <span className="templates__package">
                                {c.package} {c.installed}
                                {c.fixed ? `, fixed in ${c.fixed}` : ', no fix yet'}
                              </span>
                            </li>
                          ))}
                        </ul>
                      </details>
                    )}
                    {canManage && (
                      <div className="page__actions" data-tour="templates-actions">
                        {changesFrom(v.status).map((to) => (
                          <Button
                            key={to}
                            variant={to === 'blocked' ? 'danger' : 'secondary'}
                            aria-label={`${verb[to]} ${t.name} ${v.version}`}
                            onClick={() => {
                              setError(undefined)
                              setChange({ version: v, to })
                            }}
                          >
                            {verb[to]}
                          </Button>
                        ))}
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            </section>
          ))
        ))}
      {change && (
        <Dialog
          open
          onClose={() => setChange(undefined)}
          title={`${verb[change.to]} ${change.version.name} ${change.version.version}?`}
          footer={
            <>
              <Button onClick={() => setChange(undefined)}>Cancel</Button>
              <Button variant={change.to === 'blocked' ? 'danger' : 'primary'} loading={saving} onClick={save}>
                {verb[change.to]}
              </Button>
            </>
          }
        >
          <p>{effect[change.to]}</p>
          {change.version.igloos > 0 && <p>{`${counted(change.version.igloos, 'igloo was', 'igloos were')} built from it.`}</p>}
          {error && (
            <p className="notice notice--error" role="alert">
              {error}
            </p>
          )}
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </main>
  )
}
