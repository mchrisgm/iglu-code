import { describe, expect, it } from 'vitest'
import { actions, archiveEndsSoon, archiveText, badgeOf, backupScheduleText, verifyText, backupTitle, blockedText, busy, editorAction, editorActionOpen, editorActionRefused, editorPageAction, deletable, lifetimeOver, lifetimeText, moveName, practiceText, policyText, repoText, savePointKind, savePointRows, sizeText, startLabel, statusLabel, statusTone, unsavedText, restoredName, waitText, type Igloo } from './iglooView'

describe('status', () => {
  it('words every status and marks running warm, error red', () => {
    expect(statusLabel('running')).toBe('Running')
    expect(statusLabel('configuring')).toBe('Configuring')
    expect(statusTone('running')).toBe('running')
    expect(statusTone('error')).toBe('danger')
    expect(statusTone('stopped')).toBe('neutral')
    expect(statusTone('starting')).toBe('info')
  })

  it('treats the in-between statuses as busy, so the page keeps watching', () => {
    expect(busy('queued')).toBe(true)
    expect(busy('cloning')).toBe(true)
    expect(busy('running')).toBe(false)
    expect(busy('saved')).toBe(false)
  })

  it('offers start when stopped or saved and stop when running', () => {
    expect(actions('stopped')).toEqual({ edit: true, start: true, open: false, stop: false, retry: false, finish: false, savePoints: true, remove: true })
    expect(actions('saved')).toEqual({ edit: true, start: true, open: false, stop: false, retry: false, finish: false, savePoints: true, remove: true })
    expect(actions('running')).toEqual({ edit: true, start: false, open: true, stop: true, retry: false, finish: true, savePoints: true, remove: true })
    // Under review by IT: the owner can do nothing with it (spec §15.2).
    expect(actions('quarantined')).toEqual({ edit: false, start: false, open: false, stop: false, retry: false, finish: false, savePoints: false, remove: false })
    expect(actions('stopped', true).start).toBe(false)
    expect(actions('creating')).toEqual({ edit: false, start: false, open: false, stop: false, retry: false, finish: false, savePoints: false, remove: false })
    expect(actions('error')).toEqual({ edit: false, start: false, open: false, stop: false, retry: true, finish: false, savePoints: false, remove: true })
  })

  it('resumes a saved igloo and starts a stopped one', () => {
    expect(startLabel('saved')).toBe('Resume')
    expect(startLabel('stopped')).toBe('Start')
    expect(startLabel('archived')).toBe('Resume')
  })
})

describe('an archived igloo', () => {
  const archive = { archived_at: '2026-12-01T09:00:00Z', size_bytes: 3 * 2 ** 30, deletes_at: '2027-03-01T09:00:00Z' }

  it('can only be resumed or deleted', () => {
    expect(actions('archived')).toEqual({ edit: false, start: true, open: false, stop: false, retry: false, finish: false, savePoints: false, remove: true })
  })

  it('says what is kept, and until when', () => {
    expect(archiveText(archive, false)).toBe('Archived on Dec 1, 2026, taking 3 GB. Resuming it takes a few minutes. It is deleted on Mar 1, 2027 unless you resume it before then.')
    expect(archiveText({ ...archive, deletes_at: undefined }, false)).toBe('Archived on Dec 1, 2026, taking 3 GB. Resuming it takes a few minutes.')
  })

  it('does not offer a resume that would be refused', () => {
    const settings = { 'igloos.max_lifetime_days': 30 }
    expect(lifetimeOver('2026-11-20T09:00:00Z', settings, new Date('2026-12-20T08:59:59Z'))).toBe(false)
    expect(lifetimeOver('2026-11-20T09:00:00Z', settings, new Date('2026-12-20T09:00:00Z'))).toBe(true)
    expect(lifetimeOver('2020-11-20T09:00:00Z', { 'igloos.max_lifetime_days': 0 }, new Date())).toBe(false)
    expect(archiveText(archive, true)).toBe(
      'Archived on Dec 1, 2026, taking 3 GB. Its lifetime is over, so it can’t resume. It is deleted on Mar 1, 2027: ask an administrator before then if you still need its files.',
    )
    expect(blockedText('2027-01-05T09:00:00Z', new Date('2027-01-05T09:00:00Z'), true)).toContain('it can’t resume')
    expect(blockedText('2027-01-05T09:00:00Z', new Date('2027-01-01T09:00:00Z'), true)).toContain('resume it before then')
  })

  it('stands out in its last 14 days', () => {
    expect(archiveEndsSoon(archive, new Date('2027-02-15T08:59:59Z'))).toBe(false)
    expect(archiveEndsSoon(archive, new Date('2027-02-15T09:00:00Z'))).toBe(true)
    expect(archiveEndsSoon({ ...archive, deletes_at: undefined }, new Date('2030-01-01'))).toBe(false)
  })
})

describe('host unavailable', () => {
  it('replaces the badge while the node is offline', () => {
    const ig = { status: 'running' } as Igloo
    expect(badgeOf(ig)).toEqual({ label: 'Running', tone: 'running' })
    expect(badgeOf({ ...ig, host_unavailable: true })).toEqual({ label: 'Host unavailable', tone: 'danger' })
    expect(badgeOf({ ...ig, setup: { state: 'failed', step: 2, steps: 3 } })).toEqual({ label: 'Running (setup failed)', tone: 'danger' })
    expect(badgeOf({ ...ig, status: 'saved', setup: { state: 'failed', step: 2, steps: 3 } }).label).toBe('Saved')
    expect(badgeOf({ ...ig, status: 'saved', programs_saved: true }).label).toBe('Saved with programs running')
  })
})

describe('facts', () => {
  it('reads the size from the settings', () => {
    expect(sizeText({ 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 })).toBe('2 cores · 4 GB memory · 20 GB disk')
    expect(sizeText({ 'igloos.cores': 1, 'igloos.memory_mb': 1536, 'igloos.disk_gb': 8 })).toBe('1 core · 1.5 GB memory · 8 GB disk')
    expect(sizeText({})).toBe('')
  })

  it('names the repositories, or a blank workspace', () => {
    expect(policyText([])).toBe('')
    expect(policyText([{ id: 'a', name: 'Contractors', version: 2 }, { id: 'b', name: 'Dev-Standard', version: 7 }])).toBe('Contractors v2, Dev-Standard v7')
    expect(repoText([])).toBe('Blank workspace')
    expect(repoText([{ provider: 'github', repo: 'firm/app', branch: 'main' }])).toBe('firm/app (main)')
    expect(repoText([{ provider: 'github', repo: 'firm/app' }, { provider: 'azure_devops', repo: 'firm/Risk/model' }])).toBe('firm/app and 1 more')
  })

  it('says how long is left of the lifetime', () => {
    const made = '2026-12-01T10:00:00Z'
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 30 }, new Date('2026-12-18T10:00:00Z'))).toBe('Ends in 13 days')
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 30 }, new Date('2026-12-30T22:00:00Z'))).toBe('Ends in 12 hours')
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 30 }, new Date('2027-01-02T10:00:00Z'))).toBe('Lifetime over')
    expect(practiceText('2026-12-22T10:00:00Z', new Date('2026-12-21T11:00:00Z'))).toBe('Deleted in 23 hours, with everything in it.')
    expect(practiceText('2026-12-22T10:00:00Z', new Date('2026-12-22T10:00:00Z'))).toBe('Being deleted, with everything in it.')
    expect(lifetimeText(made, { 'igloos.max_lifetime_days': 0 }, new Date())).toBe('No time limit')
    expect(lifetimeText(made, {}, new Date())).toBe('No time limit')
  })
})

describe('unsaved work', () => {
  it('says what each repository holds that is on no remote', () => {
    expect(unsavedText({ dir: 'notes', branch: 'main', changed: 2, unpushed: 0, elsewhere: 0, files: [] })).toBe('notes on main: 2 changed files')
    expect(unsavedText({ dir: 'api', branch: 'fix', changed: 1, unpushed: 3, elsewhere: 0, files: [] })).toBe('api on fix: 1 changed file, 3 commits not pushed')
    expect(unsavedText({ dir: 'web', branch: '', changed: 0, unpushed: 1, elsewhere: 0, files: [] })).toBe('web: 1 commit not pushed')
    expect(unsavedText({ dir: 'web', branch: 'main', changed: 0, unpushed: 0, elsewhere: 2, files: [] })).toBe('web on main: 2 commits not pushed on other branches or stashed')
  })
})

describe('save points', () => {
  it('names each kind and newest first', () => {
    const points = [
      { name: 'base', note: 'first configure', kind: 'base' as const },
      { name: 'save-20261218-093000', note: 'before refactor', kind: 'save' as const, taken_at: '2026-12-18T09:30:00Z' },
      { name: 'auto-20261218-120000', note: '', kind: 'auto' as const, taken_at: '2026-12-18T12:00:00Z' },
    ]
    expect(savePointRows(points).map((p) => p.name)).toEqual(['auto-20261218-120000', 'save-20261218-093000', 'base'])
    expect(savePointKind('base')).toBe('As first set up')
    expect(savePointKind('save')).toBe('Saved')
    expect(savePointKind('auto')).toBe('Autosave')
    expect(savePointKind('forensic')).toBe('Kept for review')
    expect(savePointKind('other')).toBe('Taken outside Iglu')
  })

  it('lets people delete only their saves and autosaves', () => {
    expect(['base', 'save', 'auto', 'forensic', 'other'].map((k) => deletable(k as 'base'))).toEqual([false, true, true, false, false])
  })
})

describe('blockedText', () => {
  const now = new Date('2026-12-20T12:00:00Z')
  it('says when the igloo will be stopped', () => {
    expect(blockedText('2027-01-03T00:00:00Z', now)).toMatch(/^Its template version is blocked\. It will be saved and stopped on .*2027.*\. Move it to a newer version before then\.$/)
  })
  it('says it stays stopped once the grace period is over', () => {
    expect(blockedText('2026-12-19T00:00:00Z', now)).toBe('Its template version is blocked, so it stays stopped. Move it to a newer version.')
  })
})

describe('moveName', () => {
  it('takes the first free number', () => {
    expect(moveName('alpha', [])).toBe('alpha-2')
    expect(moveName('alpha', ['alpha-2', 'alpha-3'])).toBe('alpha-4')
  })
  it('stays within 64 characters', () => {
    const long = 'a'.repeat(63) + 'b'
    expect(moveName(long, [])).toHaveLength(64)
    expect(moveName(long, []).endsWith('-2')).toBe(true)
  })
})

describe('editor deep links', () => {
  it('opens only the dialogs it knows, and only from an editor', () => {
    expect(editorAction(new URLSearchParams('igloo=a&action=finish&source=editor'))).toEqual({ igloo: 'a', action: 'finish' })
    expect(editorAction(new URLSearchParams('igloo=a&action=save-points&source=editor'))).toEqual({ igloo: 'a', action: 'save-points' })
    expect(editorAction(new URLSearchParams('igloo=a&action=delete&source=editor'))).toBeUndefined()
    expect(editorAction(new URLSearchParams('igloo=a&action=finish'))).toBeUndefined()
    expect(editorAction(new URLSearchParams('action=finish&source=editor'))).toBeUndefined()
  })
  it('knows the dialogs that open on the igloo’s own page, pre-filled', () => {
    const of = (q: string) => editorPageAction(new URLSearchParams(q))
    expect(of('action=host-port&port=8501')).toEqual({ action: 'host-port', port: 8501, editor: false })
    expect(of('action=rename-site&site=riskapp&source=editor')).toEqual({ action: 'rename-site', site: 'riskapp', editor: true })
    expect(of('action=request-access&data=trades-uat&source=editor')).toEqual({ action: 'request-access', data: 'trades-uat', editor: true })
    expect(of('action=run-job&job=j1&source=editor')).toEqual({ action: 'run-job', job: 'j1', editor: true })
    expect(of('action=report-problem&source=editor')).toEqual({ action: 'report-problem', editor: true })
    for (const q of ['action=run-job', 'action=host-port&port=0', 'action=host-port&port=70000', 'action=host-port&port=85x', 'action=rename-site', 'action=request-access', 'action=finish&source=editor', '']) {
      expect(of(q)).toBeUndefined()
    }
  })
  it('follows the card buttons and says why not', () => {
    expect(editorActionOpen('finish', actions('running'))).toBe(true)
    expect(editorActionOpen('finish', actions('stopped'))).toBe(false)
    expect(editorActionOpen('settings', actions('stopped'))).toBe(true)
    expect(editorActionRefused('finish', 'risk-model', 'stopped')).toBe('You can’t finish work on risk-model while it is stopped.')
  })
})

describe('waiting', () => {
  it('says its place in the queue and when it gives up', () => {
    const until = new Date(2026, 11, 21, 14, 30).toISOString()
    expect(waitText(2, until)).toBe('Position 2 in the queue. It gives up at 14:30 if no room frees up.')
    expect(waitText(0, until)).toBe('It gives up at 14:30 if no room frees up.')
  })
})

describe('backups', () => {
  it('names a backup by when it was taken, and says what the policy does', () => {
    expect(backupTitle(new Date(2026, 11, 17, 2, 14))).toBe('Backup 17 Dec 02:14')
    expect(backupScheduleText('off')).toContain('not backed up')
    expect(backupScheduleText('daily')).toContain('every night')
    expect(restoredName('alpha')).toBe('alpha-restored')
    expect(restoredName('a'.repeat(64))).toHaveLength(64)
  })
})

describe('verifyText', () => {
  it('says what a verify job found, and nothing before one has looked', () => {
    expect([verifyText('ok'), verifyText('failed'), verifyText(undefined)]).toEqual(['Verified', 'Verification failed', ''])
  })
})
