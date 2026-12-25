import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { ApiError, openStream } from '../api/client'
import { copyText } from '../clipboard'
import { Button, Checkbox, Select, TextField, Time } from '../components'
import { bufferMax, highlight, jumpTime, levels, shows, splitLines, type LogLine } from './liveLogs'
import type { LiveIgloo } from './liveView'
import './live.css'
import { dateFormat } from '../time'

const units = [
  { value: 'iglu-agent', label: 'Iglu agent' },
  { value: 'code-server', label: 'Code editor' },
  { value: 'iglu-static', label: 'Static site server' },
]
const unitName = /^iglu-(site|job)-[a-z0-9][a-z0-9-]{0,62}$/

const clockText = dateFormat({ hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }).format

/**
 * Reads one service's logs from inside a running igloo (spec §19.5). Each
 * session asks for a reason, is audited, and tells the owner unless a
 * forensics.export holder marks it a security investigation. The stream is a
 * POST read with fetch, so the reason stays out of URLs and a dropped
 * connection is not silently reopened as a second, unaudited session.
 */
export function WorkspaceLogs({ igloo: ig, permissions }: { igloo: LiveIgloo; permissions: string[] }) {
  const canInvestigate = permissions.includes('forensics.export')
  const canExport = permissions.includes('audit.export')
  const [unit, setUnit] = useState('iglu-agent')
  const [other, setOther] = useState('')
  const [reason, setReason] = useState('')
  const [from, setFrom] = useState('')
  const [secret, setSecret] = useState(false)
  const [lines, setLines] = useState<LogLine[]>([])
  const [reading, setReading] = useState<string>()
  const [ended, setEnded] = useState<string>()
  const [failed, setFailed] = useState<string>()
  const [wrap, setWrap] = useState(false)
  const [paused, setPaused] = useState(false)
  // Lines read while paused wait here, so Follow (or the end of the stream) shows them.
  const pending = useRef<LogLine[]>([])
  const [waiting, setWaiting] = useState(0)
  const [filters, setFilters] = useState({ level: 'DEBUG', q: '' })
  const [copied, setCopied] = useState(false)
  const pausedNow = useRef(false)
  useEffect(() => {
    pausedNow.current = paused
  }, [paused])
  const stop = useRef<AbortController>(undefined)
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => () => stop.current?.abort(), [])
  const shown = useMemo(() => lines.filter((l) => shows(l, filters)), [lines, filters])
  useLayoutEffect(() => {
    if (!paused && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [shown, paused])

  const chosen = unit === 'other' ? other.trim() : unit
  const isJob = chosen.startsWith('iglu-job-')
  const jobs = ig.jobs.map((j) => ({ value: `iglu-job-${j.run}`, label: `Job: ${j.name}` }))
  if (unit !== 'other' && isJob && !jobs.some((j) => j.value === unit)) jobs.push({ value: unit, label: 'The job, now ended' })
  // A job's output is a file without times, so it is read from its last lines on.
  const since = isJob ? undefined : jumpTime(from)
  const ready = (unit !== 'other' || unitName.test(chosen)) && reason.trim().length >= 10 && (isJob || !from || (since !== undefined && since < new Date().toISOString()))

  const open = async () => {
    const ctl = new AbortController()
    stop.current = ctl
    setLines([])
    pending.current = []
    setWaiting(0)
    setPaused(false)
    setFailed(undefined)
    setEnded(undefined)
    setReading(chosen)
    try {
      const res = await openStream(`/api/admin/igloos/${ig.id}/workspace-logs`, { unit: chosen, reason: reason.trim(), security_investigation: secret, ...(since && { since }) }, ctl.signal)
      const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader()
      let rest = ''
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        const [got, left] = splitLines(rest + value)
        rest = left
        if (!got.length) continue
        if (pausedNow.current) {
          pending.current = [...pending.current, ...got].slice(-bufferMax)
          setWaiting(pending.current.length)
        } else setLines((b) => [...b, ...got].slice(-bufferMax))
      }
      setEnded('The session ended. Read again to open a new one; it is recorded with its reason.')
    } catch (e) {
      if (ctl.signal.aborted) setEnded('You stopped reading.')
      else setFailed((e instanceof ApiError && e.detail) || 'Unable to read the logs. Check your connection and try again.')
    } finally {
      follow()
      setReading(undefined)
    }
  }

  function follow() {
    const held = pending.current
    pending.current = []
    if (held.length) setLines((b) => [...b, ...held].slice(-bufferMax))
    setWaiting(0)
    setPaused(false)
  }
  const asJSON = () => shown.map((l) => JSON.stringify({ source: 'workspace', ...l.line })).join('\n') + '\n'
  const copy = () => {
    void copyText(asJSON()).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 2000)
    })
  }
  const download = () => {
    const url = URL.createObjectURL(new Blob([asJSON()], { type: 'application/x-ndjson' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `iglu-${ig.name}-${reading ?? chosen}-${new Date().toISOString().replace(/[:.]/g, '-')}.jsonl`
    a.click()
    URL.revokeObjectURL(url)
  }
  const state = paused ? (waiting === 1 ? 'Paused · 1 new line' : `Paused · ${waiting} new lines`) : `Reading ${reading}`

  if (ig.status !== 'running') {
    return (
      <section className="live-wlogs" aria-labelledby="live-wlogs" data-tour="live-workspace-logs">
        <h3 id="live-wlogs">Logs inside the igloo</h3>
        <p className="live__muted">Logs can be read while the igloo is running.</p>
      </section>
    )
  }
  return (
    <section className="live-wlogs" aria-labelledby="live-wlogs" data-tour="live-workspace-logs">
      <h3 id="live-wlogs">Logs inside the igloo</h3>
      {reading === undefined ? (
        <form
          className="live-wlogs__form"
          onSubmit={(e) => {
            e.preventDefault()
            if (ready) void open()
          }}
        >
          <Select label="Service" value={unit} onChange={(e) => setUnit(e.target.value)}>
            {(ig.kind === 'vm_windows' ? units.slice(0, 1) : [...units, ...jobs, { value: 'other', label: 'A site or job' }]).map((u) => (
              <option key={u.value} value={u.value}>
                {u.label}
              </option>
            ))}
          </Select>
          {unit === 'other' && (
            <TextField label="Unit" help="iglu-site-NAME or iglu-job-NAME, with the site’s or run’s id." value={other} maxLength={80} onChange={(e) => setOther(e.target.value)} autoComplete="off" spellCheck={false} />
          )}
          {!isJob && <TextField label="Read from" type="datetime-local" step={1} help="Leave empty for the last 200 lines." value={from} onChange={(e) => setFrom(e.target.value)} />}
          <TextField
            label="Reason"
            help={secret ? 'Recorded in the audit log. 10 to 500 characters.' : `${ig.owner} is told who is reading, which service and this reason. 10 to 500 characters.`}
            value={reason}
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
            autoComplete="off"
          />
          {canInvestigate && (
            <Checkbox
              label="Security investigation"
              note={`${ig.owner} is not told. Use this only for an investigation; it is recorded as one.`}
              checked={secret}
              onChange={(e) => setSecret(e.target.checked)}
            />
          )}
          <div className="page__actions">
            <Button variant="primary" type="submit" disabled={!ready}>
              Read logs
            </Button>
          </div>
        </form>
      ) : (
        <div className="live-logs__bar">
          <p className="live-logs__state" role="status">
            {state} · {shown.length === 1 ? '1 line' : `${shown.length} lines`}
          </p>
          <div className="live-logs__actions">
            {paused ? (
              <Button onClick={follow}>Follow</Button>
            ) : (
              <Button onClick={() => setPaused(true)}>Pause</Button>
            )}
            <Button variant="primary" onClick={() => stop.current?.abort()}>
              Stop
            </Button>
          </div>
        </div>
      )}
      {lines.length > 0 && (
        <div className="filters live-logs__controls">
          <TextField label="Search" type="search" value={filters.q} onChange={(e) => setFilters({ ...filters, q: e.target.value })} autoComplete="off" spellCheck={false} maxLength={200} />
          <Select label="Level" value={filters.level} onChange={(e) => setFilters({ ...filters, level: e.target.value })}>
            {levels.map((l) => (
              <option key={l} value={l}>
                {l === 'DEBUG' ? 'All' : `${l} and above`}
              </option>
            ))}
          </Select>
          <div className="live-logs__actions">
            <Button aria-pressed={wrap} onClick={() => setWrap(!wrap)}>
              Wrap lines
            </Button>
            {canExport && (
              <>
                <Button onClick={copy} disabled={shown.length === 0}>
                  {copied ? 'Copied' : 'Copy'}
                </Button>
                <Button onClick={download} disabled={shown.length === 0}>
                  Download
                </Button>
              </>
            )}
          </div>
        </div>
      )}
      {ended && <p className="live__muted">{ended}</p>}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      {(reading !== undefined || lines.length > 0) && (
        <div ref={box} className={`live-logs__box live-wlogs__box${wrap ? ' live-logs__box--wrap' : ''}`} role="log" aria-label={`Log lines of ${reading ?? chosen}`} aria-live="off" tabIndex={0}>
          {shown.length === 0 ? (
            <p className="live__muted live-logs__empty">{lines.length === 0 ? 'Waiting for the igloo’s agent…' : 'No lines match the level and search.'}</p>
          ) : (
            <ol className="live-logs__lines">
              {shown.map((l) => (
                <li key={l.seq} className={`live-logs__line live-logs__line--${l.level.toLowerCase()}`}>
                  <Time at={l.ts} exact>{clockText(new Date(l.ts))}</Time>
                  <span className="live-logs__level">{l.level}</span>
                  <span className="live-logs__msg">{highlight(l.msg, filters.q).map((p, i) => (p.match ? <mark key={i}>{p.text}</mark> : p.text))}</span>
                </li>
              ))}
            </ol>
          )}
        </div>
      )}
    </section>
  )
}
