import { useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { Button, Select } from '../components'
import { cancelPick, finishPick, pending } from './tutorialPick'
import './tutorialEditor.css'

/**
 * While an author picks a step's element (spec §29.3 authoring): a bar
 * saying so, a click on any element with a data-tour id records it, and the
 * same elements listed for keyboard and screen readers. Esc cancels.
 */
export function PickBanner() {
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const [pick, setPick] = useState(() => pending(sessionStorage))
  const [ids, setIds] = useState<string[]>([])
  const [choice, setChoice] = useState('')
  useEffect(() => setPick(pending(sessionStorage)), [pathname])
  const active = !!pick && !pick.picked
  useEffect(() => {
    if (!active || !pick) return
    const done = (target: string) => {
      finishPick(sessionStorage, target, location.pathname)
      navigate(pick.returnTo)
    }
    const click = (e: MouseEvent) => {
      const el = (e.target as Element).closest('[data-tour]')
      if (!el || el.closest('.pick-bar')) return
      e.preventDefault()
      e.stopPropagation()
      done(el.getAttribute('data-tour')!)
    }
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        cancelPick(sessionStorage)
        navigate(pick.returnTo)
      }
    }
    const list = () => setIds([...new Set([...document.querySelectorAll('main [data-tour], header [data-tour]')].map((el) => el.getAttribute('data-tour')!))].sort())
    list()
    const watch = new MutationObserver(list)
    watch.observe(document.body, { childList: true, subtree: true })
    document.addEventListener('click', click, true)
    document.addEventListener('keydown', key)
    document.documentElement.classList.add('picking')
    return () => {
      watch.disconnect()
      document.removeEventListener('click', click, true)
      document.removeEventListener('keydown', key)
      document.documentElement.classList.remove('picking')
    }
  }, [active, pick, navigate])
  if (!active || !pick) return null
  return (
    <div className="pick-bar" role="region" aria-label="Picking an element" data-tour="pick-bar">
      <p role="status">Click the element step {pick.step + 1} points at. Clicks only pick: nothing on the page changes.</p>
      <Select label="Or choose it" value={choice} onChange={(e) => setChoice(e.target.value)}>
        <option value="">Elements on this page…</option>
        {ids.map((id) => (
          <option key={id} value={id}>
            {id}
          </option>
        ))}
      </Select>
      <span className="page__actions">
        <Button
          variant="primary"
          disabled={!choice}
          onClick={() => {
            finishPick(sessionStorage, choice, pathname)
            navigate(pick.returnTo)
          }}
        >
          Use {choice || 'it'}
        </Button>
        <Button
          onClick={() => {
            cancelPick(sessionStorage)
            navigate(pick.returnTo)
          }}
        >
          Cancel
        </Button>
      </span>
    </div>
  )
}
