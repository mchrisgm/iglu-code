import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, sendJSON } from '../api/client'
import { Button, Icon, TextField } from '../components'
import { SignInFrame } from './SignIn'

/**
 * The break-glass sign-in (spec §4): the one-time password that
 * `iglu-admin breakglass enable` printed, and a code from the account's
 * authenticator app. Linked from nowhere: whoever needs it is told the address.
 */
export function BreakGlass() {
  const navigate = useNavigate()
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await sendJSON('POST', '/auth/break-glass', { password: password.trim().toUpperCase(), code: code.trim() })
      navigate('/')
    } catch (err) {
      setError(
        err instanceof ApiError && err.status === 401
          ? 'That password or code didn’t work, or the account isn’t switched on. Check both and try again; the password works once.'
          : err instanceof ApiError && err.status === 429
            ? 'Too many attempts. Wait a minute and try again.'
            : 'Unable to reach Iglu. Check your connection and try again.',
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <SignInFrame>
      <h1>Break-glass sign-in</h1>
      <p className="text-secondary">For emergencies only. Every admin is told when this account signs in, and everything it does is audited.</p>
      {error && (
        <p className="signin__error" role="alert">
          <Icon name="alert" />
          <span>{error}</span>
        </p>
      )}
      <form className="signin__form" onSubmit={submit} data-tour="break-glass-form">
        <TextField
          label="One-time password"
          help="Printed by iglu-admin breakglass enable on the Iglu host."
          autoComplete="off"
          spellCheck={false}
          required
          maxLength={64}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          data-tour="break-glass-password"
        />
        <TextField
          label="Authenticator code"
          help="The 6 digits the authenticator app shows for Iglu break-glass."
          inputMode="numeric"
          autoComplete="one-time-code"
          pattern="[0-9]{6}"
          required
          maxLength={6}
          value={code}
          onChange={(e) => setCode(e.target.value)}
          data-tour="break-glass-code"
        />
        <Button type="submit" disabled={busy} data-tour="break-glass-submit">
          {busy ? 'Signing in…' : 'Sign in'}
        </Button>
      </form>
    </SignInFrame>
  )
}
