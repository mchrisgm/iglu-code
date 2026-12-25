import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, EmptyState, ErrorState, Icon, Select, Skeleton, TextField } from '../components'
import { providerName, repoKey, useRepos } from './Repositories'
import { useLoad } from './useLoad'

type Choice = components['schemas']['Dotfiles']
type Loaded = { allowed: boolean; default_script: string; dotfiles?: Choice }

const path = '/api/me/dotfiles'

/** Profile → Dotfiles (spec §26.2): the repository each new igloo sets the person's shell up from. */
export function Dotfiles() {
  const mine = useLoad(() => getJSON<Loaded>(path))
  const [choosing, setChoosing] = useState(false)
  const [removing, setRemoving] = useState(false)
  const [failed, setFailed] = useState(false)
  const [done, setDone] = useState('')
  const result = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    if (done) result.current?.focus()
  }, [done])

  // The Shell sends a signed-out person to sign in.
  if (mine.status === 'error' && mine.error.status === 401) return null
  const data = mine.status === 'ready' ? mine.data : undefined
  const chosen = data?.dotfiles
  const finished = (message: string) => {
    setChoosing(false)
    setRemoving(false)
    setDone(message)
    mine.refresh()
  }
  const remove = () => {
    setRemoving(true)
    setFailed(false)
    sendJSON('DELETE', path).then(
      () => finished('Dotfiles removed. New igloos start without them.'),
      () => {
        setRemoving(false)
        setFailed(true)
      },
    )
  }
  return (
    <section aria-labelledby="dotfiles-heading" data-tour="profile-dotfiles">
      <h2 id="dotfiles-heading">Dotfiles</h2>
      <p className="page__hint">
        A repository with your shell, Git and editor files. Iglu clones it to <code>~/.dotfiles</code> in each new igloo and runs its script as you, with your own rights only. Without a script it links .bashrc,
        .gitconfig, .vimrc and .tmux.conf.
      </p>
      {done && (
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {done}
        </p>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          Unable to remove your dotfiles. Check your connection and try again.
        </p>
      )}
      {mine.status === 'loading' && <Skeleton label="Loading your dotfiles" />}
      {mine.status === 'error' && (
        <ErrorState title="Can’t load your dotfiles" onRetry={mine.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {data && !data.allowed && (
        <p className="notice" data-tour="dotfiles-locked">
          <Icon name="lock" /> Your access doesn’t include dotfiles. An admin can grant it through a policy with sync.dotfiles.
        </p>
      )}
      {data?.allowed && !chosen && (
        <EmptyState
          title="No dotfiles repository"
          action={
            <Button variant="primary" onClick={() => setChoosing(true)} data-tour="dotfiles-choose">
              Choose a repository
            </Button>
          }
        >
          Pick one of the repositories you can clone. It is applied to the igloos you make from then on.
        </EmptyState>
      )}
      {data && chosen && (
        <ul className="rows" aria-labelledby="dotfiles-heading">
          <li className="rows__split">
            <div>
              <div className="rows__title rows__long">{chosen.repo}</div>
              <div className="rows__meta">
                <span>{providerName[chosen.provider] ?? chosen.provider}</span>
                <span className="rows__long">Runs {chosen.script} if it is there</span>
              </div>
            </div>
            <div className="page__actions">
              {data.allowed && (
                <Button onClick={() => setChoosing(true)} aria-label="Change your dotfiles repository" data-tour="dotfiles-change">
                  Change
                </Button>
              )}
              <Button onClick={remove} loading={removing} aria-label="Remove your dotfiles repository" data-tour="dotfiles-remove">
                Remove
              </Button>
            </div>
          </li>
        </ul>
      )}
      {choosing && data?.allowed && (
        <ChooseDialog now={chosen} defaultScript={data.default_script} onClose={() => setChoosing(false)} onSaved={(repo) => finished(`${repo} saved. Igloos you make from now on get it.`)} />
      )}
    </section>
  )
}

function ChooseDialog({ now, defaultScript, onClose, onSaved }: { now?: Choice; defaultScript: string; onClose: () => void; onSaved: (repo: string) => void }) {
  const formId = useId()
  const { list, refresh, refreshing } = useRepos()
  const [key, setKey] = useState(now ? repoKey(now) : '')
  const [script, setScript] = useState(now?.script ?? defaultScript)
  const [checked, setChecked] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const repos = list.status === 'ready' ? list.repos : []
  const repo = repos.find((r) => repoKey(r) === key)
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (!repo) return
    setSaving(true)
    setError(undefined)
    sendJSON('PUT', path, { provider: repo.provider, repo: repo.full_name, script: script.trim() }).then(
      () => onSaved(repo.full_name),
      (err: unknown) => {
        setSaving(false)
        setError(err instanceof ApiError ? err : new ApiError(0))
      },
    )
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title="Choose your dotfiles repository"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={saving} disabled={repos.length === 0} data-tour="dotfiles-save">
            Save
          </Button>
        </>
      }
    >
      {list.status === 'loading' && <Skeleton label="Loading your repositories" lines={2} />}
      {list.status === 'error' && <p className="notice notice--error">Unable to list your repositories. Close this and try again.</p>}
      {list.status === 'ready' && (
        <form id={formId} className="page__form" onSubmit={submit} noValidate>
          {error && !field && (
            <p className="notice notice--error" role="alert">
              {(error.status && error.detail) || 'Unable to save. Check your connection and try again.'}
            </p>
          )}
          {list.problems.map((p) => (
            <p key={p.provider} className="notice">
              {providerName[p.provider] ?? p.provider}: {p.message}
            </p>
          ))}
          {repos.length === 0 ? (
            <p className="page__hint">There are no repositories you can clone. Link an account under Linked accounts, or make a repository there first.</p>
          ) : (
            <>
              <Select
                label="Repository"
                value={repo ? key : ''}
                onChange={(e) => {
                  setKey(e.target.value)
                  setError(undefined)
                }}
                error={(checked && !repo && 'Choose a repository.') || (field === 'repo' && error?.detail) || undefined}
                data-tour="dotfiles-repo"
              >
                <option value="">Choose a repository</option>
                {[...new Set(repos.map((r) => r.provider))].map((p) => (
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
              <TextField
                label="Script"
                value={script}
                onChange={(e) => {
                  setScript(e.target.value)
                  setError(undefined)
                }}
                maxLength={500}
                autoComplete="off"
                spellCheck={false}
                help={`A path inside the repository. It may run for 5 minutes. Empty uses ${defaultScript}. A Windows igloo runs the script of the same name that ends in .ps1, if there is one.`}
                error={field === 'script' ? error?.detail : undefined}
                data-tour="dotfiles-script"
              />
            </>
          )}
          <div>
            <Button variant="ghost" loading={refreshing} onClick={refresh}>
              Refresh list
            </Button>
          </div>
        </form>
      )}
    </Dialog>
  )
}
