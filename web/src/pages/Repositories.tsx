import { useEffect, useState } from 'react'
import { getJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Checkbox, Select, Skeleton, TextField } from '../components'
import { reposPath } from './projectView'
import './new-igloo.css'

type Repo = components['schemas']['Repo']
type Clone = components['schemas']['CloneRequest']
export type Row = Clone & { id: number }
export type PickedRepo = { provider: Clone['provider']; full_name: string; branch?: string }

export const maxRepos = 10

type RepoList = { status: 'loading' } | { status: 'error' } | { status: 'ready'; repos: Repo[]; problems: { provider: string; message: string }[] }

/** The person's repositories; read again when after changes, such as a repository just made. */
export function useRepos(after?: string) {
  const [list, setList] = useState<RepoList>({ status: 'loading' })
  const [asked, setAsked] = useState(0)
  const [refreshing, setRefreshing] = useState(false)
  useEffect(() => {
    getJSON<{ repos: Repo[]; problems: { provider: string; message: string }[] }>(reposPath(asked > 0))
      .then(
        (r) => setList({ status: 'ready', ...r }),
        // A refresh that fails keeps the list already shown.
        () => setList((had) => (had.status === 'ready' ? had : { status: 'error' })),
      )
      .finally(() => setRefreshing(false))
  }, [after, asked])
  const refresh = () => {
    setRefreshing(true)
    setAsked((n) => n + 1)
  }
  return { list, refresh, refreshing }
}

export const providerName: Record<string, string> = { github: 'GitHub', azure_devops: 'Azure DevOps' }
export const repoKey = (r: { provider: string; full_name?: string; repo?: string }) => `${r.provider} ${r.full_name ?? r.repo}`

/** The repositories to clone, each with its branch (spec §6, §10). */
export function Repositories({
  repos,
  refresh,
  refreshing,
  rows,
  onRows,
  max = maxRepos,
}: {
  repos: RepoList
  refresh: () => void
  refreshing: boolean
  rows: Row[]
  onRows: (rows: Row[]) => void
  max?: number
}) {
  if (repos.status === 'loading') return <Skeleton label="Loading your repositories" lines={2} />
  if (repos.status === 'error')
    return <p className="notice notice--error">Unable to list your repositories. Check your connection, or start from a blank workspace.</p>
  const set = (id: number, part: Partial<Clone>) => onRows(rows.map((r) => (r.id === id ? { ...r, ...part } : r)))
  return (
    <fieldset className="new-igloo__group" data-tour="new-igloo-repos">
      <legend>Repositories</legend>
      <div>
        <Button variant="ghost" loading={refreshing} onClick={refresh}>
          Refresh list
        </Button>
      </div>
      {repos.problems.map((p) => (
        <p key={p.provider} className="notice">
          {providerName[p.provider] ?? p.provider}: {p.message}
        </p>
      ))}
      {repos.repos.length === 0 ? (
        <p className="page__hint">No repositories you may clone. Start from a blank workspace instead.</p>
      ) : (
        rows.map((row, at) => (
          <RepoRow
            key={row.id}
            n={at + 1}
            row={row}
            repos={repos.repos}
            onChange={(part) => set(row.id, part)}
            onRemove={rows.length > 1 ? () => onRows(rows.filter((r) => r.id !== row.id)) : undefined}
          />
        ))
      )}
      {repos.repos.length > 0 && rows.length < max && (
        <div>
          <Button icon="plus" onClick={() => onRows([...rows, { id: Math.max(...rows.map((r) => r.id)) + 1, provider: 'github', repo: '' }])}>
            Add another repository
          </Button>
        </div>
      )}
    </fieldset>
  )
}

function RepoRow({
  n,
  row,
  repos,
  onChange,
  onRemove,
}: {
  n: number
  row: Row
  repos: Repo[]
  onChange: (part: Partial<Clone>) => void
  onRemove?: () => void
}) {
  const [branches, setBranches] = useState<string[] | 'loading' | 'error'>()
  const chosen = repos.find((r) => row.repo && repoKey(r) === repoKey(row))
  useEffect(() => {
    if (!chosen) return setBranches(undefined)
    setBranches('loading')
    const q = new URLSearchParams({ provider: chosen.provider, repo: chosen.full_name })
    let current = true
    getJSON<{ branches: string[] }>(`/api/repos/branches?${q}`).then(
      (r) => current && setBranches(r.branches),
      () => current && setBranches('error'),
    )
    return () => {
      current = false
    }
  }, [chosen?.provider, chosen?.full_name])
  const providers = [...new Set(repos.map((r) => r.provider))]
  const label = n === 1 ? 'Repository' : `Repository ${n}`
  return (
    <div className="new-igloo__repo">
      <Select
        label={label}
        value={chosen ? repoKey(chosen) : ''}
        onChange={(e) => {
          const r = repos.find((x) => repoKey(x) === e.target.value)
          onChange(r ? { provider: r.provider, repo: r.full_name, branch: undefined, ref: undefined } : { repo: '' })
        }}
        data-tour="new-igloo-repo"
      >
        <option value="">Choose a repository</option>
        {providers.map((p) => (
          <optgroup key={p} label={providerName[p] ?? p}>
            {repos
              .filter((r) => r.provider === p)
              .map((r) => (
                <option key={repoKey(r)} value={repoKey(r)}>
                  {r.full_name}
                </option>
              ))}
          </optgroup>
        ))}
      </Select>
      {chosen && (
        <Select
          label={n === 1 ? 'Branch' : `Branch ${n}`}
          value={row.branch ?? chosen.default_branch}
          disabled={!Array.isArray(branches)}
          onChange={(e) => onChange({ branch: e.target.value === chosen.default_branch ? undefined : e.target.value })}
          help={branches === 'error' ? 'Unable to list its branches; its default branch is cloned.' : undefined}
        >
          {(Array.isArray(branches) ? branches : [chosen.default_branch]).map((b) => (
            <option key={b} value={b}>
              {b === chosen.default_branch ? `${b} (default)` : b}
            </option>
          ))}
        </Select>
      )}
      {chosen && (
        <TextField
          label={n === 1 ? 'Ref (optional)' : `Ref ${n} (optional)`}
          help="A commit, tag or ref such as refs/pull/12/head, checked out after the clone."
          value={row.ref ?? ''}
          maxLength={250}
          onChange={(e) => onChange({ ref: e.target.value.trim() || undefined })}
        />
      )}
      {chosen && (
        <Checkbox
          label="Latest commit only"
          note="A shallow clone, quicker for large repositories."
          checked={row.shallow === true}
          onChange={(e) => onChange({ shallow: e.target.checked || undefined })}
        />
      )}
      {onRemove && (
        <div>
          <Button variant="ghost" onClick={onRemove} aria-label={`Remove ${label.toLowerCase()}`}>
            Remove
          </Button>
        </div>
      )}
    </div>
  )
}
