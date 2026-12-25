import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Navigate, useNavigate, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, ErrorState, Icon, Skeleton, TextField } from '../components'
import { AddressPage, FeaturesPage, GitHubPage, ReadyPage, ServerPage, SignInPage, WhoPage, YouPage, type PageProps } from './FirstStartPages'
import { bodyOf, codeFrom, firstOpen, forget, keep, keepCode, kept, pagesOf, problems, type Answers, type Page, type Secrets } from './firstStartView'
import type { ProxmoxLook } from './homeView'
import { IglooBuild } from './IglooBuild'
import { useProxmox } from './ProxmoxServer'
import './first-start.css'
import { useLoad } from './useLoad'

type FirstStartState = components['schemas']['FirstStart']

/** Every page: its question, a sentence on it, and the main button. */
const pages: Record<Page, { title: string; lead: string; next?: string; body?: (p: PageProps) => ReactNode }> = {
  welcome: { title: 'Welcome to Iglu', lead: 'Your own workspaces, on your own server. Setting it up takes a few minutes.', next: 'Set up Iglu' },
  who: { title: 'Who will use Iglu?', lead: 'This decides how people get in, and cannot be changed later.', body: WhoPage },
  you: { title: 'About you', lead: 'There is no account. Each new device asks for your passcode once, and is then remembered.', body: YouPage },
  address: { title: 'Where people find Iglu', lead: 'Two names in your company’s DNS, both with HTTPS.', body: AddressPage },
  signin: { title: 'How people sign in', lead: 'With the accounts they already have at your company.', body: SignInPage },
  server: { title: 'Your Proxmox server', lead: 'Iglu makes your igloos on it, with a token made for that alone.', body: ServerPage },
  features: { title: 'Choose your features', lead: 'Everything is on. Switch off what you do not want. You can change this at any time.', body: FeaturesPage },
  github: { title: 'Your GitHub repositories', lead: 'With a token of yours, igloos open your repositories and push to them.', body: GitHubPage },
  ready: { title: 'Ready?', lead: 'Check what you chose. Nothing has been saved yet.', next: 'Set up Iglu', body: ReadyPage },
}

/**
 * The first start in the browser (home spec §45): on an Iglu that nobody has
 * set up, the server answers this and nothing else.
 */
export function FirstStart() {
  const navigate = useNavigate()
  const [code, setCode] = useState(() => codeFrom(window.location.hash, sessionStorage))
  const start = useLoad(() => getJSON<FirstStartState>('/api/first-start', { 'Iglu-Setup-Code': code }))
  useEffect(() => {
    // The code has been read; it should not stay in the address, where the next person sees it.
    if (window.location.hash) window.history.replaceState(window.history.state, '', window.location.pathname)
  }, [])

  if (start.status === 'loading') return <Waiting />
  if (start.status === 'error') {
    if (start.error.status === 404) return <Navigate to="/" replace />
    return (
      <Frame>
        <div className="assistant__body assistant__body--middle">
          <ErrorState title={start.error.code === 'not_near' ? 'Open Iglu from your home network' : 'Can’t reach Iglu'} onRetry={start.retry}>
            {start.error.detail || 'Check your connection and try again.'}
          </ErrorState>
        </div>
      </Frame>
    )
  }
  if (start.data.code_needed)
    return (
      <SetupCode
        refused={code !== ''}
        onEnter={(typed) => {
          keepCode(typed, sessionStorage)
          setCode(typed)
          start.retry()
        }}
      />
    )
  return <Assistant start={start.data} code={code} onGone={() => navigate('/', { replace: true })} />
}

function Assistant({ start, code, onGone }: { start: FirstStartState; code: string; onGone: () => void }) {
  const navigate = useNavigate()
  const asked = useParams().page as Page | undefined
  const [answers, setAnswers] = useState(() => kept(Intl.DateTimeFormat().resolvedOptions().timeZone, sessionStorage))
  const [secrets, setSecrets] = useState<Secrets>({})
  const [tried, setTried] = useState<Page>()
  const [refused, setRefused] = useState<{ page: Page; message: string }>()
  const [finish, setFinish] = useState<{ address?: string }>()
  const managed = !!start.proxmox?.managed
  const headers = { 'Iglu-Setup-Code': code }

  const change = (patch: Partial<Answers>) => {
    setRefused(undefined)
    setAnswers((a) => ({ ...a, ...patch }))
  }
  useEffect(() => keep(answers, sessionStorage), [answers])
  const tell = (patch: Secrets) => {
    setRefused(undefined)
    setSecrets((s) => ({ ...s, ...patch }))
  }
  const server = useProxmox(
    { address: answers.pveAddress, token_id: answers.tokenId, secret: secrets.pveSecret ?? '', storage: answers.storage, fingerprint: answers.fingerprint },
    ({ address, token_id, secret, storage, fingerprint }) => {
      change({
        ...(address !== undefined && { pveAddress: address }),
        ...(token_id !== undefined && { tokenId: token_id }),
        ...(storage !== undefined && { storage }),
        ...(fingerprint !== undefined && { fingerprint }),
      })
      if (secret !== undefined) tell({ pveSecret: secret })
    },
    (body) => sendJSON<ProxmoxLook>('POST', '/api/first-start/proxmox', body, headers),
  )

  const list = pagesOf(answers.kind)
  const furthest = firstOpen(answers, secrets, managed)
  const page = asked && list.includes(asked) ? asked : 'welcome'
  const at = list.indexOf(page)
  const wrong = tried === page ? problems(page, answers, secrets, managed) : {}
  const form = useRef<HTMLFormElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => heading.current?.focus(), [page])
  // The first field that is wrong, once its message is on the page.
  useEffect(() => {
    if (tried === page) form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
  }, [tried, page])

  if (finish) return <Finishing address={finish.address} home={answers.kind === 'home'} />
  // A link or a reload into the middle: a page opens once those before it are answered.
  if (at > list.indexOf(furthest)) return <Navigate to={`/set-up/${furthest}`} replace />

  const go = (to: Page) => {
    setTried(undefined)
    void navigate(`/set-up/${to}`)
  }
  const send = async () => {
    setFinish({})
    try {
      const { address } = await sendJSON<{ address: string }>('POST', '/api/first-start/finish', bodyOf(answers, secrets, managed), headers)
      forget(sessionStorage)
      setFinish({ address })
    } catch (e) {
      setFinish(undefined)
      const error = e instanceof ApiError ? e : new ApiError(0)
      if (error.code === 'set_up' || error.status === 404) return onGone()
      const back = list.find((p) => p === error.details.page) ?? 'ready'
      setRefused({ page: back, message: error.detail || 'Iglu did not answer. Nothing was saved. Check your connection and try again.' })
      go(back)
    }
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (page === 'ready') return void send()
    if (page === 'server' && !managed && server.action) return void server.connect()
    const patch = page === 'server' && !managed ? { server: 'now' as const } : page === 'github' ? { github: 'now' as const } : {}
    if (Object.keys(problems(page, { ...answers, ...patch }, secrets, managed)).length > 0) return setTried(page)
    change(patch)
    go(list[at + 1])
  }
  const later = () => {
    change(page === 'server' ? { server: 'later' } : { github: 'later' })
    go(list[at + 1])
  }

  const { title, lead, next, body: Body } = pages[page]
  const connecting = page === 'server' && !managed ? server.action : undefined
  return (
    <Frame>
      <form ref={form} className="assistant__form" onSubmit={submit} noValidate aria-labelledby="assistant-title">
        <header className={`assistant__head ${at === 0 ? 'assistant__head--middle' : ''}`}>
          <IglooBuild step={at} steps={list.length} lit={at === 0} />
          <h1 id="assistant-title" ref={heading} tabIndex={-1}>
            {title}
          </h1>
          <p>{lead}</p>
          {at === 0 && start.mock && <p className="assistant__note">Mock mode: Proxmox and GitHub are simulated, so any token will do.</p>}
        </header>
        {Body && (
          <div className="assistant__body" key={page}>
            {refused?.page === page && (
              <p className="refusal" role="alert">
                <Icon name="alert" /> {refused.message}
              </p>
            )}
            <Body answers={answers} secrets={secrets} change={change} tell={tell} wrong={wrong} start={start} server={server} onGo={go} />
          </div>
        )}
        <footer className="assistant__foot">
          {at > 0 && (
            <Button onClick={() => go(list[at - 1])} data-tour="set-up-back">
              Back
            </Button>
          )}
          <p className="assistant__place">
            {at > 0 && answers.kind && (
              <>
                <span className="visually-hidden">Step </span>
                {at} of {list.length - 1}
              </>
            )}
          </p>
          {(page === 'server' ? connecting : page === 'github') && (
            <Button variant="ghost" onClick={later} data-tour="set-up-later">
              Set up later
            </Button>
          )}
          <Button type="submit" variant="primary" loading={server.busy} data-tour="set-up-next">
            {connecting ?? next ?? 'Continue'}
          </Button>
        </footer>
      </form>
    </Frame>
  )
}

/** Iglu saves the answers and goes on into its normal start; the page waits for it. */
function Finishing({ address, home }: { address?: string; home: boolean }) {
  const [state, setState] = useState<'starting' | 'ready' | 'slow'>('starting')
  useEffect(() => {
    if (!address || state !== 'starting') return
    let live = true
    let timer: ReturnType<typeof setTimeout>
    const until = Date.now() + 60_000
    const ask = () =>
      getJSON('/api/me').then(
        () => live && setState('ready'),
        (e: unknown) => {
          if (!live) return
          // Any other answer, such as "sign in first" at a company, is Iglu's own.
          if (e instanceof ApiError && e.status > 0 && e.status !== 502 && e.status !== 503) return setState('ready')
          if (Date.now() > until) return setState('slow')
          timer = setTimeout(ask, 500)
        },
      )
    void ask()
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [address, state])
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => heading.current?.focus(), [state])
  const ready = state === 'ready'
  return (
    <Frame>
      <div className="assistant__form">
        <div className="assistant__head assistant__head--middle">
          <IglooBuild step={1} steps={1} lit={ready} />
          <h1 ref={heading} tabIndex={-1}>
            {ready ? 'Iglu is ready' : state === 'slow' ? 'Iglu is still starting' : 'Setting up Iglu'}
          </h1>
          {ready ? (
            <p>{home ? 'This device is remembered. On your phone or laptop, open the same address and enter your passcode.' : <CompanyReady address={address!} />}</p>
          ) : state === 'slow' ? (
            <p>Your answers are saved. If this lasts, the log of the Iglu server says what holds it up.</p>
          ) : (
            <p role="status">{address ? 'Your answers are saved. Iglu is starting.' : 'Checking your answers and saving them.'}</p>
          )}
          {!ready && state !== 'slow' && <progress className="assistant__progress" aria-label="Setting up Iglu" />}
        </div>
        <footer className="assistant__foot assistant__foot--middle">
          {ready && (
            <Button variant="primary" onClick={() => window.location.assign(home ? '/' : address!)} data-tour="set-up-start">
              {home ? 'Start using Iglu' : 'Open Iglu'}
            </Button>
          )}
          {state === 'slow' && <Button onClick={() => setState('starting')}>Keep waiting</Button>}
        </footer>
      </div>
    </Frame>
  )
}

const CompanyReady = ({ address }: { address: string }) => (
  <>
    People open it at <strong>{address}</strong>. If that does not open yet, your DNS and your HTTPS proxy have to point to this server. The first admin finds the next steps in Admin, Setup.
  </>
)

/** Asked for when the server has a setup code and the link did not carry it (§45.2). */
function SetupCode({ refused, onEnter }: { refused: boolean; onEnter: (code: string) => void }) {
  const [typed, setTyped] = useState('')
  return (
    <Frame>
      <form
        className="assistant__form"
        onSubmit={(e) => {
          e.preventDefault()
          if (typed.trim()) onEnter(typed.trim())
        }}
      >
        <header className="assistant__head">
          <IglooBuild step={0} steps={1} />
          <h1>Enter the setup code</h1>
          <p>It shows that this Iglu is yours to set up.</p>
        </header>
        <div className="assistant__body">
          <TextField
            label="Setup code"
            help="The installer printed it. It is also IGLU_SETUP_CODE on the server."
            error={refused && !typed ? 'That is not the setup code. The installer printed it, and it is IGLU_SETUP_CODE on the server.' : undefined}
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            required
            data-tour="set-up-code"
          />
        </div>
        <footer className="assistant__foot">
          <p className="assistant__place" />
          <Button type="submit" variant="primary">
            Continue
          </Button>
        </footer>
      </form>
    </Frame>
  )
}

/** One window in the middle of the screen, over a snowfield at night. */
function Frame({ children }: { children: ReactNode }) {
  return (
    <div className="assistant">
      <svg className="assistant__land" viewBox="0 0 1200 240" preserveAspectRatio="none" aria-hidden="true">
        <path d="M0 120Q260 20 560 100T1200 60V240H0z" />
        <path d="M0 190Q340 90 720 170T1200 150V240H0z" />
      </svg>
      <main className="assistant__window">{children}</main>
    </div>
  )
}

const Waiting = () => (
  <Frame>
    <div className="assistant__body assistant__body--middle">
      <Skeleton label="Loading the setup" lines={4} />
    </div>
  </Frame>
)
