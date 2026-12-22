import { useState } from 'react'
import { ApiError } from '../api/client'

/**
 * Sends a change and keeps how it stands: `busy` while it goes, `error` when
 * it was refused, `askSignIn` when it needs a sign-in from the last few
 * minutes. `done` hears of one that applied; one sent for approval, which the
 * frame announces, or given up at the reason ends with `ended`.
 */
export function useChange(done: () => void, ended: () => void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const run = (send: () => Promise<unknown>) => {
    setBusy(true)
    setError(undefined)
    send().then(
      () => (setBusy(false), done()),
      (e: unknown) => {
        setBusy(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') setAskSignIn(true)
        else if (failure.code === 'change_proposed') ended()
        else if (failure.code !== 'reason_required') setError(failure)
      },
    )
  }
  return { busy, error, run, askSignIn, closeSignIn: () => setAskSignIn(false) }
}

/** What a refused change says: the server's words, or what to do when it could not be reached. */
export const refusal = (e: ApiError) => e.detail || 'That was not saved. Check your connection and try again.'
