import { useEffect, useRef, useState } from 'react'
import { getJSON, type AdminUser, type Group, type Me, type Role } from '../api/client'
import { Button, Checkbox, Select, TextField } from '../components'
import type { DLPPattern } from './downloadsView'
import { PersonPicker } from './PersonPicker'
import { approverName, hint, nameProblem, parse, toInput, type Entries, type Input, type Items, type Part, type Parts } from './settingsEdit'
import { useLoad } from './useLoad'
import { usersPath } from './userView'

type Props<I extends Input = Input> = {
  def: Part
  input: I
  problem?: string
  onInput: (input: Input) => void
  /** Where the part sits, such as features.download_approval.approvers. */
  at?: string
}

/** The parts chosen from what Iglu knows rather than typed (spec §16.1). */
const pickers: Record<string, (props: Props<string>) => React.ReactNode> = {
  'features.download_approval.approvers': ApproverPicker,
  'features.download_approval.dlp_patterns': PatternPicker,
}

/** The control for one setting's value: a checkbox, choices, a list, a text field, or an object's own controls, by its type. */
export function SettingControl({ def, input, problem, onInput, at = def.key }: Props) {
  const allowed = def.allowed ?? []
  if (typeof input === 'boolean') return <Checkbox label={def.label} checked={input} onChange={(e) => onInput(e.target.checked)} />
  if (Array.isArray(input))
    return (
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
    )
  if (typeof input === 'object') {
    const Control = 'parts' in input ? ObjectParts : 'items' in input ? ObjectItems : ObjectEntries
    return <Control def={def} input={input as Parts & Items & Entries} problem={problem} onInput={onInput} at={at} />
  }
  const Picker = pickers[at]
  if (Picker) return <Picker def={def} input={input} problem={problem} onInput={onInput} />
  if (def.type === 'enum')
    return (
      <Select label={def.label} value={input} onChange={(e) => onInput(e.target.value)} error={problem || undefined}>
        {allowed.map((option) => (
          <option key={option}>{option}</option>
        ))}
      </Select>
    )
  return (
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

/** Moves focus after a button that adds or takes away a control is gone. */
function useFocusNext() {
  const root = useRef<HTMLFieldSetElement>(null)
  const next = useRef('')
  useEffect(() => {
    if (next.current) root.current?.querySelector<HTMLElement>(`:scope > ${next.current}`)?.focus()
    next.current = ''
  })
  return { root, focus: (selector: string) => (next.current = selector) }
}

const control = ':is(input, select, button)'
/** A part's own problem, shown once the whole has been refused. */
const problemOf = (asked: string | undefined, def: Part, input: Input) => {
  const parsed = parse(def, input)
  return asked && 'problem' in parsed ? parsed.problem : undefined
}

const Problem = ({ children }: { children?: string }) => (children ? <p className="field__error">{children}</p> : null)

// The dialog's title already shows the name of the setting itself.
/** An object with fixed parts. A part that is not set is left to the other policies and the default. */
function ObjectParts({ def, input, problem, onInput, at }: Props<Parts>) {
  const { root, focus } = useFocusNext()
  return (
    <fieldset ref={root} className="parts">
      <legend className={at === def.key ? 'visually-hidden' : undefined}>{def.label}</legend>
      <Problem>{problem}</Problem>
      {(def.fields ?? []).map((part) => {
        const held = input.parts[part.key]
        const here = `[data-part="${part.key}"]`
        return held === undefined ? (
          <div key={part.key} className="parts__unset" data-part={part.key}>
            <span>{part.label}</span>
            <span className="page__hint">Not set</span>
            <Button
              variant="ghost"
              aria-label={`Set ${part.label}`}
              onClick={() => {
                const preset = (def.default as Record<string, unknown> | undefined)?.[part.key]
                focus(`${here} ${control}`)
                onInput({ parts: { ...input.parts, [part.key]: toInput(part, preset) } })
              }}
            >
              Set
            </Button>
          </div>
        ) : (
          <div key={part.key} className="parts__set" data-part={part.key}>
            <SettingControl def={part} input={held} at={`${at}.${part.key}`} problem={problemOf(problem, part, held)} onInput={(next) => onInput({ parts: { ...input.parts, [part.key]: next } })} />
            {!part.required && (
              <Button
                variant="ghost"
                aria-label={`Clear ${part.label}`}
                onClick={() => {
                  const { [part.key]: _, ...rest } = input.parts
                  focus(`${here} ${control}`)
                  onInput({ parts: rest })
                }}
              >
                Clear
              </Button>
            )}
          </div>
        )
      })}
    </fieldset>
  )
}

/** A list of objects, each with its own parts. */
function ObjectItems({ def, input, problem, onInput, at }: Props<Items>) {
  const { root, focus } = useFocusNext()
  const item = def.item!
  const { items } = input
  // A new entry shows the parts it must have or, when none is marked, all of them.
  const blank = item.fields?.some((part) => part.required) ? undefined : Object.fromEntries((item.fields ?? []).map((part) => [part.key, null]))
  return (
    <fieldset ref={root} className="parts">
      <legend className={at === def.key ? 'visually-hidden' : undefined}>{def.label}</legend>
      <Problem>{problem}</Problem>
      {items.length === 0 && <p className="page__hint">None yet.</p>}
      {items.map((held, i) => {
        const name = `${item.label} ${i + 1}`
        return (
          <div key={i} className="parts__item" data-part={i}>
            <SettingControl def={{ ...item, label: name }} input={held} at={`${at}[]`} problem={problemOf(problem, item, held)} onInput={(next) => onInput({ items: items.map((old, n) => (n === i ? next : old)) })} />
            <Button
              variant="ghost"
              aria-label={`Remove ${name}`}
              onClick={() => {
                focus('button')
                onInput({ items: items.filter((_, n) => n !== i) })
              }}
            >
              Remove
            </Button>
          </div>
        )
      })}
      <Button
        onClick={() => {
          focus(`[data-part="${items.length}"] ${control}`)
          onInput({ items: [...items, toInput(item, blank)] })
        }}
      >
        Add {item.label.toLowerCase()}
      </Button>
    </fieldset>
  )
}

/** An object with free names, such as the versions of each language. */
function ObjectEntries({ def, input, problem, onInput, at }: Props<Entries>) {
  const { root, focus } = useFocusNext()
  const { entries } = input
  const label = (def.key_label ?? 'name').replace(/^./, (c) => c.toUpperCase())
  const change = (i: number, over: Partial<Entries['entries'][number]>) => onInput({ entries: entries.map((e, n) => (n === i ? { ...e, ...over } : e)) })
  return (
    <fieldset ref={root} className="parts">
      <legend className={at === def.key ? 'visually-hidden' : undefined}>{def.label}</legend>
      <Problem>{problem}</Problem>
      {entries.length === 0 && <p className="page__hint">None yet.</p>}
      {entries.map((entry, i) => (
        <div key={i} className="parts__item" data-part={i}>
          <TextField
            label={label}
            value={entry.name}
            onChange={(e) => change(i, { name: e.target.value })}
            error={(problem && nameProblem(entries, i)) || undefined}
            autoComplete="off"
            spellCheck={false}
            maxLength={100}
          />
          <SettingControl def={def.values!} input={entry.input} at={`${at}[]`} problem={problemOf(problem, def.values!, entry.input)} onInput={(next) => change(i, { input: next })} />
          <Button
            variant="ghost"
            aria-label={`Remove ${entry.name || `entry ${i + 1}`}`}
            onClick={() => {
              focus('button')
              onInput({ entries: entries.filter((_, n) => n !== i) })
            }}
          >
            Remove
          </Button>
        </div>
      ))}
      <Button
        onClick={() => {
          focus(`[data-part="${entries.length}"] ${control}`)
          onInput({ entries: [...entries, { name: '', input: toInput(def.values!, undefined) }] })
        }}
      >
        Add an entry
      </Button>
    </fieldset>
  )
}

const listed = (text: string) => text.split(',').map((item) => item.trim()).filter(Boolean)

/** Who approves downloads: owners, managers, roles, groups and people, each by name (spec §16.1). */
function ApproverPicker({ def, input, problem, onInput }: Props<string>) {
  // Without permission to read them, groups and roles already chosen keep their ids and none is offered.
  const groups = useLoad(() => getJSON<{ groups: Group[] }>('/api/admin/groups').catch(() => ({ groups: [] })))
  const roles = useLoad(() => getJSON<{ roles: Role[] }>('/api/admin/roles').catch(() => ({ roles: [] })))
  const [adding, setAdding] = useState(false)
  const chosen = listed(input)
  const groupList = groups.status === 'ready' ? groups.data.groups : []
  const roleList = roles.status === 'ready' ? roles.data.roles : []
  const add = (rule: string) => rule && !chosen.includes(rule) && onInput([...chosen, rule].join(', '))
  const offer = (rules: string[]) =>
    rules
      .filter((rule) => !chosen.includes(rule))
      .map((rule) => (
        <option key={rule} value={rule}>
          {approverName(rule, groupList)}
        </option>
      ))
  return (
    <fieldset className="parts__pick">
      <legend>{def.label}</legend>
      <Problem>{problem}</Problem>
      {chosen.length === 0 && <p className="page__hint">Nobody yet.</p>}
      <ul className="rows" aria-label={def.label}>
        {chosen.map((rule) => (
          <li key={rule} className="rows__split">
            <span className="rows__grow">{approverName(rule, groupList)}</span>
            <Button variant="ghost" aria-label={`Remove ${approverName(rule, groupList)}`} onClick={() => onInput(chosen.filter((c) => c !== rule).join(', '))}>
              Remove
            </Button>
          </li>
        ))}
      </ul>
      <Select label="Add an approver" value="" onChange={(e) => (e.target.value === 'person' ? setAdding(true) : add(e.target.value))}>
        <option value="">Choose who</option>
        {offer(['group_owners', 'line_manager'])}
        <option value="person">One person…</option>
        <optgroup label="Everyone in a group">{offer(groupList.map((g) => `group:${g.id}`))}</optgroup>
        <optgroup label="Everyone with a role">{offer(roleList.map((r) => `role:${r.name}`))}</optgroup>
      </Select>
      {adding && (
        <PersonPicker
          value=""
          label="Person to add"
          find={signInNames}
          onChange={(login) => {
            if (!login) return
            add(`user:${login}`)
            setAdding(false)
          }}
        />
      )}
    </fieldset>
  )
}

/** Active people by their sign-in name at the company sign-in, which is what an approver rule holds. */
const signInNames = (q: string) =>
  Promise.all([getJSON<{ users: AdminUser[] }>(usersPath(q, 'active')), getJSON<Me>('/api/me')]).then(([{ users }, me]) =>
    users.flatMap((u) => u.accounts.filter((a) => a.provider === me.company_provider).map((a) => ({ id: a.login, name: `${u.name} (${a.login})` }))),
  )

/** The patterns a scan looks for, ticked from the firm's library (spec §16.1). */
function PatternPicker({ def, input, problem, onInput }: Props<string>) {
  const library = useLoad(() => getJSON<{ patterns: DLPPattern[] }>('/api/admin/dlp-patterns').catch(() => ({ patterns: [] })))
  const chosen = listed(input)
  const known = library.status === 'ready' ? library.data.patterns : []
  // A pattern no longer in the library, or a library the person may not read, still shows what is chosen.
  const all = [...known.map((p) => ({ id: p.id, label: p.name })), ...chosen.filter((id) => !known.some((p) => p.id === id)).map((id) => ({ id, label: id }))]
  return (
    <fieldset className="settings__choices">
      <legend>{def.label}</legend>
      <Problem>{problem}</Problem>
      {library.status === 'ready' && all.length === 0 && <p className="page__hint">The pattern library is empty. Add patterns under Admin → Downloads.</p>}
      {all.map((p) => (
        <Checkbox key={p.id} label={p.label} checked={chosen.includes(p.id)} onChange={(e) => onInput((e.target.checked ? [...chosen, p.id] : chosen.filter((id) => id !== p.id)).join(', '))} />
      ))}
    </fieldset>
  )
}
