import { useState, type KeyboardEvent, type PointerEvent } from 'react'

export type ChartSeries = { name: string; values: (number | null)[] }

type Props = {
  title: string
  /** One entry per sample; each series has a value (or null, a gap) per time. */
  times: string[]
  series: ChartSeries[]
  /** The top of the scale, such as the igloo's memory; 0 fits the data. */
  max: number
  format: (n: number) => string
  formatTime: (t: Date) => string
}

const W = 600
const H = 120

const peak = (series: ChartSeries[]) => Math.max(0, ...series.flatMap((s) => s.values.filter((v): v is number => v !== null)))
const latest = (s: ChartSeries) => [...s.values].reverse().find((v) => v !== null) ?? null

/** The SVG path of one series, broken where a sample is missing. */
function path(values: (number | null)[], top: number): string {
  const step = values.length > 1 ? W / (values.length - 1) : 0
  let d = ''
  let pen = false
  values.forEach((v, i) => {
    if (v === null) return void (pen = false)
    d += `${pen ? 'L' : 'M'}${(i * step).toFixed(1)} ${(H - (Math.min(v, top) / top) * H).toFixed(1)}`
    pen = true
  })
  return d
}

/**
 * The in-house line chart (spec §3): one scale, thin lines, a crosshair with a
 * tooltip on hover or arrow keys, a legend once there are two series, and the
 * same numbers as a table for anyone who cannot use the picture.
 */
export function LineChart({ title, times, series, max, format, formatTime }: Props) {
  const [at, setAt] = useState<number>()
  const top = Math.max(max, peak(series)) || 1
  const n = times.length
  const pick = (e: PointerEvent<HTMLDivElement>) => {
    const box = e.currentTarget.getBoundingClientRect()
    setAt(Math.round(((e.clientX - box.left) / box.width) * (n - 1)))
  }
  const key = (e: KeyboardEvent<HTMLDivElement>) => {
    const moves: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, Home: -n, End: n }
    if (!(e.key in moves) || n === 0) return
    e.preventDefault()
    setAt((i) => Math.min(n - 1, Math.max(0, (i ?? n - 1) + moves[e.key])))
  }
  const now = series.map((s) => `${s.name} ${latest(s) === null ? 'not recorded' : format(latest(s)!)}`).join(', ')
  const x = at === undefined || n < 2 ? 0 : (at / (n - 1)) * 100

  return (
    <figure className="chart">
      <figcaption className="chart__head">
        <h3>{title}</h3>
        <span className="chart__now">{now}</span>
      </figcaption>
      {series.length > 1 && (
        <ul className="chart__legend" aria-hidden="true">
          {series.map((s, i) => (
            <li key={s.name}>
              <span className={`chart__swatch chart__swatch--${i + 1}`} />
              {s.name}
            </li>
          ))}
        </ul>
      )}
      <div className="chart__frame">
        <span className="chart__axis chart__axis--top">{format(top)}</span>
        <div
          className="chart__plot"
          role="img"
          tabIndex={0}
          aria-label={`${title}: now ${now}. Peak ${format(peak(series))}. Arrow keys show each sample.`}
          onPointerMove={pick}
          onPointerLeave={() => setAt(undefined)}
          onKeyDown={key}
          onBlur={() => setAt(undefined)}
        >
          <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" aria-hidden="true">
            {[0, H / 2, H].map((y) => (
              <line key={y} className="chart__grid" x1="0" x2={W} y1={y} y2={y} vectorEffect="non-scaling-stroke" />
            ))}
            {series.map((s, i) => (
              <path key={s.name} className={`chart__line chart__line--${i + 1}`} d={path(s.values, top)} vectorEffect="non-scaling-stroke" />
            ))}
            {at !== undefined && <line className="chart__cross" x1={(x / 100) * W} x2={(x / 100) * W} y1="0" y2={H} vectorEffect="non-scaling-stroke" />}
          </svg>
          {at !== undefined && times[at] && (
            <div className={`chart__tip${x > 60 ? ' chart__tip--left' : ''}`} style={{ left: `${x}%` }} aria-hidden="true">
              <time>{formatTime(new Date(times[at]))}</time>
              {series.map((s, i) => (
                <span key={s.name}>
                  {series.length > 1 && <span className={`chart__swatch chart__swatch--${i + 1}`} />}
                  {s.name} {s.values[at] === null ? '–' : format(s.values[at]!)}
                </span>
              ))}
            </div>
          )}
        </div>
        {n > 0 && (
          <div className="chart__times" aria-hidden="true">
            <span>{formatTime(new Date(times[0]))}</span>
            <span>{formatTime(new Date(times[n - 1]))}</span>
          </div>
        )}
      </div>
      <details className="chart__table">
        <summary>{title} as a table</summary>
        <div className="chart__scroll">
          <table>
            <thead>
              <tr>
                <th scope="col">Time</th>
                {series.map((s) => (
                  <th key={s.name} scope="col">
                    {s.name}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {times.map((t, i) => (
                <tr key={t}>
                  <th scope="row">{formatTime(new Date(t))}</th>
                  {series.map((s) => (
                    <td key={s.name}>{s.values[i] === null ? '–' : format(s.values[i]!)}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </figure>
  )
}
