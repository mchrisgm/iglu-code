import { describe, expect, it } from 'vitest'
import type { CatalogSecret } from '../api/client'
import { bodyOf, classifications, draftOf, envVarFrom, keptSecret } from './secretView'

const secret: CatalogSecret = {
  id: 'market-data', name: 'Market data API', description: 'Vendor feed key', keyvault_secret_name: 'market-data-key', env_var: 'MARKET_DATA_KEY',
  owner: 'u1', owner_name: 'Ann Lee', classification: 'confidential', version: 2, updated_at: '2026-12-01T00:00:00Z',
}

describe('draftOf and bodyOf', () => {
  it('copies an entry, starts a new one confidential and unowned, as the API does, and sends no id', () => {
    expect(draftOf(secret)).toEqual({ id: 'market-data', name: 'Market data API', description: 'Vendor feed key', keyvault_secret_name: 'market-data-key', env_var: 'MARKET_DATA_KEY', owner: 'u1', owner_name: 'Ann Lee', classification: 'confidential' })
    expect(draftOf(undefined)).toMatchObject({ id: '', name: '', env_var: '', owner: '', classification: 'confidential' })
    expect(bodyOf({ ...draftOf(secret), name: ' Market ', description: ' d ', keyvault_secret_name: ' k ', env_var: ' V ' })).toEqual({
      name: 'Market', description: 'd', keyvault_secret_name: 'k', env_var: 'V', owner: 'u1', classification: 'confidential',
    })
  })
})

describe('envVarFrom', () => {
  it('suggests a variable from the name, in the shape the API accepts', () => {
    expect(envVarFrom('Market data API')).toBe('MARKET_DATA_API')
    expect(envVarFrom('  3rd-party  key! ')).toBe('X3RD_PARTY_KEY')
    expect(envVarFrom('é')).toBe('')
  })
})

describe('classifications', () => {
  it('lists the four levels in order, most open first', () => {
    expect(classifications.map((c) => c.value)).toEqual(['public', 'internal', 'confidential', 'restricted'])
  })
})

describe('keptSecret', () => {
  it('takes back a draft with the form’s shape only', () => {
    expect(keptSecret(draftOf(secret))).toEqual(draftOf(secret))
    expect(keptSecret({ ...draftOf(secret), classification: 'secret' })).toBeUndefined()
    expect(keptSecret({ name: 'x' })).toBeUndefined()
    expect(keptSecret(null)).toBeUndefined()
  })
})
