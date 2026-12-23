import { useCallback, useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, getJSON } from '../api/client'
import { Button, Dialog, Icon, Logo, StatusBadge, TextArea, type IconName } from '../components'
import { openDesktop, type Session } from './desktopSession'
import { specialKeys, told, transferText, type Ending, type Told, type Transfer } from './desktopView'
import { stepUp } from './roleDraft'
import './desktop.css'

/** A Windows igloo's desktop in the browser (spec §12.18), in a window of its own. */
export function Desktop() {
  const { id = '' } = useParams()
  return <Screen key={id} igloo={id} />
}

/** A socket that did not open says nothing, so ask the same address without one. */
const whyNot = async (igloo: string, why: Ending): Promise<Ending> => {
  if (why.code !== 'unknown') return why
  try {
    await getJSON(`/api/desktop/${encodeURIComponent(igloo)}`)
  } catch (e) {
    const { status, detail } = e as ApiError
    if (status === 401) return { code: 'signed_out' }
    if (status === 404 || status === 400) return { code: 'not_found' }
    if (status === 403) return { code: 'no_socket' }
    if (status === 503 && detail) return { code: 'unavailable', message: detail }
  }
  return { code: 'lost' }
}

function Screen({ igloo }: { igloo: string }) {
  const navigate = useNavigate()
  const page = useRef<HTMLElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const session = useRef<Session>(undefined)
  const tries = useRef(0)
  const [attempt, setAttempt] = useState(0) // each opens the desktop once
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [may, setMay] = useState<string[]>([])
  const [ended, setEnded] = useState<Told>()
  const [shaky, setShaky] = useState(false)
  const [dialog, setDialog] = useState<'clipboard' | 'files' | 'keys'>()
  const [clip, setClip] = useState('')
  const [files, setFiles] = useState<Transfer[]>([])
  const [note, setNote] = useState('')

  useEffect(() => {
    let left = false
    let timer = 0
    let since = 0
    const s = openDesktop(igloo, box.current!, {
      opened: (called, what) => {
        since = Date.now()
        setName(called)
        setMay(what)
        setEnded(undefined)
        setOpen(true)
        if (document.activeElement === document.body) s.focus()
      },
      ended: async (cause) => {
        session.current = undefined
        setOpen(false)
        setDialog(undefined)
        const why = await whyNot(igloo, cause)
        if (left) return
        if (since && Date.now() - since > 30_000) tries.current = 0
        const next = told(why, tries.current)
        setEnded(next)
        if (next.then !== 'retry') return
        tries.current++
        timer = window.setTimeout(() => setAttempt((n) => n + 1), 3000)
      },
      shaky: setShaky,
      copied: (text) => {
        setClip(text)
        // Browsers allow this only on a page in use and over HTTPS; the Clipboard button works everywhere.
        const kept = () => setNote('Copied in the desktop. Open Clipboard to take the text out.')
        if (navigator.clipboard) navigator.clipboard.writeText(text).then(() => setNote('Copied from the desktop.'), kept)
        else kept()
      },
      file: (t) => {
        setFiles((all) => (all.some((x) => x.id === t.id) ? all.map((x) => (x.id === t.id ? t : x)) : [t, ...all]))
        setNote(`${t.name}: ${transferText(t)}`)
      },
      leave: () => page.current?.querySelector<HTMLElement>('.desktop__tools button')?.focus(),
    })
    session.current = s
    return () => {
      left = true
      window.clearTimeout(timer)
      s.close()
    }
  }, [igloo, attempt])

  useEffect(() => {
    if (!name) return
    const was = document.title
    document.title = `${name} – Iglu`
    return () => {
      document.title = was
    }
  }, [name])
  useEffect(() => {
    if (!note) return
    const timer = window.setTimeout(() => setNote(''), 6000)
    return () => window.clearTimeout(timer)
  }, [note, files])

  const close = useCallback(() => setDialog(undefined), [])
  const again = () => {
    tries.current = 0
    setEnded(undefined)
    setAttempt((n) => n + 1)
  }
  const signIn = () => {
    stepUp.remember(sessionStorage, `/desktop/${igloo}`, undefined)
    navigate('/sign-in')
  }
  // Without this, a file dropped here would replace the page.
  const over = (e: DragEvent) => e.preventDefault()
  const drop = (e: DragEvent) => {
    e.preventDefault()
    if (e.dataTransfer.files.length === 0) return
    if (open && may.includes('files')) session.current?.send(e.dataTransfer.files)
    else setNote('This desktop takes no files.')
  }

  return (
    <main ref={page} className="desktop" onDragOver={over} onDrop={drop} data-tour="desktop-page">
      <header className="desktop__bar">
        <Link to="/" className="topbar__home" aria-label="Iglu, go to the dashboard">
          <Logo title="" />
        </Link>
        <h1 className="desktop__name">{name || 'Remote desktop'}</h1>
        {open && may.includes('recorded') && <StatusBadge tone="info">Recorded</StatusBadge>}
        {open && may.includes('watch') && <StatusBadge tone="info">You are watching</StatusBadge>}
        {open && shaky && <StatusBadge tone="danger">Slow connection</StatusBadge>}
        {open && (
          <>
            {!may.includes('watch') && <p className="desktop__hint">Ctrl+Alt+Shift leaves the desktop</p>}
            <div className="desktop__tools">
              {(may.includes('copy') || may.includes('paste')) && (
                <Tool icon="clipboard" onClick={() => setDialog('clipboard')} tour="desktop-clipboard">
                  Clipboard
                </Tool>
              )}
              {may.includes('files') && (
                <Tool icon="files" onClick={() => setDialog('files')} tour="desktop-files">
                  Files
                </Tool>
              )}
              {!may.includes('watch') && (
                <>
                  <Tool icon="keycap" onClick={() => setDialog('keys')} tour="desktop-keys">
                    Special keys
                  </Tool>
                  <Tool icon="keyboard" className="desktop__touch" onClick={() => session.current?.focus()} tour="desktop-keyboard">
                    Show keyboard
                  </Tool>
                </>
              )}
              {document.fullscreenEnabled && (
                <Tool icon="expand" onClick={() => void fullScreen(page.current!)} tour="desktop-full-screen">
                  Full screen
                </Tool>
              )}
            </div>
          </>
        )}
      </header>
      <div className="desktop__room">
        <div ref={box} className="desktop__screen" data-tour="desktop-screen" />
        {!open && (
          <div className="desktop__panel">
            <div role="status">
              <h2>{ended?.title ?? 'Connecting to the desktop'}</h2>
              <p>{ended?.text ?? 'This takes a few seconds.'}</p>
              {ended?.then === 'retry' && (
                <p className="desktop__again">
                  <Icon name="spinner" className="icon--spin" /> Trying again
                </p>
              )}
            </div>
            {ended && (
              <div className="page__actions">
                {(ended.then === 'ask' || ended.then === 'retry') && (
                  <Button variant="primary" onClick={again} data-tour="desktop-again">
                    Connect again
                  </Button>
                )}
                {ended.then === 'sign-in' && (
                  <Button variant="primary" onClick={signIn} data-tour="desktop-sign-in">
                    Sign in
                  </Button>
                )}
                <Link to="/">Go to the dashboard</Link>
              </div>
            )}
          </div>
        )}
        <p className="desktop__note" role="status" hidden={!note}>
          {note}
        </p>
      </div>

      <ClipboardDialog open={dialog === 'clipboard'} onClose={close} text={clip} may={may} onPaste={(text) => session.current?.paste(text)} />
      <Dialog open={dialog === 'files'} onClose={close} title="Files">
        <FileButton onFiles={(chosen) => session.current?.send(chosen)} />
        <p>They go to the drive called Iglu, in This PC. To take a file out, copy it to the Download folder of that drive. Your administrator’s download rules apply.</p>
        <p>The drive is emptied when you leave the desktop, so save files in Documents to keep them.</p>
        {files.length > 0 && (
          <ul className="rows" aria-label="Files of this session" data-tour="desktop-transfers">
            {files.map((t) => (
              <li key={t.id}>
                <div className="rows__title">{t.name}</div>
                <div className={t.state === 'refused' || t.state === 'failed' ? 'notice notice--error' : 'rows__meta'}>{transferText(t)}</div>
              </li>
            ))}
          </ul>
        )}
      </Dialog>
      <Dialog open={dialog === 'keys'} onClose={close} title="Special keys">
        <p>Your browser or computer keeps these for itself. In full screen, Chrome and Edge send most of them to the desktop.</p>
        <div className="page__actions">
          {specialKeys.map((k) => (
            <Button
              key={k.name}
              onClick={() => {
                session.current?.press(k.keys)
                close()
              }}
              data-tour="desktop-key"
            >
              {k.name}
            </Button>
          ))}
        </div>
      </Dialog>
    </main>
  )
}

/** Full screen also takes keys such as Ctrl+W and Alt+Tab from the browser, where it lets go of them. */
async function fullScreen(page: HTMLElement) {
  if (document.fullscreenElement) return document.exitFullscreen()
  await page.requestFullscreen()
  await (navigator as Navigator & { keyboard?: { lock?: () => Promise<void> } }).keyboard?.lock?.()
}

/** A button of the bar: its name is read out also where only the icon fits. */
function Tool({ icon, children, className = '', onClick, tour }: { icon: IconName; children: string; className?: string; onClick: () => void; tour: string }) {
  return (
    <Button variant="ghost" icon={icon} className={`topbar__button ${className}`} onClick={onClick} aria-label={children} title={children} data-tour={tour}>
      <span className="desktop__word">{children}</span>
    </Button>
  )
}

function FileButton({ onFiles }: { onFiles: (files: File[]) => void }) {
  const input = useRef<HTMLInputElement>(null)
  return (
    <div>
      <input
        ref={input}
        type="file"
        multiple
        hidden
        onChange={(e) => {
          onFiles([...(e.target.files ?? [])])
          e.target.value = '' // so the same file can be sent again
        }}
      />
      <Button variant="primary" onClick={() => input.current?.click()} data-tour="desktop-send">
        Send files to the desktop
      </Button>
    </div>
  )
}

function ClipboardDialog({ open, onClose, text, may, onPaste }: { open: boolean; onClose: () => void; text: string; may: string[]; onPaste: (text: string) => void }) {
  const [draft, setDraft] = useState('')
  const [done, setDone] = useState<ReactNode>()
  useEffect(() => {
    setDraft(text)
    setDone(undefined)
  }, [text, open])
  const paste = may.includes('paste')
  const field = useRef<HTMLDivElement>(null)
  const copy = () => {
    const select = () => {
      field.current?.querySelector('textarea')?.select()
      setDone('The text is selected. Copy it with your browser.')
    }
    if (navigator.clipboard) navigator.clipboard.writeText(draft).then(() => setDone('Copied.'), select)
    else select()
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Clipboard"
      footer={
        <>
          {may.includes('copy') && (
            <Button onClick={copy} data-tour="desktop-clipboard-copy">
              Copy to this computer
            </Button>
          )}
          {paste && (
            <Button
              variant="primary"
              onClick={() => {
                onPaste(draft)
                setDone('The desktop has it. Paste it there with Ctrl+V.')
              }}
              data-tour="desktop-clipboard-paste"
            >
              Send to the desktop
            </Button>
          )}
        </>
      }
    >
      <div ref={field}>
        <TextArea
          label="Text"
          rows={6}
          value={draft}
          readOnly={!paste}
          onChange={(e) => setDraft(e.target.value)}
          help={paste ? 'Ctrl+C and Ctrl+V work in the desktop too. On a Mac, send text from here.' : 'This desktop takes no text from outside.'}
        />
      </div>
      <p role="status">{done}</p>
    </Dialog>
  )
}
