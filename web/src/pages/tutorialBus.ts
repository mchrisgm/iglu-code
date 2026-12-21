import type { TutorialEvent } from './tutorialView'

/**
 * The app's tutorial events (spec §29.3): UI events the pages emit, and the
 * person's own server actions that arrive over the live connection. The
 * tutorial player listens; nothing else does.
 */
const bus = new EventTarget()

export function emitTutorialEvent(e: TutorialEvent) {
  bus.dispatchEvent(new CustomEvent<TutorialEvent>('tutorial', { detail: e }))
}

export function onTutorialEvent(listen: (e: TutorialEvent) => void): () => void {
  const handler = (e: Event) => listen((e as CustomEvent<TutorialEvent>).detail)
  bus.addEventListener('tutorial', handler)
  return () => bus.removeEventListener('tutorial', handler)
}
