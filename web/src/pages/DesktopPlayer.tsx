import Guacamole from 'guacamole-common-js'
import { useEffect, useRef, useState } from 'react'
import { ApiError, getBlob } from '../api/client'
import { Button, ErrorState, Skeleton } from '../components'
import { clock, reasonHeader, type DesktopRecording } from './commandAuditView'

/** How far apart the places of the slider are, in milliseconds. */
const step = 1000

type State = 'loading' | 'playing' | 'paused' | { failed: string }

/** Plays one recorded desktop session (spec §12.18). Loading it is a read, and audited with the reason. */
export function DesktopPlayer({ recording: { id, igloo_name }, reason }: { recording: DesktopRecording; reason: string }) {
  const box = useRef<HTMLDivElement>(null)
  const player = useRef<Guacamole.SessionRecording>(null)
  const target = useRef<number>(undefined) // where a seek is going, while it is on its way
  const [state, setState] = useState<State>('loading')
  const [position, setPosition] = useState(0)
  const [length, setLength] = useState(0)

  useEffect(() => {
    const screen = box.current!
    let gone = false
    let stop = () => {}
    getBlob(`/api/admin/command-audit/desktops/${id}`, reasonHeader(reason)).then(
      (blob) => {
        if (gone) return
        const it = new Guacamole.SessionRecording(blob, 250)
        const display = it.getDisplay()
        screen.replaceChildren(display.getElement())
        const fit = () => {
          const [w, h] = [display.getWidth(), display.getHeight()]
          if (!w || !h) return
          screen.style.aspectRatio = `${w} / ${h}`
          display.scale(Math.min(screen.clientWidth / w, screen.clientHeight / h))
        }
        display.onresize = fit
        const resized = new ResizeObserver(fit)
        resized.observe(screen)
        it.onplay = () => setState('playing')
        it.onpause = () => setState('paused')
        it.onseek = (at) => target.current ?? setPosition(at)
        it.onerror = () => setState({ failed: 'The recording’s file is damaged. Tell your administrator.' })
        it.onload = () => {
          setLength(it.getDuration())
          setState('paused')
          it.play()
        }
        player.current = it
        stop = () => {
          resized.disconnect()
          it.onplay = it.onpause = it.onseek = it.onerror = it.onload = null
          it.abort()
          if (it.isPlaying()) it.pause()
        }
      },
      (e: unknown) => gone || setState({ failed: (e instanceof ApiError && e.detail) || 'Check your connection, then close this and try again.' }),
    )
    return () => {
      gone = true
      stop()
    }
  }, [id, reason])

  // Reaching a place far on takes a while: the slider stays where it was put, and does not follow the frames passed.
  const seek = (to: number, then?: () => void) => {
    target.current = to
    setPosition(to)
    player.current?.seek(to, () => {
      if (target.current === to) target.current = undefined
      then?.()
    })
  }
  const toggle = () => {
    const it = player.current
    if (!it) return
    if (it.isPlaying()) it.pause()
    else if (position > length - step) seek(0, () => it.play()) // the slider's last place is up to a step before the end
    else it.play()
  }

  if (typeof state === 'object') return <ErrorState title="Unable to play this recording">{state.failed}</ErrorState>
  return (
    <>
      {state === 'loading' && <Skeleton label="Opening the recording" lines={6} />}
      <div ref={box} className="desktop-player__screen" role="img" aria-label={`What the desktop of ${igloo_name} showed`} hidden={state === 'loading'} data-tour="command-audit-player" />
      {state !== 'loading' && (
        <div className="desktop-player__controls">
          <Button variant="primary" icon={state === 'playing' ? 'pause' : 'play'} onClick={toggle}>
            {state === 'playing' ? 'Pause' : 'Play'}
          </Button>
          <input
            type="range"
            aria-label="Position"
            aria-valuetext={`${clock(position)} of ${clock(length)}`}
            min={0}
            max={length}
            step={step}
            value={Math.min(position, length)}
            onChange={(e) => seek(Number(e.target.value))}
          />
          <span className="desktop-player__time">
            {clock(position)} / {clock(length)}
          </span>
        </div>
      )}
    </>
  )
}
