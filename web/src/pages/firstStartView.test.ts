import { describe, expect, it } from 'vitest'
import { blank, bodyOf, codeFrom, firstOpen, githubTokenLink, keep, kept, pagesOf, problems, type Answers, type Secrets } from './firstStartView'

const none: Secrets = {}
const home = (over: Partial<Answers> = {}): Answers => ({ ...blank('Europe/London'), kind: 'home', name: 'Robin', ...over })
const firm = (over: Partial<Answers> = {}): Answers => ({
  ...blank('Europe/London'),
  kind: 'company',
  address: 'https://iglu.firm.example/',
  workspaceDomain: 'ws.iglu.firm.example',
  provider: 'microsoft',
  tenant: 't',
  clientId: 'c',
  admin: 'robin@firm.example',
  server: 'later',
  ...over,
})
const passcode: Secrets = { passcode: '246810', again: '246810' }

const memory = () => {
  const store = new Map<string, string>()
  return { store, getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v), removeItem: (k: string) => void store.delete(k) }
}

describe('the pages of the first start', () => {
  it('ask one person at home for other things than a company', () => {
    expect(pagesOf('home')).toEqual(['welcome', 'who', 'you', 'server', 'features', 'github', 'ready'])
    expect(pagesOf('company')).toEqual(['welcome', 'who', 'address', 'signin', 'server', 'ready'])
  })

  it('open one after the other', () => {
    expect(firstOpen({ ...blank('UTC') }, none, false)).toBe('who')
    expect(firstOpen(home(), none, false)).toBe('you')
    expect(firstOpen(home(), passcode, false)).toBe('server')
    expect(firstOpen(home({ server: 'later' }), passcode, false)).toBe('github')
    expect(firstOpen(home({ server: 'later', github: 'later' }), passcode, false)).toBe('ready')
    expect(firstOpen(firm(), { clientSecret: 's' }, false)).toBe('ready')
  })

  it('ask nothing about a server that the environment names', () => {
    expect(problems('server', home(), none, true)).toEqual({})
    expect(problems('server', home(), none, false)).toEqual({ storage: 'Connect your Proxmox server, or set it up later.' })
  })

  it('want a server’s secret again after a reload', () => {
    const connected = home({ server: 'now', pveAddress: 'https://pve:8006', tokenId: 'iglu@pve!iglu', storage: 'local-zfs' })
    expect(problems('server', connected, { pveSecret: 's' }, false)).toEqual({})
    expect(firstOpen(connected, passcode, false)).toBe('server')
  })
})

describe('the passcode', () => {
  const wrong = (passcode: string, again = passcode) => problems('you', home(), { passcode, again }, false)

  it('is refused as the server would', () => {
    for (const good of ['246810', 'my igloo', 'ένας χειμώνας', 'aabbcc', '131313']) expect(wrong(good), good).toEqual({})
    for (const bad of ['', '12345', 'ab cd', '000000', 'zzzzzzzz', '123456', '654321', 'abcdefg', '3456789', 'snow '.repeat(20)]) expect(wrong(bad).passcode, bad).toBeTruthy()
  })

  it('has to be typed the same twice', () => expect(wrong('246810', '246811')).toEqual({ again: 'This is not the same passcode.' }))
})

describe('what a company answers', () => {
  it('has an address with https and a domain', () => {
    expect(problems('address', firm(), none, false)).toEqual({})
    expect(problems('address', firm({ address: 'http://iglu.firm.example', workspaceDomain: '' }), none, false)).toEqual({
      address: 'Enter an address with https and nothing after the name, such as https://iglu.firm.example.',
      workspaceDomain: 'Enter the domain for workspaces, such as ws.iglu.firm.example.',
    })
  })

  it('depends on the provider', () => {
    expect(problems('signin', firm({ tenant: '' }), { clientSecret: 's' }, false)).toEqual({ tenant: 'Enter the tenant ID.' })
    expect(problems('signin', firm({ provider: 'oidc', tenant: '' }), { clientSecret: 's' }, false)).toEqual({ issuer: 'Enter the issuer address of your sign-in provider.' })
  })
})

describe('the answers', () => {
  it('are sent for the kind that was chosen, and nothing of the other', () => {
    const typedBoth = home({ server: 'now', pveAddress: 'https://pve:8006', tokenId: 'iglu@pve!iglu', storage: 'local-zfs', fingerprint: 'AA', github: 'now', featuresOff: ['docker'], address: 'https://x.example' })
    expect(bodyOf(typedBoth, { ...passcode, pveSecret: 's', githubToken: 't' }, false)).toEqual({
      home: true,
      time_zone: 'Europe/London',
      name: 'Robin',
      passcode: '246810',
      features_off: ['docker'],
      github_token: 't',
      proxmox: { address: 'https://pve:8006', token_id: 'iglu@pve!iglu', secret: 's', storage: 'local-zfs', fingerprint: 'AA' },
    })
    expect(bodyOf(firm(), { ...passcode, clientSecret: 's', githubToken: 't' }, false)).toEqual({
      home: false,
      time_zone: 'Europe/London',
      address: 'https://iglu.firm.example/',
      company: { workspace_domain: 'ws.iglu.firm.example', provider: 'microsoft', tenant: 't', client_id: 'c', client_secret: 's', admin: 'robin@firm.example' },
    })
  })

  it('leave out what waits, and a server that the environment names', () => {
    const later = home({ server: 'later', pveAddress: 'https://pve:8006', github: 'later' })
    expect(bodyOf(later, { ...passcode, githubToken: 't' }, false)).toEqual({ home: true, time_zone: 'Europe/London', name: 'Robin', passcode: '246810', features_off: [] })
    expect(bodyOf(home({ server: 'now' }), passcode, true).proxmox).toBeUndefined()
  })

  it('survive a reload', () => {
    const storage = memory()
    keep(home({ name: 'Robin' }), storage)
    expect(kept('UTC', storage)).toEqual(home({ name: 'Robin' }))
    expect(kept('UTC', memory())).toEqual(blank('UTC'))
    storage.setItem('iglu.first-start', '{"broken')
    expect(kept('UTC', storage)).toEqual(blank('UTC'))
  })
})

describe('the setup code', () => {
  it('comes with the installer’s link and leaves the address', () => {
    const storage = memory()
    expect(codeFrom('#code=4F7K-22', storage)).toBe('4F7K-22')
    expect(codeFrom('', storage)).toBe('4F7K-22')
    expect(codeFrom('', memory())).toBe('')
  })
})

it('the link to GitHub asks for just what Iglu needs', () => {
  const url = new URL(githubTokenLink)
  expect(url.origin + url.pathname).toBe('https://github.com/settings/personal-access-tokens/new')
  expect(Object.fromEntries(url.searchParams)).toMatchObject({ name: 'Iglu', contents: 'write', administration: 'write', pull_requests: 'write' })
})
