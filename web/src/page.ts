import { lazy, type ComponentType, type LazyExoticComponent } from 'react'

// page loads a named page export when it is first shown; Shell's Suspense
// shows a skeleton meanwhile. The module's type is taken whole and the page
// looked up in it, so the page keeps its own props: inferring the component
// from the module would widen it to every export at once. `any` is React's
// own bound for lazy().
export function page<K extends string, M extends Record<K, ComponentType<any>>>(load: () => Promise<M>, name: K): LazyExoticComponent<M[K]> {
  return lazy(async () => ({ default: (await load())[name] }))
}
