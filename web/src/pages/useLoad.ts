import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../api/client'

type State<T> = { status: 'loading' } | { status: 'ready'; data: T } | { status: 'error'; error: ApiError }

/** Loads once on mount; `retry` loads again. */
export function useLoad<T>(load: () => Promise<T>): State<T> & { retry: () => void } {
  const [state, setState] = useState<State<T>>({ status: 'loading' })
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    let current = true
    setState({ status: 'loading' })
    load().then(
      (data) => current && setState({ status: 'ready', data }),
      (error) => current && setState({ status: 'error', error: error instanceof ApiError ? error : new ApiError(0) }),
    )
    return () => {
      current = false
    }
    // `load` is a fresh closure every render; the attempt count is the trigger.
  }, [attempt])
  return { ...state, retry: useCallback(() => setAttempt((n) => n + 1), []) }
}
