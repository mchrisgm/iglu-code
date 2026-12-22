import { describe, expect, it } from 'vitest'
import { bufferMax, highlight, jumpTime, merge, sourceOf, splitLines, toJSONLines, topicOf, visibleLines, type Buffered } from './liveLogs'
import { setZone } from '../time'

const line = (over: Partial<Buffered>): Buffered => ({
  source: 'platform', seq: 1, ts: '2026-12-20T10:00:00Z', level: 'INFO', msg: 'started', line: { msg: 'started' }, ...over,
})

describe('merge', () => {
  it('orders lines by time and keeps each once', () => {
    const a = line({ seq: 2, ts: '2026-12-20T10:00:02Z', msg: 'b' })
    const b = line({ seq: 1, ts: '2026-12-20T10:00:01.5Z', msg: 'a' })
    const audit = line({ source: 'audit', seq: 2, ts: '2026-12-20T10:00:03Z', msg: 'c' })
    const out = merge(merge([a], [b, a]), [audit])
    expect(out.map((l) => l.msg)).toEqual(['a', 'b', 'c'])
  })

  it('tells table lines apart by time and message, as they have no number', () => {
    const t = line({ seq: 0, msg: 'x' })
    expect(merge([t], [t, line({ seq: 0, msg: 'y' })])).toHaveLength(2)
  })

  it('drops the oldest lines past the limit', () => {
    const many = Array.from({ length: bufferMax + 5 }, (_, i) => line({ seq: i + 1, ts: new Date(Date.UTC(2026, 11, 20, 10, 0, i)).toISOString() }))
    const out = merge([], many)
    expect(out).toHaveLength(bufferMax)
    expect(out[0].seq).toBe(6)
  })
})

describe('visibleLines', () => {
  const buf = [line({ seq: 1, level: 'DEBUG', msg: 'tick' }), line({ seq: 2, level: 'WARN', msg: 'Disk nearly full' }), line({ source: 'audit', seq: 3, msg: 'alice: igloo.start' })]
  it('keeps the chosen level and above', () => {
    expect(visibleLines(buf, ['platform', 'audit'], { level: 'WARN', q: '' }).map((l) => l.seq)).toEqual([2])
  })
  it('searches the message in any case, in the chosen sources', () => {
    expect(visibleLines(buf, ['platform'], { level: 'DEBUG', q: 'DISK' }).map((l) => l.seq)).toEqual([2])
    expect(visibleLines(buf, ['platform'], { level: 'DEBUG', q: 'igloo' })).toEqual([])
  })
})

describe('highlight', () => {
  it('marks every match in any case', () => {
    expect(highlight('Disk is full, disk!', 'disk')).toEqual([
      { text: 'Disk', match: true },
      { text: ' is full, ', match: false },
      { text: 'disk', match: true },
      { text: '!', match: false },
    ])
  })
  it('leaves text alone without a search', () => {
    expect(highlight('abc', ' ')).toEqual([{ text: 'abc', match: false }])
  })
})

describe('helpers', () => {
  it('names the source of a topic', () => {
    expect(sourceOf('logs:audit')).toBe('audit')
    expect(sourceOf('logs:other')).toBeUndefined()
  })
  it('keeps one igloo’s lines apart from everyone’s', () => {
    expect(topicOf('data', 'ig-1')).toBe('logs:data:ig-1')
    expect(sourceOf('logs:data:ig-1', 'ig-1')).toBe('data')
    expect(sourceOf('logs:data', 'ig-1')).toBeUndefined()
    expect(sourceOf('logs:data:ig-1')).toBeUndefined()
  })
  it('writes JSON lines with the source', () => {
    expect(toJSONLines([line({})])).toBe('{"source":"platform","msg":"started"}\n')
  })
  it('reads a jump time', () => {
    expect(jumpTime('')).toBeUndefined()
    expect(jumpTime('nonsense')).toBeUndefined()
    setZone('Europe/Paris') // read on the firm's clock, as the lines are shown
    expect(jumpTime('2026-12-20T10:00')).toBe('2026-12-20T09:00:00.000Z')
    setZone(undefined)
  })
})

describe('splitLines', () => {
  it('keeps an unfinished line for the next read', () => {
    const a = JSON.stringify({ seq: 1, ts: '2026-12-20T10:00:00Z', level: 'INFO', msg: 'one', line: {} })
    const [lines, rest] = splitLines(`${a}\n\n{"seq":2,`)
    expect(lines.map((l) => l.msg)).toEqual(['one'])
    expect(rest).toBe('{"seq":2,')
  })
})
