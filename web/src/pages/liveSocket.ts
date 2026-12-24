export type LiveMessage = { type: string; data: unknown }

type Handlers = {
  opened: () => void
  message: (m: LiveMessage) => void
  /** The server ended it, because the session is over or no longer allows it. It is not opened again. */
  ended: () => void
  /** None could be opened at all: blocked by a proxy, or refused. It is not tried again. */
  never: () => void
  /** One that worked is gone and could not be opened again just now, as while the server restarts. It is tried again. */
  lost: () => void
}

/** A WebSocket to path that is opened again whenever it drops, for as long as the page is open. */
export function liveSocket(path: string, on: Handlers) {
  let closed = false
  let worked = false
  let socket: WebSocket
  let timer: ReturnType<typeof setTimeout> | undefined
  const open = (retry: number) => {
    let opened = false
    socket = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${path}`)
    socket.onopen = () => {
      opened = worked = true
      on.opened()
    }
    socket.onmessage = (e: MessageEvent<string>) => on.message(JSON.parse(e.data) as LiveMessage)
    socket.onclose = (e) => {
      if (closed) return
      if (e.code === 1008) return on.ended()
      if (!worked) return on.never()
      timer = setTimeout(() => open(retry + 1), Math.min(30000, 1000 * 2 ** retry))
      if (!opened) on.lost()
    }
  }
  open(0)
  return {
    /** Sends m if the socket is open. */
    send: (m: Record<string, unknown>) => {
      if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify(m))
    },
    close: () => {
      closed = true
      clearTimeout(timer)
      socket.close()
    },
  }
}
