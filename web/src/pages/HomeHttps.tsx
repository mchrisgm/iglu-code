import { useEffect, useState, type ReactNode } from 'react'
import { Navigate, useSearchParams } from 'react-router'
import { getJSON, sendJSON } from '../api/client'
import { Button, ButtonLink, EmptyState, ErrorState, Select, Skeleton, Switch } from '../components'
import { Outcome } from './HomePasscode'
import { said } from './homeView'
import { deviceOf, devices, target, trusts, type Device, type HomeHttps } from './httpsView'
import { Command } from './ProxmoxServer'
import { SignInFrame } from './SignIn'
import { useLoad } from './useLoad'

/** Home settings, Secure connection: HTTPS with a certificate that Iglu makes (home spec §48). */
export function HttpsSettings() {
  const loaded = useLoad(() => getJSON<HomeHttps>('/api/home/https'))
  const [saved, setSaved] = useState<HomeHttps>()
  const [busy, setBusy] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string }>()
  const now = saved ?? (loaded.status === 'ready' ? loaded.data : undefined)
  const change = (method: 'POST' | 'PUT', body: unknown, done: (got: HomeHttps) => string) => {
    setBusy(true)
    setOutcome(undefined)
    sendJSON<HomeHttps>(method, '/api/home/https', body).then(
      (got) => {
        setSaved(got)
        setOutcome({ ok: true, text: done(got) })
        setBusy(false)
      },
      (e: unknown) => {
        setOutcome({ ok: false, text: said(e) })
        setBusy(false)
      },
    )
  }
  const make = () =>
    change('POST', undefined, (got) =>
      now?.certificate && now.certificate !== got.certificate ? 'This address needed a new certificate. Every device has to trust it, also those that trusted the old one.' : 'The certificate is ready.',
    )
  return (
    <main className="page" data-tour="home-https">
      <h1>Secure connection</h1>
      <p className="page__hint">
        With HTTPS nobody on your network can read what a device and Iglu say to each other. Browsers also need it to show previews in VS Code and to install Iglu as an app.
      </p>
      {!now && loaded.status === 'loading' && <Skeleton label="Loading the connection" lines={4} />}
      {!now && loaded.status === 'error' && (
        <ErrorState title="Unable to load the connection" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      <Outcome {...outcome} />
      {now?.over === 'proxy' && <p className="notice">This address has HTTPS already, from the reverse proxy in front of Iglu. There is nothing to do here.</p>}
      {now && now.over !== 'proxy' && !now.covered && (
        <section aria-labelledby="https-make">
          <h2 id="https-make">{now.certificate ? 'This address is new' : 'Make a certificate'}</h2>
          <p className="page__hint">
            {now.certificate
              ? `Iglu made its certificate for another address. It can cover ${new URL(now.address).host} too.`
              : 'Browsers know no certificate for a server at home, so Iglu makes one, and each of your devices has to trust it once. It is good for this server and your home network, and for no other website.'}
          </p>
          <div>
            <Button variant="primary" loading={busy} onClick={make} data-tour="home-https-make">
              {now.certificate ? 'Cover this address' : 'Make a certificate'}
            </Button>
          </div>
        </section>
      )}
      {now?.over === 'none' && now.covered && (
        <section aria-labelledby="https-trust">
          <h2 id="https-trust">Trust it on this device</h2>
          <TrustSteps to={`${now.address}/home-settings/https`} />
        </section>
      )}
      {now?.over === 'iglu' && (
        <>
          <p className="notice">This device uses HTTPS.</p>
          <section aria-labelledby="https-others">
            <h2 id="https-others">Your other devices</h2>
            <p className="page__hint">Open this address on each of them. It has the certificate and the steps.</p>
            <Command text={`${now.address.replace('https://', 'http://')}/https`} />
          </section>
          <section aria-labelledby="https-only">
            <h2 id="https-only">Without HTTPS</h2>
            <div className="switches__rows">
              <Switch
                label="Use HTTPS only"
                note="A device that comes without HTTPS then gets the certificate and the steps instead of Iglu. Switching this on signs your other devices and your AI assistants out: they sign in again, over HTTPS."
                checked={now.only}
                disabled={busy}
                onChange={() => change('PUT', { only: !now.only }, (got) => (got.only ? 'Iglu now takes HTTPS only.' : 'Iglu also works without HTTPS again.'))}
                data-tour="home-https-only"
              />
            </div>
          </section>
        </>
      )}
    </main>
  )
}

/** For a device that comes without HTTPS: it goes on with HTTPS if it can, and else gets the certificate. */
export function Https() {
  const [params] = useSearchParams()
  const address = target(window.location, params.get('to'))
  const [state, setState] = useState<'looking' | 'steps' | 'none'>('looking')
  useEffect(() => {
    if (window.location.protocol === 'https:') return
    let gone = false
    void trusts().then(async (ok) => {
      if (ok) return window.location.replace(address)
      const there = await fetch('/iglu.crt', { cache: 'no-store' }).then(
        (r) => r.status !== 404,
        () => true,
      )
      if (!gone) setState(there ? 'steps' : 'none')
    })
    return () => {
      gone = true
    }
  }, [address])
  if (window.location.protocol === 'https:') return <Navigate to="/" replace />
  return (
    <SignInFrame>
      <h1>Open Iglu with HTTPS</h1>
      {state === 'looking' && <Skeleton label="Checking whether this device trusts Iglu" lines={3} />}
      {state === 'none' && <EmptyState title="There is no certificate yet">On a device that is signed in, open Home settings, then Secure connection.</EmptyState>}
      {state === 'steps' && (
        <>
          <p className="text-secondary">This device has to trust Iglu’s own certificate first. You do that once.</p>
          <TrustSteps to={address} />
        </>
      )}
    </SignInFrame>
  )
}

/** How a device comes to trust the certificate, and the way on once it does. */
function TrustSteps({ to }: { to: string }) {
  const [device, setDevice] = useState<Device>(() => deviceOf(navigator.userAgent, navigator.maxTouchPoints))
  const [checking, setChecking] = useState(false)
  const [failed, setFailed] = useState(false)
  const go = () => {
    setChecking(true)
    setFailed(false)
    void trusts().then((ok) => {
      if (ok) return window.location.assign(to)
      setChecking(false)
      setFailed(true)
    })
  }
  return (
    <div className="home-form">
      <Select label="This device is" value={device} onChange={(e) => setDevice(e.target.value as Device)} data-tour="https-device">
        {devices.map((d) => (
          <option key={d.id} value={d.id}>
            {d.name}
          </option>
        ))}
      </Select>
      <ol className="steps">
        <li>
          {device === 'ios' ? 'Download the certificate with Safari, and allow the profile.' : 'Download the certificate.'}
          <span className="steps__action">
            <ButtonLink href="/iglu.crt" download={device === 'ios' ? undefined : 'iglu.crt'} data-tour="https-certificate">
              Download certificate
            </ButtonLink>
          </span>
        </li>
        {install[device].map((step, i) => (
          <li key={i}>{step}</li>
        ))}
      </ol>
      <p className="page__hint">Then continue. Over HTTPS, Iglu asks for your passcode once more.</p>
      <div>
        <Button variant="primary" loading={checking} onClick={go} data-tour="https-go">
          Continue with HTTPS
        </Button>
      </div>
      <div role="alert">
        {failed && (
          <p className="notice notice--error">
            This browser does not trust the certificate yet. Check the steps, close the browser completely and open this page again. Or <a href={to}>open Iglu anyway</a>, past the browser’s warning.
          </p>
        )}
      </div>
    </div>
  )
}

/** The words that each system uses, in the order they come. The certificate is called "Iglu at home" and a few letters. */
const install: Record<Device, ReactNode[]> = {
  windows: [
    <>
      Open the file and choose <b>Install Certificate</b>, then <b>Current User</b>.
    </>,
    <>
      Choose <b>Place all certificates in the following store</b>, then <b>Browse</b>, and pick <b>Trusted Root Certification Authorities</b>.
    </>,
    <>
      Finish, and answer <b>Yes</b> to the warning.
    </>,
  ],
  macos: [
    <>
      Open the file. Keychain Access asks where to add it: choose <b>login</b>.
    </>,
    <>
      Double-click “Iglu at home” in the list, open <b>Trust</b>, and set <b>When using this certificate</b> to <b>Always Trust</b>.
    </>,
    <>Close that window and enter the password of your Mac.</>,
  ],
  ios: [
    <>
      Open <b>Settings</b>, tap <b>Profile Downloaded</b>, then <b>Install</b>.
    </>,
    <>
      In <b>Settings</b>, open <b>General</b>, <b>About</b>, <b>Certificate Trust Settings</b>, and switch “Iglu at home” on.
    </>,
  ],
  android: [
    <>
      Open <b>Settings</b> and search for <b>Install a certificate</b>. It is under Security & privacy, More security settings, Encryption & credentials.
    </>,
    <>
      Choose <b>CA certificate</b>, then <b>Install anyway</b>, and pick iglu.crt.
    </>,
  ],
  linux: [
    <>
      For Chrome, Chromium and Edge, run this. The command is in the package libnss3-tools, or nss-tools on Fedora.
      <Command text={'certutil -d sql:$HOME/.pki/nssdb -A -t "C,," -n "Iglu at home" -i ~/Downloads/iglu.crt'} />
    </>,
    <>
      For Firefox, open its settings, search for <b>View Certificates</b>, and choose <b>Import</b> under <b>Authorities</b>.
    </>,
  ],
}
