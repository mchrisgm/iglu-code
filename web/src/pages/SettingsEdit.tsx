import { useState, type FormEvent } from 'react'
import type { ApiError, SettingDefinition, SettingValue } from '../api/client'
import { Button, Checkbox, Dialog, Select, StatusBadge, TextField } from '../components'
import { hint, parse, toInput, type Change, type Draft, type Input } from './settingsEdit'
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

/** The control for one setting's value: a checkbox, choices, a list or a text field, by its type. */
export function SettingControl({ def, input, problem, onInput }: { def: SettingDefinition; input: Input; problem?: string; onInput: (input: Input) => void }) {
  const allowed = def.allowed ?? []
  return typeof input === 'boolean' ? (
    <Checkbox label={def.label} checked={input} onChange={(e) => onInput(e.target.checked)} />
  ) : Array.isArray(input) ? (
    <fieldset className="settings__choices">
      <legend>{def.label}</legend>
      {allowed.map((option) => (
        <Checkbox
          key={option}
          label={option}
          checked={input.includes(option)}
          onChange={(e) => onInput(allowed.filter((o) => (o === option ? e.target.checked : input.includes(o))))}
        />
      ))}
    </fieldset>
  ) : def.type === 'enum' ? (
    <Select label={def.label} value={input} onChange={(e) => onInput(e.target.value)}>
      {allowed.map((option) => (
        <option key={option}>{option}</option>
      ))}
    </Select>
  ) : (
    <TextField
      label={def.label}
      value={input}
      onChange={(e) => onInput(e.target.value)}
      help={[hint(def), def.unit && `In ${def.unit}.`, def.sensitive && 'The value in force is not shown. Enter a new one to replace it.'].filter(Boolean).join(' ') || undefined}
      error={problem || undefined}
      inputMode={def.type === 'int' ? 'numeric' : def.type === 'number' ? 'decimal' : undefined}
      type={def.sensitive ? 'password' : 'text'}
      autoComplete="off"
      spellCheck={false}
      maxLength={2000}
    />
  )
}

type ReviewProps = {
  registry: SettingDefinition[]
  values: SettingValue[]
  draft: Draft
  saving: boolean
  error?: ApiError
  onClose: () => void
  onSave: () => void
}

/** Every unsaved change as one list, before it is sent as one request (spec §5.7). */
export function ReviewChanges({ registry, values, draft, saving, error, onClose, onSave }: ReviewProps) {
  const changes = Object.entries(draft)
  const n = counted(changes.length, 'change', 'changes')
  const refused = (key: string) => (typeof error?.details[key] === 'string' ? (error.details[key] as string) : '')
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Review ${n}`}
      footer={
        <>
          <Button onClick={onClose}>Keep editing</Button>
          <Button variant="primary" loading={saving} onClick={onSave} data-tour="settings-save">
            Save {n}
          </Button>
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
    </Dialog>
  )
}
