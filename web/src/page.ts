import { lazy, type ComponentType } from 'react'

// page loads a named page export when it is first shown, keeping its props;
// Shell's Suspense shows a skeleton meanwhile.
// eslint-disable-next-line @typescript-eslint/no-explicit-any -- React's own bound for lazy()
export function page<T extends ComponentType<any>, K extends string>(load: () => Promise<Record<NoInfer<K>, T>>, name: K) {
  return lazy(async () => ({ default: (await load())[name] }))
}
