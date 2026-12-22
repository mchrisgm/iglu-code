import { describe, expect, it } from 'vitest'
import type { ImportValidation } from '../api/client'
import { applies, blockers, exportKinds, exportSelection, firstExport, firstImport, importRequest, mappingKey, tally } from './transferView'

const validation = (over: Partial<ImportValidation> = {}): ImportValidation => ({
  id: '00000000-0000-0000-0000-000000000001',
  signature: { status: 'trusted' },
  manifest: {} as ImportValidation['manifest'],
  problems: [],
  warnings: [],
  objects: [
    { path: 'groups/trading', kind: 'groups', name: 'Trading', action: 'create' },
    { path: 'policies/dev', kind: 'policies', name: 'Dev', action: 'update' },
    { path: 'roles/viewer', kind: 'roles', name: 'viewer', action: 'unchanged' },
    { path: 'groups/stray', kind: 'groups', name: 'Stray', action: 'delete' },
  ],
  mappings: [],
  redacted: [],
  ...over,
})

describe('the export selection', () => {
  it('asks for everything by default', () => {
    expect(exportSelection(firstExport)).toEqual({ settings: ['all'], kinds: exportKinds.map((k) => k.id), format: 'yaml' })
  })
  it('sends only what is chosen, members only with groups', () => {
    expect(exportSelection({ everything: false, settings: false, kinds: ['groups'], members: true, packs: false, format: 'json', categories: [], allVersions: false })).toEqual({ kinds: ['groups'], group_members: true, format: 'json' })
    expect(exportSelection({ everything: false, settings: true, kinds: [], members: true, packs: false, format: 'yaml', categories: [], allVersions: false })).toEqual({ settings: ['all'], format: 'yaml' })
  })
  it('picks settings categories and every policy version', () => {
    expect(exportKinds.map((k) => k.id)).toContain('dlp_patterns')
    const chosen = { ...firstExport, everything: false, kinds: ['policies' as const], categories: ['identity_sessions'], allVersions: true }
    expect(exportSelection(chosen)).toEqual({ settings: ['identity_sessions'], kinds: ['policies'], policy_versions: 'all', format: 'yaml' })
    // Everything means every category, whatever was ticked before.
    expect(exportSelection({ ...chosen, everything: true })?.settings).toEqual(['all'])
  })
  it('is nothing when nothing is chosen', () => {
    expect(exportSelection({ everything: false, settings: false, kinds: [], members: false, packs: false, format: 'yaml', categories: [], allVersions: false })).toBeUndefined()
  })
})

describe('an import', () => {
  it('applies creates and updates, deletes only in mirror mode, never the unchanged', () => {
    const v = validation()
    expect(v.objects.filter((o) => applies(o, firstImport)).map((o) => o.path)).toEqual(['groups/trading', 'policies/dev'])
    expect(v.objects.filter((o) => applies(o, { ...firstImport, mirror: true, skipped: { 'policies/dev': true } })).map((o) => o.path)).toEqual(['groups/trading', 'groups/stray'])
    expect(tally(v)).toEqual({ create: 1, update: 1, unchanged: 1, delete: 1 })
  })
  it('waits for every mapping, the trust confirmation and no problems', () => {
    const v = validation({ signature: { status: 'unsigned' }, problems: ['broken'], mappings: [{ type: 'user', ref: 'nina@firm.example', used_by: ['groups/trading'] }] })
    expect(blockers(v, firstImport)).toHaveLength(3)
    const chosen = { ...firstImport, acceptUntrusted: true, mappings: { [mappingKey(v.mappings[0])]: '' } }
    expect(blockers({ ...v, problems: [] }, chosen)).toEqual([])
    expect(blockers(validation(), { ...firstImport, skipped: { 'groups/trading': true, 'policies/dev': true } })).toEqual(['Nothing is chosen to import.'])
  })
  it('keeps a Key Vault or storage name as written unless it is replaced', () => {
    const v = validation({ mappings: [{ type: 'key_vault', ref: 'test-db', used_by: ['secrets/db'] }] })
    expect(blockers(v, firstImport)).not.toContain('Choose a replacement for one reference this Iglu cannot find.')
    expect(importRequest(v, firstImport).mappings).toEqual([{ type: 'key_vault', ref: 'test-db', replacement: '' }])
  })

  it('builds the request, reading redacted values as JSON when they are', () => {
    const v = validation({ signature: { status: 'foreign', key_id: 'k' }, redacted: ['a.token', 'a.port'], mappings: [{ type: 'microsoft', ref: 'SG-Quant', used_by: [] }] })
    const c = { ...firstImport, strategy: 'overwrite' as const, acceptUntrusted: true, mappings: { [mappingKey(v.mappings[0])]: 'SG-Quant-2' }, values: { 'a.token': 'secret', 'a.port': '8443' } }
    expect(importRequest(v, c)).toEqual({
      import_id: v.id,
      objects: ['groups/trading', 'policies/dev'],
      strategy: 'overwrite',
      mirror: false,
      mappings: [{ type: 'microsoft', ref: 'SG-Quant', replacement: 'SG-Quant-2' }],
      values: { 'a.token': 'secret', 'a.port': 8443 },
      accept_untrusted: true,
    })
  })
})
