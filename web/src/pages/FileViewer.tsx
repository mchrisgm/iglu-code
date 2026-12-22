import { useState } from 'react'
import { ApiError, getJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, ErrorState, Skeleton, Time } from '../components'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

type Folder = components['schemas']['IglooFolder']
type File = components['schemas']['IglooFile']

const sizeText = (n: number) => (n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KB` : `${(n / (1 << 20)).toFixed(1)} MB`)
const shortTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const failure = (e: unknown) => (e instanceof ApiError && e.detail) || 'Check your connection and try again.'

/** Security's read-only view of a quarantined igloo's home (spec §15.2). Each file opened is audited. */
export function FileViewer({ igloo, name, onClose }: { igloo: string; name: string; onClose: () => void }) {
  const [path, setPath] = useState('.')
  const [file, setFile] = useState<string>()
  const parts = path === '.' ? [] : path.split('/')
  const go = (p: string) => {
    setFile(undefined)
    setPath(p || '.')
  }
  return (
    <Dialog open onClose={onClose} title={`Files of ${name}`} size="large">
      <div data-tour="ops-file-viewer">
        <p className="page__hint">Read only. Each file you open is recorded in the audit log, with your name and its path.</p>
        <nav aria-label="Folder" className="page__actions">
          <Button variant="ghost" onClick={() => go('.')} aria-current={parts.length === 0 && !file ? 'location' : undefined}>
            Home
          </Button>
          {parts.map((p, i) => (
            <Button key={i} variant="ghost" onClick={() => go(parts.slice(0, i + 1).join('/'))} aria-current={i === parts.length - 1 && !file ? 'location' : undefined}>
              {p}
            </Button>
          ))}
        </nav>
        {file ? <Opened key={file} igloo={igloo} path={file} back={() => setFile(undefined)} /> : <Listing key={path} igloo={igloo} path={path} open={(p, dir) => (dir ? go(p) : setFile(p))} />}
      </div>
    </Dialog>
  )
}

function Listing({ igloo, path, open }: { igloo: string; path: string; open: (path: string, dir: boolean) => void }) {
  const loaded = useLoad(() => getJSON<Folder>(`/api/admin/igloos/${igloo}/files?path=${encodeURIComponent(path)}`))
  if (loaded.status === 'loading') return <Skeleton label="Reading the folder" lines={6} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to read the folder" onRetry={loaded.retry}>
        {failure(loaded.error)}
      </ErrorState>
    )
  const at = (name: string) => (path === '.' ? name : `${path}/${name}`)
  return loaded.data.entries.length === 0 ? (
    <p className="notice">This folder is empty.</p>
  ) : (
    <>
      <ul className="rows" aria-label={`Contents of ${path === '.' ? 'the home folder' : path}`}>
        {loaded.data.entries.map((e) => (
          <li key={e.name} className="rows__split">
            <div className="rows__grow">
              <div className="rows__title">
                {e.kind === 'dir' || e.kind === 'file' ? (
                  <Button variant="ghost" onClick={() => open(at(e.name), e.kind === 'dir')}>
                    {e.name === '@drives' ? 'Network drives/' : e.kind === 'dir' ? `${e.name}/` : e.name}
                  </Button>
                ) : (
                  <span>
                    {e.name} ({e.kind === 'link' ? 'link, not followed' : 'not a file'})
                  </span>
                )}
              </div>
              <div className="rows__meta">
                {e.kind === 'file' && <span>{sizeText(e.size)}</span>}
                <span>
                  Changed <Time at={e.modified}>{shortTime(new Date(e.modified))}</Time>
                </span>
              </div>
            </div>
          </li>
        ))}
      </ul>
      {loaded.data.truncated && <p className="notice">Only the first 2,000 entries are shown.</p>}
    </>
  )
}

function Opened({ igloo, path, back }: { igloo: string; path: string; back: () => void }) {
  const loaded = useLoad(() => getJSON<File>(`/api/admin/igloos/${igloo}/file?path=${encodeURIComponent(path)}`))
  return (
    <section aria-label={`File ${path}`}>
      <Button variant="ghost" onClick={back}>
        Back to the folder
      </Button>
      {loaded.status === 'loading' && <Skeleton label="Reading the file" lines={8} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to read the file" onRetry={loaded.retry}>
          {failure(loaded.error)}
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <figure className="filepreview">
          <figcaption>
            <code>{loaded.data.path}</code> · {sizeText(loaded.data.size)}
          </figcaption>
          {loaded.data.binary ? (
            <p className="notice">This is a binary file, so it isn’t shown. Its forensic save points hold it.</p>
          ) : (
            <pre tabIndex={0} aria-label={`Content of ${loaded.data.path}`}>
              {loaded.data.text}
            </pre>
          )}
          {loaded.data.truncated && <p className="notice">Only the first 128 KB is shown.</p>}
        </figure>
      )}
    </section>
  )
}
