import { useCallback, useEffect, useState } from 'react'
import { ApiError, getJSON } from '../api/client'

export type Watched<T> = { data?: T; error?: ApiError; reload: () => void }

/** Loads path, if there is one, then asks again after every(data) milliseconds. What is shown stays while it asks, and when an ask fails. */
export function useWatched<T>(path: string | undefined, every: (data: T) => number): Watched<T> {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<ApiError>()
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    if (!path) return
    let live = true
    let timer: ReturnType<typeof setTimeout> | undefined
    const ask = () =>
      getJSON<T>(path).then(
        (got) => {
          if (!live) return
          setData(got)
          setError(undefined)
          timer = setTimeout(ask, every(got))
        },
        (e: unknown) => {
          if (!live) return
          setError(e instanceof ApiError ? e : new ApiError(0))
          if (!(e instanceof ApiError && e.status === 404)) timer = setTimeout(ask, 30_000)
        },
      )
    void ask()
    return () => {
      live = false
      clearTimeout(timer)
    }
    // `every` is a fresh closure every render.
  }, [path, attempt])
  return { data, error, reload: useCallback(() => setAttempt((n) => n + 1), []) }
}
