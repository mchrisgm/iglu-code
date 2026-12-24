import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../api/client'

type State<T> = { status: 'loading' } | { status: 'ready'; data: T } | { status: 'error'; error: ApiError }

/** How long a refresh that failed waits before it is tried again. */
const againAfter = 5000

/**
 * Loads once on mount. `retry` starts over; `refresh` loads again with what is shown left in place, so forms and
 * results on it survive. A refresh that gets no answer, or a server's fault, leaves it too and is tried again.
 */
export function useLoad<T>(load: () => Promise<T>): State<T> & { retry: () => void; refresh: () => void } {
  const [state, setState] = useState<State<T>>({ status: 'loading' })
  const [attempt, setAttempt] = useState({ keep: false })
  useEffect(() => {
    let current = true
    let timer: ReturnType<typeof setTimeout> | undefined
    if (!attempt.keep) setState({ status: 'loading' })
    load().then(
      (data) => current && setState({ status: 'ready', data }),
      (e: unknown) => {
        if (!current) return
        const error = e instanceof ApiError ? e : new ApiError(0)
        const passing = attempt.keep && (error.status === 0 || error.status >= 500)
        if (passing) timer = setTimeout(() => setAttempt({ keep: true }), againAfter)
        setState((s) => (passing && s.status === 'ready' ? s : { status: 'error', error }))
      },
    )
    return () => {
      current = false
      clearTimeout(timer)
    }
    // `load` is a fresh closure every render; each attempt is a new object and the trigger.
  }, [attempt])
  return { ...state, retry: useCallback(() => setAttempt({ keep: false }), []), refresh: useCallback(() => setAttempt({ keep: true }), []) }
}
