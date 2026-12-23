import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { ApiError, getText, readStream } from '../api/client'
import { Button, ButtonLink, Skeleton, TextField } from '../components'
import { logView } from './jobsView'
import { highlight, splitLines, type LogLine } from './liveLogs'
import './jobs.css'
import './live.css'

// Colours and cursor moves a program writes for a terminal.
const ansi = new RegExp(String.raw`\u001b\[[0-9;?]*[A-Za-z]`, 'g')

/**
 * What a job's run or a setup step wrote, read from path: followed while it goes
 * on, whole once it has ended, with search (spec §23.3, §23.4, §11.1). downloads
 * is the igloo's download rule, where the log can be saved.
 */
export function RunLog({ path, live, running, downloads }: { path: string; live: boolean; running: boolean; downloads?: string }) {
  const [lines, setLines] = useState<string[]>()
  const [failed, setFailed] = useState<string>()
  const [attempt, setAttempt] = useState(0)
  const [q, setQ] = useState('')
  const [wrap, setWrap] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const atEnd = useRef(true)
  useEffect(() => {
    const ctl = new AbortController()
    setFailed(undefined)
    ;(async () => {
      try {
        if (!live) {
          const text = await getText(path)
          if (!ctl.signal.aborted) setLines(text.replace(ansi, '').replace(/\r?\n$/, '').split(/\r?\n/))
          return
        }
        // The server ends a stream after an hour. A new one starts with the
        // log's last lines, which take the place of those shown.
        for (; !ctl.signal.aborted; await new Promise((r) => setTimeout(r, 2000))) {
          const res = await readStream(`${path}/stream`, ctl.signal)
          const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader()
          let rest = ''
          let shown: string[] = []
          for (;;) {
            const { value, done } = await reader.read()
            if (done) break
            const [got, left] = splitLines<LogLine>(rest + value)
            rest = left
            if (got.length) setLines((shown = [...shown, ...got.map((l) => l.msg.replace(ansi, ''))].slice(-5000)))
          }
        }
      } catch (e) {
        if (!ctl.signal.aborted) setFailed((e instanceof ApiError && e.detail) || 'Unable to read the log. Check your connection and try again.')
      }
    })()
    return () => ctl.abort()
  }, [path, live, attempt, running])
  const view = useMemo(() => logView(lines ?? [], q), [lines, q])
  useLayoutEffect(() => {
    if (atEnd.current && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [view])
  return (
    <section aria-label="Log" className="jobs__log" data-tour="job-log">
      <div className="jobs__log-head">
        <h4>Log</h4>
        {(lines || live) && !failed && <p aria-live={q.trim() ? 'polite' : 'off'}>{view.words}</p>}
      </div>
      {failed ? (
        <p className="notice" role="status">
          {failed}{' '}
          <Button variant="ghost" onClick={() => setAttempt(attempt + 1)}>
            Try again
          </Button>
        </p>
      ) : !lines && !live ? (
        <Skeleton label="Reading the log" lines={4} />
      ) : (
        <>
          <div className="filters">
            <TextField label="Search the log" type="search" value={q} onChange={(e) => setQ(e.target.value)} autoComplete="off" spellCheck={false} maxLength={200} />
            <div className="page__actions">
              <Button aria-pressed={wrap} onClick={() => setWrap(!wrap)}>
                Wrap lines
              </Button>
              {!live && downloads === 'on' && (
                <ButtonLink href={`${path}?download=true`} download>
                  Download log
                </ButtonLink>
              )}
            </div>
          </div>
          <div
            ref={box}
            className={`live-logs__box${wrap ? ' live-logs__box--wrap' : ''}`}
            role="log"
            aria-label="Lines of the log"
            aria-live="off"
            tabIndex={0}
            onScroll={(e) => {
              const b = e.currentTarget
              atEnd.current = b.scrollTop + b.clientHeight >= b.scrollHeight - 8
            }}
          >
            {view.shown.length === 0 ? (
              <p className="live-logs__empty">{live && !lines ? 'Waiting for lines…' : 'Nothing to show.'}</p>
            ) : (
              <ol className="live-logs__lines">
                {view.shown.map((l, i) => (
                  <li key={i} className="live-logs__line">
                    <span className="live-logs__msg">{q.trim() ? highlight(l, q).map((p, n) => (p.match ? <mark key={n}>{p.text}</mark> : p.text)) : l || ' '}</span>
                  </li>
                ))}
              </ol>
            )}
          </div>
          {!live && downloads && downloads !== 'on' && <p className="igloo-page__muted">This igloo’s download rules let you read the log here, not save it.</p>}
        </>
      )}
    </section>
  )
}
