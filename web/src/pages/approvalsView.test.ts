import { describe, expect, it } from 'vitest'
import { approvalTitle, type Approval } from './approvalsView'

describe('approvalTitle', () => {
  it.each<[Approval['kind'], string, string]>([
    ['access', 'CPU cores', 'Dave Diaz: more access: CPU cores'],
    ['data', 'Trades (UAT)', 'Dave Diaz: access to Trades (UAT)'],
    ['download', '1 from alpha', 'Dave Diaz: download 1 file from alpha'],
    ['download', '3 from alpha', 'Dave Diaz: download 3 files from alpha'],
    ['duplicate', 'alpha', 'Dave Diaz: duplicate the igloo alpha'],
    ['export', 'alpha', 'Dave Diaz: export the work folder of alpha'],
    ['transfer', 'alpha', 'Dave Diaz offers you the igloo alpha'],
    ['publish', 'ops-docs', 'Dave Diaz: publish the site ops-docs'],
    ['template', 'quant-base', 'Dave Diaz: share the team template quant-base'],
    ['change', 'changePolicy', 'Dave Diaz: change a policy'],
    ['crossing', 'Research wall', 'Dave Diaz: cross Research wall'],
  ])('says what a %s request asks', (kind, subject, want) => {
    expect(approvalTitle({ kind, subject, requester: 'Dave Diaz' })).toBe(want)
  })
})
