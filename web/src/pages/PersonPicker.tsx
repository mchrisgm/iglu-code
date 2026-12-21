import { useEffect, useState } from 'react'
import { getJSON, type AdminUser } from '../api/client'
import { Select, TextField } from '../components'
import { usersPath } from './userView'

type Props = {
  value: string
  error?: string
  onChange: (id: string, name: string) => void
  label?: string
  /** Offers "nobody" when set, as the empty choice's text. */
  none?: string
  /** The chosen person's name, shown even when the search does not find them. */
  currentName?: string
  /** Where people are found; the admin user list (users.read) when left out. */
  find?: (q: string) => Promise<Found[]>
}

type Found = { id: string; name: string }

const fromUsers = (q: string) => getJSON<{ users: AdminUser[] }>(usersPath(q, 'active')).then(({ users }): Found[] => users)

/** Find a person among the active people who have signed in. */
export function PersonPicker({ value, error, onChange, label = 'Person', none, currentName, find = fromUsers }: Props) {
  const [q, setQ] = useState('')
  const [people, setPeople] = useState<Found[]>([])
  const [failed, setFailed] = useState(false)
  // The list stays while the next one loads, so typing does not make it flicker.
  useEffect(() => {
    let current = true
    const timer = setTimeout(() => {
      find(q).then(
        (users) => {
          if (!current) return
          setPeople(users)
          setFailed(false)
        },
        () => current && setFailed(true),
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [q])
  return (
    <>
      <TextField label="Find a person" type="search" placeholder="Name or sign-in name" value={q} onChange={(e) => setQ(e.target.value)} autoComplete="off" spellCheck={false} maxLength={100} />
      <Select label={label} value={value} onChange={(e) => onChange(e.target.value, e.target.selectedOptions[0]?.dataset.name ?? '')} error={error} help={failed ? (find === fromUsers ? 'Unable to list people. Reading them needs the users.read permission.' : 'Unable to list people. Check your connection and try again.') : undefined}>
        <option value="">{none ?? (people.length === 0 ? 'Nobody matches' : 'Choose a person')}</option>
        {value && currentName && !people.some((u) => u.id === value) && (
          <option value={value} data-name={currentName}>
            {currentName}
          </option>
        )}
        {people.map((u) => (
          <option key={u.id} value={u.id} data-name={u.name}>
            {u.name}
          </option>
        ))}
      </Select>
    </>
  )
}
