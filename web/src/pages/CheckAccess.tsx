import { useId, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON, type AccessDecision, type PermissionCategory, type Person } from '../api/client'
import { Button, ErrorState, Icon, Select, Skeleton } from '../components'
import { FindPerson } from './GiveRole'
import { RolesTabs } from './Roles'
import './shell.css'
import { useLoad } from './useLoad'

type Question = { person?: Person; permission: string; target?: Person }

/** Admin → Roles & admins → Check access: "Can this person do this, and why?" (spec §4.1). */
export function CheckAccess() {
  const catalogue = useLoad(() => getJSON<{ categories: PermissionCategory[] }>('/api/admin/permissions'))
  const [question, setQuestion] = useState<Question>({ permission: '' })
  const [asked, setAsked] = useState(false)
  const [checking, setChecking] = useState(false)
  const [answer, setAnswer] = useState<AccessDecision>()
  const [failed, setFailed] = useState<string>()
  // An answer belongs to the question it was asked for, so a change clears it.
  const set = (change: Partial<Question>) => {
    setQuestion({ ...question, ...change })
    setAnswer(undefined)
    setFailed(undefined)
  }

  const check = (event: FormEvent) => {
    event.preventDefault()
    setAsked(true)
    setFailed(undefined)
    if (!question.person || !question.permission) return
    setChecking(true)
    sendJSON<AccessDecision>('POST', '/api/admin/check-access', {
      user_id: question.person.id,
      permission: question.permission,
      target_user_id: question.target?.id,
    })
      .then(setAnswer, (error: unknown) => setFailed((error instanceof ApiError && error.detail) || 'Unable to check right now. Check your connection and try again.'))
      .finally(() => setChecking(false))
  }

  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Roles &amp; admins</h1>
      </div>
      <RolesTabs />
      <p className="page__hint">Ask whether someone can do something, and read why. The answer is for a session of theirs signed in with their company account right now.</p>
      {catalogue.status === 'loading' && <Skeleton label="Loading permissions" lines={4} />}
      {catalogue.status === 'error' &&
        (catalogue.error.status === 403 ? (
          <ErrorState title="You don’t have access to Check access">{catalogue.error.detail || 'It needs the roles.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load permissions" onRetry={catalogue.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {catalogue.status === 'ready' && (
        <form className="page__form" onSubmit={check} noValidate data-tour="check-access-form">
          <Chosen
            label="Person"
            tour="check-access-person"
            person={question.person}
            error={asked && !question.person ? 'Search for a person and choose them.' : undefined}
            onChange={(person) => set({ person })}
          />
          <Select
            label="Permission"
            error={asked && !question.permission ? 'Choose a permission.' : undefined}
            value={question.permission}
            onChange={(e) => set({ permission: e.target.value })}
          >
            <option value="">Choose a permission</option>
            {catalogue.data.categories.map((category) => (
              <optgroup key={category.name} label={category.name}>
                {category.permissions.map((p) => (
                  <option key={p.name} value={p.name}>
                    {p.name}: {p.description}
                  </option>
                ))}
              </optgroup>
            ))}
          </Select>
          <Chosen
            label="Done to"
            tour="check-access-target"
            help="Optional. The person the action would be done to. Leave it empty to ask about the whole organisation, which a role limited to some cost centres does not cover."
            person={question.target}
            onChange={(target) => set({ target })}
          />
          <div className="page__actions">
            <Button type="submit" variant="primary" loading={checking}>
              Check access
            </Button>
          </div>
          {failed && (
            <p className="notice notice--error" role="alert">
              {failed}
            </p>
          )}
          <div aria-live="polite">
            {answer && (
              <p className="callout" data-tour="check-access-answer">
                <Icon name={answer.allowed ? 'info' : 'stop'} />
                <span>{answer.why}</span>
              </p>
            )}
          </div>
        </form>
      )}
    </main>
  )
}

/** A person field: the search until someone is chosen, then who it is with a way to change it. */
function Chosen({
  label,
  help,
  tour,
  person,
  error,
  onChange,
}: {
  label: string
  help?: string
  tour: string
  person?: Person
  error?: string
  onChange: (person?: Person) => void
}) {
  const id = useId()
  if (!person) return <FindPerson label={label} help={help} tour={tour} error={error} onChoose={onChange} />
  return (
    <div className="field">
      <span className="field__label" id={id}>
        {label}
      </span>
      <ul className="rows" aria-labelledby={id}>
        <li className="rows__split">
          <div>
            <span>{person.name}</span>
            <span className="rows__source">{person.login}</span>
          </div>
          <Button aria-label={`Change ${label.toLowerCase()}`} onClick={() => onChange(undefined)}>
            Change
          </Button>
        </li>
      </ul>
    </div>
  )
}
