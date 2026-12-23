import Guacamole from 'guacamole-common-js'
import { saveFile } from '../saveFile'
import { askFor, pixels, type Ending, type Transfer } from './desktopView'

// The library has it, and its types do not.
const { AudioContextFactory } = Guacamole as unknown as { AudioContextFactory: { getAudioContext: () => AudioContext | null } }

const ctrl = 0xffe3
const isV = (keysym: number) => keysym === 0x76 || keysym === 0x56

/** What the desktop tells the page. */
export type Hears = {
  /** `may` holds what applies of copy, paste, files and recorded, and for a guest joined (it is the owner's screen) and watch. */
  opened: (name: string, may: string[]) => void
  ended: (why: Ending) => void
  /** The connection is slow to answer, or answers again. */
  shaky: (is: boolean) => void
  copied: (text: string) => void
  file: (t: Transfer) => void
  /** The person asked to leave the desktop, with Ctrl+Alt+Shift. */
  leave: () => void
}

export type Session = { close: () => void; focus: () => void; paste: (text: string) => void; press: (keys: number[]) => void; send: (files: Iterable<File>) => void }

let transfers = 0 // counts them, for their ids

/** Shows an igloo's desktop in `box` until it ends or the page closes it. */
export function openDesktop(igloo: string, box: HTMLElement, hears: Hears): Session {
  const tunnel = new Guacamole.WebSocketTunnel(`/api/desktop/${encodeURIComponent(igloo)}`)
  tunnel.receiveTimeout = 30_000 // Iglu says nothing until a recording has begun
  const client = new Guacamole.Client(tunnel)
  const display = client.getDisplay()
  const screen = display.getElement()
  let ending: Ending | undefined
  let may: string[] = []
  let opened = false
  let over = false

  // The keyboard goes to a text field nobody sees: phones show their keys for one, and browsers let it paste.
  const keys = document.createElement('textarea')
  keys.className = 'desktop__keys'
  keys.setAttribute('aria-label', 'The desktop’s keyboard. Press Ctrl+Alt+Shift to leave it.')
  keys.setAttribute('autocapitalize', 'off')
  keys.autocomplete = 'off'
  keys.spellcheck = false
  box.replaceChildren(screen, keys)

  // The picture fills the page's room, and the desktop is asked to be as large as that.
  const room = () => pixels(box.clientWidth, box.clientHeight, window.devicePixelRatio)
  const fit = () => {
    if (display.getWidth() && box.clientWidth) display.scale(Math.min(box.clientWidth / display.getWidth(), box.clientHeight / display.getHeight()))
  }
  display.onresize = fit
  let settling = 0
  let asked = room()
  const resized = new ResizeObserver(() => {
    fit()
    window.clearTimeout(settling)
    settling = window.setTimeout(() => {
      const now = room()
      if (may.includes('joined') || (now.width === asked.width && now.height === asked.height)) return
      asked = now
      client.sendSize(now.width, now.height)
    }, 300)
  })
  resized.observe(box)

  const mouse = new Guacamole.Mouse(screen)
  for (const from of [mouse, new Guacamole.Mouse.Touchscreen(screen)])
    from.onEach(['mousedown', 'mousemove', 'mouseup'], (event) => {
      const e = event as Guacamole.Mouse.Event
      e.preventDefault() // or the browser takes the focus from the keyboard's field, and drags the picture
      if (!may.includes('watch')) client.sendMouseState(e.state, true)
    })
  const focus = () => keys.focus({ preventScroll: true })
  mouse.on('mousedown', () => {
    focus()
    AudioContextFactory.getAudioContext()?.resume().catch(() => undefined) // browsers keep a page silent until it is used
  })
  display.oncursor = (picture, x, y) => display.showCursor(!mouse.setCursor(picture, x, y))

  const keyboard = new Guacamole.Keyboard(keys)
  const key = (down: boolean, keysym: number) => client.sendKeyEvent(down ? 1 : 0, keysym)
  let pasting = 0
  // Ctrl+V waits for the browser to hand over the clipboard, so that the desktop pastes the new text.
  // shortcut: a Mac pastes with Cmd+V, which Windows does not know; there the Clipboard button does it.
  const typeV = () => {
    window.clearTimeout(pasting)
    const held = keyboard.modifiers.ctrl
    if (!held) key(true, ctrl)
    key(true, 0x76)
    key(false, 0x76)
    if (!held) key(false, ctrl)
  }
  keyboard.onkeydown = (keysym) => {
    const held = keyboard.modifiers
    if (held.ctrl && held.alt && held.shift) {
      keyboard.reset()
      hears.leave()
      return false
    }
    if (isV(keysym) && held.ctrl && !held.alt && may.includes('paste')) {
      pasting = window.setTimeout(typeV, 100) // an empty clipboard gives no paste event
      return true
    }
    key(true, keysym)
    return false
  }
  keyboard.onkeyup = (keysym) => key(false, keysym)
  keys.addEventListener('blur', () => keyboard.reset())
  keys.addEventListener('input', (e) => {
    if (!(e as InputEvent).isComposing) keys.value = ''
  })
  keys.addEventListener('compositionend', () => (keys.value = ''))

  // Whether the desktop's clipboard is newer than the browser's, which would undo it at the next Ctrl+V: a browser does not
  // always let a page write its clipboard. Text copied on this page, or in another window, is newer again.
  let newer = false
  const older = () => {
    newer = false
  }
  const left = new AbortController()
  for (const at of ['copy', 'cut']) document.addEventListener(at, older, { signal: left.signal })
  window.addEventListener('blur', older, { signal: left.signal })

  const paste = (text: string) => {
    const out = new Guacamole.StringWriter(client.createClipboardStream('text/plain'))
    out.sendText(text)
    out.sendEnd()
  }
  keys.addEventListener('paste', (e) => {
    e.preventDefault()
    const text = e.clipboardData?.getData('text/plain')
    if (text && !newer && may.includes('paste')) paste(text)
    typeV()
  })
  client.onclipboard = (stream, type) => {
    if (!type.startsWith('text/')) return
    let text = ''
    const from = new Guacamole.StringReader(stream)
    from.ontext = (more) => (text += more)
    from.onend = () => {
      newer = true
      hears.copied(text)
    }
  }

  client.onfile = (stream, type, name) => {
    const id = ++transfers
    hears.file({ id, name, in: false, state: 'moving' })
    const from = new Guacamole.BlobReader(stream, type)
    from.onend = () => {
      saveFile(from.getBlob(), name)
      hears.file({ id, name, in: false, state: 'done' })
    }
    stream.sendAck('OK', Guacamole.Status.Code.SUCCESS)
  }
  const send = (file: File) => {
    const id = ++transfers
    const { name } = file
    const says = (t: Pick<Transfer, 'state' | 'percent' | 'why'>) => hears.file({ id, name, in: true, ...t })
    const out = new Guacamole.ArrayBufferWriter(client.createFileStream(file.type || 'application/octet-stream', name))
    let at = 0
    let unanswered = 1 // the file's name; its pieces follow, 16 at once
    out.onack = (status) => {
      if (over || at < 0) return
      if (status.isError()) {
        at = -1
        says({ state: 'failed', why: 'The desktop did not take it. Its drive may be full.' })
        return
      }
      if (--unanswered > 0) return
      says({ state: 'moving', percent: file.size ? Math.floor((at / file.size) * 100) : 0 })
      if (at >= file.size) {
        out.sendEnd()
        says({ state: 'done' })
        return
      }
      file
        .slice(at, at + 16 * out.blobLength)
        .arrayBuffer()
        .then((piece) => {
          at += piece.byteLength
          unanswered = Math.ceil(piece.byteLength / out.blobLength)
          out.sendData(piece)
        })
        .catch(() => {
          at = -1
          out.sendEnd()
          says({ state: 'failed', why: 'Your browser could not read it. A folder must be zipped first.' })
        })
    }
    says({ state: 'moving', percent: 0 })
  }

  const draws = tunnel.oninstruction
  tunnel.oninstruction = (opcode, args) => {
    if (opcode !== 'iglu') return draws?.(opcode, args)
    const [what, ...rest] = args as string[]
    switch (what) {
      case 'opened':
        opened = true
        may = rest.slice(1)
        keys.disabled = may.includes('watch')
        hears.opened(rest[0], may)
        break
      case 'ended':
        ending ??= { code: rest[0], message: rest[1] }
        break
      case 'file-refused':
      case 'file-failed':
        hears.file({ id: ++transfers, name: rest[0], in: false, state: what === 'file-refused' ? 'refused' : 'failed', why: rest[1] })
        break
    }
  }
  client.onerror = (status) => (ending ??= { code: `guacd-${status.code}`, message: status.message })
  tunnel.onerror = () => (ending ??= { code: opened ? 'lost' : 'unknown' })
  tunnel.onstatechange = (state) => {
    if (state === Guacamole.Tunnel.State.UNSTABLE) hears.shaky(true)
    if (state === Guacamole.Tunnel.State.OPEN) hears.shaky(false)
    if (state === Guacamole.Tunnel.State.CLOSED && !over) {
      close()
      hears.ended(ending ?? { code: 'closed' })
    }
  }

  const close = () => {
    over = true
    left.abort()
    resized.disconnect()
    window.clearTimeout(settling)
    window.clearTimeout(pasting)
    keyboard.onkeydown = keyboard.onkeyup = null
    client.disconnect()
    box.replaceChildren()
  }

  client.connect(askFor(box.clientWidth, box.clientHeight, window.devicePixelRatio, Intl.DateTimeFormat().resolvedOptions().timeZone))
  return {
    close,
    focus,
    paste: (text) => {
      newer = true
      paste(text)
    },
    press: (all) => {
      for (const k of all) key(true, k)
      for (const k of [...all].reverse()) key(false, k)
    },
    send: (files) => {
      for (const f of files) send(f)
    },
  }
}
