import { useRef, useState } from 'react'
import { Link, Navigate, useOutletContext, useParams } from 'react-router'
import { getJSON, sendJSON, type Me } from '../api/client'
import { ErrorState, Skeleton } from '../components'
import { adminSections, opens } from './adminNav'
import { FeatureSwitches } from './FeatureSwitches'
import { BackupSettings } from './HomeBackups'
import { GitHubSettings, ProxmoxSettings } from './HomeConnections'
import { HttpsSettings } from './HomeHttps'
import { PasscodeSettings } from './HomePasscode'
import { advancedGroups, type HomeFeature } from './homeView'
import { useLoad } from './useLoad'
import './home.css'

/** What one person at home sets, a page for each thing (home spec §44.3). */
export function HomeSettings() {
  const me = useOutletContext<Me>()
  const { section } = useParams()
  if (!me.home) return <Navigate to="/" replace />
  switch (section) {
    case undefined:
      return <Features />
    case 'passcode':
      return <PasscodeSettings />
    case 'proxmox':
      return <ProxmoxSettings />
    case 'github':
      return <GitHubSettings />
    case 'https':
      return <HttpsSettings />
    case 'backups':
      return <BackupSettings />
    case 'advanced':
      return <Advanced me={me} />
    default:
      return <Navigate to="/home-settings" replace />
  }
}

function Features() {
  const loaded = useLoad(() => getJSON<{ features: HomeFeature[] }>('/api/home/features'))
  return (
    <main className="page" data-tour="home-features">
      <h1>Features</h1>
      <p className="page__hint">Switch off what you don’t use. A change reaches your running igloos within a minute, and nothing you made is deleted.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading the features" lines={8} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the features" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && <Switches features={loaded.data.features} />}
    </main>
  )
}

const offIn = (features: HomeFeature[]) => features.filter((f) => !f.on).map((f) => f.id)

function Switches({ features }: { features: HomeFeature[] }) {
  const [off, setOff] = useState(() => offIn(features))
  const [failed, setFailed] = useState(false)
  // One after the other, so that the last switch turned is the last one saved.
  const saving = useRef(Promise.resolve(off))
  const save = (next: string[]) => {
    setOff(next)
    setFailed(false)
    const mine = saving.current.then((saved) =>
      sendJSON<{ features: HomeFeature[] }>('PUT', '/api/home/features', { off: next }).then(
        (got) => offIn(got.features),
        () => {
          setFailed(true)
          // Later switches carry this one with them; only the last goes back to what is saved.
          if (saving.current === mine) setOff(saved)
          return saved
        },
      ),
    )
    saving.current = mine
  }
  return (
    <>
      <div className="home-switches">
        <FeatureSwitches features={features} off={off} onChange={save} />
      </div>
      <p className="notice notice--error home-switches__failed" role="alert" hidden={!failed}>
        {failed && 'That was not saved. Check your connection and try again.'}
      </p>
    </>
  )
}

/** The rest of the settings, for whoever wants more: what a company finds under Admin, without the parts for other people. */
function Advanced({ me }: { me: Me }) {
  return (
    <main className="page" data-tour="home-advanced">
      <h1>Advanced</h1>
      <p className="page__hint">Everything else that can be set or looked up. You can use Iglu without ever opening these pages.</p>
      <div className="home-switches">
        {advancedGroups(adminSections.filter((s) => opens(me, s))).map((g) => (
          <section key={g.name} aria-labelledby={`advanced-${g.name}`} className="switches">
            <h2 id={`advanced-${g.name}`} className="switches__name">
              {g.name}
            </h2>
            <ul className="switches__rows pages">
              {g.pages.map((p) => (
                <li key={p.to}>
                  <Link to={p.to}>{p.name}</Link>
                  <span className="text-secondary">{p.about}</span>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </main>
  )
}
