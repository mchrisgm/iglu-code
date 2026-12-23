import { describe, expect, it } from 'vitest'
import { bytesText, charts, cleanupHint, eventFailed, eventText, liveCharts, type GraphPoint, canClone } from './iglooPageView'

const point = (over: Partial<GraphPoint> = {}): GraphPoint => ({
  time: '2026-12-20T10:00:00Z',
  cpu: 0.25,
  cores: 2,
  memory: 1024,
  memoryMax: 4096,
  disk: 10,
  diskMax: 100,
  netIn: 5,
  netOut: 6,
  diskRead: 0,
  diskWrite: 0,
  ...over,
})

describe('bytesText', () => {
  it('uses binary multiples with one decimal below ten', () => {
    expect(bytesText(0)).toBe('0 B')
    expect(bytesText(1023)).toBe('1023 B')
    expect(bytesText(1536)).toBe('1.5 KB')
    expect(bytesText(20 * 1024 ** 3)).toBe('20 GB')
    expect(bytesText(2 * 1024 ** 5)).toBe('2048 TB')
  })
})

describe('charts', () => {
  it('scales to the igloo’s own limits, from the latest sample that has them', () => {
    const [cpu, memory, disk, network] = charts([point(), point({ memoryMax: 8192, diskMax: null })], false)
    expect(cpu.max).toBe(1)
    expect(memory.max).toBe(8192)
    expect(disk.max).toBe(100)
    expect(network.max).toBe(0)
    expect(network.series.map((s) => s.name)).toEqual(['In', 'Out'])
  })
  it('keeps gaps as gaps', () => {
    const [cpu] = charts([point({ cpu: null }), point()], false)
    expect(cpu.series[0].values).toEqual([null, 0.25])
  })
  it('draws the GPU of an igloo that had one, and not what its driver does not say', () => {
    const gpu = charts([point(), point({ gpu: 0.5, gpuMemory: 0.25 })], false)[4]
    expect(gpu).toMatchObject({ title: 'GPU', max: 1, series: [{ name: 'Busy', values: [null, 0.5] }, { name: 'Memory', values: [null, 0.25] }] })
    const slice = charts([point({ gpuMemory: 0.25 })], false)[4]
    expect(slice.series.map((s) => s.name)).toEqual(['Memory'])
    expect(charts([point()], false)).toHaveLength(4)
  })
  it('shows only the disk of a saved igloo', () => {
    expect(charts([point()], true).map((c) => c.title)).toEqual(['Disk'])
  })
})

describe('eventText', () => {
  it('says who asked, and how an action ended', () => {
    expect(eventText({ at: '', kind: 'action.start', by: 'Kim Khan' })).toBe('Start asked for by Kim Khan')
    expect(eventText({ at: '', kind: 'action.save_point.delete' })).toBe('Deleting a save point asked for')
    expect(eventText({ at: '', kind: 'action.done', action: 'finish' })).toBe('Finish work finished')
    expect(eventText({ at: '', kind: 'action.done', action: 'copy' })).toBe('Duplicate finished')
    expect(eventText({ at: '', kind: 'action.pr_update', by: 'Kim Khan' })).toBe('Update from the pull request asked for by Kim Khan')
    expect(eventText({ at: '', kind: 'action.failed', action: 'start', error: 'no room' })).toBe('Start failed: no room')
    expect(eventText({ at: '', kind: 'placement', what: 'pve2: 40% committed after placing it' })).toBe('Placed on pve2: 40% committed after placing it')
    expect(eventText({ at: '', kind: 'moved', what: 'pve1 to pve2' })).toBe('Moved from pve1 to pve2')
    expect(eventText({ at: '', kind: 'template.requested', by: 'Kim Khan', what: 'quant-base' })).toBe('Saving as the team template quant-base asked for by Kim Khan')
    expect(eventText({ at: '', kind: 'template.published', what: 'quant-base' })).toBe('The team template quant-base was published')
    expect(eventText({ at: '', kind: 'setup.step_ended', step: 'Install', result: 'succeeded' })).toBe('Setup step Install finished')
    expect(eventText({ at: '', kind: 'setup.step_ended', step: 'Install', result: 'failed', error: 'It exited with code 2.' })).toBe('Setup step Install failed: It exited with code 2.')
    expect(eventText({ at: '', kind: 'setup.done', repo: 'firm/risk' })).toBe('Finished the setup firm/risk asks for')
    expect(eventFailed({ at: '', kind: 'setup.step_ended', result: 'timed_out' })).toBe(true)
    expect(eventFailed({ at: '', kind: 'setup.step_ended', result: 'succeeded' })).toBe(false)
    expect(eventText({ at: '', kind: 'settings.edited', by: 'Kim Khan', keys: ['igloos.cores'] })).toBe('Settings changed by Kim Khan: igloos.cores')
    expect(eventText({ at: '', kind: 'clone.failed', repo: 'acme/api' })).toBe('Couldn’t clone acme/api')
  })
  it('says what became of the person’s own editor setup', () => {
    const at = ''
    expect(eventText({ at, kind: 'settings.extensions', installed: ['a.b'], skipped: ['c.d', 'e.f'], not_installed: [{ id: 'g.h', error: 'not found' }] })).toBe(
      'Installed editor extensions: a.b. Skipped by policy: c.d, e.f. Couldn’t install g.h (not found).',
    )
    expect(eventText({ at, kind: 'settings.extensions' })).toBe('Editor extensions are up to date')
    expect(eventText({ at, kind: 'dotfiles.applied', repo: 'ana/dotfiles', script: 'install.sh' })).toBe('Applied dotfiles from ana/dotfiles: ran install.sh')
    expect(eventText({ at, kind: 'dotfiles.applied', repo: 'ana/dotfiles', linked: ['.bashrc', '.vimrc'] })).toBe('Applied dotfiles from ana/dotfiles: linked .bashrc, .vimrc')
    expect(eventText({ at, kind: 'dotfiles.applied', repo: 'ana/dotfiles' })).toBe('Applied dotfiles from ana/dotfiles: nothing to link')
    expect(eventText({ at, kind: 'dotfiles.failed', error: 'timed out' })).toBe('Couldn’t apply dotfiles: timed out')
  })
  it('marks failures', () => {
    expect(eventFailed({ at: '', kind: 'settings.extensions', installed: ['a.b'], skipped: ['c.d'] })).toBe(false)
    expect(eventFailed({ at: '', kind: 'settings.extensions', not_installed: [{ id: 'g.h', error: 'x' }] })).toBe(true)
    expect(eventFailed({ at: '', kind: 'clone.failed' })).toBe(true)
    expect(eventFailed({ at: '', kind: 'action.done' })).toBe(false)
  })
})

describe('cleanupHint', () => {
  it('names the largest folder', () => {
    const usage = { checked: true, path: '/home/dev/work', folders: [{ name: 'data', bytes: 3 * 1024 ** 3 }], restBytes: 0, complete: true }
    expect(cleanupHint(usage)).toMatch(/^data is the largest folder, at 3 GB\./)
    expect(cleanupHint({ ...usage, folders: [] })).toBe('')
  })
})

describe('liveCharts', () => {
  it('draws CPU, memory, network and disk I/O from the agent’s samples', () => {
    const s = (cpu: number) => ({ ts: '2026-12-20T10:00:00Z', cpu, cores: 2, memory: 2 ** 30, memory_max: 4 * 2 ** 30, net_in: 1, net_out: 2, disk_read: 3, disk_write: 4 })
    const c = liveCharts([s(0.1), s(0.3)])
    expect(c.map((x) => x.title)).toEqual(['CPU', 'Memory', 'Network', 'Disk I/O'])
    expect(c[0].series[0].values).toEqual([0.1, 0.3])
    expect(c[1].max).toBe(4 * 2 ** 30)
    expect(c[3].series.map((x) => x.values[0])).toEqual([3, 4])
    const gpu = liveCharts([s(0.1), { ...s(0.3), gpu: { cards: 1, use: 0.8, memory: 2 ** 30, memory_max: 4 * 2 ** 30 } }])[4]
    expect(gpu.series.map((x) => x.values)).toEqual([[null, 0.8], [null, 0.25]])
  })
})

describe('canClone', () => {
  it('is for the owner of a running igloo', () => {
    expect(canClone('running', true)).toBe(true)
    expect(canClone('stopped', true)).toBe(false)
    expect(canClone('running', false)).toBe(false)
  })
})
