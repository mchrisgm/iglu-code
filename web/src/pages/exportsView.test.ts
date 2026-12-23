import { describe, expect, it } from 'vitest'
import { deletable, exportName, importable, importProblem, type IglooExport } from './exportsView'

const one = (patch: Partial<IglooExport>): IglooExport => ({ status: 'ready', igloo: 'alpha', file: 'exports:backup/ct/1/a', node: 'n1', bytes: 1, at: '2026-12-23T09:00:00Z', note: '', ...patch })

describe('full exports', () => {
  it('names a file from elsewhere by its file', () => {
    expect(exportName(one({}))).toBe('alpha')
    expect(exportName(one({ igloo: undefined, status: 'found' }))).toBe('exports:backup/ct/1/a')
  })
  it('imports what has a file, and deletes what Iglu knows of', () => {
    const at = (check: (e: IglooExport) => boolean) => (['making', 'ready', 'failed', 'gone', 'unreachable', 'found'] as const).filter((status) => check(one({ status })))
    expect(at(importable)).toEqual(['ready', 'found'])
    expect(at(deletable)).toEqual(['ready', 'failed', 'gone'])
  })
  it('says a refusal about the new owner', () => {
    expect(importProblem('name_taken', 'You already have …', 'alpha', 'Dave Diaz')).toEqual({ name: 'Dave Diaz already has an igloo called alpha. Choose another name.' })
    expect(importProblem('bad_name', 'Use 3 to 64 letters.', 'a', 'Dave Diaz')).toEqual({ name: 'Use 3 to 64 letters.' })
    expect(importProblem('igloo_limit', 'You have …', 'alpha', 'Dave Diaz')).toEqual({ other: 'Dave Diaz has as many igloos as they may.' })
    expect(importProblem('barrier', 'An information barrier …', 'alpha', 'Dave Diaz')).toEqual({ other: 'An information barrier …' })
    expect(importProblem('', '', 'alpha', 'Dave Diaz').other).toContain('Check your connection')
  })
})
