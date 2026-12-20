import { useEffect, useState } from 'react'
import { ApiError, getJSON } from '../api/client'
import { applyDelta, type Delta, type LiveEvent, type Snapshot } from './liveView'

export type Transport = 'websocket' | 'stream' | 'polling'

export type LiveState = {
  snap?: Snapshot
  events: LiveEvent[]
  transport: Transport
  /** Set when the console cannot show anything: no access, Proxmox missing, signed out. */
  error?: ApiError
  /** Set while the statistics cannot be read; the last snapshot stays on screen. */
  stale?: string
}

/** Events kept in the feed. */
const eventsKept = 200
const pollEvery = 5000

type Message = { type: string; data: unknown }

/**
 * The live console's connection (spec §19.5): a WebSocket, else Server-Sent
 * Events, else polling every 5 seconds. A hidden tab is told to the server, which
 * then sends every 15 seconds.
 */
export function useLive(attempt: number): LiveState {
  const [state, setState] = useState<LiveState>({ events: [], transport: 'websocket' })

  useEffect(() => {
    let stopped = false
    let socket: WebSocket | undefined
    let stream: EventSource | undefined
    let timer: ReturnType<typeof setTimeout> | undefined
    setState({ events: [], transport: 'websocket' })

    const receive = ({ type, data }: Message) => {
      if (stopped) return
      setState((s) => {
        switch (type) {
          case 'snapshot':
            return { ...s, snap: data as Snapshot, stale: undefined, error: undefined }
          case 'delta':
            return s.snap ? { ...s, snap: applyDelta(s.snap, data as Delta), stale: undefined } : s
          case 'event':
            return { ...s, events: [data as LiveEvent, ...s.events].slice(0, eventsKept) }
          case 'error':
            return { ...s, stale: (data as { message?: string }).message ?? 'The live statistics cannot be read right now.' }
          default:
            return s
        }
      })
    }
    const fail = (error: ApiError) => !stopped && setState((s) => ({ ...s, error }))

    const poll = () => {
      setState((s) => ({ ...s, transport: 'polling' }))
      const once = () =>
        getJSON<Snapshot>('/api/admin/live/snapshot').then(
          (snap) => receive({ type: 'snapshot', data: snap }),
          (e: unknown) => {
            const err = e instanceof ApiError ? e : new ApiError(0)
            if (err.status === 401 || err.status === 403) fail(err)
            else receive({ type: 'error', data: { message: err.detail || undefined } })
          },
        )
      const loop = () => {
        void once().finally(() => {
          if (!stopped) timer = setTimeout(loop, pollEvery)
        })
      }
      loop()
    }

    const openStream = () => {
      setState((s) => ({ ...s, transport: 'stream' }))
      let heard = false
      stream = new EventSource(`/api/admin/live/stream${document.hidden ? '?hidden=true' : ''}`)
      for (const type of ['snapshot', 'delta', 'event', 'error', 'heartbeat']) {
        stream.addEventListener(type, (e) => {
          // The stream's own failures are also "error" events, without data.
          if (!(e instanceof MessageEvent) || typeof e.data !== 'string') return
          heard = true
          receive({ type, data: JSON.parse((e as MessageEvent<string>).data) })
        })
      }
      // EventSource reconnects by itself once it has worked; if it never did, poll.
      stream.onerror = () => {
        if (!heard) {
          stream?.close()
          if (!stopped) poll()
        }
      }
    }

    const openSocket = (retry: number) => {
      let opened = false
      socket = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/admin/live`)
      socket.onopen = () => {
        opened = true
        if (document.hidden) socket?.send(JSON.stringify({ type: 'visibility', hidden: true }))
      }
      socket.onmessage = (e: MessageEvent<string>) => receive(JSON.parse(e.data) as Message)
      socket.onclose = (e) => {
        if (stopped) return
        if (e.code === 1008) return fail(new ApiError(401, 'Your session ended or no longer allows the live console. Sign in again.'))
        if (!opened) return openStream() // blocked by a proxy, or refused: the stream or polling says which
        timer = setTimeout(() => openSocket(retry + 1), Math.min(30000, 1000 * 2 ** retry))
      }
    }

    // The first answer comes over plain HTTP, so a refusal shows its reason.
    getJSON<Snapshot>('/api/admin/live/snapshot').then(
      (snap) => {
        receive({ type: 'snapshot', data: snap })
        if (!stopped) openSocket(0)
      },
      (e: unknown) => fail(e instanceof ApiError ? e : new ApiError(0)),
    )

    const visibility = () => {
      if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'visibility', hidden: document.hidden }))
      else if (stream) {
        stream.close()
        openStream()
      }
    }
    document.addEventListener('visibilitychange', visibility)
    return () => {
      stopped = true
      document.removeEventListener('visibilitychange', visibility)
      clearTimeout(timer)
      socket?.close()
      stream?.close()
    }
  }, [attempt])

  return state
}
