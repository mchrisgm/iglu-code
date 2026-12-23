import { describe, expect, it } from 'vitest'
import { durationText, exportText, filesText, linkReady, maxFiles, toggled, within, type DownloadRequest } from './downloadsView'

const request = (patch: Partial<DownloadRequest>): DownloadRequest => ({
  id: 'r1',
  kind: 'files',
  igloo_id: 'i1',
  igloo_name: 'risk',
  requester_id: 'u1',
  requester_name: 'Bob Brown',
  justification: '',
  status: 'pending',
  files: [{ path: 'results/summary.csv', size: 65, sha256: 'ab', mime: 'text/plain' }],
  file_count: 1,
  total_bytes: 65,
  findings: [],
  approvals_needed: 1,
  auto_approved: false,
  created_at: '2026-12-21T09:00:00Z',
  expires_at: '2026-12-24T09:00:00Z',
  ...patch,
})

describe('download requests', () => {
  const now = new Date('2026-12-21T10:00:00Z')
  it('offers the link only while it is approved, unexpired and has uses left', () => {
    expect(linkReady(request({ status: 'approved', uses_left: 1, link_expires_at: '2026-12-22T09:00:00Z' }), now)).toBe(true)
    expect(linkReady(request({ status: 'approved', uses_left: 0, link_expires_at: '2026-12-22T09:00:00Z' }), now)).toBe(false)
    expect(linkReady(request({ status: 'approved', uses_left: 1, link_expires_at: '2026-12-21T09:59:00Z' }), now)).toBe(false)
    expect(linkReady(request({ status: 'pending' }), now)).toBe(false)
    expect(linkReady(request({ kind: 'duplicate', status: 'approved', uses_left: 1, link_expires_at: '2026-12-22T09:00:00Z' }), now)).toBe(false)
  })
  it('chooses at most 20 files, each once', () => {
    let chosen: string[] = []
    for (let i = 0; i < 25; i++) chosen = toggled(chosen, `f${i}`, true)
    expect(chosen).toHaveLength(maxFiles)
    expect(toggled(['a'], 'a', true)).toEqual(['a'])
    expect(toggled(['a', 'b'], 'a', false)).toEqual(['b'])
  })
  it('names paths inside the work folder', () => {
    expect(within('.', 'notes.md')).toBe('notes.md')
    expect(within('results', 'summary.csv')).toBe('results/summary.csv')
  })
  it('says how long an approval took', () => {
    expect(durationText(20)).toBe('1 min')
    expect(durationText(45 * 60)).toBe('45 min')
    expect(durationText(3 * 3600 + 20 * 60)).toBe('3 h 20 min')
    expect(durationText(2 * 86400 + 4 * 3600)).toBe('2 d 4 h')
  })
  it('names the files of a request briefly', () => {
    expect(filesText(request({}))).toBe('summary.csv')
    expect(filesText(request({ files: [...request({}).files, { path: 'notes.md', size: 1, sha256: '', mime: '' }], file_count: 2 }))).toBe('summary.csv and 1 more')
    // A site's request names the site, and never offers a download.
    const site = request({ site: { id: 's', name: 'ops-docs' }, file_count: 3200, status: 'approved', uses_left: 1, link_expires_at: '2026-12-22T09:00:00Z' })
    expect(filesText(site)).toBe('Publish ops-docs (3200 files)')
    expect(filesText(request({ kind: 'duplicate', files: [], file_count: 0 }))).toBe('Duplicate risk')
    expect(linkReady(site, new Date('2026-12-21T10:00:00Z'))).toBe(false)
  })
  it('offers an export once it is approved, and says what is in it', () => {
    const made = { files: 1204, bytes: 5_000_000, without: ['node_modules'], left_out: 1, left_out_first: [] }
    const work = request({ kind: 'work', status: 'approved', uses_left: 1, link_expires_at: '2026-12-22T09:00:00Z', export: made })
    expect(filesText(work)).toBe('Work folder of risk')
    expect(linkReady(work, now)).toBe(true)
    expect(exportText(made)).toBe('1,204 files, without node_modules')
    expect(exportText({ ...made, files: 1, without: ['node_modules', '.venv'] })).toBe('1 file, without node_modules and .venv')
    expect(exportText({ ...made, without: [] })).toBe('1,204 files')
  })
})

describe('DLP pattern drafts', () => {
  it('keeps only a whole draft across a sign-in', async () => {
    const { keptPattern, patternDraft } = await import('./downloadsView')
    expect(keptPattern({ ...patternDraft(), name: 'Client id' })).toEqual({ id: '', name: 'Client id', description: '', regex: '' })
    expect(keptPattern({ name: 'x' })).toBeUndefined()
    expect(keptPattern(null)).toBeUndefined()
  })
  it('tries a pattern on a sample', async () => {
    const { tryPattern } = await import('./downloadsView')
    expect(tryPattern('\\bCL-[0-9]{6}\\b', 'see CL-123456')).toBe(true)
    expect(tryPattern('\\bCL-[0-9]{6}\\b', 'see CL-12')).toBe(false)
    expect(tryPattern('(', 'x')).toBeUndefined()
  })
})
