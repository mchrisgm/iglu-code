import { useState } from 'react'
import { ApiError, downloadJSON, getJSON, sendFile, sendJSON, type ConfigBackups, type ConfigGit, type ImportResult, type ImportValidation, type Me, type SettingCategory } from '../api/client'
import { Button, Checkbox, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { applies, blockers, exportKinds, exportSelection, driftLabel, firstExport, firstImport, importRequest, mappingKey, nameOnly, signatureLabel, tally, type ExportChoice, type ImportChoice } from './transferView'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const actionWords = { create: 'Create', update: 'Update', unchanged: 'Unchanged', delete: 'Delete' } as const
const appliedWords = { create: 'created', update: 'updated', delete: 'deleted', keep_both: 'kept beside', skip: 'passed over' } as const
const mappingWords = { user: 'Person', microsoft: 'Entra group', github: 'GitHub team', key_vault: 'Key Vault secret', storage: 'Proxmox storage' } as const
const mappingHelp = {
  user: 'Someone who has signed in, by sign-in name.',
  microsoft: 'The group’s id.',
  github: 'The group’s id.',
  key_vault: 'Nothing here uses this name yet. Change it if this Iglu’s vault names it differently.',
  storage: 'Nothing here uses this name yet. Change it if this cluster names its storage differently.',
} as const

/** Saves a file the browser was given, under its name. */
function save(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.click()
  URL.revokeObjectURL(url)
}

const failure = (e: unknown) => (e instanceof ApiError ? e.detail || 'Iglu could not do that. Try again.' : 'Iglu could not be reached. Check your connection and try again.')

/** Admin → Settings → Configuration export & import (spec §13.4): download a signed bundle, or upload one, check it and propose it. */
export function ConfigTransfer({ me, categories }: { me: Me; categories: SettingCategory[] }) {
  const canExport = me.permissions.includes('config.export')
  const canImport = me.permissions.includes('config.import')
  if (!canExport && !canImport) return null
  return (
    <div className="transfer">
      {canExport && <ExportForm categories={categories} />}
      {canImport && <ImportForm />}
      {canExport && <GitRepository canImport={canImport} />}
      {canExport && <BackupList />}
    </div>
  )
}

function ExportForm({ categories }: { categories: SettingCategory[] }) {
  const [choice, setChoice] = useState<ExportChoice>(firstExport)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const selection = exportSelection(choice)
  const set = (c: Partial<ExportChoice>) => setChoice({ ...choice, ...c })
  const download = () => {
    if (!selection) return
    setBusy(true)
    setError('')
    downloadJSON('/api/admin/export', selection).then(
      ({ blob, name }) => {
        setBusy(false)
        save(blob, name)
      },
      (e: unknown) => {
        setBusy(false)
        setError(failure(e))
      },
    )
  }
  return (
    <section className="transfer__part" aria-labelledby="export-title" data-tour="config-export">
      <h3 id="export-title">Export</h3>
      <p className="settings__help">A zip of one file per object, signed with this Iglu’s key. Secrets never leave; sensitive settings come out as “&lt;redacted&gt;”.</p>
      <Checkbox label="Everything" checked={choice.everything} onChange={(e) => set({ everything: e.target.checked })} />
      {!choice.everything && (
        <fieldset className="checks">
          <legend>What to export</legend>
          <Checkbox label="Settings" checked={choice.settings} onChange={(e) => set({ settings: e.target.checked })} />
          {choice.settings && (
            <fieldset className="checks" data-tour="config-export-categories">
              <legend>Settings categories (none ticked means all)</legend>
              {categories.map((c) => (
                <Checkbox
                  key={c.id}
                  label={c.name}
                  checked={choice.categories.includes(c.id)}
                  onChange={(e) => set({ categories: e.target.checked ? [...choice.categories, c.id] : choice.categories.filter((id) => id !== c.id) })}
                />
              ))}
            </fieldset>
          )}
          {exportKinds.map((k) => (
            <Checkbox
              key={k.id}
              label={k.label}
              checked={choice.kinds.includes(k.id)}
              onChange={(e) => set({ kinds: e.target.checked ? [...choice.kinds, k.id] : choice.kinds.filter((id) => id !== k.id) })}
            />
          ))}
        </fieldset>
      )}
      {(choice.everything || choice.kinds.includes('groups')) && (
        <Checkbox label="Include the people added to groups by hand" checked={choice.members} onChange={(e) => set({ members: e.target.checked })} />
      )}
      {(choice.everything || choice.kinds.includes('repo_templates')) && (
        <Checkbox label="Include the uploaded starter packs" checked={choice.packs} onChange={(e) => set({ packs: e.target.checked })} />
      )}
      {(choice.everything || choice.kinds.includes('policies')) && (
        <Select label="Policy versions" value={choice.allVersions ? 'all' : 'current'} onChange={(e) => set({ allVersions: e.target.value === 'all' })}>
          <option value="current">Current version only</option>
          <option value="all">Every version</option>
        </Select>
      )}
      <Select label="Format" value={choice.format} onChange={(e) => set({ format: e.target.value as ExportChoice['format'] })}>
        <option value="yaml">YAML</option>
        <option value="json">JSON</option>
      </Select>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <div className="page__actions">
        <Button variant="primary" onClick={download} disabled={!selection || busy}>
          {busy ? 'Preparing the bundle…' : 'Download bundle'}
        </Button>
        {!selection && <p className="notice">Choose at least one thing to export.</p>}
      </div>
    </section>
  )
}

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** The nightly signed backups (spec §13.4): where they go and the last ones made. */
function BackupList() {
  const loaded = useLoad(() => getJSON<ConfigBackups>('/api/admin/config-backups'))
  return (
    <section className="transfer__part" aria-labelledby="backups-title" data-tour="config-backups">
      <h3 id="backups-title">Nightly backups</h3>
      {loaded.status === 'loading' && <Skeleton label="Loading the backups" lines={2} />}
      {loaded.status === 'error' && (
        <p className="notice notice--error" role="alert">
          Unable to load the backups. <Button variant="ghost" onClick={loaded.retry}>Try again</Button>
        </p>
      )}
      {loaded.status === 'ready' && (
        <>
          <p className="settings__help">
            {loaded.data.path
              ? `Each night a signed bundle of everything goes to ${loaded.data.path}, kept ${loaded.data.retention_days} days.`
              : 'Off. Set the nightly backup folder below to keep a signed bundle of everything each night.'}
          </p>
          {loaded.data.backups.length === 0 ? (
            <p className="notice">No backups made yet.</p>
          ) : (
            <ul className="transfer__backups">
              {loaded.data.backups.slice(0, 7).map((b) => (
                <li key={b.id}>
                  <Time at={b.created_at}>{when(new Date(b.created_at))}</Time>
                  <span className="transfer__file" title={`SHA-256 ${b.sha256}`}>
                    {b.path.split('/').pop()}
                  </span>
                  <StatusBadge tone={b.present ? 'info' : 'danger'}>{b.present ? 'Kept' : 'Missing'}</StatusBadge>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}

/** Configuration as code (spec §13.4): the repository Iglu commits to, what was edited there, and proposing that. */
function GitRepository({ canImport }: { canImport: boolean }) {
  const loaded = useLoad(() => getJSON<ConfigGit>('/api/admin/config-git'))
  const [reading, setReading] = useState(false)
  const [error, setError] = useState('')
  const [validation, setValidation] = useState<ImportValidation>()
  const [done, setDone] = useState<ImportResult>()
  const propose = () => {
    setReading(true)
    setError('')
    setValidation(undefined)
    setDone(undefined)
    sendJSON<ImportValidation>('POST', '/api/admin/config-git/propose').then(
      (v) => {
        setReading(false)
        setValidation(v)
        loaded.refresh() // Iglu looked at the repository just now
      },
      (e: unknown) => {
        setReading(false)
        setError(failure(e))
      },
    )
  }
  const git = loaded.status === 'ready' ? loaded.data : undefined
  return (
    <section className="transfer__part" aria-labelledby="git-title" data-tour="config-git">
      <h3 id="git-title">Configuration as code</h3>
      {loaded.status === 'loading' && <Skeleton label="Loading the repository" lines={2} />}
      {loaded.status === 'error' && (
        <p className="notice notice--error" role="alert">
          Unable to load the repository. <Button variant="ghost" onClick={loaded.retry}>Try again</Button>
        </p>
      )}
      {git && !git.repo && <p className="settings__help">Off. Name a configuration repository below to have Iglu commit every applied change to git.</p>}
      {git?.repo && (
        <>
          <p className="settings__help">Iglu commits every applied change here, and never writes over a file someone edited.</p>
          <dl className="facts">
            <dt>Repository</dt>
            <dd className="transfer__file">{git.repo}</dd>
            <dt>Branch</dt>
            <dd>{git.branch}</dd>
            <dt>Iglu’s last commit</dt>
            <dd>
              {git.commit ? <code title={git.commit}>{git.commit.slice(0, 10)}</code> : 'None yet'}
              {git.committed_at && (
                <>
                  , <Time at={git.committed_at}>{when(new Date(git.committed_at))}</Time>
                </>
              )}
            </dd>
            <dt>Last checked</dt>
            <dd>{git.checked_at ? <Time at={git.checked_at}>{when(new Date(git.checked_at))}</Time> : 'Not yet. Iglu looks within a minute.'}</dd>
          </dl>
          {git.problem && (
            <p className="notice notice--error" role="alert">
              {git.problem}
            </p>
          )}
          {git.drift.length > 0 && (
            <>
              <h4 id="git-drift">Edited in the repository</h4>
              <p className="settings__help">Iglu does not follow these edits. Propose them here, or revert them there.</p>
              <ul className="transfer__backups" aria-labelledby="git-drift" data-tour="config-git-drift">
                {git.drift.map((d) => (
                  <li key={d.path}>
                    <span className="transfer__file">{d.path}</span>
                    <StatusBadge tone={driftLabel[d.change].tone}>{driftLabel[d.change].text}</StatusBadge>
                  </li>
                ))}
              </ul>
            </>
          )}
          {!git.problem && git.checked_at && git.drift.length === 0 && <p className="notice">The repository matches Iglu.</p>}
          {canImport && (
            <div className="page__actions">
              <Button onClick={propose} disabled={reading} data-tour="config-git-propose">
                {reading ? 'Reading the repository…' : 'Propose from git'}
              </Button>
            </div>
          )}
        </>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {done && <Imported result={done} />}
      {validation && !done && <ImportReview key={validation.id} validation={validation} strategy="overwrite" onDone={setDone} />}
    </section>
  )
}

function Imported({ result }: { result: ImportResult }) {
  return (
    <p className="notice" role="status">
      Imported: {result.applied.length === 0 ? 'nothing needed changing.' : result.applied.map((a) => `${a.path} ${appliedWords[a.action]}`).join(', ') + '.'}
    </p>
  )
}

function ImportForm() {
  const [checking, setChecking] = useState(false)
  const [error, setError] = useState('')
  const [validation, setValidation] = useState<ImportValidation>()
  const [done, setDone] = useState<ImportResult>()
  const upload = (file: File) => {
    setChecking(true)
    setError('')
    setValidation(undefined)
    setDone(undefined)
    sendFile<ImportValidation>('/api/admin/import/validate', file, 'application/zip').then(
      (v) => {
        setChecking(false)
        setValidation(v)
      },
      (e: unknown) => {
        setChecking(false)
        setError(failure(e))
      },
    )
  }
  return (
    <section className="transfer__part" aria-labelledby="import-title" data-tour="config-import">
      <h3 id="import-title">Import</h3>
      <p className="settings__help">Upload a bundle to see what it would change. Nothing changes until a second admin approves the import.</p>
      <TextField
        label="Bundle"
        type="file"
        accept=".zip,application/zip"
        help="A zip exported from this or another Iglu, up to 64 MB."
        disabled={checking}
        onChange={(e) => {
          const file = e.target.files?.[0]
          if (file) upload(file)
        }}
      />
      {checking && <p role="status">Checking the bundle…</p>}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {done && <Imported result={done} />}
      {validation && !done && <ImportReview key={validation.id} validation={validation} onDone={setDone} />}
    </section>
  )
}

export function ImportReview({ validation: v, strategy = 'skip', onDone }: { validation: ImportValidation; strategy?: ImportChoice['strategy']; onDone: (r: ImportResult) => void }) {
  const [choice, setChoice] = useState<ImportChoice>({ ...firstImport, strategy })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [showUnchanged, setShowUnchanged] = useState(false)
  const set = (c: Partial<ImportChoice>) => setChoice({ ...choice, ...c })
  const counts = tally(v)
  const listed = v.objects.filter((o) => showUnchanged || o.action !== 'unchanged')
  const stops = blockers(v, choice)
  const signature = signatureLabel[v.signature.status]
  const propose = () => {
    setBusy(true)
    setError('')
    // A 202 sends the person to the change request (client.ts); a 200 applied it at once (bootstrap mode).
    sendJSON<ImportResult>('POST', '/api/admin/import', importRequest(v, choice)).then(
      (r) => {
        setBusy(false)
        onDone(r)
      },
      (e: unknown) => {
        setBusy(false)
        if (!(e instanceof ApiError && e.code === 'change_proposed')) setError(failure(e))
      },
    )
  }
  return (
    <div className="transfer__review" data-tour="config-import-review">
      <div className="rows__title">
        <StatusBadge tone={signature.tone}>{signature.text}</StatusBadge>
        <span className="notice">
          {counts.create} to create, {counts.update} to update, {counts.unchanged} unchanged{counts.delete > 0 && `, ${counts.delete} only here`}
        </span>
      </div>
      {v.problems.length > 0 && (
        <div role="alert">
          <h4>Problems</h4>
          <ul>
            {v.problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      {v.warnings.length > 0 && (
        <ul aria-label="Warnings">
          {v.warnings.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
      )}
      {v.signature.status !== 'trusted' && (
        <Checkbox label="I know where this bundle came from and trust it" checked={choice.acceptUntrusted} onChange={(e) => set({ acceptUntrusted: e.target.checked })} />
      )}
      {v.mappings.length > 0 && (
        <fieldset className="transfer__mappings" data-tour="config-import-mappings">
          <legend>References this Iglu cannot find</legend>
          {v.mappings.map((m) => {
            const key = mappingKey(m)
            const chosen = choice.mappings[key]
            return (
              <div key={key} className="transfer__mapping">
                <TextField
                  label={`${mappingWords[m.type]} ${m.ref}: replace with`}
                  help={`Used by ${m.used_by.join(', ')}. ${mappingHelp[m.type]}`}
                  value={chosen ?? (nameOnly(m) ? m.ref : '')}
                  disabled={chosen === '' && !nameOnly(m)}
                  onChange={(e) => set({ mappings: { ...choice.mappings, [key]: e.target.value } })}
                  maxLength={300}
                  spellCheck={false}
                />
                {!nameOnly(m) && (
                  <Checkbox
                    label="Leave it out"
                    checked={chosen === ''}
                    onChange={(e) => {
                      const { [key]: _, ...rest } = choice.mappings
                      set({ mappings: e.target.checked ? { ...rest, [key]: '' } : rest })
                    }}
                  />
                )}
              </div>
            )
          })}
        </fieldset>
      )}
      {v.redacted.length > 0 && (
        <fieldset className="checks">
          <legend>Redacted settings</legend>
          {v.redacted.map((key) => (
            <TextField
              key={key}
              label={key}
              help="Leave it empty to keep this Iglu’s value."
              value={choice.values[key] ?? ''}
              onChange={(e) => set({ values: { ...choice.values, [key]: e.target.value } })}
              autoComplete="off"
              spellCheck={false}
            />
          ))}
        </fieldset>
      )}
      <Select
        label="For objects this Iglu already has"
        value={choice.strategy}
        onChange={(e) => set({ strategy: e.target.value as ImportChoice['strategy'] })}
        help={choice.strategy === 'keep_both' ? 'Each comes in beside this Iglu’s, under a new name.' : undefined}
      >
        <option value="skip">Skip them</option>
        <option value="overwrite">Overwrite them</option>
        <option value="keep_both">Keep both</option>
      </Select>
      {counts.delete > 0 && (
        <Checkbox
          label={`Mirror mode: also delete the ${counts.delete === 1 ? 'object' : `${counts.delete} objects`} the bundle lacks`}
          checked={choice.mirror}
          onChange={(e) => set({ mirror: e.target.checked })}
        />
      )}
      {counts.unchanged > 0 && <Checkbox label={`Show the ${counts.unchanged} unchanged`} checked={showUnchanged} onChange={(e) => setShowUnchanged(e.target.checked)} />}
      {listed.length === 0 ? (
        <p className="notice">Nothing in this bundle differs from this Iglu.</p>
      ) : (
      <ul className="rows" aria-label="Objects" data-tour="config-import-objects">
        {listed.map((o) => (
          <li key={o.path} className="rows__split">
            {o.action === 'unchanged' || (o.action === 'delete' && !choice.mirror) ? (
              <span>{o.name}</span>
            ) : (
              <Checkbox label={o.name} checked={applies(o, choice)} onChange={(e) => set({ skipped: { ...choice.skipped, [o.path]: !e.target.checked } })} />
            )}
            <div className="rows__meta">
              <span>{o.path}</span>
              <StatusBadge tone={o.action === 'delete' ? 'danger' : o.action === 'unchanged' ? 'neutral' : 'info'}>{actionWords[o.action]}</StatusBadge>
            </div>
          </li>
        ))}
      </ul>
      )}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {stops.length > 0 && (
        <ul className="notice" aria-label="Before you can import">
          {stops.map((s) => (
            <li key={s}>{s}</li>
          ))}
        </ul>
      )}
      <div className="page__actions">
        <Button variant="primary" onClick={propose} disabled={stops.length > 0 || busy} data-tour="config-import-propose">
          {busy ? 'Proposing…' : 'Propose the import'}
        </Button>
      </div>
    </div>
  )
}
