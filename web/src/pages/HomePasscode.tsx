import { useId, useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, getJSON, post, sendJSON } from '../api/client'
import { Button, Checkbox, Dialog, ErrorState, Skeleton, Switch, TextField } from '../components'
import { forgetOffline } from '../pwa'
import { passcodeProblem } from './firstStartView'
import type { HomeSettings } from './homeView'
import { Sessions } from './Profile'
import { useLoad } from './useLoad'

/** What went wrong, in the server's words where it has some. */
export const said = (e: unknown) => (e instanceof ApiError && e.detail ? e.detail : 'Iglu did not answer. Check your connection and try again.')
const wrongPasscode = (e: unknown) => e instanceof ApiError && e.code === 'wrong_passcode'

/** Home settings, Passcode & devices: who gets in, and from where (home spec §44.2). */
export function PasscodeSettings() {
  const loaded = useLoad(() => getJSON<HomeSettings>('/api/home'))
  // Changing the passcode can sign other devices out, which the list below then has to show.
  const [turn, setTurn] = useState(0)
  return (
    <main className="page" data-tour="home-passcode">
      <h1>Passcode & devices</h1>
      <ChangePasscode onSignedOut={() => setTurn((n) => n + 1)} />
      {loaded.status === 'loading' && <Skeleton label="Loading the passcode settings" />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the passcode settings" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && <Anywhere on={loaded.data.passcode_anywhere} onChanged={loaded.refresh} />}
      <Sessions key={turn} home />
      <ForgetThis />
    </main>
  )
}

const blank = { current: '', passcode: '', again: '' }

function ChangePasscode({ onSignedOut }: { onSignedOut: () => void }) {
  const [typed, setTyped] = useState(blank)
  const [others, setOthers] = useState(true)
  const [wrong, setWrong] = useState<Partial<typeof blank>>({})
  const [busy, setBusy] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string }>()
  const form = useRef<HTMLFormElement>(null)
  const field = (name: keyof typeof blank) => ({
    type: 'password',
    value: typed[name],
    error: wrong[name],
    maxLength: 72,
    onChange: (e: { target: { value: string } }) => {
      setTyped({ ...typed, [name]: e.target.value })
      setWrong({ ...wrong, [name]: undefined })
    },
  })
  const refuse = (now: Partial<typeof blank>) => {
    setWrong(now)
    const first = (['current', 'passcode', 'again'] as const).findIndex((n) => now[n])
    form.current?.querySelectorAll('input')[first]?.focus()
  }
  const save = (e: FormEvent) => {
    e.preventDefault()
    const now = {
      current: typed.current ? undefined : 'Enter the passcode you use now.',
      passcode: passcodeProblem(typed.passcode),
      again: typed.again === typed.passcode ? undefined : 'This is not the same passcode.',
    }
    if (now.current || now.passcode || now.again) return refuse(now)
    setBusy(true)
    setOutcome(undefined)
    sendJSON('PUT', '/api/home/passcode', { current: typed.current, passcode: typed.passcode, sign_out_others: others }).then(
      () => {
        setBusy(false)
        setTyped(blank)
        setOutcome({ ok: true, text: others ? 'Passcode changed. Your other devices have to enter the new one.' : 'Passcode changed. Your other devices stay signed in.' })
        if (others) onSignedOut()
      },
      (err: unknown) => {
        setBusy(false)
        if (wrongPasscode(err)) refuse({ current: 'That is not the passcode you use now.' })
        else setOutcome({ ok: false, text: said(err) })
      },
    )
  }
  return (
    <section aria-labelledby="change-passcode">
      <h2 id="change-passcode">Change your passcode</h2>
      <form className="home-form" noValidate onSubmit={save} ref={form}>
        <TextField label="Passcode now" autoComplete="current-password" {...field('current')} data-tour="home-passcode-now" />
        <TextField label="New passcode" help="At least 6 characters." autoComplete="new-password" {...field('passcode')} data-tour="home-passcode-new" />
        <TextField label="New passcode again" autoComplete="new-password" {...field('again')} data-tour="home-passcode-again" />
        <Checkbox label="Ask my other devices for the new passcode" checked={others} onChange={(e) => setOthers(e.target.checked)} data-tour="home-passcode-others" />
        <div>
          <Button type="submit" variant="primary" loading={busy} data-tour="home-passcode-save">
            Change passcode
          </Button>
        </div>
      </form>
      <Outcome {...outcome} />
    </section>
  )
}

/** Whether the passcode is also taken from the internet. The passcode is asked for, as for any change to who gets in. */
function Anywhere({ on, onChanged }: { on: boolean; onChanged: () => void }) {
  const [asking, setAsking] = useState(false)
  const [current, setCurrent] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const form = useId()
  const close = () => {
    setAsking(false)
    setCurrent('')
    setError('')
  }
  const save = (e: FormEvent) => {
    e.preventDefault()
    if (!current) return setError('Enter your passcode.')
    setBusy(true)
    sendJSON('PUT', '/api/home/passcode', { current, anywhere: !on }).then(
      () => {
        setBusy(false)
        close()
        onChanged()
      },
      (err: unknown) => {
        setBusy(false)
        setCurrent('')
        setError(said(err))
      },
    )
  }
  return (
    <section aria-labelledby="passcode-anywhere">
      <h2 id="passcode-anywhere">New devices away from home</h2>
      <div className="switches__rows">
        <Switch
          label="Take the passcode from anywhere"
          note="Off, a new device can sign in only from your home network or through a VPN into it. Devices that are signed in work from anywhere they can reach Iglu."
          checked={on}
          onChange={() => setAsking(true)}
          data-tour="home-passcode-anywhere"
        />
      </div>
      <Dialog
        open={asking}
        onClose={close}
        title={on ? 'Only from your home network?' : 'Take the passcode from anywhere?'}
        footer={
          <>
            <Button onClick={close}>Cancel</Button>
            <Button variant="primary" type="submit" form={form} loading={busy} data-tour="home-passcode-anywhere-save">
              {on ? 'Only from home' : 'Take it from anywhere'}
            </Button>
          </>
        }
      >
        <form id={form} className="home-form" noValidate onSubmit={save}>
          <p>
            {on
              ? 'New devices will have to be on your home network, or on a VPN into it.'
              : 'If Iglu can be reached from the internet, anyone there can then try passcodes, up to 30 an hour. Use a long passcode.'}
          </p>
          <TextField
            label="Your passcode"
            type="password"
            autoComplete="current-password"
            value={current}
            error={error}
            onChange={(e) => {
              setCurrent(e.target.value)
              setError('')
            }}
            maxLength={72}
          />
        </form>
      </Dialog>
    </section>
  )
}

/** What signing out is called where there is nothing to sign in to. */
function ForgetThis() {
  const navigate = useNavigate()
  const [failed, setFailed] = useState(false)
  const forget = () =>
    post('/auth/logout').then(
      () => forgetOffline().then(() => navigate('/sign-in', { replace: true, state: { unguarded: true } })),
      () => setFailed(true),
    )
  return (
    <section aria-labelledby="forget-this">
      <h2 id="forget-this">This device</h2>
      <p className="page__hint">For a device that you give away or lend. It has to enter the passcode to get back in.</p>
      <div>
        <Button onClick={forget} data-tour="home-forget-device">
          Forget this device
        </Button>
      </div>
      {failed && <Outcome ok={false} text="Unable to forget this device. Check your connection and try again." />}
    </section>
  )
}

/** How a save went. The regions are there before they say anything, so that screen readers hear them. */
export const Outcome = ({ ok, text }: { ok?: boolean; text?: string }) => (
  <div role={ok === false ? 'alert' : 'status'}>{text && <p className={ok ? 'notice' : 'notice notice--error'}>{text}</p>}</div>
)
