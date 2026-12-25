import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useLocation } from 'react-router'
import { ApiError, getJSON, sendJSON, type SshKey } from '../api/client'
import { copyText } from '../clipboard'
import type { components } from '../api/schema'
import { Button, Dialog, EmptyState, ErrorState, Icon, Select, Skeleton, StatusBadge, TextField, Time } from '../components'
import { dateFormat } from '../time'
import { stepUp } from './roleDraft'
import { keptKey, keyProblem, lifetimes, newKey, type KeyDraft } from './sshKeyView'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

type Gateway = components['schemas']['SshGateway']
type Loaded = { keys: SshKey[]; allowed: boolean; max: number; gateway?: Gateway }

const day = dateFormat({ dateStyle: 'medium' })
const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })

/** Profile → SSH keys (spec §26.3): the public keys that open the person's igloos to their own editor and terminal. */
export function SshKeys() {
  const { pathname } = useLocation()
  const list = useLoad(() => getJSON<Loaded>('/api/me/ssh-keys'))
  const [kept] = useState(() => keptKey(stepUp.take(sessionStorage, pathname)))
  const [adding, setAdding] = useState(!!kept)
  const [removing, setRemoving] = useState<SshKey>()
  const [done, setDone] = useState('')
  const result = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    if (done) result.current?.focus()
  }, [done])
  const finished = (message: string) => {
    setAdding(false)
    setRemoving(undefined)
    setDone(message)
    list.refresh()
  }

  // The Shell sends a signed-out person to sign in.
  if (list.status === 'error' && list.error.status === 401) return null
  const data = list.status === 'ready' ? list.data : undefined
  const full = !!data && data.keys.length >= data.max
  return (
    <section aria-labelledby="ssh-keys-heading" data-tour="profile-ssh-keys">
      <div className="page__section-header">
        <h2 id="ssh-keys-heading">SSH keys</h2>
        {data?.allowed && (
          <Button variant="primary" icon="plus" onClick={() => setAdding(true)} disabled={full} data-tour="ssh-keys-new">
            Add key
          </Button>
        )}
      </div>
      <p className="page__hint">Public keys that let your own editor or terminal into your igloos, for example VS Code with Remote-SSH.</p>
      {done && (
        <p className="notice" role="status" tabIndex={-1} ref={result}>
          {done}
        </p>
      )}
      {list.status === 'loading' && <Skeleton label="Loading your SSH keys" />}
      {list.status === 'error' && (
        <ErrorState title="Can’t load your SSH keys" onRetry={list.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {data && !data.allowed && (
        <p className="notice" data-tour="ssh-keys-locked">
          <Icon name="lock" /> Your access doesn’t include your own editor. An admin can grant it through a policy with sync.local_ide, which needs file upload and download on.
        </p>
      )}
      {data?.allowed && data.keys.length === 0 && (
        <EmptyState title="No SSH keys yet">
          Make one with <code>ssh-keygen -t ed25519</code> on your computer, then add the file that ends in .pub here.
        </EmptyState>
      )}
      {data && data.keys.length > 0 && (
        <>
          <ul className="rows" aria-labelledby="ssh-keys-heading">
            {data.keys.map((k) => (
              <li key={k.id} className="rows__split">
                <div>
                  <div className="rows__title rows__long">
                    {k.label}
                    {k.expired && <StatusBadge tone="danger">Expired</StatusBadge>}
                  </div>
                  <code className="rows__wrap">{k.fingerprint}</code>
                  <div className="rows__meta">
                    <span>{k.type}</span>
                    <span>
                      {k.expired ? 'Expired' : 'Expires'} <Time at={k.expires_at}>{day.format(new Date(k.expires_at))}</Time>
                    </span>
                    <span>
                      {k.last_used_at ? (
                        <>
                          Last used <Time at={k.last_used_at}>{dateTime.format(new Date(k.last_used_at))}</Time>
                        </>
                      ) : (
                        'Never used'
                      )}
                    </span>
                  </div>
                </div>
                <Button onClick={() => setRemoving(k)} aria-label={`Remove ${k.label}`} data-tour="ssh-keys-remove">
                  Remove
                </Button>
              </li>
            ))}
          </ul>
          {data.allowed && (
            <p className="page__hint">
              {data.keys.length} of {data.max} keys used.{full && ' Remove one to add another.'}
            </p>
          )}
        </>
      )}
      {data?.allowed && <Connect gateway={data.gateway} />}
      {adding && data?.allowed && <AddDialog kept={kept} onClose={() => setAdding(false)} onAdded={(k) => finished(`${k.label} added. It opens your igloos until ${day.format(new Date(k.expires_at))}.`)} />}
      <RemoveDialog sshKey={removing} onClose={() => setRemoving(undefined)} onRemoved={(label) => finished(`${label} removed. Its sessions close within seconds.`)} />
    </section>
  )
}

/** What to put on the person's computer, ready to copy (spec §26.3). */
function Connect({ gateway: g }: { gateway?: Gateway }) {
  return (
    <div className="page__form" data-tour="ssh-keys-connect">
      <h3>Connect</h3>
      {!g ? (
        <p className="notice">Iglu’s SSH gateway is not running, so your keys can’t connect now. Ask an admin to turn it on.</p>
      ) : g.igloos.length === 0 ? (
        <p>None of your igloos takes your own editor yet. Open an igloo’s settings and turn on Local editor.</p>
      ) : (
        <>
          <p>
            Add these lines to <code>~/.ssh/config</code>, and change <code>IdentityFile</code> if your key is in another file. Then run <code>{`ssh iglu-${g.igloos[0]}`}</code>, or pick the igloo in VS Code’s Remote-SSH.
          </p>
          <Snippet name="SSH config" text={g.config} />
          <p>
            Add this line to <code>~/.ssh/known_hosts</code>, so your computer knows it reached Iglu. Without it, check that ssh shows <code className="rows__wrap">{g.fingerprint}</code> the first time.
          </p>
          <Snippet name="known hosts line" text={g.known_host} />
        </>
      )}
    </div>
  )
}

export function Snippet({ name, text }: { name: string; text: string }) {
  const [said, setSaid] = useState('')
  const copy = () =>
    copyText(text).then(
      () => setSaid('Copied.'),
      () => setSaid('Your browser did not allow copying. Select the text instead.'),
    )
  return (
    <div className="filepreview">
      <pre tabIndex={0} aria-label={name}>
        {text}
      </pre>
      <div className="page__actions">
        <Button onClick={copy} aria-label={`Copy the ${name}`}>
          Copy
        </Button>
        <span role="status">{said}</span>
      </div>
    </div>
  )
}

function AddDialog({ kept, onClose, onAdded }: { kept?: KeyDraft; onClose: () => void; onAdded: (k: SshKey) => void }) {
  const formId = useId()
  const [draft, setDraft] = useState(kept ?? newKey)
  const [checked, setChecked] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const edit = (patch: Partial<KeyDraft>) => {
    setDraft({ ...draft, ...patch })
    setError(undefined)
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (keyProblem(draft.public_key)) return
    setSaving(true)
    setError(undefined)
    sendJSON<SshKey>('POST', '/api/me/ssh-keys', { ...draft, expires_in_days: Number(draft.expires_in_days) }).then(onAdded, (err: unknown) => {
      const failure = err instanceof ApiError ? err : new ApiError(0)
      setSaving(false)
      if (failure.code === 'step_up_required') setAskSignIn(true)
      else setError(failure)
    })
  }
  return (
    <>
      <Dialog
        open={!askSignIn}
        onClose={onClose}
        title="Add an SSH key"
        footer={
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button type="submit" form={formId} variant="primary" loading={saving} data-tour="ssh-keys-save">
              Add key
            </Button>
          </>
        }
      >
        <form id={formId} className="page__form" onSubmit={submit} noValidate>
          {error && !field && (
            <p className="notice notice--error" role="alert">
              {error.detail || 'Unable to add the key. Check your connection and try again.'}
            </p>
          )}
          <TextField
            label="Public key"
            value={draft.public_key}
            onChange={(e) => edit({ public_key: e.target.value })}
            autoComplete="off"
            spellCheck={false}
            placeholder="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5… you@laptop"
            help="The line in your .pub file, such as ~/.ssh/id_ed25519.pub. Ed25519 or ECDSA."
            error={(checked && keyProblem(draft.public_key)) || failed('public_key')}
            data-tour="ssh-keys-public-key"
          />
          <TextField
            label="Label"
            value={draft.label}
            onChange={(e) => edit({ label: e.target.value })}
            maxLength={100}
            autoComplete="off"
            placeholder="Work laptop"
            help="Which computer it is on. Empty uses the comment in the key."
            error={failed('label')}
            data-tour="ssh-keys-label"
          />
          <Select label="Expires after" value={draft.expires_in_days} onChange={(e) => edit({ expires_in_days: e.target.value })} error={failed('expires_in_days')} data-tour="ssh-keys-expiry">
            {lifetimes.map((d) => (
              <option key={d} value={d}>
                {d} days
              </option>
            ))}
          </Select>
        </form>
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </>
  )
}

function RemoveDialog({ sshKey, onClose, onRemoved }: { sshKey?: SshKey; onClose: () => void; onRemoved: (label: string) => void }) {
  const [working, setWorking] = useState(false)
  const [failed, setFailed] = useState(false)
  const remove = () => {
    if (!sshKey) return
    setWorking(true)
    setFailed(false)
    sendJSON('DELETE', `/api/me/ssh-keys/${sshKey.id}`).then(
      () => {
        setWorking(false)
        onRemoved(sshKey.label)
      },
      () => {
        setWorking(false)
        setFailed(true)
      },
    )
  }
  return (
    <Dialog
      open={!!sshKey}
      onClose={onClose}
      title={`Remove ${sshKey?.label ?? 'key'}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={remove} loading={working} data-tour="ssh-keys-confirm-remove">
            Remove key
          </Button>
        </>
      }
    >
      <p>Sessions open with this key close within seconds, and the computer that holds it can no longer connect.</p>
      {failed && (
        <p className="notice notice--error" role="alert">
          Unable to remove the key. Check your connection and try again.
        </p>
      )}
    </Dialog>
  )
}
