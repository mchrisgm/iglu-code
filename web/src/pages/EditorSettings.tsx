import { useEffect, useRef, useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, EmptyState, ErrorState, Icon, Select, Skeleton } from '../components'
import { saveFile } from '../saveFile'
import { dateFormat } from '../time'
import { downloadName, versionText, type SettingsVersion } from './editorSettingsView'
import { useLoad } from './useLoad'

type Loaded = { allowed: boolean; can_download: boolean; keeps: number; versions: SettingsVersion[] }
type SettingsFile = components['schemas']['EditorSettingsFile']

const path = '/api/me/settings-sync'
const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const when = (d: Date) => dateTime.format(d)

/** Profile → Editor settings (spec §26.1): what follows the person from igloo to igloo, to look at, go back to or clear. */
export function EditorSettings() {
  const sync = useLoad(() => getJSON<Loaded>(path))
  const [chosen, setChosen] = useState('')
  const [clearing, setClearing] = useState(false)
  const [working, setWorking] = useState(false)
  const [failed, setFailed] = useState('')
  const [done, setDone] = useState('')
  const result = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    if (done) result.current?.focus()
  }, [done])

  // The Shell sends a signed-out person to sign in.
  if (sync.status === 'error' && sync.error.status === 401) return null
  const data = sync.status === 'ready' ? sync.data : undefined
  const newest = data?.versions[0]
  const shown = data?.versions.find((v) => v.id === chosen) ?? newest
  const finished = (message: string) => {
    setClearing(false)
    setWorking(false)
    setChosen('')
    setDone(message)
    sync.refresh()
  }
  const use = (v: SettingsVersion) => {
    setWorking(true)
    setFailed('')
    sendJSON('PUT', path, { version_id: v.id }).then(
      () => finished(`New igloos start with the version of ${when(new Date(v.updated_at))} now. The igloos you have keep their settings.`),
      (e: unknown) => {
        setWorking(false)
        setFailed((e instanceof ApiError && e.status && e.detail) || 'Unable to go back to that version. Check your connection and try again.')
      },
    )
  }
  return (
    <section aria-labelledby="editor-settings-heading" data-tour="profile-editor-settings">
      <div className="page__section-header">
        <h2 id="editor-settings-heading">Editor settings</h2>
        {newest && (
          <Button onClick={() => setClearing(true)} data-tour="editor-settings-clear">
            Clear synced settings
          </Button>
        )}
      </div>
      <p className="page__hint">Settings, keyboard shortcuts, snippets and extensions that Iglu saves from your igloos and puts into each new one.</p>
      {done && (
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {done}
        </p>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      {sync.status === 'loading' && <Skeleton label="Loading your editor settings" />}
      {sync.status === 'error' && (
        <ErrorState title="Can’t load your editor settings" onRetry={sync.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {data && !data.allowed && (
        <p className="notice" data-tour="editor-settings-locked">
          <Icon name="lock" /> Your access doesn’t include settings sync. An admin can grant it through a policy with sync.settings_sync.
          {newest && ' Iglu still keeps what it saved before, until you clear it.'}
        </p>
      )}
      {data?.allowed && !newest && (
        <EmptyState title="No editor settings saved yet">
          Change a setting or install an extension in an igloo. Iglu saves it when you finish work, and every 30 minutes while the igloo runs.
        </EmptyState>
      )}
      {data && newest && shown && (
        <>
          <Select
            label="Version"
            value={shown.id}
            onChange={(e) => setChosen(e.target.value)}
            help={`Iglu keeps the last ${data.keeps}.`}
            data-tour="editor-settings-version"
          >
            {data.versions.map((v) => (
              <option key={v.id} value={v.id}>
                {versionText(v, v === newest, when)}
              </option>
            ))}
          </Select>
          {data.allowed && shown !== newest && (
            <div>
              <Button onClick={() => use(shown)} loading={working} data-tour="editor-settings-use">
                Start new igloos with this version
              </Button>
            </div>
          )}
          <ul className="rows" aria-label="Files in this version">
            {shown.files.map((f) => (
              <FileRow key={`${shown.id} ${f.name}`} file={f} canDownload={data.can_download} />
            ))}
            <li>
              <div className="rows__title">Extensions</div>
              <div className="rows__long">{shown.extensions.join(', ') || 'None'}</div>
            </li>
          </ul>
          {!data.can_download && <p className="page__hint">You can look at the files here. Downloading them needs file download turned on in your access.</p>}
        </>
      )}
      <ClearDialog open={clearing} versions={data?.versions.length ?? 0} onClose={() => setClearing(false)} onCleared={() => finished('Synced settings cleared.')} />
    </section>
  )
}

function FileRow({ file: f, canDownload }: { file: SettingsFile; canDownload: boolean }) {
  return (
    <li>
      <details className="editorfile">
        <summary>{f.name}</summary>
        <div className="filepreview">
          <pre tabIndex={0} aria-label={f.name}>
            {f.text}
          </pre>
          {canDownload && (
            <div>
              <Button onClick={() => saveFile(new Blob([f.text], { type: 'application/json' }), downloadName(f.name))} aria-label={`Download ${f.name}`} data-tour="editor-settings-download">
                Download
              </Button>
            </div>
          )}
        </div>
      </details>
    </li>
  )
}

function ClearDialog({ open, versions, onClose, onCleared }: { open: boolean; versions: number; onClose: () => void; onCleared: () => void }) {
  const [working, setWorking] = useState(false)
  const [failed, setFailed] = useState(false)
  const clear = () => {
    setWorking(true)
    setFailed(false)
    sendJSON('DELETE', path).then(
      () => {
        setWorking(false)
        onCleared()
      },
      () => {
        setWorking(false)
        setFailed(true)
      },
    )
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Clear synced settings"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={clear} loading={working} data-tour="editor-settings-confirm-clear">
            Clear settings
          </Button>
        </>
      }
    >
      <p>{versions === 1 ? 'Iglu deletes the version it keeps.' : `Iglu deletes all ${versions} versions it keeps.`} This cannot be undone.</p>
      <p>New igloos then start with the standard editor. The igloos you have keep their settings, and the next change you make in one is saved again.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          Unable to clear your settings. Check your connection and try again.
        </p>
      )}
    </Dialog>
  )
}
