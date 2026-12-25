import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { ApiError, getJSON, sendOnce } from '../api/client'
import type { components } from '../api/schema'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { SwitchedOff, useAtHome } from './atHome'
import { canClone } from './iglooPageView'
import type { Igloo } from './iglooView'
import { providerName, useRepos, type PickedRepo } from './Repositories'
import { forkNote, type PickedPR, type Pull } from './prView'
import { filterRepos } from './reposView'
import { useLoad } from './useLoad'
import { useMicrosoft } from './useMicrosoft'
import './igloo-page.css'

type Repo = components['schemas']['Repo']
const providers = ['azure_devops', 'github'] as const

/** Repos (spec §29): what you may clone, by provider, to open in a new igloo or clone into a running one, and their open pull requests (§11.2). */
export function ReposPage() {
  const { list, refresh, refreshing } = useRepos()
  const microsoft = useMicrosoft()
  const atHome = useAtHome()
  const [provider, setProvider] = useState<(typeof providers)[number]>('github')
  const [q, setQ] = useState('')
  const [pushOnly, setPushOnly] = useState(false)
  const [into, setInto] = useState<PickedRepo>()
  const [started, setStarted] = useState('')
  const navigate = useNavigate()
  const openIn = (repo: PickedRepo) => navigate('/', { state: { newIgloo: true, repo } })
  const openPR = (pr: PickedPR) => navigate('/', { state: { newIgloo: true, pr } })
  const shown = list.status === 'ready' ? filterRepos(list.repos, provider, q, pushOnly) : []
  const problem = list.status === 'ready' ? list.problems.find((p) => p.provider === provider) : undefined
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Repos</h1>
        <Button variant="ghost" loading={refreshing} onClick={refresh} data-tour="repos-refresh">
          Refresh
        </Button>
      </div>
      {microsoft && (
        <div className="segmented" role="group" aria-label="Provider" data-tour="repos-providers">
          {providers.map((p) => (
            <button key={p} type="button" aria-pressed={provider === p} onClick={() => setProvider(p)}>
              {providerName[p]}
            </button>
          ))}
        </div>
      )}
      <div className="filters" role="search" aria-label="Filter repositories">
        <TextField label="Search" type="search" value={q} onChange={(e) => setQ(e.target.value)} data-tour="repos-search" />
        <Checkbox label="Only ones I can push to" checked={pushOnly} onChange={(e) => setPushOnly(e.target.checked)} />
      </div>
      {started && <p role="status">{`Cloning ${started}. Its card on the Dashboard shows how it is going.`}</p>}
      {problem && (
        <p className="notice" role="status">
          {problem.message} {atHome ? <Link to="/home-settings/github">Open the GitHub settings</Link> : <Link to="/profile">Open your profile</Link>}
        </p>
      )}
      {list.status === 'loading' && <Skeleton label="Loading repositories" lines={5} />}
      {list.status === 'error' && (
        <ErrorState title="Unable to load repositories" onRetry={refresh}>
          Check your connection and try again.
        </ErrorState>
      )}
      {list.status === 'ready' && shown.length === 0 && !problem && (
        <EmptyState title="No repositories">{q || pushOnly ? 'Nothing matches. Change the search or the filter.' : `You have none to clone from ${providerName[provider]}.`}</EmptyState>
      )}
      {shown.length > 0 && (
        <ul className="rows" aria-label={`${providerName[provider]} repositories`} data-tour="repos-list">
          {shown.map((r) => (
            <RepoRow key={r.full_name} repo={r} onOpen={openIn} onClone={setInto} onOpenPR={openPR} />
          ))}
        </ul>
      )}
      {into && (
        <CloneInto
          repo={into}
          onClose={() => setInto(undefined)}
          onStarted={() => {
            setStarted(into.full_name)
            setInto(undefined)
          }}
        />
      )}
    </main>
  )
}

function RepoRow({ repo, onOpen, onClone, onOpenPR }: { repo: Repo; onOpen: (r: PickedRepo) => void; onClone: (r: PickedRepo) => void; onOpenPR: (pr: PickedPR) => void }) {
  const [open, setOpen] = useState(false)
  const [branches, setBranches] = useState<string[] | 'error'>()
  const [pulls, setPulls] = useState(false)
  const picked = { provider: repo.provider, full_name: repo.full_name }
  const toggle = () => {
    setOpen(!open)
    if (open || Array.isArray(branches)) return
    setBranches(undefined)
    getJSON<{ branches: string[] }>(`/api/repos/branches?${new URLSearchParams({ provider: repo.provider, repo: repo.full_name })}`).then(
      (r) => setBranches(r.branches),
      () => setBranches('error'),
    )
  }
  const actions = (branch: string | undefined, of: string) => (
    <div className="page__actions">
      <Button variant="ghost" aria-label={`Open ${of} in a new igloo`} onClick={() => onOpen({ ...picked, branch })}>
        Open in new igloo
      </Button>
      <Button variant="ghost" aria-label={`Clone ${of} into an igloo`} onClick={() => onClone({ ...picked, branch })}>
        Clone into…
      </Button>
    </div>
  )
  return (
    <li>
      <div className="rows__title">
        <a href={repo.web_url} target="_blank" rel="noopener noreferrer">
          {repo.full_name}
        </a>
        {repo.private && <StatusBadge tone="neutral">Private</StatusBadge>}
        {repo.trusted_config && <StatusBadge tone="info">Trusted repo config</StatusBadge>}
      </div>
      <div className="page__actions">
        <Button variant="ghost" aria-expanded={open} aria-label={`Branches of ${repo.full_name}`} onClick={toggle}>
          Branches
        </Button>
        <Button variant="ghost" aria-expanded={pulls} aria-label={`Pull requests of ${repo.full_name}`} onClick={() => setPulls(!pulls)} data-tour="repo-pulls">
          Pull requests
        </Button>
        {actions(undefined, repo.full_name)}
      </div>
      {open &&
        (branches === undefined ? (
          <Skeleton label={`Loading the branches of ${repo.full_name}`} lines={2} />
        ) : branches === 'error' ? (
          <p role="alert">The branches could not be listed. Close and open again to retry.</p>
        ) : (
          <ul className="rows" aria-label={`Branches of ${repo.full_name}`}>
            {branches.map((b) => (
              <li key={b} className="rows__split">
                <span>{b === repo.default_branch ? `${b} (default)` : b}</span>
                {actions(b === repo.default_branch ? undefined : b, `${repo.full_name} at ${b}`)}
              </li>
            ))}
          </ul>
        ))}
      {pulls && <Pulls repo={repo} onOpen={onOpenPR} />}
    </li>
  )
}

const checks = { passed: ['success', 'Checks passed'], failed: ['danger', 'Checks failed'], running: ['info', 'Checks running'] } as const

/** A repository's open pull requests (spec §11.2), read each time they are shown. */
function Pulls({ repo, onOpen }: { repo: Repo; onOpen: (pr: PickedPR) => void }) {
  const atHome = useAtHome()
  const loaded = useLoad(() => getJSON<{ may_open: boolean; forks: boolean; pulls: Pull[] }>(`/api/repos/pulls?${new URLSearchParams({ provider: repo.provider, repo: repo.full_name })}`))
  if (loaded.status === 'loading') return <Skeleton label={`Loading the pull requests of ${repo.full_name}`} lines={2} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to load the pull requests" onRetry={loaded.retry}>
        {loaded.error.detail || 'Check your connection and try again.'}
      </ErrorState>
    )
  const { may_open, forks, pulls } = loaded.data
  if (pulls.length === 0) return <p className="page__hint">No open pull requests.</p>
  return (
    <>
      {!may_open && (
        <p className="page__hint">
          {atHome ? (
            <SwitchedOff feature="GitHub" />
          ) : (
            <>
              You can’t open pull requests in igloos yet. On <Link to="/profile">your profile</Link>, request access to both Pull request igloos and Pull request igloos per person.
            </>
          )}
        </p>
      )}
      <ul className="rows" aria-label={`Pull requests of ${repo.full_name}`} data-tour="repo-pull-list">
        {pulls.map(({ number, title, url, source_branch, fork, ...p }) => (
          <li key={number} className="rows__split">
            <div>
              <div className="rows__title">
                <a className="rows__long" href={url} target="_blank" rel="noopener noreferrer">
                  {title}
                </a>
                {p.draft && <StatusBadge tone="neutral">Draft</StatusBadge>}
                {p.checks && <StatusBadge tone={checks[p.checks][0]}>{checks[p.checks][1]}</StatusBadge>}
              </div>
              <div className="rows__meta">
                <span>
                  #{number} by {p.author}
                </span>
                <span className="rows__long">
                  {source_branch} into {p.target_branch}
                </span>
                {fork && <span className="rows__long">{forkNote(fork, forks)}</span>}
              </div>
            </div>
            {may_open && (!fork || forks) && (
              <Button
                aria-label={`Open PR in igloo: #${number} of ${repo.full_name}`}
                onClick={() => onOpen({ provider: repo.provider, repo: repo.full_name, number, title, url, source_branch, fork })}
                data-tour="repo-pull-open"
              >
                Open PR in igloo
              </Button>
            )}
          </li>
        ))}
      </ul>
    </>
  )
}

function CloneInto({ repo, onClose, onStarted }: { repo: PickedRepo; onClose: () => void; onStarted: () => void }) {
  const loaded = useLoad(() => getJSON<{ igloos: Igloo[] }>('/api/igloos'))
  const running = loaded.status === 'ready' ? loaded.data.igloos.filter((i) => canClone(i.status, true)) : []
  const [chosen, setChosen] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const [sendClone] = useState(sendOnce)
  const id = chosen || running[0]?.id
  const send = () => {
    setSending(true)
    setProblem('')
    sendClone<Igloo>('POST', `/api/igloos/${id}/clone`, { provider: repo.provider, repo: repo.full_name, branch: repo.branch }).then(onStarted, (e: unknown) => {
      setSending(false)
      setProblem((e instanceof ApiError && e.status && e.detail) || 'Unable to clone. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Clone ${repo.full_name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={sending} disabled={!id} onClick={send}>
            Clone
          </Button>
        </>
      }
    >
      {loaded.status === 'loading' && <Skeleton label="Loading your igloos" lines={2} />}
      {loaded.status === 'error' && <p role="alert">Unable to load your igloos. Close this and try again.</p>}
      {loaded.status === 'ready' &&
        (running.length === 0 ? (
          <p>You have no running igloo. Start one, or use “Open in new igloo”.</p>
        ) : (
          <Select label="Into" value={id} onChange={(e) => setChosen(e.target.value)}>
            {running.map((i) => (
              <option key={i.id} value={i.id}>
                {i.name}
              </option>
            ))}
          </Select>
        ))}
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}
