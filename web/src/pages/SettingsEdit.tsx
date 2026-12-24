import { useState, type FormEvent } from 'react'
import type { ApiError, SettingDefinition, SettingValue } from '../api/client'
import { Button, Dialog, StatusBadge } from '../components'
import { SettingControl } from './SettingControl'
import { parse, toInput, type Change, type Draft, type Input } from './settingsEdit'
import { showValue } from './settingsView'

const plural = new Intl.PluralRules('en')
/** "1 change", "3 changes". */
export const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`

/** The value a change leads to, in words. */
export const newValue = (def: SettingDefinition, change: Change) =>
  'reset' in change ? (change.ceiling ? 'No ceiling' : `${showValue(def, def.default)} (the default)`) : showValue({ ...def, sensitive: false }, change.value)

/** A setting's ceiling in force, in words. */
export const ceilingOf = (def: SettingDefinition, current?: SettingValue) => (current?.ceiling == null ? 'No ceiling' : showValue(def, current.ceiling))

type EditProps = {
  def: SettingDefinition
  current?: SettingValue
  pending?: Change
  /** Edit the setting's ceiling, the most any policy can give, not its value. */
  ceiling?: boolean
  onClose: () => void
  onChange: (change: Change) => void
}

/** One setting's control. Its change joins the others until they are reviewed and saved together. */
export function EditSetting({ def, current, pending, ceiling, onClose, onChange }: EditProps) {
  const start = ceiling ? (current?.ceiling ?? current?.value) : current?.value
  const [input, setInput] = useState<Input>(() => toInput(def, pending && 'value' in pending ? pending.value : pending && !ceiling ? def.default : start))
  const [problem, setProblem] = useState('')
  const formId = `edit-${def.key}${ceiling ? '-ceiling' : ''}`
  const mark = ceiling ? ({ ceiling: true } as const) : {}
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const parsed = parse(def, input)
    if ('problem' in parsed) return setProblem(parsed.problem)
    onChange({ key: def.key, value: parsed.value, ...mark })
  }
  const resettable = !(pending && 'reset' in pending) && (ceiling ? current?.ceiling != null : current?.changed)
  return (
    <Dialog
      open
      onClose={onClose}
      title={ceiling ? `${def.label}: ceiling` : def.label}
      footer={
        <>
          {resettable && <Button onClick={() => onChange({ key: def.key, reset: true, ...mark })}>{ceiling ? 'Remove ceiling' : 'Reset to default'}</Button>}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form={formId}>
            Add to changes
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={submit} noValidate>
        <p className="settings__help">
          {ceiling ? 'The most any policy can give for this setting. A policy that gives more is held to it; the value set here is not.' : def.help}
        </p>
        <SettingControl
          def={def}
          input={input}
          problem={problem}
          onInput={(next) => {
            setInput(next)
            setProblem('')
          }}
        />
      </form>
    </Dialog>
  )
}

type ReviewProps = {
  registry: SettingDefinition[]
  values: SettingValue[]
  draft: Draft
  saving: boolean
  error?: ApiError
  /** What was confirmed already: a save can ask for more than one thing. */
  sure?: Confirmed
  onClose: () => void
  onSave: (sure: Confirmed) => void
}

/** What a save does to people beyond the settings, once an admin has said so (extension spec §34.6, §35.4). */
export type Confirmed = { disable_oidc_accounts?: true; suspend_left_out?: true; sign_out_everyone?: true }

const confirmations: Record<string, { flag: Confirmed; button: string }> = {
  other_provider: { flag: { disable_oidc_accounts: true }, button: 'Confirm the new provider and save' },
  only_way_in: { flag: { suspend_left_out: true }, button: 'Suspend them and save' },
  signs_out: { flag: { sign_out_everyone: true }, button: 'Sign everybody out and save' },
}

/** Every unsaved change as one list, before it is sent as one request (spec §5.7). */
export function ReviewChanges({ registry, values, draft, saving, error, sure, onClose, onSave }: ReviewProps) {
  const changes = Object.entries(draft)
  const n = counted(changes.length, 'change', 'changes')
  const confirm = error && confirmations[error.code]
  const names = Array.isArray(error?.details.names) ? (error.details.names as string[]) : []
  const refused = (key: string) => (typeof error?.details[key] === 'string' ? (error.details[key] as string) : '')
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Review ${n}`}
      footer={
        <>
          <Button onClick={onClose}>Keep editing</Button>
          {confirm ? (
            <Button variant="danger" loading={saving} onClick={() => onSave({ ...sure, ...confirm.flag })} data-tour="settings-confirm">
              {confirm.button}
            </Button>
          ) : (
            <Button variant="primary" loading={saving} onClick={() => onSave({ ...sure })} data-tour="settings-save">
              Save {n}
            </Button>
          )}
        </>
      }
    >
      <p className="page__hint">These take effect for everyone as soon as you save.</p>
      <ul className="rows" aria-label="Changes">
        {changes.map(([at, change]) => {
          const def = registry.find((d) => d.key === change.key)!
          const current = values.find((v) => v.key === change.key)
          return (
            <li key={at}>
              <div className="rows__title">
                <span>{change.ceiling ? `${def.label}: ceiling` : def.label}</span>
                {def.restart !== 'none' && <StatusBadge tone="neutral">{def.restart === 'server' ? 'Applies when the server restarts' : 'Applies when an igloo restarts'}</StatusBadge>}
              </div>
              <dl className="settings__values">
                <div>
                  <dt>From</dt>
                  <dd>{change.ceiling ? ceilingOf(def, current) : showValue(def, current?.value)}</dd>
                </div>
                <div>
                  <dt>To</dt>
                  <dd>{newValue(def, change)}</dd>
                </div>
              </dl>
              {refused(change.key) && <p className="notice notice--error">This value was refused: {refused(change.key)}.</p>}
            </li>
          )
        })}
      </ul>
      {error && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {names.length > 0 && (
        <ul aria-label="People who lose their only way in" data-tour="settings-left-out">
          {names.map((name, i) => (
            <li key={i}>{name}</li>
          ))}
        </ul>
      )}
    </Dialog>
  )
}
