import { useEffect, useState } from 'react'
import { getJSON } from '../api/client'
import { Button, Checkbox } from '../components'
import { line } from './hostingView'
import { problemText, refusals, type Refused, type RepoConfig } from './repoSetupView'

type Repo = { provider: string; repo: string; branch?: string; ref?: string }
export type RepoFile = { status: 'none' } | { status: 'loading' } | { status: 'error' } | { status: 'ready'; config: RepoConfig }

/** How long after the last change to the repository, branch or ref its file is read. */
const readAfter = 300

/** The settings file of the repository to be cloned (spec §11.1), read again when the repository or its branch changes. */
export function useRepoFile(repo?: Repo): [RepoFile, () => void] {
  const [file, setFile] = useState<RepoFile>({ status: 'none' })
  const [asked, setAsked] = useState(0)
  const at = repo?.ref ?? repo?.branch
  useEffect(() => {
    if (!repo) return setFile({ status: 'none' })
    setFile({ status: 'loading' })
    let current = true
    const timer = setTimeout(() => {
      getJSON<RepoConfig>(`/api/source/${repo.provider}/repo-config?${new URLSearchParams({ repo: repo.repo, ...(at && { ref: at }) })}`).then(
        (config) => current && setFile({ status: 'ready', config }),
        () => current && setFile({ status: 'error' }),
      )
    }, readAfter)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [repo?.provider, repo?.repo, at, asked])
  return [file, () => setAsked((n) => n + 1)]
}

type Props = {
  file: RepoFile
  repo?: string
  used: boolean
  onUse: (on: boolean) => void
  onRetry: () => void
  /** The igloo is a Windows one, which runs no setup steps. */
  windows: boolean
  /** A setting's name, and whether the person may ask for more of it. */
  settingOf: (field: string) => { label: string; askable: boolean }
  onAsk: (r: Refused) => void
}

/** What the first repository's own file asks for (spec §11.1): used, not trusted, or wrong, and what the person may not have. */
export function RepoFilePanel({ file, repo, used, onUse, onRetry, windows, settingOf, onAsk }: Props) {
  if (file.status === 'none') return null
  if (file.status === 'loading')
    return (
      <p className="page__hint" role="status">
        Looking for a settings file in {repo}…
      </p>
    )
  if (file.status === 'error')
    return (
      <p className="notice" role="status">
        Unable to look for a settings file in {repo}. You can make the igloo without it.{' '}
        <Button variant="ghost" onClick={onRetry}>
          Look again
        </Button>
      </p>
    )
  const c = file.config
  if (!c.found) return null
  if (!c.trusted)
    return (
      <p className="notice" data-tour="new-igloo-repo-file">
        <strong>{c.file}</strong> found but not trusted, so Iglu ignores it. An admin decides which repositories may set up igloos.
      </p>
    )
  if (c.errors.length > 0)
    return (
      <div className="notice notice--error" role="alert" data-tour="new-igloo-repo-file">
        <p>
          <strong>{c.file}</strong> has mistakes, so the igloo is made without it:
        </p>
        <Problems list={c.errors} />
      </div>
    )
  const refused = refusals(c.refused)
  const env = Object.entries(c.env)
  const offers = [c.sites.length && `${c.sites.length} ${c.sites.length === 1 ? 'site' : 'sites'}`, c.jobs.length && `${c.jobs.length} ${c.jobs.length === 1 ? 'job' : 'jobs'}`].filter(Boolean)
  return (
    <section className="repo-file" aria-label={`What ${c.file} asks for`} data-tour="new-igloo-repo-file">
      <Checkbox
        label={`Use this repository’s ${c.file}`}
        note="What it asks for becomes the default below. You can change each setting."
        checked={used}
        onChange={(e) => onUse(e.target.checked)}
      />
      {used && windows && c.steps.length > 0 && <p className="page__hint">Its setup steps are for Linux igloos, so none will run in Windows.</p>}
      {used && !windows && c.steps.length > 0 && (
        <details>
          <summary>
            Runs {c.steps.length} setup {c.steps.length === 1 ? 'step' : 'steps'} after the clone
          </summary>
          <ol>
            {c.steps.map((s, i) => (
              <li key={i}>
                {s.name} <code>{line(s.run)}</code> <span className="repo-file__note">up to {s.timeout_minutes} min</span>
              </li>
            ))}
          </ol>
        </details>
      )}
      {used && env.length > 0 && (
        <details>
          <summary>
            Sets {env.length} environment {env.length === 1 ? 'variable' : 'variables'}
          </summary>
          <ul>
            {env.map(([k, v]) => (
              <li key={k}>
                <code>
                  {k}={v}
                </code>
              </li>
            ))}
          </ul>
        </details>
      )}
      {used && c.extensions.length > 0 && (
        <details>
          <summary>
            Installs {c.extensions.length} editor {c.extensions.length === 1 ? 'extension' : 'extensions'}
          </summary>
          <ul>
            {c.extensions.map((x) => (
              <li key={x}>
                <code>{x}</code>
              </li>
            ))}
          </ul>
        </details>
      )}
      {used && offers.length > 0 && <p>Suggests {offers.join(' and ')}. You find them on the igloo’s page, and nothing is shared or scheduled until you add it.</p>}
      {used && refused.length > 0 && (
        <>
          <h4>Requested by repo, not available to you</h4>
          <ul className="repo-file__refused">
            {refused.map((r) => {
              const { label, askable } = settingOf(r.field)
              return (
                <li key={r.field}>
                  <span>
                    <strong>{label}:</strong> {r.values.join(', ')}. {r.messages.join(' ')}
                    {r.field === 'data' && ' See Data below for what you can ask for.'}
                  </span>
                  {askable && (
                    <Button variant="ghost" icon="lock" aria-label={`Request access to ${label}`} onClick={() => onAsk(r)}>
                      Request access
                    </Button>
                  )}
                </li>
              )
            })}
          </ul>
        </>
      )}
      {(c.warnings.length > 0 || c.ignored.length > 0) && (
        <details>
          <summary>Iglu ignores some of it</summary>
          <Problems list={c.warnings} />
          {c.ignored.length > 0 && <p>Keys Iglu does not use: {c.ignored.join(', ')}.</p>}
        </details>
      )}
    </section>
  )
}

const Problems = ({ list }: { list: RepoConfig['errors'] }) =>
  list.length > 0 && (
    <ul>
      {list.map((p, i) => (
        <li key={i}>{problemText(p)}</li>
      ))}
    </ul>
  )
