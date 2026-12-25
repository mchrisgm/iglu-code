import { useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Dialog, ErrorState, Skeleton } from '../components'
import { GitHubToken } from './FirstStartPages'
import type { HomeSettings, ProxmoxLook } from './homeView'
import { Outcome } from './HomePasscode'
import { ProxmoxFields, useProxmox, type Typed } from './ProxmoxServer'
import { useLoad } from './useLoad'

const said = (e: unknown) => (e instanceof ApiError && e.detail ? e.detail : 'Iglu did not answer. Check your connection and try again.')

function useHome() {
  const loaded = useLoad(() => getJSON<HomeSettings>('/api/home'))
  const waiting =
    loaded.status === 'loading' ? (
      <Skeleton label="Loading the connection" lines={4} />
    ) : loaded.status === 'error' ? (
      <ErrorState title="Unable to load the connection" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    ) : undefined
  return { home: loaded.status === 'ready' ? loaded.data : undefined, waiting, refresh: loaded.refresh }
}

/** Home settings, Proxmox: the server that igloos run on. */
export function ProxmoxSettings() {
  const { home, waiting, refresh } = useHome()
  const [changing, setChanging] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string }>()
  const server = home?.proxmox
  return (
    <main className="page" data-tour="home-proxmox">
      <h1>Proxmox</h1>
      <p className="page__hint">The server that your igloos run on.</p>
      {waiting}
      <Outcome {...outcome} />
      {home && server?.connected && !changing && (
        <>
          <dl className="facts">
            <dt>Address</dt>
            <dd>{server.address}</dd>
            <dt>Token ID</dt>
            <dd>{server.token_id}</dd>
            <dt>Storage for igloos</dt>
            <dd>{server.storage}</dd>
          </dl>
          {server.managed ? (
            <p className="notice">The environment of the Iglu server sets this, so it is changed there.</p>
          ) : (
            <div>
              <Button
                onClick={() => {
                  setOutcome(undefined)
                  setChanging(true)
                }}
                data-tour="home-proxmox-change"
              >
                Change server
              </Button>
            </div>
          )}
        </>
      )}
      {home && server && (changing || !server.connected) && (
        <ServerForm
          home={home}
          onCancel={server.connected ? () => setChanging(false) : undefined}
          onSaved={(text, ok) => {
            setChanging(false)
            setOutcome({ ok, text })
            refresh()
          }}
        />
      )}
    </main>
  )
}

function ServerForm({ home, onCancel, onSaved }: { home: HomeSettings; onCancel?: () => void; onSaved: (text: string, ok: boolean) => void }) {
  const { address = '', token_id = '', storage = '', connected } = home.proxmox
  const [typed, setTyped] = useState<Typed>({ address, token_id, secret: '', storage, fingerprint: '' })
  const server = useProxmox(typed, (patch) => setTyped((t) => ({ ...t, ...patch })), (t) => sendJSON<ProxmoxLook>('POST', '/api/home/proxmox/look', t))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setError('')
    if (server.action) return server.connect()
    setBusy(true)
    try {
      await sendJSON('PUT', '/api/home/proxmox', { ...typed, fingerprint: typed.fingerprint || undefined })
    } catch (err) {
      setBusy(false)
      return setError(said(err))
    }
    if (await restarted(home.started_at)) onSaved('Saved. Iglu uses this server now.', true)
    else onSaved('Saved, but Iglu has not come back yet. Reload this page in a minute. If it stays away, the log of the Iglu server says why.', false)
  }
  if (busy)
    return (
      <div role="status">
        <p>Saving. Iglu starts again with this server, which takes a few seconds. Your igloos keep running.</p>
        <progress aria-label="Iglu starts again" />
      </div>
    )
  return (
    <form className="home-form" noValidate onSubmit={submit}>
      {connected && <p className="notice">Igloos stay where they are. On another server, Iglu does not find the ones you have now.</p>}
      <ProxmoxFields server={server} />
      <Outcome ok={false} text={error} />
      <div className="page__actions">
        {onCancel && <Button onClick={onCancel}>Cancel</Button>}
        <Button type="submit" variant="primary" loading={server.busy} disabled={!server.action && !typed.storage} data-tour="home-proxmox-save">
          {server.action ?? 'Use this server'}
        </Button>
      </div>
    </form>
  )
}

/** Waits until Iglu has started again, for a minute at most. */
async function restarted(before: string): Promise<boolean> {
  for (const until = Date.now() + 60_000; Date.now() < until; ) {
    await new Promise((r) => setTimeout(r, 500))
    const now = await getJSON<HomeSettings>('/api/home').catch(() => undefined)
    if (now && now.started_at !== before) return true
  }
  return false
}

/** Home settings, GitHub: the account whose repositories igloos use, by a personal access token (home spec §46.3). */
export function GitHubSettings() {
  const { home, waiting, refresh } = useHome()
  const [token, setToken] = useState('')
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [replacing, setReplacing] = useState(false)
  const [removing, setRemoving] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string }>()
  const connect = (e: FormEvent) => {
    e.preventDefault()
    if (!token.trim()) return setError('Paste the token.')
    setBusy(true)
    setOutcome(undefined)
    sendJSON<{ login: string }>('PUT', '/api/home/github', { token }).then(
      ({ login }) => {
        setBusy(false)
        setToken('')
        setReplacing(false)
        setOutcome({ ok: true, text: `Connected as ${login}.` })
        refresh()
      },
      (err: unknown) => {
        setBusy(false)
        setError(said(err))
      },
    )
  }
  const disconnect = () => {
    setBusy(true)
    sendJSON('DELETE', '/api/home/github').then(
      () => {
        setBusy(false)
        setRemoving(false)
        setOutcome({ ok: true, text: 'Disconnected. The token itself is still valid until you delete it at GitHub.' })
        refresh()
      },
      (err: unknown) => {
        setBusy(false)
        setRemoving(false)
        setOutcome({ ok: false, text: said(err) })
      },
    )
  }
  const connected = !!home?.github && !replacing
  return (
    <main className="page" data-tour="home-github">
      <h1>GitHub</h1>
      <p className="page__hint">With a token from GitHub, igloos can clone and push your repositories, and Iglu can open pull requests and make new repositories.</p>
      {waiting}
      <Outcome {...outcome} />
      {home && connected && (
        <>
          <dl className="facts">
            <dt>Connected as</dt>
            <dd>{home.github}</dd>
          </dl>
          <div className="page__actions">
            <Button
              onClick={() => {
                setOutcome(undefined)
                setReplacing(true)
              }}
              data-tour="home-github-replace"
            >
              Use another token
            </Button>
            <Button variant="ghost" onClick={() => setRemoving(true)} data-tour="home-github-disconnect">
              Disconnect
            </Button>
          </div>
          <Dialog
            open={removing}
            onClose={() => setRemoving(false)}
            title="Disconnect GitHub?"
            footer={
              <>
                <Button onClick={() => setRemoving(false)}>Cancel</Button>
                <Button variant="danger" loading={busy} onClick={disconnect}>
                  Disconnect
                </Button>
              </>
            }
          >
            <p>Iglu forgets the token. Igloos keep the files they have, but cannot fetch or push until you connect GitHub again.</p>
          </Dialog>
        </>
      )}
      {home && !connected && (
        <form className="home-form" noValidate onSubmit={connect}>
          <GitHubToken
            value={token}
            error={error}
            onChange={(v) => {
              setToken(v)
              setError(undefined)
            }}
          />
          <div className="page__actions">
            {replacing && <Button onClick={() => setReplacing(false)}>Cancel</Button>}
            <Button type="submit" variant="primary" loading={busy} data-tour="home-github-save">
              Connect
            </Button>
          </div>
        </form>
      )}
    </main>
  )
}
