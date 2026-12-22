import { useLocation } from 'react-router'
import { Button, ButtonLink, Dialog } from '../components'
import { stepUp } from './roleDraft'
import { leavingToSignIn } from './useLeaveGuard'

/**
 * Shown when the server wants a sign-in from the last few minutes before a
 * change (spec §4.1). Signing in again leaves the page, so the work in hand
 * is kept and the Shell brings the person back here.
 */
export function StepUp({ open, onClose, draft }: { open: boolean; onClose: () => void; draft?: unknown }) {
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
            href="/auth/login/microsoft?fresh=true"
            data-tour="step-up-sign-in"
            onClick={() => {
              stepUp.remember(sessionStorage, pathname, draft)
              leavingToSignIn()
            }}
          >
            Sign in again
          </ButtonLink>
        </>
      }
    >
      <p>Changes like this need a sign-in from the last few minutes. Your changes are kept, and you’ll come back to this page.</p>
    </Dialog>
  )
}
