import { describe, expect, it } from 'vitest'
import { downloadName, versionText } from './editorSettingsView'

const version = { id: '1', updated_at: '2026-12-20T10:00:00Z', files: [], extensions: [] }

describe('versionText', () => {
  it('says when, from which igloo and which one new igloos get', () => {
    const day = (d: Date) => d.toISOString().slice(0, 10)
    expect(versionText({ ...version, igloo: 'risk-model' }, true, day)).toBe('2026-12-20, from risk-model (new igloos start with this)')
    expect(versionText(version, false, day)).toBe('2026-12-20')
  })
})

describe('downloadName', () => {
  it('drops the folder', () => {
    expect(downloadName('snippets/go.json')).toBe('go.json')
    expect(downloadName('settings.json')).toBe('settings.json')
  })
})
