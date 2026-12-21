import { afterEach, describe, expect, it, vi } from 'vitest'
import { getJSON, postJSON, sendJSON, tagSource } from './client'

const ok = () => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })

describe('tagging changes from an editor deep link', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('sends Iglu-Source on changes until the undo, never on reads', async () => {
    const fetch = vi.fn().mockImplementation(async () => ok())
    vi.stubGlobal('fetch', fetch)
    const undo = tagSource('editor')
    await sendJSON('POST', '/api/igloos/x/finish', {}, { 'Idempotency-Key': 'k' })
    await postJSON('/api/igloos/x/stop')
    await getJSON('/api/igloos')
    undo()
    await postJSON('/api/igloos/x/stop')
    const headers = (i: number) => (fetch.mock.calls[i][1]?.headers ?? {}) as Record<string, string>
    expect(headers(0)['Iglu-Source']).toBe('editor')
    expect(headers(0)['Idempotency-Key']).toBe('k')
    expect(headers(1)['Iglu-Source']).toBe('editor')
    expect(headers(2)['Iglu-Source']).toBeUndefined()
    expect(headers(3)['Iglu-Source']).toBeUndefined()
  })
})
