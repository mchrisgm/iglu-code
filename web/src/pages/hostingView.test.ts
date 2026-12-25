import { describe, expect, it } from 'vitest'
import { allowedExposures, keptAwake, keptAwakeNote, draftOf, formOf, hourly, folderText, inWork, latestEnd, line, sparkPath, suggestName, summary, words, type HostingLimits, type Site, linkTarget } from './hostingView'

const limits: HostingLimits = {
  enabled: true, types: ['live_port', 'static_live'], managed_processes: true, max_exposure: 'iglu_users', audience: 'same_group', audience_groups: [], ports: ['1024-65535'],
  max_sites: 5, sites: 1, max_days: { iglu_users: 30 }, keep_awake: 'while_shared', in_project: false, wake_on_request: true, default_exposure: 'private', csp_sources: ['cdn.firm.internal'], zone: 'apps.firm.internal',
}

describe('suggestName', () => {
  it('names a server after its process and port, or app-<port>', () => {
    expect(suggestName({ port: 8501, process: 'streamlit' })).toBe('streamlit-8501')
    expect(suggestName({ port: 3000, process: 'Node.js server' })).toBe('node-js-server-3000')
    expect(suggestName({ port: 9000, process: 'r' })).toBe('app-9000')
  })
})

describe('words and line', () => {
  it('splits a command into argv, keeping quoted words whole, and back', () => {
    expect(words('streamlit run "my app.py" --server.port 8501')).toEqual(['streamlit', 'run', 'my app.py', '--server.port', '8501'])
    expect(words("  python -m http.server  ")).toEqual(['python', '-m', 'http.server'])
    expect(line(['streamlit', 'run', 'my app.py'])).toBe('streamlit run "my app.py"')
  })
})

describe('formOf and draftOf', () => {
  it('starts with the default exposure and sends only what the type uses', () => {
    const f = { ...formOf(limits, { type: 'live_port', port: '8501', name: ' streamlit-8501 ' }), command: 'streamlit run app.py', keepAwake: true }
    expect(draftOf(f)).toMatchObject({ name: 'streamlit-8501', type: 'live_port', port: 8501, folder: undefined, process: { argv: ['streamlit', 'run', 'app.py'] }, exposure: 'private', keep_awake: true })
    expect(draftOf({ ...f, workdir: ' app ', env: 'PORT=8501\n\nDEBUG' }).process).toEqual({ argv: ['streamlit', 'run', 'app.py'], workdir: 'app', env: { PORT: '8501', DEBUG: '' } })
    // Embedding and the extra sources are the owner's to set; sources are for static types only.
    const shared = { ...formOf(limits, { type: 'static_live', folder: 'site', name: 'docs' }), allowEmbed: true, csp: ['cdn.firm.internal'] }
    expect(draftOf(shared)).toMatchObject({ allow_embed: true, csp_sources: ['cdn.firm.internal'] })
    expect(draftOf({ ...shared, type: 'live_port' })).toMatchObject({ csp_sources: [], index_file: undefined, spa_fallback: undefined })
    expect(draftOf({ ...shared, indexFile: ' home.html ', spaFallback: false })).toMatchObject({ index_file: 'home.html', spa_fallback: false })
    const folder = draftOf({ ...formOf(limits, { type: 'static_live', folder: 'site', name: 'docs' }), groups: ['g'] })
    expect(folder).toMatchObject({ port: undefined, folder: 'site', process: undefined, audience: { users: [], groups: [] } })
  })
  it('fills from a site and keeps what the form does not edit', () => {
    const site = { name: 'fx-dash', type: 'live_port', port: 8050, exposure: 'iglu_users', audience: { users: ['u'], groups: [] }, keep_awake: false, wake_on_request: true,
      health_path: '/health', pass_identity: true, allow_embed: true, csp_sources: ['cdn.firm.internal'], process: { argv: ['python', 'app.py'], workdir: '/home/dev/work/fx', env: { A: '1=2' } } } as unknown as Site
    const f = formOf(limits, {}, site)
    expect(f).toMatchObject({ workdir: 'fx', env: 'A=1=2', name: 'fx-dash', port: '8050', command: 'python app.py', users: ['u'], healthPath: '/health' })
    expect(draftOf(f)).toMatchObject({ allow_embed: true, csp_sources: [], process: { argv: ['python', 'app.py'], workdir: 'fx', env: { A: '1=2' } }, audience: { users: ['u'], groups: [] } })
  })
  it('names folders inside the work folder', () => {
    expect(['/home/dev/work', '/home/dev/work/a/b', '/home/dev/workers', ''].map(inWork)).toEqual(['.', 'a/b', '/home/dev/workers', ''])
    expect(folderText('/home/dev/work/a')).toBe('work/a')
  })
})

describe('summary', () => {
  it('says who can open the site in words', () => {
    const f = formOf(limits)
    expect(summary(f, [])).toBe('Who can open this: only you. Same rules as this igloo.')
    expect(summary({ ...f, exposure: 'iglu_users', groups: ['q'], users: ['a', 'b'] }, ['Quant Research'])).toBe(
      'Who can open this: members of Quant Research and 2 people, on the firm network. Same rules as this igloo.',
    )
    expect(summary({ ...f, exposure: 'iglu_users' }, [])).toContain('nobody yet')
    expect(summary({ ...f, collaborators: true }, [])).toContain('you and the project’s collaborators')
    expect(draftOf({ ...f, collaborators: true })).toMatchObject({ include_collaborators: true })
    expect(draftOf({ ...f, collaborators: true, exposure: 'firm' })).toMatchObject({ include_collaborators: false })
    expect(summary({ ...f, exposure: 'firm', expires: '2027-01-16' }, [])).toMatch(/^Who can open this: anyone at the firm who signs in, on the firm network\. Until (16 Jan|Jan 16)\./)
  })
})

describe('limits', () => {
  it('offers exposures up to the cap and the latest end for each', () => {
    expect(allowedExposures(limits)).toEqual(['private', 'iglu_users'])
    expect(latestEnd(limits, 'iglu_users', new Date(2026, 11, 21, 9))).toBe('2027-01-19')
    expect(latestEnd(limits, 'private')).toBe('')
  })
})

describe('sparklines', () => {
  it('fills 24 hours ending now and scales to the box', () => {
    const now = new Date('2026-12-21T10:30:00Z')
    const points = hourly([{ hour: '2026-12-21T10:00:00Z', requests: 4, errors: 1 }, { hour: '2026-12-21T08:00:00Z', requests: 2, errors: 0 }], 'requests', now)
    expect(points).toHaveLength(24)
    expect(points.slice(-3)).toEqual([2, 0, 4])
    expect(sparkPath([0, 2, 4], 10, 4)).toBe('M0.0,4.0 L5.0,2.0 L10.0,0.0')
  })
})

describe('deep links into the Hosting tab', () => {
  const limits = { types: ['live_port'], sites: 1, max_sites: 3 } as unknown as HostingLimits
  const site = { name: 'riskapp', port: 8501 } as unknown as Site
  it('names a new port, pre-filled, and opens the site of a hosted one', () => {
    expect(linkTarget({ action: 'host-port', port: 9000 }, [site], limits)).toEqual({ start: { type: 'live_port', port: '9000', name: 'app-9000' } })
    expect(linkTarget({ action: 'host-port', port: 8501 }, [site], limits)).toEqual({ site })
    expect(linkTarget({ action: 'rename-site', site: 'riskapp' }, [site], limits)).toEqual({ site })
  })
  it('says why nothing opens', () => {
    expect(linkTarget({ action: 'rename-site', site: 'gone' }, [site], limits)).toBe('This igloo has no site named gone.')
    expect(linkTarget({ action: 'host-port', port: 9000 }, [], { ...limits, sites: 3 })).toContain('as many sites')
    expect(linkTarget({ action: 'host-port', port: 9000 }, [], { ...limits, types: [] })).toContain('policies')
  })
})

describe('keptAwake', () => {
  it('names the sites a finish puts to sleep', () => {
    const site = (name: string, keep_awake: boolean) => ({ name, keep_awake }) as unknown as Site
    expect(keptAwake([site('a', true), site('b', false), site('c', true)])).toEqual(['a', 'c'])
  })
  it('says what an always-on igloo needs', () => {
    expect(keptAwakeNote({ keep_awake: 'always_on' })).toContain('budget')
    expect(keptAwakeNote({ keep_awake: 'while_shared' })).toContain('While the site is shared')
  })
})
