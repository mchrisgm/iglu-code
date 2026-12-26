import type { components } from '../api/schema'

export type FirstStartAnswers = components['schemas']['FirstStartAnswers']

/** The pages of the first start, in the manner of the setup assistant on a Mac (home spec §45.3). */
export type Page = 'welcome' | 'who' | 'you' | 'address' | 'signin' | 'server' | 'features' | 'github' | 'ready'

/** What was typed and may outlive a reload of the page. `now` and `later` say whether something was connected or put off. */
export type Answers = {
  from: 'new' | 'backup'
  kind?: 'home' | 'company'
  timeZone: string
  name: string
  address: string
  workspaceDomain: string
  provider: 'microsoft' | 'oidc'
  tenant: string
  providerName: string
  issuer: string
  clientId: string
  admin: string
  server?: 'now' | 'later'
  pveAddress: string
  tokenId: string
  storage: string
  fingerprint: string
  featuresOff: string[]
  github?: 'now' | 'later'
}

/** What is never written anywhere in the browser: a reload asks for it again. */
export type Secrets = { passcode?: string; again?: string; pveSecret?: string; clientSecret?: string; githubToken?: string }

export const blank = (timeZone: string): Answers => ({
  from: 'new',
  timeZone,
  name: '',
  address: '',
  workspaceDomain: '',
  provider: 'microsoft',
  tenant: '',
  providerName: '',
  issuer: '',
  clientId: '',
  admin: '',
  pveAddress: '',
  tokenId: '',
  storage: '',
  fingerprint: '',
  featuresOff: [],
})

const answersKey = 'iglu.first-start'
const codeKey = 'iglu.setup-code'
type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

export const keep = (a: Answers, storage: Store) => storage.setItem(answersKey, JSON.stringify(a))

export function kept(timeZone: string, storage: Store): Answers {
  try {
    return { ...blank(timeZone), ...(JSON.parse(storage.getItem(answersKey) ?? '{}') as Partial<Answers>) }
  } catch {
    return blank(timeZone)
  }
}

/** The setup code: from the installer's link (`#code=…`), or as it was typed or came earlier in this tab. */
export function codeFrom(hash: string, storage: Store): string {
  const code = new URLSearchParams(hash.replace(/^#/, '')).get('code')
  if (code) keepCode(code, storage)
  return code ?? storage.getItem(codeKey) ?? ''
}
export const keepCode = (code: string, storage: Store) => storage.setItem(codeKey, code)

export function forget(storage: Store) {
  storage.removeItem(answersKey)
  storage.removeItem(codeKey)
}

export const pagesOf = (kind: Answers['kind']): Page[] =>
  kind === 'company' ? ['welcome', 'who', 'address', 'signin', 'server', 'ready'] : ['welcome', 'who', 'you', 'server', 'features', 'github', 'ready']

/** The words of a passcode's refusal, by the same rules as the server's (§44.2). */
export function passcodeProblem(passcode: string): string | undefined {
  const runes = [...passcode].map((c) => c.codePointAt(0)!)
  if (runes.length < 6) return 'Use at least 6 characters.'
  if (new TextEncoder().encode(passcode).length > 72) return 'That is too long. Use at most 72 characters.'
  const step = runes[1] - runes[0]
  if (Math.abs(step) <= 1 && runes.every((r, i) => i === 0 || r - runes[i - 1] === step)) return 'That one is easy to guess. Avoid a repeated character or a run such as 123456.'
  return undefined
}

/** What is missing or cannot be on a page, by the name of its field. */
export function problems(page: Page, a: Answers, s: Secrets, managed: boolean): Record<string, string> {
  const out: Record<string, string | undefined> = {}
  const need = (field: string, value: string | undefined, message: string) => {
    if (!value?.trim()) out[field] = message
  }
  switch (page) {
    case 'who':
      need('kind', a.kind, 'Choose who will use Iglu.')
      break
    case 'you':
      need('name', a.name, 'Enter your name.')
      out.passcode = passcodeProblem(s.passcode ?? '')
      if (!out.passcode && s.again !== s.passcode) out.again = 'This is not the same passcode.'
      break
    case 'address':
      if (!isAddress(a.address)) out.address = 'Enter an address with https and nothing after the name, such as https://iglu.firm.example.'
      need('workspaceDomain', a.workspaceDomain, 'Enter the domain for workspaces, such as ws.iglu.firm.example.')
      break
    case 'signin':
      if (a.provider === 'microsoft') need('tenant', a.tenant, 'Enter the tenant ID.')
      else need('issuer', a.issuer, 'Enter the issuer address of your sign-in provider.')
      need('clientId', a.clientId, 'Enter the client ID.')
      need('clientSecret', s.clientSecret, 'Enter the client secret.')
      need('admin', a.admin, a.provider === 'microsoft' ? 'Enter the sign-in name of the first admin.' : 'Enter the name of the group of admins.')
      break
    case 'server':
      if (!managed && a.server !== 'later' && !(a.server === 'now' && a.storage && s.pveSecret)) out.storage = 'Connect your Proxmox server, or set it up later.'
      break
    case 'github':
      if (a.github !== 'later' && !s.githubToken?.trim()) out.githubToken = 'Paste the token, or set GitHub up later.'
      break
  }
  return Object.fromEntries(Object.entries(out).filter((e): e is [string, string] => e[1] !== undefined))
}

function isAddress(typed: string): boolean {
  const url = URL.parse(typed.trim())
  return !!url && url.protocol === 'https:' && url.pathname === '/' && !url.search && !url.hash && !url.username
}

/** The page to be on when a later one is asked for: the first that still misses an answer. */
export const firstOpen = (a: Answers, s: Secrets, managed: boolean): Page =>
  a.kind ? pagesOf(a.kind).find((p) => Object.keys(problems(p, a, s, managed)).length > 0) ?? 'ready' : 'who'

/** The answers as the server takes them: those of the chosen kind, without what is put off. */
export function bodyOf(a: Answers, s: Secrets, managed: boolean): FirstStartAnswers {
  const proxmox =
    !managed && a.server === 'now'
      ? { proxmox: { address: a.pveAddress, token_id: a.tokenId, secret: s.pveSecret ?? '', storage: a.storage, ...(a.fingerprint && { fingerprint: a.fingerprint }) } }
      : {}
  if (a.kind === 'home')
    return {
      home: true,
      time_zone: a.timeZone,
      name: a.name,
      passcode: s.passcode ?? '',
      features_off: a.featuresOff,
      ...(a.github === 'now' && s.githubToken && { github_token: s.githubToken }),
      ...proxmox,
    }
  return {
    home: false,
    time_zone: a.timeZone,
    address: a.address,
    company: {
      workspace_domain: a.workspaceDomain,
      provider: a.provider,
      client_id: a.clientId,
      client_secret: s.clientSecret ?? '',
      admin: a.admin,
      ...(a.provider === 'microsoft' ? { tenant: a.tenant } : { issuer: a.issuer, ...(a.providerName && { provider_name: a.providerName }) }),
    },
    ...proxmox,
  }
}

/** Opens GitHub's form for a token with what Iglu needs already chosen: https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens */
export const githubTokenLink = `https://github.com/settings/personal-access-tokens/new?${new URLSearchParams({
  name: 'Iglu',
  description: 'Lets Iglu at home clone, push, open pull requests and make repositories.',
  expires_in: '366',
  contents: 'write',
  pull_requests: 'write',
  administration: 'write',
  workflows: 'write',
  statuses: 'read',
  metadata: 'read',
})}`

/** Every time zone that the browser knows, with its own among them. */
export const timeZones = (own: string): string[] => [...new Set([own, 'UTC', ...Intl.supportedValuesOf('timeZone')])].sort()
