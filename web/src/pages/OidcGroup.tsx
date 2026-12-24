import { useEffect, useState } from 'react'
import { getJSON, type DirectoryGroup } from '../api/client'
import { Button, TextField } from '../components'
import { counted } from './SettingsEdit'

/** A group of the OpenID Connect provider: what it is stored by, and its name if it was chosen from the directory. */
export type OidcGroup = { ref: string; name?: string }

/**
 * Names a group of the OpenID Connect provider: chosen from the SCIM directory,
 * where a rename changes nothing, or typed as tokens carry it (extension spec
 * §35.3).
 */
export function OidcGroupField({ value, missing, help, onChange }: { value: OidcGroup; missing?: string; help: string; onChange: (group: OidcGroup) => void }) {
  const [text, setText] = useState(value.name ? '' : value.ref)
  const [found, setFound] = useState<{ q: string; groups: DirectoryGroup[]; used: boolean }>()
  const typed = text.trim()
  useEffect(() => {
    let current = true
    const timer = setTimeout(() => {
      getJSON<{ groups: DirectoryGroup[]; used: boolean }>(`/api/admin/scim/groups?q=${encodeURIComponent(typed)}`).then(
        (r) => current && setFound({ q: typed, ...r }),
        () => {}, // the field still takes what is typed, and the server decides
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [typed])

  if (value.name)
    return (
      <ul className="rows" aria-label="Group chosen">
        <li className="rows__split" data-tour="oidc-group-chosen">
          <div>
            <span>{value.name}</span>
            <span className="rows__source">From the SCIM directory</span>
          </div>
          <Button
            onClick={() => {
              setText('')
              onChange({ ref: '' })
            }}
          >
            Change group
          </Button>
        </li>
      </ul>
    )
  const used = !!found?.used
  return (
    <>
      <TextField
        label="Group"
        type={used ? 'search' : 'text'}
        help={used ? 'Type part of its name, then choose it below.' : help}
        error={missing}
        value={text}
        onChange={(e) => {
          setText(e.target.value)
          onChange({ ref: used ? '' : e.target.value }) // while groups come from the directory, only a choice names one
        }}
        autoComplete="off"
        spellCheck={false}
        maxLength={256}
        data-tour="oidc-group"
      />
      <div aria-live="polite">
        {used && found.q === typed && found.groups.length === 0 && <p className="notice">{typed ? `The directory has no group with “${typed}” in its name.` : 'The directory has no groups yet.'}</p>}
        {found && found.groups.length > 0 && (
          <>
            {!used && <p className="settings__help">These groups are in the SCIM directory. One of them counts once Iglu takes groups from there.</p>}
            <ul className="rows" aria-label="Groups in the directory">
              {found.groups.map((g) => (
                <li key={g.id} className="rows__split">
                  <div>
                    <span>{g.name}</span>
                    <span className="rows__source">{counted(g.members, 'person', 'people')}</span>
                  </div>
                  <Button aria-label={`Choose ${g.name}`} onClick={() => onChange({ ref: g.id, name: g.name })}>
                    Choose
                  </Button>
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
    </>
  )
}
