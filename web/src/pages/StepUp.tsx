import { useState } from 'react'
import { useLocation } from 'react-router'
import { Button, ButtonLink, Dialog } from '../components'
import { savedAgainst, stepUp } from './roleDraft'
import { leavingToSignIn } from './useLeaveGuard'

/**
 * The work this page kept across a sign-in, once, and the version to save it
 * against: the one it was made from, so that the server refuses it when
 * somebody else saved meanwhile. `version` is of what the page shows now.
 */
export function useKept<T>(read: (draft: unknown) => T | undefined, version?: number): [T | undefined, number | undefined] {
  const { pathname } = useLocation()
  const [work] = useState(() => {
    const { draft, version: from } = stepUp.takeWork(sessionStorage, pathname)
    return { kept: read(draft), from, shown: version }
  })
  return [work.kept, savedAgainst(work, version)]
}

/**
 * Shown when the server wants a sign-in from the last few minutes before a
 * change (spec §4.1). Signing in again leaves the page, so the work in hand
 * is kept and the Shell brings the person back here.
 */
export function StepUp({ open, onClose, draft, version }: { open: boolean; onClose: () => void; draft?: unknown; version?: number }) {
  const { pathname } = useLocation()
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Sign in again to continue"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <ButtonLink
            variant="primary"
            href="/auth/login/company?fresh=true"
            data-tour="step-up-sign-in"
            onClick={() => {
              stepUp.remember(sessionStorage, pathname, draft, undefined, version)
              leavingToSignIn()
            }}
          >
            Sign in again
          </ButtonLink>
        </>
      }
    >
      <p>Changes like this need a sign-in from the last few minutes. {draft === undefined ? 'You’ll come back to this page.' : 'Your changes are kept, and you’ll come back to this page.'}</p>
    </Dialog>
  )
}
