import { describe, expect, it } from 'vitest'
import { anonymousWarning, authModesText, bodyOf, bytesText, configBody, draftOf, needsMicrosoft, reportBySource, reportPath, slugFrom, viaText, withClassification, withType, type DataAccessHolder, type DataAccessReportRow, type DataSource } from './dataSourceView'

const me = { id: 'u1', name: 'Carol Clark' }

const source: DataSource = {
  id: 's1',
  slug: 'trades-uat',
  name: 'Trades UAT',
  description: '',
  type: 'postgres',
  environment: 'uat',
  classification: 'confidential',
  owners: ['u1'],
  people: { u1: 'Carol Clark' },
  config: { host: 'trades.db.firm.example', port: 5432, database: 'trades', sslmode: 'verify-full' },
  targets: [{ host: 'trades.db.firm.example', port: 5432, proxied: false }],
  auth_modes: ['service'],
  secrets: { read: 'trades-ro' },
  discoverable: true,
  barrier_side: '',
  tags: ['trades', 'market-data'],
  docs_url: '',
  owner_can_grant: false,
  enabled: true,
  version: 3,
  updated_at: '2026-12-01T00:00:00Z',
  review_due: '2027-06-01T00:00:00Z',
}

describe('the data source form', () => {
  it('round-trips a source into the body the API takes', () => {
    const body = bodyOf(draftOf(source, me))
    expect(body).toMatchObject({
      name: 'Trades UAT',
      type: 'postgres',
      owners: ['u1'],
      config: { host: 'trades.db.firm.example', port: 5432, database: 'trades', sslmode: 'verify-full' },
      secrets: { read: 'trades-ro' },
      tags: ['trades', 'market-data'],
      review_due: '2027-06-01T00:00:00Z',
    })
    expect(body).not.toHaveProperty('steward')
  })

  it('starts a new source owned by the person, with the service account', () => {
    const d = draftOf(undefined, me)
    expect(d.owners).toEqual([me])
    expect(d.auth_modes).toEqual(['service'])
    expect(d.config.sslmode).toBe('verify-full')
  })

  it('sends only the type’s settings, typed, leaving empty ones to the server', () => {
    expect(configBody('smb', { unc: '\\\\fs\\share', domain: '', min_dialect: '3.1.1', seal: true, dfs: false, subpaths_allowed: 'desk\n\nother ' })).toEqual({
      unc: '\\\\fs\\share',
      min_dialect: '3.1.1',
      seal: true,
      subpaths_allowed: ['desk', 'other'],
    })
    expect(configBody('odbc_generic', { host: 'db', port: '6000', driver: 'PostgreSQL Unicode', dsn: 'Database=sales\nSSLMode = require' })).toEqual({
      host: 'db',
      port: 6000,
      driver: 'PostgreSQL Unicode',
      dsn: { Database: 'sales', SSLMode: 'require' },
    })
    expect(configBody('nfs', { server: 'nas', export: '/x', nfs_version: '4.2', options: 'ro, nosuid', host: 'ignored' })).toEqual({
      server: 'nas',
      export: '/x',
      nfs_version: '4.2',
      options: ['ro', 'nosuid'],
    })
  })

  it('changing type keeps the sign-in ways the new type offers', () => {
    const d = withType({ ...draftOf(undefined, me), auth_modes: ['service', 'user_password'] }, 's3')
    expect(d.auth_modes).toEqual(['service'])
    expect(Object.keys(d.config)).toEqual(['endpoint', 'bucket', 'region', 'prefix', 'role_arn'])
    expect(withType({ ...draftOf(undefined, me), auth_modes: ['user_password'] }, 'databricks').auth_modes).toEqual(['service'])
  })

  it('a restricted source is not discoverable', () => {
    expect(withClassification(draftOf(source, me), 'restricted').discoverable).toBe(false)
    expect(withClassification(draftOf(source, me), 'internal').discoverable).toBe(true)
  })

  it('makes a slug from a name', () => {
    expect(slugFrom('  Trades UAT (EU) ')).toBe('trades-uat-eu')
  })
})

describe('who has access', () => {
  const holder: DataAccessHolder = { person: { id: 'u2', name: 'Dave Diaz' }, via: 'rule', mode: 'read', auth_mode: 'service', approved_by: [], igloos: [] }
  it('says how each person got access', () => {
    expect(viaText({ ...holder, rule: { policy: 'UAT data', group: 'Everyone', version: 2 } })).toBe('Policy UAT data through Everyone')
    expect(viaText({ ...holder, via: 'request', approved_by: [{ id: 'u1', name: 'Carol Clark' }] })).toBe('Request approved by Carol Clark')
    expect(viaText({ ...holder, via: 'owner_grant' })).toBe('Granted by an owner')
  })
  it('shows bytes as people read them', () => {
    expect(bytesText(undefined)).toBe('None')
    expect(bytesText(512)).toBe('512 B')
    expect(bytesText(1_500_000_000)).toBe('1.5 GB')
  })
})

describe('Entra tokens without Microsoft sign-in', () => {
  it('says that a source needs a Microsoft account only when it has no other way', () => {
    expect(needsMicrosoft(['entra_token'], false)).toBe(true)
    expect(needsMicrosoft(['entra_token', 'service'], false)).toBe(false)
    expect(needsMicrosoft(['entra_token'], true)).toBe(false)
    expect(authModesText(['entra_token', 'service'], false)).toMatch(/needs a Microsoft account, /)
    expect(authModesText(['entra_token', 'service'], true)).not.toMatch(/needs/)
  })
})

describe('the data access report', () => {
  it('asks only for the filters that are set, and the same ones as a file', () => {
    expect(reportPath({ owner: '', classification: '', environment: '' })).toBe('/api/admin/data-access-report')
    expect(reportPath({ owner: 'u1', classification: '', environment: 'prod' })).toBe('/api/admin/data-access-report?owner=u1&environment=prod')
    expect(reportPath({ owner: '', classification: 'restricted', environment: '' }, true)).toBe('/api/admin/data-access-report?classification=restricted&format=csv')
  })

  it('groups the rows by source, keeping their order', () => {
    const row = (slug: string, person: string): DataAccessReportRow => ({
      source: { slug, name: slug, type: 'postgres', environment: 'uat', classification: 'internal', owners: [] },
      holder: { person: { id: person, name: person }, via: 'rule', mode: 'read', auth_mode: 'service', approved_by: [], igloos: [] },
    })
    const groups = reportBySource([row('a', 'p1'), row('a', 'p2'), row('b', 'p1')])
    expect(groups.map((g) => [g.source.slug, g.holders.map((h) => h.person.id)])).toEqual([
      ['a', ['p1', 'p2']],
      ['b', ['p1']],
    ])
  })

  it('warns when a source needs no sign-in', () => {
    expect(anonymousWarning(['service', 'anonymous'])).toMatch(/cannot tell who is connecting/)
    expect(anonymousWarning(['service'])).toBeNull()
  })
})
