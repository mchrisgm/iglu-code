import { useEffect, useState } from 'react'
import { liveSocket } from './liveSocket'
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
    const visibility = () => socket.send({ type: 'visibility', hidden: document.hidden })
    const socket = liveSocket('/api/live', {
      opened: () => {
        setOff(undefined)
        if (document.hidden) visibility()
      },
      message: ({ type, data }) => {
        if (type === 'snapshot') setSnap(data as Snapshot)
        else if (type === 'delta') setSnap((s) => (s ? applyDelta(s, data as Delta) : s))
        else if (type === 'event' && (data as LiveEvent).igloo === id) setChanges((n) => n + 1)
        else if (type === 'error') setOff((data as { message?: string }).message ?? 'Live figures cannot be read right now.')
      },
      ended: () => setOff('Your session ended. Sign in again for live figures.'),
      never: () => setOff('Live figures are not available here; the charts refresh every minute.'),
      lost: () => setOff('The connection to Iglu dropped, so these figures are old. Iglu keeps trying to connect again.'),
    })
    document.addEventListener('visibilitychange', visibility)
    return () => {
      document.removeEventListener('visibilitychange', visibility)
      socket.close()
    }
  }, [id])

  return { igloo: snap?.igloos.find((ig) => ig.id === id), sampledAt: snap?.sampledAt, changes, off }
}
