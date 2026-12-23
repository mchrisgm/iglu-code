import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, ButtonLink, EmptyState, ErrorState, Icon, Select, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { colourText, looksInWords, openFolders, stateWords, type SharedView } from './sharedView'
import { useLoad } from './useLoad'
import { useWatched } from './useWatched'
import './igloo-page.css'
import './shared.css'

type Folder = components['schemas']['IglooFolder']
type File = components['schemas']['IglooFile']
type Log = components['schemas']['SharedLog']

const sizeText = (n: number) => (n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KB` : `${(n / (1 << 20)).toFixed(1)} MB`)
const shortTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const wordsOf = (e: unknown, fallback = 'Check your connection and try again.') => (e instanceof ApiError && e.detail) || fallback

/** Someone else's igloo, read only: its files and last commits (spec §12.14), and the way to its workspace for support access (§20). */
export function SharedViewer() {
  const { view = '' } = useParams()
  return <Viewer key={view} id={view} />
}

function Viewer({ id }: { id: string }) {
  const { data, error, reload } = useWatched<SharedView>(`/api/shared-with-me/${encodeURIComponent(id)}`, (v) => (v.state === 'starting' ? 3000 : 30_000))
  const back =
    data?.kind === 'guest' ? (
      <Link to={`/sessions/${data.id}`} className="page__back">
        Back to the session
      </Link>
    ) : (
      <Link to="/shared" className="page__back">
        Back to Shared with me
      </Link>
    )
  if (error?.status === 404 || error?.status === 400)
    return (
      <main className="page">
        {back}
        <h1>Not shared with you</h1>
        <EmptyState title="There is nothing to see here">This share, session or support access has ended, or it was never yours. Ask the owner to share the igloo again.</EmptyState>
      </main>
    )
  if (!data)
    return (
      <main className="page">
        {back}
        <h1>Shared igloo</h1>
        {error ? (
          <ErrorState title="Unable to open the igloo" onRetry={reload}>
            {wordsOf(error)}
          </ErrorState>
        ) : (
          <Skeleton label="Opening the igloo" lines={6} />
        )}
      </main>
    )
  return (
    <main className="page" data-tour="shared-viewer">
      {back}
      <header className="shared__head">
        <h1>{data.igloo_name}</h1>
        <StatusBadge tone={data.kind === 'support' ? 'info' : 'neutral'}>{looksInWords(data)}</StatusBadge>
      </header>
      <p className="shared__facts">
        {data.kind === 'share' ? 'Shared by' : 'Belongs to'} {data.owner_name}. Ends <Time at={data.expires_at}>{`on ${shortTime(new Date(data.expires_at))}`}</Time>.{' '}
        {data.kind === 'support' ? 'Each file you open is recorded with your name.' : 'You can look, but not change, run or download anything. The files you open are recorded.'}
      </p>
      {data.note && (
        <p className="shared__note">
          <strong>{data.kind === 'support' ? 'Reason:' : 'Message:'}</strong> {data.note}
        </p>
      )}
      {data.kind === 'support' && <SupportActions view={data} />}
      {data.state === 'ready' ? <Work id={id} /> : <Waiting view={data} reload={reload} />}
    </main>
  )
}

function SupportActions({ view }: { view: SharedView }) {
  const navigate = useNavigate()
  const [ending, setEnding] = useState(false)
  const [failed, setFailed] = useState('')
  const end = () => {
    setEnding(true)
    setFailed('')
    sendJSON('DELETE', `/api/shared-with-me/${view.id}`).then(
      () => navigate('/shared'),
      (e: unknown) => {
        setEnding(false)
        setFailed(wordsOf(e, 'Unable to end the support access. Check your connection and try again.'))
      },
    )
  }
  return (
    <>
      <div className="page__actions" data-tour="support-actions">
        {view.opens && (
          <ButtonLink variant="primary" href={`/api/igloos/${view.igloo_id}/open`} target="_blank" rel="noopener noreferrer" data-tour="support-open-workspace">
            Open the workspace
          </ButtonLink>
        )}
        <Button loading={ending} onClick={end} data-tour="support-end">
          End support access
        </Button>
      </div>
      {view.level === 'workspace' && view.state === 'ready' && !view.opens && <p className="notice">The igloo is busy. Its workspace opens again in a moment.</p>}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </>
  )
}

/** Why there are no files yet. Opening a share starts its igloo where that is on, once: one that stops while the page is open is left alone. */
function Waiting({ view, reload }: { view: SharedView; reload: () => void }) {
  const starts = view.state === 'saved' && view.starts
  const [refused, setRefused] = useState('')
  const [asking, setAsking] = useState(false)
  const open = () => {
    setAsking(true)
    setRefused('')
    sendJSON('POST', `/api/shared-with-me/${view.id}/open`).then(reload, (e: unknown) => {
      setAsking(false)
      setRefused(wordsOf(e))
    })
  }
  useEffect(() => {
    if (view.state !== 'saved') setAsking(false)
    else if (starts && !started.has(view.id)) {
      started.add(view.id)
      open()
    }
  }, [view.state])
  if (refused)
    return (
      <ErrorState title="The igloo did not start" onRetry={open}>
        {refused}
      </ErrorState>
    )
  if (starts && !asking)
    return (
      <EmptyState title="The igloo is saved" action={<Button onClick={open}>Start it</Button>}>
        Starting it uses {view.owner_name}’s own limits.
      </EmptyState>
    )
  return (
    <p className="notice" role="status" data-tour="shared-waiting">
      {stateWords(view)}
    </p>
  )
}

/** The shares this page has started since it was loaded. */
const started = new Set<string>()

/** The work folder: its files, or the last commits of a repository in it. */
function Work({ id }: { id: string }) {
  const [params, setParams] = useSearchParams()
  const file = params.get('file') ?? ''
  const commits = params.get('show') === 'commits'
  const root = useLoad(() => readFolder(id, ''))
  const set = (change: (p: URLSearchParams) => void) => {
    const next = new URLSearchParams(window.location.search)
    change(next)
    setParams(next)
  }
  if (root.status === 'loading') return <Skeleton label="Reading the work folder" lines={8} />
  if (root.status === 'error')
    return (
      <ErrorState title="Unable to read the work folder" onRetry={root.retry}>
        {wordsOf(root.error)}
      </ErrorState>
    )
  return (
    <>
      <div className="segmented shared__show" role="group" aria-label="What to look at" data-tour="shared-show">
        <button type="button" aria-pressed={!commits} onClick={() => set((p) => p.delete('show'))}>
          Files
        </button>
        <button type="button" aria-pressed={commits} onClick={() => set((p) => p.set('show', 'commits'))}>
          Commits
        </button>
      </div>
      {commits ? <Commits id={id} folders={root.data.entries.filter((e) => e.kind === 'dir').map((e) => e.name)} first={file.split('/')[0] ?? ''} /> : <Files id={id} root={root.data} file={file} choose={(path) => set((p) => (path ? p.set('file', path) : p.delete('file')))} />}
    </>
  )
}

const readFolder = (id: string, path: string) => getJSON<Folder>(`/api/shared-with-me/${id}/files?path=${encodeURIComponent(path)}`)

function Files({ id, root, file, choose }: { id: string; root: Folder; file: string; choose: (path: string) => void }) {
  // The folders of the file in the address start open; after that the visitor opens and closes them.
  const [open] = useState(() => openFolders(file))
  if (root.entries.length === 0) return <EmptyState title="Nothing to show">The work folder is empty, or all it holds is kept from sharing, such as .env files.</EmptyState>
  return (
    <div className={file ? 'shared__panes shared__panes--file' : 'shared__panes'}>
      <nav className="shared__tree" aria-label="Files" data-tour="shared-tree">
        <Entries id={id} path="" folder={root} file={file} open={open} choose={choose} />
      </nav>
      {file ? <Opened key={file} id={id} path={file} back={() => choose('')} /> : <p className="notice shared__choose">Choose a file to read it.</p>}
    </div>
  )
}

type TreeProps = { id: string; file: string; open: string[]; choose: (path: string) => void }

function Entries({ path, folder, ...tree }: TreeProps & { path: string; folder: Folder }) {
  if (folder.entries.length === 0) return <p className="notice">Empty</p>
  return (
    <>
      <ul>
        {folder.entries.map((e) => {
          const at = path ? `${path}/${e.name}` : e.name
          return (
            <li key={e.name}>
              {e.kind === 'dir' ? (
                <Branch {...tree} path={at} name={e.name} />
              ) : e.kind === 'file' ? (
                <button type="button" aria-current={at === tree.file || undefined} onClick={() => tree.choose(at)}>
                  {e.name}
                </button>
              ) : (
                <span>
                  {e.name} ({e.kind === 'link' ? 'link, not followed' : 'not a file'})
                </span>
              )}
            </li>
          )
        })}
      </ul>
      {folder.truncated && <p className="notice">Only the first 2,000 entries are shown.</p>}
    </>
  )
}

function Branch({ path, name, ...tree }: TreeProps & { path: string; name: string }) {
  const [shown, setShown] = useState(tree.open.includes(path))
  return (
    <>
      <button type="button" className="shared__folder" aria-expanded={shown} onClick={() => setShown(!shown)}>
        <Icon name="chevron" />
        {name}
      </button>
      {shown && <Inside {...tree} path={path} />}
    </>
  )
}

function Inside({ path, ...tree }: TreeProps & { path: string }) {
  const loaded = useLoad(() => readFolder(tree.id, path))
  if (loaded.status === 'loading') return <Skeleton label={`Reading ${path}`} lines={2} />
  if (loaded.status === 'error')
    return (
      <p className="notice notice--error" role="alert">
        {wordsOf(loaded.error)}{' '}
        <Button variant="ghost" onClick={loaded.retry}>
          Try again
        </Button>
      </p>
    )
  return <Entries {...tree} path={path} folder={loaded.data} />
}

function Opened({ id, path, back }: { id: string; path: string; back: () => void }) {
  const loaded = useLoad(() => getJSON<File>(`/api/shared-with-me/${id}/file?path=${encodeURIComponent(path)}`))
  const toFiles = useRef<HTMLButtonElement>(null)
  // On a phone the file takes the tree's place, and with it the button that had the focus.
  useEffect(() => {
    if (toFiles.current?.offsetParent) toFiles.current.focus()
  }, [])
  const pieces = useMemo(() => (loaded.status === 'ready' && !loaded.data.binary ? colourText(loaded.data.text, path) : []), [loaded.status])
  return (
    <section className="shared__file" aria-label={`File ${path}`} data-tour="shared-file">
      <button ref={toFiles} type="button" className="btn btn--ghost shared__back" onClick={back}>
        Back to the files
      </button>
      {loaded.status === 'loading' && <Skeleton label="Reading the file" lines={8} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to read the file" onRetry={loaded.retry}>
          {wordsOf(loaded.error)}
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <figure className="filepreview">
          <figcaption>
            <code>{path}</code> · {sizeText(loaded.data.size)} · Changed <Time at={loaded.data.modified}>{shortTime(new Date(loaded.data.modified))}</Time>
          </figcaption>
          {loaded.data.binary ? (
            <p className="notice">This is a binary file, so only its size and date are shown.</p>
          ) : (
            <pre tabIndex={0} aria-label={`Content of ${path}`}>
              {pieces.map((p, i) =>
                p.kind ? (
                  <span key={i} className={`code--${p.kind}`}>
                    {p.text}
                  </span>
                ) : (
                  p.text
                ),
              )}
            </pre>
          )}
          {loaded.data.truncated && <p className="notice">Only the first 2 MB is shown.</p>}
        </figure>
      )}
    </section>
  )
}

function Commits({ id, folders, first }: { id: string; folders: string[]; first: string }) {
  const [folder, setFolder] = useState(folders.includes(first) ? first : (folders[0] ?? ''))
  if (!folder) return <EmptyState title="No repositories">The work folder has no folders, so there are no commits to show.</EmptyState>
  return (
    <div className="shared__commits" data-tour="shared-commits">
      <Select label="Folder" value={folder} onChange={(e) => setFolder(e.target.value)}>
        {folders.map((f) => (
          <option key={f}>{f}</option>
        ))}
      </Select>
      <CommitList key={folder} id={id} folder={folder} />
    </div>
  )
}

function CommitList({ id, folder }: { id: string; folder: string }) {
  const loaded = useLoad(() => getJSON<Log>(`/api/shared-with-me/${id}/log?path=${encodeURIComponent(folder)}`))
  if (loaded.status === 'loading') return <Skeleton label="Reading the commits" lines={6} />
  if (loaded.status === 'error')
    return loaded.error.status === 404 ? (
      <EmptyState title="No commits here">{`${folder} is not a git repository. Choose another folder.`}</EmptyState>
    ) : (
      <ErrorState title="Unable to read the commits" onRetry={loaded.retry}>
        {wordsOf(loaded.error)}
      </ErrorState>
    )
  if (loaded.data.commits.length === 0) return <EmptyState title="No commits yet">{`Nothing has been committed in ${folder}.`}</EmptyState>
  return (
    <>
      <ol className="rows" aria-label={`Last commits in ${folder}, newest first`}>
        {loaded.data.commits.map((c) => (
          <li key={c.hash}>
            <div className="rows__title rows__long">{c.subject}</div>
            <div className="rows__meta">
              <span>{c.author}</span>
              <Time at={c.at}>{shortTime(new Date(c.at))}</Time>
              <code>{c.hash.slice(0, 8)}</code>
            </div>
          </li>
        ))}
      </ol>
      {loaded.data.commits.length === 20 && <p className="notice">Only the last 20 commits are shown.</p>}
    </>
  )
}
