import { useState, type FormEvent } from 'react'
import type { ApiError, SettingDefinition, SettingValue } from '../api/client'
import { Button, Checkbox, Dialog, Select, StatusBadge, TextField } from '../components'
import { hint, parse, toInput, type Change, type Draft, type Input } from './settingsEdit'
import { showValue } from './settingsView'

const plural = new Intl.PluralRules('en')
/** "1 change", "3 changes". */
export const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`

/** The value a change leads to, in words. */
export const newValue = (def: SettingDefinition, change: Change) => ('reset' in change ? `${showValue(def, def.default)} (the default)` : showValue({ ...def, sensitive: false }, change.value))

type EditProps = {
  def: SettingDefinition
  current?: SettingValue
  pending?: Change
  onClose: () => void
  onChange: (change: Change) => void
}

/** One setting's control. Its change joins the others until they are reviewed and saved together. */
export function EditSetting({ def, current, pending, onClose, onChange }: EditProps) {
  const [input, setInput] = useState<Input>(() => toInput(def, pending && 'value' in pending ? pending.value : pending ? def.default : current?.value))
  const [problem, setProblem] = useState('')
  const formId = `edit-${def.key}`
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const parsed = parse(def, input)
    if ('problem' in parsed) return setProblem(parsed.problem)
    onChange({ key: def.key, value: parsed.value })
  }
  const allowed = def.allowed ?? []
  return (
    <Dialog
      open
      onClose={onClose}
      title={def.label}
      footer={
        <>
          {current?.changed && !(pending && 'reset' in pending) && <Button onClick={() => onChange({ key: def.key, reset: true })}>Reset to default</Button>}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form={formId}>
            Add to changes
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={submit} noValidate>
        <p className="settings__help">{def.help}</p>
        {typeof input === 'boolean' ? (
          <Checkbox label={def.label} checked={input} onChange={(e) => setInput(e.target.checked)} />
        ) : Array.isArray(input) ? (
          <fieldset className="settings__choices">
            <legend>{def.label}</legend>
            {allowed.map((option) => (
              <Checkbox
                key={option}
                label={option}
                checked={input.includes(option)}
                onChange={(e) => setInput(allowed.filter((o) => (o === option ? e.target.checked : input.includes(o))))}
              />
            ))}
          </fieldset>
        ) : def.type === 'enum' ? (
          <Select label={def.label} value={input} onChange={(e) => setInput(e.target.value)}>
            {allowed.map((option) => (
              <option key={option}>{option}</option>
            ))}
          </Select>
        ) : (
          <TextField
            label={def.label}
            value={input}
            onChange={(e) => {
              setInput(e.target.value)
              setProblem('')
            }}
            help={[hint(def), def.unit && `In ${def.unit}.`, def.sensitive && 'The value in force is not shown. Enter a new one to replace it.'].filter(Boolean).join(' ') || undefined}
            error={problem || undefined}
            inputMode={def.type === 'int' ? 'numeric' : def.type === 'number' ? 'decimal' : undefined}
            type={def.sensitive ? 'password' : 'text'}
            autoComplete="off"
            spellCheck={false}
            maxLength={2000}
          />
        )}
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
  onClose: () => void
  onSave: () => void
}

/** Every unsaved change as one list, before it is sent as one request (spec §5.7). */
export function ReviewChanges({ registry, values, draft, saving, error, onClose, onSave }: ReviewProps) {
  const changes = Object.values(draft)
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
        {changes.map((change) => {
          const def = registry.find((d) => d.key === change.key)!
          return (
            <li key={change.key}>
              <div className="rows__title">
                <span>{def.label}</span>
                {def.restart !== 'none' && <StatusBadge tone="neutral">{def.restart === 'server' ? 'Applies when the server restarts' : 'Applies when an igloo restarts'}</StatusBadge>}
              </div>
              <dl className="settings__values">
                <div>
                  <dt>From</dt>
                  <dd>{showValue(def, values.find((v) => v.key === change.key)?.value)}</dd>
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
