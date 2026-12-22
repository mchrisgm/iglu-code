import { useState } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, ErrorState, Select, Skeleton, StatusBadge } from '../components'
import type { Igloo } from './iglooView'
import { changedLanguages, langName, pickerLabel, statusTone, upgradeLabel, versionWarning } from './runtimeView'
import { Unsaved, useUnsaved } from './SavePoints'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

type IglooLanguage = components['schemas']['IglooLanguage']
type Offer = components['schemas']['IglooChoices']['languages'][number]
type UnsavedRepo = components['schemas']['UnsavedRepo']
type Upgrade = { lang: string; from: string; to: string }

const day = dateFormat({ dateStyle: 'medium' }).format

/** The igloo's languages in Edit settings: change the set, or take a minor or major upgrade (spec §12.22). */
export function Languages({ igloo, offers, onUpgraded }: { igloo: Igloo; offers: Offer[]; onUpgraded: (igloo: Igloo) => void }) {
  const loaded = useLoad(() => getJSON<{ languages: IglooLanguage[] }>(`/api/igloos/${igloo.id}/languages`))
  const [asked, setAsked] = useState<Upgrade>()
  if (loaded.status === 'loading') return <Skeleton label="Loading the igloo's languages" />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Languages did not load" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  const langs = loaded.data.languages
  const running = igloo.status === 'running'
  return (
    <div className="languages" data-tour="igloo-languages">
      {langs.length === 0 && <p className="page__hint">This igloo has no language versions from Iglu.</p>}
      <ul className="languages__list">
        {langs.map((l) => {
          const warning = versionWarning(l.status, l.eol_date, day)
          return (
            <li key={l.lang} className="languages__row">
              <span className="languages__name">
                {langName(l.lang)} {l.version}
              </span>
              {warning && <StatusBadge tone={statusTone[l.status]}>{warning}</StatusBadge>}
              {running &&
                l.upgrades.map((to) => (
                  <Button key={to} onClick={() => setAsked({ lang: l.lang, from: l.version, to })} data-tour={`igloo-upgrade-${l.lang}`}>
                    {upgradeLabel(l.lang, l.version, to)}
                  </Button>
                ))}
            </li>
          )
        })}
      </ul>
      {running && offers.length > 0 && <ChangeLanguages igloo={igloo} offers={offers} current={langs} onDone={onUpgraded} />}
      {running && <CheckPins igloo={igloo} onDone={loaded.retry} />}
      {!running && (offers.length > 0 || langs.some((l) => l.upgrades.length > 0)) && <p className="page__hint">Start the igloo to change its languages.</p>}
      {asked && <Confirm igloo={igloo} upgrade={asked} onCancel={() => setAsked(undefined)} onDone={onUpgraded} />}
    </div>
  )
}

/** Adds, removes or changes the igloo's languages among the versions offered (spec §12.22). */
function ChangeLanguages({ igloo, offers, current, onDone }: { igloo: Igloo; offers: Offer[]; current: IglooLanguage[]; onDone: (igloo: Igloo) => void }) {
  const [picked, setPicked] = useState<Record<string, string>>({})
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string>()
  const changed = changedLanguages(current, picked)
  const save = () => {
    setSending(true)
    setError(undefined)
    sendJSON<Igloo>('PUT', `/api/igloos/${igloo.id}/runtimes`, { runtimes: changed }, { 'Idempotency-Key': crypto.randomUUID() }).then(onDone, (e: unknown) => {
      setSending(false)
      const err = e instanceof ApiError ? e : new ApiError(0)
      setError((err.status && err.detail) || 'Unable to change the languages. Check your connection and try again.')
    })
  }
  return (
    <div data-tour="igloo-change-languages">
      <div className="new-igloo__languages">
        {offers.map((o) => {
          const has = current.find((l) => l.lang === o.lang)?.version
          return (
            <Select key={o.lang} label={langName(o.lang)} value={picked[o.lang] ?? has ?? ''} onChange={(e) => setPicked({ ...picked, [o.lang]: e.target.value })}>
              <option value="">None</option>
              {has && !o.versions.some((v) => v.version === has) && <option value={has}>{has}</option>}
              {o.versions.map((v) => (
                <option key={v.version} value={v.version}>
                  {pickerLabel(v, day)}
                </option>
              ))}
            </Select>
          )
        })}
      </div>
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <div className="languages__actions">
        <Button loading={sending} disabled={!changed} onClick={save}>
          Change languages
        </Button>
      </div>
    </div>
  )
}

/** Installs what the repositories pin now, without waiting for the next start (spec §12.22). */
function CheckPins({ igloo, onDone }: { igloo: Igloo; onDone: () => void }) {
  const [sending, setSending] = useState(false)
  const [result, setResult] = useState<{ error?: string }>()
  const check = () => {
    setSending(true)
    setResult(undefined)
    sendJSON<Igloo>('POST', `/api/igloos/${igloo.id}/languages/refresh`, undefined, { 'Idempotency-Key': crypto.randomUUID() }).then(
      () => {
        setSending(false)
        setResult({})
        onDone()
      },
      (e: unknown) => {
        setSending(false)
        const err = e instanceof ApiError ? e : new ApiError(0)
        setResult({ error: (err.status && err.detail) || 'Unable to check the pins. Check your connection and try again.' })
      },
    )
  }
  return (
    <div className="languages__actions">
      <Button loading={sending} onClick={check} data-tour="igloo-check-pins">
        Check repository pins
      </Button>
      {result &&
        (result.error ? (
          <p className="notice notice--error" role="alert">
            {result.error}
          </p>
        ) : (
          <p className="page__hint" role="status">
            Repository pins checked.
          </p>
        ))}
    </div>
  )
}

function Confirm({ igloo, upgrade: u, onCancel, onDone }: { igloo: Igloo; upgrade: Upgrade; onCancel: () => void; onDone: (igloo: Igloo) => void }) {
  const [unsaved, setUnsaved] = useUnsaved(igloo)
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string>()
  const upgrade = () => {
    setSending(true)
    setError(undefined)
    const body = { version: u.to, upgrade_anyway: (unsaved?.length ?? 0) > 0 }
    sendJSON<Igloo>('POST', `/api/igloos/${igloo.id}/languages/${encodeURIComponent(u.lang)}/upgrade`, body, { 'Idempotency-Key': crypto.randomUUID() }).then(onDone, (e: unknown) => {
      setSending(false)
      const err = e instanceof ApiError ? e : new ApiError(0)
      if (err.code === 'unsaved_work' && Array.isArray(err.details.repos)) return setUnsaved(err.details.repos as UnsavedRepo[])
      setError((err.status && err.detail) || 'Unable to upgrade. Check your connection and try again.')
    })
  }
  return (
    <section className="languages__confirm" aria-labelledby="upgrade-title" data-tour="igloo-upgrade-confirm">
      <h4 id="upgrade-title">{upgradeLabel(u.lang, u.from, u.to)}?</h4>
      <p>
        Iglu takes a save point first, so you can go back. {langName(u.lang)} {u.from} stays installed; new shells and kernels use {u.to}.
      </p>
      <Unsaved repos={unsaved} advice="A save point lives only on this server and is not a backup. Push your work first, or upgrade anyway." />
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <div className="languages__actions">
        <Button onClick={onCancel}>Cancel</Button>
        <Button variant="primary" loading={sending} disabled={!unsaved} onClick={upgrade}>
          {(unsaved?.length ?? 0) > 0 ? 'Upgrade anyway' : 'Upgrade'}
        </Button>
      </div>
    </section>
  )
}
