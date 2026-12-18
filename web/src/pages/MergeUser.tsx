import { useEffect, useId, useState } from 'react'
import { ApiError, getJSON, sendJSON, type AdminUser } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, TextField } from '../components'
import { StepUp } from './StepUp'
import { about, mergedNotice, usersPath } from './userView'

type MergeResult = components['schemas']['MergeResult']

/**
 * Merging moves everything of one person to another and cannot be undone
 * (spec §4), so the dialog names the person kept and says what moves before
 * the button does it.
 */
export function MergeUser({ user, onClose, onDone }: { user: AdminUser; onClose: () => void; onDone: (notice: string) => void }) {
  const [q, setQ] = useState('')
  const [people, setPeople] = useState<AdminUser[]>()
  const [into, setInto] = useState<AdminUser>()
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const name = useId()

  useEffect(() => {
    let current = true
    const timer = setTimeout(() => {
      getJSON<{ users: AdminUser[] }>(usersPath(q, 'active')).then(
        (found) => current && setPeople(found.users.filter((u) => u.id !== user.id)),
        () => current && setFailed('Unable to load people. Check your connection and try again.'),
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [q, user.id])

  const merge = () => {
    if (!into) return
    setBusy(true)
    setFailed(undefined)
    sendJSON<MergeResult>('POST', `/api/admin/users/${user.id}/merge`, { into: into.id }).then(
      (result) => onDone(mergedNotice(user.name, into.name, result.renamed_igloos)),
      (error: unknown) => {
        setBusy(false)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') setAskSignIn(true)
        else setFailed(detail || 'Unable to merge them. Check your connection and try again.')
      },
    )
  }

  if (askSignIn) return <StepUp open onClose={onClose} />
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Merge ${user.name} into someone else`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" loading={busy} disabled={!into} onClick={merge} data-tour="merge-user-submit">
            {into ? `Merge into ${into.name}` : 'Merge'}
          </Button>
        </>
      }
    >
      <p>
        Their sign-in accounts, igloos, presets, roles, groups, override, requests and notifications move to the person you choose, and {user.name} is
        signed out and stays suspended as merged. This cannot be undone. The audit log keeps their name.
      </p>
      <TextField
        label="Find the person to keep"
        type="search"
        placeholder="Name or sign-in name"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        autoComplete="off"
        spellCheck={false}
        maxLength={100}
        data-tour="merge-user-search"
      />
      <fieldset className="merge__people" data-tour="merge-user-people">
        <legend className="visually-hidden">The person to keep</legend>
        {people === undefined ? (
          <p className="page__hint">Loading people…</p>
        ) : people.length === 0 ? (
          <p className="page__hint">{q.trim() ? `No active people match “${q.trim()}”.` : 'There is nobody else to merge into.'}</p>
        ) : (
          people.map((p) => (
            <div className="check" key={p.id}>
              <input id={`${name}-${p.id}`} type="radio" className="check__box" name={name} checked={into?.id === p.id} onChange={() => setInto(p)} />
              <label className="check__label" htmlFor={`${name}-${p.id}`}>
                {p.name}
              </label>
              <p className="check__note">{[p.accounts.map((a) => a.login).join(', '), about(p)].filter(Boolean).join(' · ') || 'No other details'}</p>
            </div>
          ))
        )}
      </fieldset>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}
