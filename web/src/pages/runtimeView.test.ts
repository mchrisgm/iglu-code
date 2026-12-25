import { describe, expect, it } from 'vitest'
import type { RuntimeVersion } from '../api/client'
import { buildsOf, byLang, changedLanguages, changeLabel, changesFrom, chosenRuntimes, importRequest, rolloutState, stageLabel, daysToEOL, endingSoon, eolSoon, langName, lineOf, offeredChecksum, offerName, pickerLabel, readChecksum, upgradeLabel, usageByGroup, versionWarning, waitingFor } from './runtimeView'

const v = (lang: string, version: string, extra: Partial<RuntimeVersion> = {}): RuntimeVersion => ({
  lang,
  kind: lang === 'ruff' ? 'tool' : 'language',
  version,
  status: 'supported',
  published: true,
  artifact_ref: '',
  sha256: '',
  signature_ok: false,
  notes: '',
  igloos: 0,
  ...extra,
})

describe('runtime view', () => {
  it('groups versions by language in server order', () => {
    const groups = byLang([v('python', '3.13.1'), v('python', '3.12.8'), v('node', '22.12.0'), v('ruff', '0.8.4')])
    expect(groups.map((g) => `${langName(g.lang)} ${g.kind} ${g.versions.length}`)).toEqual(['Python language 2', 'Node.js language 1', 'ruff tool 1'])
  })

  it('offers publishing for an unpublished version and every other status otherwise', () => {
    expect(changesFrom(v('python', '3.14.0', { published: false }))).toEqual(['current', 'supported', 'blocked'])
    expect(changesFrom(v('python', '3.12.8', { status: 'current' }))).toEqual(['supported', 'deprecated', 'blocked'])
  })

  it('publishes a build that was added to a published version', () => {
    const windows = { sha256: 'b', signature_ok: true, published: false }
    const added = v('python', '3.12.8', { status: 'current', artifact_ref: 'a', windows })
    expect([waitingFor(added), changesFrom(added), changeLabel(added, 'current'), changeLabel(added, 'supported')]).toEqual([
      'Windows',
      ['current', 'supported', 'deprecated', 'blocked'],
      'Publish for Windows',
      'Make supported',
    ])
    expect(buildsOf(added).map((b) => `${b.system} ${b.signature_ok}`)).toEqual(['Linux false', 'Windows true'])
    expect(changesFrom({ ...added, status: 'deprecated' })).toEqual(['current', 'supported', 'blocked'])
    // One for Windows igloos alone is published like any other.
    const alone = v('go', '1.27.5', { published: false, windows })
    expect([waitingFor(alone), changeLabel(alone, 'supported'), buildsOf(alone).length]).toEqual([undefined, 'Publish as supported', 1])
    expect(waitingFor({ ...alone, artifact_ref: 'a', windows: { ...windows, published: true } })).toBe('Linux')
    expect(buildsOf(v('go', '1.27.5'))[0].system).toBeUndefined()
    expect(offerName({ lang: 'go', version: '1.27.5', platform: 'windows' })).toBe('Go 1.27.5 for Windows')
  })

  it('counts days to end of life and warns within 90', () => {
    const now = new Date(2026, 11, 20, 15)
    expect(daysToEOL('2027-03-20', now)).toBe(90)
    expect(daysToEOL('2026-12-19', now)).toBe(-1)
    expect(daysToEOL(undefined, now)).toBeUndefined()
    expect(eolSoon(90)).toBe(true)
    expect(eolSoon(91)).toBe(false)
    expect(eolSoon(undefined)).toBe(false)
  })

  it('reads checksums by length', () => {
    expect(readChecksum(` ${'A'.repeat(64)} `)).toEqual({ sha256: 'a'.repeat(64) })
    expect(readChecksum('b'.repeat(128))).toEqual({ sha512: 'b'.repeat(128) })
    expect(readChecksum('c'.repeat(63))).toBeUndefined()
    expect(readChecksum('z'.repeat(64))).toBeUndefined()
    expect(offeredChecksum({ lang: 'r', platform: 'linux', version: '4.6.2', url: 'u', notes_url: 'n' })).toEqual({})
    expect(offeredChecksum({ lang: 'dotnet', platform: 'linux', version: '10', url: 'u', notes_url: 'n', sha512: 'f' })).toEqual({ sha512: 'f' })
  })

  it('lists published versions ending within 90 days, soonest first', () => {
    const now = new Date(2026, 11, 20)
    const got = endingSoon(
      [
        v('node', '22.12.0', { eol_date: '2027-03-01' }),
        v('node', '20.18.1', { eol_date: '2026-04-30' }),
        v('python', '3.11.11', { eol_date: '2027-10-31' }),
        v('python', '3.10.1', { eol_date: '2027-01-01', published: false }),
        v('python', '3.9.1', { eol_date: '2026-01-01', status: 'blocked' }),
      ],
      now,
    )
    expect(got.map((r) => `${r.version} ${r.days}`)).toEqual(['20.18.1 -234', '22.12.0 71'])
  })

  it('groups report rows by group', () => {
    const rows = [
      { group_id: 'g1', group_name: 'Quant', lang: 'python', version: '3.12.8', igloos: 2 },
      { group_id: 'g1', group_name: 'Quant', lang: 'node', version: '22.12.0', igloos: 1 },
      { group_id: 'g2', group_name: 'Data', lang: 'python', version: '3.12.8', igloos: 4 },
    ]
    expect(usageByGroup(rows).map((g) => `${g.name} ${g.rows.length}`)).toEqual(['Quant 2', 'Data 1'])
  })

  it('labels picker versions, warning of deprecated ones', () => {
    const day = (d: Date) => d.toISOString().slice(0, 10)
    expect(pickerLabel({ version: '3.12.8', status: 'current' }, day)).toBe('3.12.8')
    expect(pickerLabel({ version: '3.11.11', status: 'deprecated', eol_date: '2027-10-31' }, day)).toMatch(/^3\.11\.11 \(deprecated, support ends 2027-10-(30|31)\)$/)
    expect(pickerLabel({ version: '3.11.11', status: 'deprecated' }, day)).toBe('3.11.11 (deprecated)')
  })

  it('sends only the languages with a version', () => {
    expect(chosenRuntimes({ python: '3.12.8', node: '' })).toEqual({ python: '3.12.8' })
  })
})

describe('language upgrades', () => {
  it('names an upgrade by release lines', () => {
    expect(lineOf('3.12.8')).toBe('3.12')
    expect(lineOf('22')).toBe('22')
    expect(upgradeLabel('python', '3.12.8', '3.13.1')).toBe('Upgrade Python 3.12 → 3.13')
    expect(upgradeLabel('node', '20.18.1', '22.12.0')).toBe('Upgrade Node.js 20.18 → 22.12')
  })

  it('warns about deprecated and blocked versions only', () => {
    expect(versionWarning('current', '2028-10-31')).toBeUndefined()
    expect(versionWarning('deprecated', undefined)).toBe('Deprecated')
    expect(versionWarning('deprecated', '2028-10-31')).toMatch(/^Deprecated, end of life .*2028/)
    expect(versionWarning('blocked', undefined)).toMatch(/^Blocked/)
  })
})

describe('patch rollouts', () => {
  it('names the stage and the state', () => {
    expect(stageLabel(5)).toBe('5% of igloos on its line')
    expect(stageLabel(100)).toBe('All igloos on its line')
    expect(rolloutState({ paused_reason: '', completed_at: undefined })).toEqual({ label: 'Rolling out', tone: 'info' })
    expect(rolloutState({ paused_reason: '2 of the 10 igloos it reached failed.' })).toEqual({ label: 'Paused', tone: 'danger' })
    expect(rolloutState({ paused_reason: '', completed_at: '2026-12-20T10:00:00Z' })).toEqual({ label: 'Complete', tone: 'neutral' })
  })
})

describe('import from address', () => {
  const sum = 'a'.repeat(64)
  const fields = { lang: 'ruff', platform: 'linux', version: ' 0.9.0 ', url: ' https://github.com/x/ruff.tar.gz ', checksum: sum, signature_url: '', eol_date: '', notes: ' from the mirror ' }
  it('sends only what was filled in', () => {
    expect(importRequest(fields)).toEqual({ body: { lang: 'ruff', platform: 'linux', version: '0.9.0', url: 'https://github.com/x/ruff.tar.gz', sha256: sum, notes: 'from the mirror' } })
  })
  it('says what is missing or wrong', () => {
    expect(importRequest({ ...fields, lang: '', version: '', url: 'http://x', checksum: 'abc', signature_url: 'ftp://x' }).errors).toEqual({
      lang: expect.any(String),
      version: expect.any(String),
      url: expect.any(String),
      checksum: expect.any(String),
      signature_url: expect.any(String),
    })
  })
})

describe('changedLanguages', () => {
  const has = [{ lang: 'python', version: '3.12.8' }]
  it('is nothing until a pick differs', () => {
    expect(changedLanguages(has, {})).toBeUndefined()
    expect(changedLanguages(has, { python: '3.12.8', node: '' })).toBeUndefined()
  })
  it('keeps the others, adds, and leaves out None', () => {
    expect(changedLanguages(has, { node: '22.12.0' })).toEqual({ python: '3.12.8', node: '22.12.0' })
    expect(changedLanguages(has, { python: '' })).toEqual({})
  })
})
