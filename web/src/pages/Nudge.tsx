import { useEffect, useState } from 'react'
import { getJSON, sendJSON } from '../api/client'
import { Button, Checkbox, Skeleton } from '../components'
import { nudgeShown, type Onboarding, type TutorialSummary } from './onboardingView'
import { useTutorialPlayer } from './TutorialPlayer'
import './onboarding.css'

/**
 * The "New to this?" chip (spec §29.3) on a feature's first visits: offers its
 * short tutorial until the person starts it, dismisses it for this feature, or
 * switches nudges off on Profile. Shows nothing while loading or on error.
 */
export function Nudge({ feature, tutorial }: { feature: string; tutorial: string }) {
  const [onboarding, setOnboarding] = useState<Onboarding>()
  const [summary, setSummary] = useState<TutorialSummary>()
  const [gone, setGone] = useState(false)
  const { start } = useTutorialPlayer()
  useEffect(() => {
    let live = true
    getJSON<Onboarding>('/api/me/onboarding').then(
      (o) => {
        if (!live || !o.nudges || o.nudges_dismissed.includes(feature)) return
        setOnboarding(o)
        // Not offered (404) means no chip.
        getJSON<TutorialSummary>(`/api/tutorials/${tutorial}`).then((t) => live && setSummary(t), () => undefined)
      },
      () => undefined,
    )
    return () => {
      live = false
    }
  }, [feature, tutorial])
  if (gone || !nudgeShown(onboarding, feature, summary)) return null
  const dismiss = () => {
    setGone(true)
    sendJSON('PUT', '/api/me/onboarding', { dismiss_nudge: feature }).catch(() => undefined)
  }
  return (
    <aside className="nudge" aria-label="Tutorial suggestion" data-tour={`nudge-${feature}`}>
      <span className="nudge__text">New to this? {summary!.duration_min}-minute tutorial: {summary!.title}</span>
      <Button
        variant="secondary"
        onClick={() => {
          dismiss()
          start(tutorial)
        }}
        data-tour={`nudge-${feature}-start`}
      >
        Start
      </Button>
      <Button variant="ghost" icon="close" aria-label={`Dismiss the ${summary!.title} suggestion`} onClick={dismiss} data-tour={`nudge-${feature}-dismiss`} />
    </aside>
  )
}

/** Profile's switch for the chips (spec §29.3, `learning.nudges`). */
export function NudgeSetting() {
  const [state, setState] = useState<Onboarding>()
  const [saving, setSaving] = useState(false)
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    getJSON<Onboarding>('/api/me/onboarding').then(setState, () => setFailed(true))
  }, [])
  // Off by policy: nudges false although the person did not switch them off.
  const byPolicy = !!state && !state.nudges && !state.nudges_off
  const change = (on: boolean) => {
    const before = state
    setState(before && { ...before, nudges_off: !on, nudges: on }) // the box follows the click; the answer confirms it
    setSaving(true)
    setFailed(false)
    sendJSON<Onboarding>('PUT', '/api/me/onboarding', { nudges_off: !on })
      .then(setState, () => {
        setState(before)
        setFailed(true)
      })
      .finally(() => setSaving(false))
  }
  return (
    <section aria-labelledby="learning-heading" data-tour="profile-learning">
      <h2 id="learning-heading">Learning</h2>
      {!state && !failed ? (
        <Skeleton label="Loading your learning settings" lines={1} />
      ) : (
        <>
          {state && (
            <Checkbox
              label="Suggest a short tutorial the first time I open a feature"
              checked={!state.nudges_off && !byPolicy}
              disabled={saving || byPolicy}
              note={byPolicy ? 'Your organisation has switched tutorial suggestions off.' : undefined}
              onChange={(e) => change(e.target.checked)}
              data-tour="profile-nudges"
            />
          )}
          {failed && <p className="notice notice--error" role="alert">Your learning settings could not be {state ? 'saved' : 'loaded'}. Try again.</p>}
        </>
      )}
    </section>
  )
}
