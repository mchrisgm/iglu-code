import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { liveSocket } from './liveSocket'

class FakeSocket {
  static OPEN = 1
  static made: FakeSocket[] = []
  readyState = 0
  sent: string[] = []
  onopen?: () => void
  onmessage?: (e: { data: string }) => void
  onclose?: (e: { code: number }) => void
  constructor(readonly url: string) {
    FakeSocket.made.push(this)
  }
  open() {
    this.readyState = 1
    this.onopen?.()
  }
  drop(code = 1006) {
    this.readyState = 3
    this.onclose?.({ code })
  }
  send(m: string) {
    this.sent.push(m)
  }
  close() {
    this.drop(1000)
  }
}

const last = () => FakeSocket.made[FakeSocket.made.length - 1]
const start = () => {
  const heard: string[] = []
  const say = (word: string) => () => void heard.push(word)
  const socket = liveSocket('/api/live', { opened: say('opened'), message: (m) => heard.push(m.type), ended: say('ended'), never: say('never'), lost: say('lost') })
  return { heard, socket }
}

describe('liveSocket', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.stubGlobal('WebSocket', FakeSocket)
    vi.stubGlobal('location', { protocol: 'https:', host: 'iglu.firm.example' })
    FakeSocket.made = []
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('keeps trying after a restart of the server, however many tries it takes', () => {
    const { heard, socket } = start()
    expect(last().url).toBe('wss://iglu.firm.example/api/live')
    last().open()
    last().onmessage?.({ data: '{"type":"snapshot","data":{}}' })
    last().drop()
    for (let tries = 2; tries <= 9; tries++) {
      vi.advanceTimersByTime(30_000)
      expect(FakeSocket.made).toHaveLength(tries)
      last().drop() // the server is not back yet
    }
    vi.advanceTimersByTime(30_000)
    last().open()
    socket.send({ type: 'visibility', hidden: true })
    expect(last().sent).toEqual(['{"type":"visibility","hidden":true}'])
    expect(heard).toEqual(['opened', 'snapshot', ...Array(8).fill('lost'), 'opened'])
  })

  it('gives up where no socket ever opened, and where the server ended the session', () => {
    const blocked = start()
    last().drop()
    const ended = start()
    last().open()
    last().drop(1008)
    vi.advanceTimersByTime(120_000)
    expect(FakeSocket.made).toHaveLength(2)
    expect(blocked.heard).toEqual(['never'])
    expect(ended.heard).toEqual(['opened', 'ended'])
  })

  it('opens nothing more once closed', () => {
    const { heard, socket } = start()
    last().open()
    last().drop()
    socket.close()
    vi.advanceTimersByTime(120_000)
    expect(FakeSocket.made).toHaveLength(1)
    expect(heard).toEqual(['opened'])
  })
})
