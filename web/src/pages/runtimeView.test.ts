import { describe, expect, it } from 'vitest'
import type { RuntimeVersion } from '../api/client'
import { byLang, changesFrom, daysToEOL, eolSoon, langName, offeredChecksum, readChecksum } from './runtimeView'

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
    expect(changesFrom({ status: 'supported', published: false })).toEqual(['current', 'supported', 'blocked'])
    expect(changesFrom({ status: 'current', published: true })).toEqual(['supported', 'deprecated', 'blocked'])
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
    expect(offeredChecksum({ lang: 'r', version: '4.6.2', url: 'u', notes_url: 'n' })).toEqual({})
    expect(offeredChecksum({ lang: 'dotnet', version: '10', url: 'u', notes_url: 'n', sha512: 'f' })).toEqual({ sha512: 'f' })
  })
})
