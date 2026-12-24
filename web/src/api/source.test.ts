import { afterEach, describe, expect, it, vi } from 'vitest'
import { getJSON, postJSON, sendJSON, sendOnce, tagSource } from './client'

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

describe('marking what the page asks with nobody at it', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('sends Iglu-Background on reads a minute after the last input, never on changes', async () => {
    vi.useFakeTimers()
    const fetch = vi.fn().mockImplementation(async () => ok())
    vi.stubGlobal('fetch', fetch)
    vi.stubGlobal('window', new EventTarget())
    vi.resetModules()
    const { getJSON, postJSON } = await import('./client')
    const marked = async (send: () => Promise<unknown>) => {
      await send()
      return ((fetch.mock.lastCall?.[1]?.headers ?? {}) as Record<string, string>)['Iglu-Background'] === '1'
    }
    const poll = () => getJSON('/api/freezes')
    window.dispatchEvent(new Event('keydown'))
    vi.advanceTimersByTime(60_000)
    expect(await marked(poll)).toBe(false)
    vi.advanceTimersByTime(60_000)
    expect(await marked(poll)).toBe(true)
    expect(await marked(() => postJSON('/api/igloos/x/stop'))).toBe(false)
    window.dispatchEvent(new Event('pointerdown'))
    expect(await marked(poll)).toBe(false)
  })
})

describe('sending a request once', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('keeps the key after a lost answer, and takes a new one for another request or after success', async () => {
    const fetch = vi.fn().mockRejectedValueOnce(new TypeError('network')).mockImplementation(async () => ok())
    vi.stubGlobal('fetch', fetch)
    const send = sendOnce()
    await expect(send('POST', '/api/igloos', { name: 'a' })).rejects.toThrow()
    await send('POST', '/api/igloos', { name: 'a' })
    await send('POST', '/api/igloos', { name: 'a' })
    fetch.mockRejectedValueOnce(new TypeError('network'))
    await expect(send('POST', '/api/igloos', { name: 'b' })).rejects.toThrow()
    await send('POST', '/api/igloos', { name: 'c' })
    const keys = fetch.mock.calls.map((c) => (c[1].headers as Record<string, string>)['Idempotency-Key'])
    expect(keys[0]).toMatch(/^[0-9a-f-]{36}$/)
    expect(keys[1]).toBe(keys[0])
    expect(new Set(keys).size).toBe(4)
  })
})
