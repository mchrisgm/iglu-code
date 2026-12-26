import type { ReactNode } from 'react'
import type { components } from '../api/schema'
import { Button, ButtonLink, Icon, Select, TextField } from '../components'
import { FeatureSwitches } from './FeatureSwitches'
import { githubTokenLink, timeZones, type Answers, type Page, type Secrets } from './firstStartView'
import { ProxmoxFields, type useProxmox } from './ProxmoxServer'

export type PageProps = {
  answers: Answers
  secrets: Secrets
  change: (patch: Partial<Answers>) => void
  tell: (patch: Secrets) => void
  /** What is wrong, by field, once the person tried to go on. */
  wrong: Record<string, string>
  start: components['schemas']['FirstStart']
  server: ReturnType<typeof useProxmox>
  onGo: (page: Page) => void
}

/** One of a few answers, as a row with a radio button. */
function Option({ name, label, note, checked, onChoose, tour }: { name: string; label: string; note: string; checked: boolean; onChoose: () => void; tour: string }) {
  return (
    <label className="option">
      <input type="radio" name={name} checked={checked} onChange={onChoose} data-tour={tour} />
      <span>
        <span className="option__label">{label}</span>
        <span className="option__note">{note}</span>
      </span>
    </label>
  )
}

export function WelcomePage({ answers, change }: PageProps) {
  return (
    <fieldset className="options">
      <legend className="visually-hidden">How do you want to start?</legend>
      <Option
        name="from"
        label="Set up new"
        note="A few questions, and Iglu is ready to use."
        checked={answers.from === 'new'}
        onChoose={() => change({ from: 'new' })}
        tour="set-up-new"
      />
      <Option
        name="from"
        label="Restore from a backup"
        note="Bring back an Iglu you had before, with its igloos, settings and history."
        checked={answers.from === 'backup'}
        onChoose={() => change({ from: 'backup' })}
        tour="set-up-restore"
      />
    </fieldset>
  )
}

export function WhoPage({ answers, change, wrong }: PageProps) {
  return (
    <fieldset className="options" aria-describedby={wrong.kind ? 'who-wrong' : undefined}>
      <legend className="visually-hidden">Who will use Iglu?</legend>
      <Option
        name="kind"
        label="Just me, at home"
        note="No accounts and no sign-in. You get everything Iglu can do, and a passcode keeps others in your network out."
        checked={answers.kind === 'home'}
        onChoose={() => change({ kind: 'home' })}
        tour="set-up-home"
      />
      <Option
        name="kind"
        label="My team or company"
        note="People sign in with Microsoft or OpenID Connect, and admins decide who may do what."
        checked={answers.kind === 'company'}
        onChoose={() => change({ kind: 'company' })}
        tour="set-up-company"
      />
      {wrong.kind && (
        <p className="refusal" role="alert" id="who-wrong">
          <Icon name="alert" /> {wrong.kind}
        </p>
      )}
    </fieldset>
  )
}

function TimeZone({ answers, change }: Pick<PageProps, 'answers' | 'change'>) {
  return (
    <Select label="Time zone" value={answers.timeZone} onChange={(e) => change({ timeZone: e.target.value })} data-tour="set-up-zone">
      {timeZones(answers.timeZone).map((z) => (
        <option key={z} value={z}>
          {z.replaceAll('_', ' ')}
        </option>
      ))}
    </Select>
  )
}

export function YouPage({ answers, secrets, change, tell, wrong }: PageProps) {
  return (
    <>
      <TextField label="Your name" value={answers.name} error={wrong.name} onChange={(e) => change({ name: e.target.value })} autoComplete="name" maxLength={80} data-tour="set-up-name" />
      <div className="pair">
        <TextField
          label="Passcode"
          type="password"
          help="At least 6 characters or digits."
          value={secrets.passcode ?? ''}
          error={wrong.passcode}
          onChange={(e) => tell({ passcode: e.target.value })}
          autoComplete="new-password"
          maxLength={72}
          data-tour="set-up-passcode"
        />
        <TextField
          label="The passcode again"
          type="password"
          value={secrets.again ?? ''}
          error={wrong.again}
          onChange={(e) => tell({ again: e.target.value })}
          autoComplete="new-password"
          maxLength={72}
          data-tour="set-up-passcode-again"
        />
      </div>
      <TimeZone answers={answers} change={change} />
    </>
  )
}

export function AddressPage({ answers, change, wrong }: PageProps) {
  return (
    <>
      <TextField
        label="Address of Iglu"
        type="url"
        placeholder="https://iglu.firm.example"
        value={answers.address}
        error={wrong.address}
        onChange={(e) => change({ address: e.target.value })}
        autoComplete="off"
        spellCheck={false}
        maxLength={300}
        data-tour="set-up-address"
      />
      <TextField
        label="Domain for workspaces"
        help="Each workspace gets a name under it. It needs a wildcard entry in your DNS and a wildcard certificate."
        placeholder="ws.iglu.firm.example"
        value={answers.workspaceDomain}
        error={wrong.workspaceDomain}
        onChange={(e) => change({ workspaceDomain: e.target.value })}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        maxLength={253}
        data-tour="set-up-domain"
      />
      <TimeZone answers={answers} change={change} />
    </>
  )
}

export function SignInPage({ answers, secrets, change, tell, wrong }: PageProps) {
  const microsoft = answers.provider === 'microsoft'
  const text = (field: 'tenant' | 'issuer' | 'providerName' | 'clientId' | 'admin') => ({
    value: answers[field],
    error: wrong[field],
    onChange: (e: { target: { value: string } }) => change({ [field]: e.target.value }),
    autoComplete: 'off',
    autoCapitalize: 'none',
    spellCheck: false,
    maxLength: 300,
  })
  return (
    <>
      <Select label="Sign-in provider" value={answers.provider} onChange={(e) => change({ provider: e.target.value as Answers['provider'] })} data-tour="set-up-provider">
        <option value="microsoft">Microsoft Entra ID</option>
        <option value="oidc">OpenID Connect, such as Okta, Keycloak or Authentik</option>
      </Select>
      <p className="assistant__note">
        Register Iglu there as a web application, with this redirect address:{' '}
        <code>
          {answers.address.trim().replace(/\/$/, '')}/auth/callback/{answers.provider}
        </code>
      </p>
      {microsoft ? (
        <TextField label="Tenant ID" {...text('tenant')} />
      ) : (
        <>
          <TextField label="Issuer address" placeholder="https://login.firm.example" {...text('issuer')} />
          <TextField label="Name on the sign-in button" help="Optional. “Company account” unless you name it." {...text('providerName')} maxLength={40} spellCheck />
        </>
      )}
      <div className="pair">
        <TextField label="Client ID" {...text('clientId')} />
        <TextField
          label="Client secret"
          type="password"
          value={secrets.clientSecret ?? ''}
          error={wrong.clientSecret}
          onChange={(e) => tell({ clientSecret: e.target.value })}
          autoComplete="off"
          maxLength={500}
        />
      </div>
      {microsoft ? (
        <TextField label="First admin" help="Their sign-in name at Microsoft. They can name more admins later." placeholder="robin@firm.example" {...text('admin')} />
      ) : (
        <TextField label="Group of admins" help="Its name in the groups claim. Everyone in it is an admin of Iglu." {...text('admin')} />
      )}
    </>
  )
}

export function ServerPage({ start, server, wrong }: PageProps) {
  const known = start.proxmox
  if (known?.managed)
    return (
      <p className="connected" data-tour="proxmox-connected">
        <Icon name="check" /> The installer connected it already: {known.address?.replace('https://', '')}, with storage {known.storage}.
      </p>
    )
  return (
    <>
      <ProxmoxFields server={server} />
      {wrong.storage && !server.error && (
        <p className="refusal" role="alert">
          <Icon name="alert" /> {wrong.storage}
        </p>
      )}
    </>
  )
}

export function FeaturesPage({ answers, change, start }: PageProps) {
  return <FeatureSwitches features={start.features ?? []} off={answers.featuresOff} onChange={(featuresOff) => change({ featuresOff })} />
}

export function GitHubPage({ secrets, tell, wrong }: PageProps) {
  return <GitHubToken value={secrets.githubToken ?? ''} error={wrong.githubToken} onChange={(githubToken) => tell({ githubToken })} />
}

/** How to make a token at GitHub, and the field for it. */
export function GitHubToken({ value, error, onChange }: { value: string; error?: string; onChange: (value: string) => void }) {
  return (
    <>
      <ol className="steps">
        <li>
          Open GitHub’s page for a new token. What Iglu needs is chosen there already.
          <span className="steps__action">
            <ButtonLink href={githubTokenLink} target="_blank" rel="noreferrer" icon="open" data-tour="github-new-token">
              Make a token at GitHub
            </ButtonLink>
          </span>
        </li>
        <li>Under “Repository access”, choose which repositories igloos may use. Then make the token and copy it.</li>
        <li>Paste it here.</li>
      </ol>
      <TextField
        label="GitHub token"
        type="password"
        help="Iglu keeps it encrypted and never shows it again."
        value={value}
        error={error}
        onChange={(e) => onChange(e.target.value)}
        autoComplete="off"
        maxLength={300}
        data-tour="github-token"
      />
    </>
  )
}

export function ReadyPage({ answers, start, onGo }: PageProps) {
  const home = answers.kind === 'home'
  const features = start.features ?? []
  const off = features.filter((f) => answers.featuresOff.includes(f.id))
  const rows: [Page, string, ReactNode][] = [
    ['who', 'For', home ? 'Just me, at home' : 'My team or company'],
    ...(home
      ? ([['you', 'You', `${answers.name}, with a passcode. Time zone ${answers.timeZone.replaceAll('_', ' ')}`]] as [Page, string, ReactNode][])
      : ([
          ['address', 'Address', `${answers.address}, with workspaces under ${answers.workspaceDomain}`],
          ['signin', 'Sign-in', `${answers.provider === 'microsoft' ? 'Microsoft Entra ID' : answers.providerName || 'OpenID Connect'}. First admin: ${answers.admin}`],
        ] as [Page, string, ReactNode][])),
    [
      'server',
      'Proxmox',
      start.proxmox?.managed ? start.proxmox.address?.replace('https://', '') : answers.server === 'now' ? `${answers.pveAddress.replace('https://', '')}, storage ${answers.storage}` : 'Later. Until then you cannot make igloos.',
    ],
    ...(home
      ? ([
          ['features', 'Features', off.length === 0 ? 'All on' : `All on except ${new Intl.ListFormat('en-GB').format(off.map((f) => f.name))}`],
          ['github', 'GitHub', answers.github === 'now' ? 'With your token' : 'Later'],
        ] as [Page, string, ReactNode][])
      : []),
  ]
  return (
    <dl className="summary">
      {rows.map(([page, name, value]) => (
        <div key={page}>
          <dt>{name}</dt>
          <dd>{value}</dd>
          <dd className="summary__change">
            <Button variant="ghost" onClick={() => onGo(page)} aria-label={`Change: ${name}`} data-tour={`set-up-change-${page}`}>
              Change
            </Button>
          </dd>
        </div>
      ))}
    </dl>
  )
}
