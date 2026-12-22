import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../api/client'

type State<T> = { status: 'loading' } | { status: 'ready'; data: T } | { status: 'error'; error: ApiError }

/** Loads once on mount. `retry` starts over; `refresh` loads again with what is shown left in place, so forms and results on it survive. */
export function useLoad<T>(load: () => Promise<T>): State<T> & { retry: () => void; refresh: () => void } {
  const [state, setState] = useState<State<T>>({ status: 'loading' })
  const [attempt, setAttempt] = useState({ keep: false })
  useEffect(() => {
    let current = true
    if (!attempt.keep) setState({ status: 'loading' })
    load().then(
      (data) => current && setState({ status: 'ready', data }),
      (error) => current && setState({ status: 'error', error: error instanceof ApiError ? error : new ApiError(0) }),
    )
    return () => {
      current = false
    }
    // `load` is a fresh closure every render; each attempt is a new object and the trigger.
  }, [attempt])
  return { ...state, retry: useCallback(() => setAttempt({ keep: false }), []), refresh: useCallback(() => setAttempt({ keep: true }), []) }
}
