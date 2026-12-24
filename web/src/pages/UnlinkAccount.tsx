import { useId, useState } from 'react'
import { ApiError, sendJSON, type AdminUser, type Identity } from '../api/client'
import { Button, Dialog } from '../components'
import { providerName } from './profileCopy'
import { StepUp } from './StepUp'

/**
 * Takes one sign-in account off a person: the one way to remove a Microsoft
 * account, and what a merge of two people who both have one needs first.
 */
export function UnlinkAccount({ user, onClose, onDone }: { user: AdminUser; onClose: () => void; onDone: (notice: string) => void }) {
  const [chosen, setChosen] = useState<Identity>()
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const name = useId()

  const unlink = () => {
    if (!chosen) return
    setBusy(true)
    setFailed(undefined)
    sendJSON<void>('DELETE', `/api/admin/users/${user.id}/identities/${chosen.provider}`).then(
      () => onDone(`${user.name} can no longer sign in with ${providerName[chosen.provider]}.`),
      (error: unknown) => {
        setBusy(false)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') setAskSignIn(true)
        else setFailed(detail || 'Unable to unlink the account. Check your connection and try again.')
      },
    )
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Unlink an account of ${user.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" loading={busy} disabled={!chosen} onClick={unlink} data-tour="unlink-account-submit">
            {chosen ? `Unlink ${providerName[chosen.provider]}` : 'Unlink'}
          </Button>
        </>
      }
    >
      <p>
        They can’t sign in with it any more, and sessions signed in with it end. Groups and roles that come from the account go with it, and so does their side
        of an information barrier.
      </p>
      <fieldset className="merge__people" data-tour="unlink-account-choice">
        <legend className="visually-hidden">The account to unlink</legend>
        {user.accounts.map((a) => (
          <div className="check" key={a.provider}>
            <input
              id={`${name}-${a.provider}`}
              type="radio"
              className="check__box"
              name={name}
              checked={chosen?.provider === a.provider}
              onChange={() => setChosen(a)}
            />
            <label className="check__label" htmlFor={`${name}-${a.provider}`}>
              {providerName[a.provider]}
            </label>
            <p className="check__note">{a.login}</p>
          </div>
        ))}
      </fieldset>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}
