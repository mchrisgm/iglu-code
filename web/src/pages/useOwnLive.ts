import { useEffect, useState } from 'react'
import { applyDelta, type Delta, type LiveEvent, type LiveIgloo, type Snapshot } from './liveView'

export type OwnLive = {
  /** The igloo's live figures, once the server has sent them. */
  igloo?: LiveIgloo
  /** When they were read, up to 5 seconds before they came. */
  sampledAt?: string
  /** How many status changes arrived, so the page can read its events again. */
  changes: number
  /** Set when live figures cannot be had; the page keeps its per-minute charts. */
  off?: string
}

type Message = { type: string; data: unknown }

/**
 * The owner's live view of one igloo (spec §19.5): the console's WebSocket
 * protocol at /api/live, scoped by the server to the person's own igloos.
 * There is no polling fallback: the page's charts already refresh every minute.
 */
export function useOwnLive(id: string): OwnLive {
  const [snap, setSnap] = useState<Snapshot>()
  const [changes, setChanges] = useState(0)
  const [off, setOff] = useState<string>()

  useEffect(() => {
    let stopped = false
    let socket: WebSocket | undefined
    let timer: ReturnType<typeof setTimeout> | undefined
    const open = (retry: number) => {
      let opened = false
      socket = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/live`)
      socket.onopen = () => {
        opened = true
        setOff(undefined)
        if (document.hidden) socket?.send(JSON.stringify({ type: 'visibility', hidden: true }))
      }
      socket.onmessage = (e: MessageEvent<string>) => {
        const { type, data } = JSON.parse(e.data) as Message
        if (type === 'snapshot') setSnap(data as Snapshot)
        else if (type === 'delta') setSnap((s) => (s ? applyDelta(s, data as Delta) : s))
        else if (type === 'event' && (data as LiveEvent).igloo === id) setChanges((n) => n + 1)
        else if (type === 'error') setOff((data as { message?: string }).message ?? 'Live figures cannot be read right now.')
      }
      socket.onclose = (e) => {
        if (stopped) return
        if (e.code === 1008) return setOff('Your session ended. Sign in again for live figures.')
        if (!opened) return setOff('Live figures are not available here; the charts refresh every minute.')
        timer = setTimeout(() => open(retry + 1), Math.min(30000, 1000 * 2 ** retry))
      }
    }
    open(0)
    const visibility = () => {
      if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'visibility', hidden: document.hidden }))
    }
    document.addEventListener('visibilitychange', visibility)
    return () => {
      stopped = true
      document.removeEventListener('visibilitychange', visibility)
      clearTimeout(timer)
      socket?.close()
    }
  }, [id])

  return { igloo: snap?.igloos.find((ig) => ig.id === id), sampledAt: snap?.sampledAt, changes, off }
}
