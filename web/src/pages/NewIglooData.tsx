import { useEffect, useRef, useState, type ReactNode } from 'react'
import { getJSON } from '../api/client'
import { Button, Checkbox, ErrorState, Icon, Select, Skeleton } from '../components'
import { AskForData } from './AskForData'
import { askable, attachable, cardFacts, kindOf, lockedBy, modeStrength, modeText, neverIn, notesOf, optionFor, ruleLines, unmetBy, type GateTutorial, type Making, type MySource } from './iglooDataView'
import { Locked } from './Locked'
import { useLoad } from './useLoad'
import './igloo-page.css'

type Mode = 'read' | 'read_write'
export type Picks = Record<string, Mode>

type Props = {
  making: Making
  /** The settings this dialog draws: a fix may set only these. */
  fixable: string[]
  picks: Picks
  onPicks: (p: Picks) => void
  onFix: (key: string, value: unknown) => void
  onAsked: (name: string) => void
  /** The mark of a source the repository's file asked for. */
  fromRepo: (source: string) => ReactNode
}

const kinds = ['Drives', 'Databases', 'Storage', 'APIs'] as const
const kindIcons = { Drives: 'drive', Databases: 'database', Storage: 'storage', APIs: 'api' } as const

/**
 * The new-igloo dialog's Data section (spec §8.6): the sources a person may
 * attach, grouped, with PROD marked, the access to choose, and what the
 * igloo's settings still miss with a one-click fix; sources that need an
 * approval offer a request instead. Auto-attach sources start ticked.
 */
export function NewIglooData({ making, fixable, picks, onPicks, onFix, onAsked, fromRepo }: Props) {
  const loaded = useLoad(() => getJSON<{ sources: MySource[]; tutorials: GateTutorial[] }>('/api/data-sources'))
  const [asking, setAsking] = useState<MySource>()
  // Tick the auto-attach sources once, when the list first arrives. A drive that
  // this kind of igloo cannot have is unticked; an automatic one is ticked again where it can.
  const seeded = useRef(false)
  useEffect(() => {
    if (loaded.status !== 'ready') return
    const next = { ...picks }
    for (const s of loaded.data.sources) {
      const drive = kindOf(s.type) === 'Drives'
      const o = s.options.find((x) => x.auto_attach && x.requires_approval === 'none')
      if (neverIn(s.type, making.kind)) delete next[s.slug]
      else if (o && (drive || !seeded.current)) next[s.slug] ??= o.mode
    }
    seeded.current = true
    if (Object.keys(next).sort().join() !== Object.keys(picks).sort().join()) onPicks(next)
  }, [loaded.status, making.kind])
  if (loaded.status === 'loading') return <Skeleton label="Loading data sources" lines={3} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Can’t load data sources" onRetry={loaded.retry}>
        Check your connection and try again. You can attach data from the igloo’s page later.
      </ErrorState>
    )
  const sources = loaded.data.sources
  const now = new Map(attachable(sources, []).map((a) => [a.slug, a]))
  const shown = sources.filter((s) => now.has(s.slug) || askable(s).length > 0 || s.pending_request || s.needs_microsoft)
  if (shown.length === 0) return <p className="igloo-page__muted">No data sources are open to you. Your policies decide which you may use.</p>
  return (
    <>
      {kinds.map((kind) => {
        const here = shown.filter((s) => kindOf(s.type) === kind)
        if (here.length === 0) return null
        return (
          <fieldset key={kind} className="new-igloo__group">
            <legend>{kind}</legend>
            <ul className="data-list">
              {here.map((s) => {
                const never = neverIn(s.type, making.kind)
                const a = now.get(s.slug)
                const mode = picks[s.slug]
                const tutorials = loaded.data.tutorials ?? []
                const option = mode && optionFor(s, mode, (o) => unmetBy(o, s.type, making).length === 0 && lockedBy(o.conditions, tutorials).length === 0)
                const auth = option?.auth_mode ?? s.grant?.auth_mode
                const unmet = mode && auth ? unmetBy({ conditions: option?.conditions ?? [], auth_mode: auth, subpaths: (option ?? s.grant)?.subpaths ?? [] }, s.type, making) : []
                const strength = mode && auth ? modeStrength(s.type, auth, mode, making.kind) : null
                return (
                  <li key={s.slug} className="data-list__item">
                    <div className="data-list__head">
                      {a ? (
                        <Checkbox
                          label={s.name}
                          checked={mode !== undefined}
                          disabled={!!never && mode === undefined}
                          note={never}
                          onChange={(e) => {
                            const next = { ...picks }
                            if (e.target.checked) next[s.slug] = a.modes[a.modes.length - 1]
                            else delete next[s.slug]
                            onPicks(next)
                          }}
                        />
                      ) : (
                        <strong>{s.name}</strong>
                      )}
                      <span className={s.environment === 'prod' ? 'env env--prod' : 'env'}>{s.environment.toUpperCase()}</span>
                      {fromRepo(s.slug)}
                    </div>
                    <p className="igloo-page__muted">
                      <Icon name={kindIcons[kind]} /> {cardFacts(s, option || undefined).join(' · ')}
                    </p>
                    {s.description && <p className="igloo-page__muted">{s.description}</p>}
                    {s.needs_microsoft && <p className="igloo-page__muted">Needs a Microsoft account, so it can’t be attached here.</p>}
                    {a && mode && a.modes.length > 1 && (
                      <Select label={`Access to ${s.name}`} value={mode} onChange={(e) => onPicks({ ...picks, [s.slug]: e.target.value as Mode })}>
                        {a.modes.map((m) => (
                          <option key={m} value={m}>
                            {modeText(m)}
                          </option>
                        ))}
                      </Select>
                    )}
                    {a &&
                      mode &&
                      (option ? [modeText(mode), ...ruleLines(option)] : [modeText(mode), 'Your approved access']).map((line) => (
                        <p key={line} className="igloo-page__muted">
                          {line}
                        </p>
                      ))}
                    {a && strength && <p className="igloo-page__muted">{strength}</p>}
                    {unmet.map((u) => (
                      <p key={u.text} className="data-unmet">
                        {u.text}{' '}
                        {u.fix && fixable.includes(u.fix.key) && (
                          <Button variant="ghost" onClick={() => onFix(u.fix!.key, u.fix!.value)}>
                            {u.fix.label}
                          </Button>
                        )}
                      </p>
                    ))}
                    {option && <Locked tutorials={lockedBy(option.conditions, tutorials)} />}
                    {option &&
                      notesOf(option.conditions).map((n) => (
                        <p key={n} className="igloo-page__muted">
                          {n}
                        </p>
                      ))}
                    {s.pending_request ? (
                      <p className="igloo-page__muted">You asked for access. It waits for approval.</p>
                    ) : (
                      !a &&
                      askable(s).length > 0 && (
                        <Button variant="ghost" onClick={() => setAsking(s)} aria-label={`Ask for access to ${s.name}`}>
                          Ask for access
                        </Button>
                      )
                    )}
                  </li>
                )
              })}
            </ul>
          </fieldset>
        )
      })}
      {asking && (
        <AskForData
          source={asking}
          onClose={() => setAsking(undefined)}
          onDone={() => {
            onAsked(asking.name)
            setAsking(undefined)
            loaded.retry()
          }}
        />
      )}
    </>
  )
}
