import { useEffect, useRef } from 'react'
import { useBlocker } from 'react-router'
import { Button, Dialog } from '../components'

// Set on the way to a fresh sign-in, which keeps the work (D-053, D-069).
let signingIn = false
/** Call just before leaving for a sign-in that brings the person back. */
export const leavingToSignIn = () => {
  signingIn = true
}
if (typeof window !== 'undefined') window.addEventListener('pageshow', () => (signingIn = false))

/**
 * Asks before unsaved changes are lost: on in-app links and Back with the
 * app's own dialog, on closing or reloading the tab with the browser's.
 * `stays` names paths that keep the changes. Call `release` once they are
 * saved, before moving on. Navigating with the state `unguarded` asks
 * nothing: to a change just sent for approval, or once signed out.
 */
export function useLeaveGuard(dirty: boolean, stays: (path: string) => boolean = () => false) {
  const released = useRef(false)
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      dirty &&
      !released.current &&
      !(nextLocation.state as { unguarded?: boolean } | null)?.unguarded &&
      currentLocation.pathname !== nextLocation.pathname &&
      !stays(nextLocation.pathname),
  )
  useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => {
      if (!signingIn && !released.current) e.preventDefault()
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])
  const stay = () => blocker.reset?.()
  return {
    release: () => {
      released.current = true
    },
    dialog: (
      <Dialog
        open={blocker.state === 'blocked'}
        onClose={stay}
        title="Leave without saving?"
        footer={
          <>
            <Button onClick={stay}>Stay here</Button>
            <Button variant="danger" onClick={() => blocker.proceed?.()} data-tour="leave-unsaved">
              Leave
            </Button>
          </>
        }
      >
        <p>Your unsaved changes will be lost.</p>
      </Dialog>
    ),
  }
}
