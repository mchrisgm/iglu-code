import { useEffect, useMemo, useRef, useState } from 'react'
import { ApiError, getJSON } from '../api/client'
import type { LogBatch } from './liveLogs'
import { liveSocket, type LiveMessage } from './liveSocket'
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
  /** The log topics: choose them, and hear their lines. */
  logs: LogChannel
}

/** What a log listener hears: a batch of lines, or that a topic was refused. */
export type LogNews = { batch: LogBatch } | { refused: string }
export type LogChannel = {
  /** Asks for topics until the returned function is called; the page and the drawer each ask for their own. */
  follow: (topics: string[]) => () => void
  listen: (fn: (news: LogNews) => void) => () => void
}

const defaultTopics = ['igloos', 'host', 'events', 'alerts']

/** Events kept in the feed. */
const eventsKept = 200
const pollEvery = 5000

/**
 * The live console's connection (spec §19.5): a WebSocket, else Server-Sent
 * Events, else polling every 5 seconds. A hidden tab is told to the server, which
 * then sends every 15 seconds.
 */
export function useLive(attempt: number): LiveState {
  const [state, setState] = useState<Omit<LiveState, 'logs'>>({ events: [], transport: 'websocket' })
  const followed = useRef(new Set<string[]>())
  const listeners = useRef(new Set<(news: LogNews) => void>())
  const resubscribe = useRef<() => void>(undefined)
  const logs = useMemo<LogChannel>(
    () => ({
      follow: (t) => {
        followed.current.add(t)
        resubscribe.current?.()
        return () => {
          followed.current.delete(t)
          resubscribe.current?.()
        }
      },
      listen: (fn) => {
        listeners.current.add(fn)
        return () => listeners.current.delete(fn)
      },
    }),
    [],
  )

  useEffect(() => {
    let stopped = false
    let socket: ReturnType<typeof liveSocket> | undefined
    let stream: EventSource | undefined
    let timer: ReturnType<typeof setTimeout> | undefined
    setState({ events: [], transport: 'websocket' })
    const logTopics = () => [...new Set([...followed.current].flat())]

    const receive = ({ type, data }: LiveMessage) => {
      if (stopped) return
      const topic = (data as { topic?: string } | null)?.topic
      if (type === 'log' || (type === 'error' && topic)) {
        const news: LogNews = type === 'log' ? { batch: data as LogBatch } : { refused: topic! }
        listeners.current.forEach((fn) => fn(news))
        return
      }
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

    const once = () =>
      getJSON<Snapshot>('/api/admin/live/snapshot').then(
        (snap) => receive({ type: 'snapshot', data: snap }),
        (e: unknown) => {
          const err = e instanceof ApiError ? e : new ApiError(0)
          if (err.status === 401 || err.status === 403) fail(err)
          else receive({ type: 'error', data: { message: err.detail || undefined } })
        },
      )

    const poll = () => {
      setState((s) => ({ ...s, transport: 'polling' }))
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
      const params = new URLSearchParams()
      if (document.hidden) params.set('hidden', 'true')
      if (logTopics().length) params.set('topics', [...defaultTopics, ...logTopics()].join(','))
      stream = new EventSource(`/api/admin/live/stream${params.size ? `?${params}` : ''}`)
      for (const type of ['snapshot', 'delta', 'event', 'error', 'heartbeat', 'log']) {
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
          stream = undefined
          if (!stopped) poll()
        }
      }
    }

    // The stream takes what it is asked for only when it opens.
    const reopenStream = () => {
      if (!stream) return
      stream.close()
      openStream()
    }

    const openSocket = () => {
      socket = liveSocket('/api/admin/live', {
        opened: () => {
          if (document.hidden) visibility()
          if (logTopics().length) subscribe()
        },
        message: receive,
        ended: () => fail(new ApiError(401, 'Your session ended or no longer allows the live console. Sign in again.')),
        never: () => {
          socket = undefined
          openStream() // the stream or polling says which
        },
        lost: () => void once(), // the figures meanwhile, or why there are none
      })
    }

    const subscribe = () => {
      socket?.send({ type: 'subscribe', topics: [...defaultTopics, ...logTopics()] })
      reopenStream()
    }
    resubscribe.current = subscribe

    // The first answer comes over plain HTTP, so a refusal shows its reason.
    getJSON<Snapshot>('/api/admin/live/snapshot').then(
      (snap) => {
        receive({ type: 'snapshot', data: snap })
        if (!stopped) openSocket()
      },
      (e: unknown) => fail(e instanceof ApiError ? e : new ApiError(0)),
    )

    const visibility = () => {
      socket?.send({ type: 'visibility', hidden: document.hidden })
      reopenStream()
    }
    document.addEventListener('visibilitychange', visibility)
    return () => {
      stopped = true
      resubscribe.current = undefined
      document.removeEventListener('visibilitychange', visibility)
      clearTimeout(timer)
      socket?.close()
      stream?.close()
    }
  }, [attempt])

  return { ...state, logs }
}
