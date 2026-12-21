import { describe, expect, it } from 'vitest'
import { bodyOf, draftOf, keptDraft, sizeText, toggled } from './codeQualityView'

describe('code-quality profile drafts', () => {
  it('starts a new profile at the 5 MB guard with an empty prettier config', () => {
    expect(bodyOf({ ...draftOf(undefined), name: 'Analysts' })).toEqual({ name: 'Analysts', description: '', hooks: [], max_file_kb: 5120, ruff_toml: '', prettierrc: '{}\n' })
  })
  it('sends an unreadable limit for the server to refuse by name', () => {
    expect(bodyOf({ ...draftOf(undefined), maxFileKB: '5 MB' }).max_file_kb).toBe(-1)
  })
  it('keeps checks in catalogue order', () => {
    const order = ['ruff-check', 'prettier', 'gitleaks']
    expect(toggled(order, ['gitleaks'], 'ruff-check', true)).toEqual(['ruff-check', 'gitleaks'])
    expect(toggled(order, ['ruff-check', 'gitleaks'], 'gitleaks', false)).toEqual(['ruff-check'])
  })
  it('reads the limit as people say it', () => {
    expect(sizeText(5120)).toBe('5 MB')
    expect(sizeText(700)).toBe('700 KB')
  })
  it('restores only a draft of the right shape', () => {
    const d = draftOf(undefined)
    expect(keptDraft(d)).toEqual(d)
    expect(keptDraft({ ...d, hooks: [1] })).toBeUndefined()
    expect(keptDraft('x')).toBeUndefined()
  })
})
