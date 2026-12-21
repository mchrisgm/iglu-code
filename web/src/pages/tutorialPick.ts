import type { TutorialDocument } from './tutorialEditView'

/**
 * Picking a step's element on the real page (spec §29.3 authoring): the
 * editor keeps its draft here and opens the page; a click there records the
 * element's data-tour id and returns. Kept in this tab's session only.
 */
export type Pick = { returnTo: string; step: number; draft: TutorialDocument; picked?: { target: string; route: string } }

const key = 'iglu.tutorial-pick'

type Store = globalThis.Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

export const pending = (s: Store): Pick | undefined => {
  try {
    const p = JSON.parse(s.getItem(key) ?? 'null') as Pick | null
    return p && typeof p.returnTo === 'string' && typeof p.step === 'number' && Array.isArray(p.draft?.steps) ? p : undefined
  } catch {
    return undefined
  }
}

export const startPick = (s: Store, p: Pick) => s.setItem(key, JSON.stringify(p))

export const cancelPick = (s: Store) => s.removeItem(key)

export function finishPick(s: Store, target: string, route: string) {
  const p = pending(s)
  if (p) s.setItem(key, JSON.stringify({ ...p, picked: { target, route } }))
  return p
}

/** The draft with the pick applied, once, for the page the pick started from; the step keeps a page it already had. */
export function takePick(s: Store, path: string): TutorialDocument | undefined {
  const p = pending(s)
  if (!p || p.returnTo !== path || !p.picked) return undefined
  s.removeItem(key)
  const steps = p.draft.steps.map((st, i) => (i === p.step ? { ...st, target: p.picked!.target, route: st.route || p.picked!.route } : st))
  return { ...p.draft, steps }
}
