import { describe, expect, it } from 'vitest'
import type { PackageRegistry } from '../api/client'
import { bodyOf, draftOf, keptRegistry } from './registryView'

const reg: PackageRegistry = {
  id: 'nexus-pypi', name: 'Nexus PyPI', ecosystem: 'pip', url: 'https://nexus.firm.example/simple/', host: 'nexus.firm.example',
  auth: 'basic', secret_name: 'nexus-pypi-creds', ca_bundle: 'firm-root', trusted_host: false, public_upstream: false, notes: 'Team ML', enabled: true,
  version: 2, updated_at: '2026-12-01T00:00:00Z',
}

describe('draftOf', () => {
  it('copies a registry, and starts a new one enabled for pip with no credentials', () => {
    expect(draftOf(reg)).toEqual({ id: 'nexus-pypi', name: 'Nexus PyPI', ecosystem: 'pip', url: 'https://nexus.firm.example/simple/', auth: 'basic', secret_name: 'nexus-pypi-creds', ca_bundle: 'firm-root', trusted_host: false, public_upstream: false, notes: 'Team ML', enabled: true })
    expect(draftOf(undefined)).toMatchObject({ id: '', ecosystem: 'pip', auth: 'none', secret_name: '', enabled: true })
  })
})

describe('bodyOf', () => {
  it('drops the secret name when no credentials are used, and trims', () => {
    expect(bodyOf({ ...draftOf(reg), auth: 'none', url: ' https://x.example/ ' })).toMatchObject({ auth: 'none', secret_name: '', url: 'https://x.example/' })
    expect(bodyOf(draftOf(reg))).not.toHaveProperty('id')
    expect(bodyOf(draftOf(reg))).toMatchObject({ ca_bundle: 'firm-root' })
  })
})

describe('keptRegistry', () => {
  it('takes back a draft of the right shape only', () => {
    expect(keptRegistry(draftOf(reg))).toEqual(draftOf(reg))
    expect(keptRegistry({ ...draftOf(reg), enabled: 'yes' })).toBeUndefined()
    expect(keptRegistry({ ...draftOf(reg), ecosystem: 'pypi' })).toBeUndefined()
    expect(keptRegistry(null)).toBeUndefined()
  })
})
