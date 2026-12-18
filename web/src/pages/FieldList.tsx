import { useState } from 'react'
import type { SettingDefinition, SettingsRegistry } from '../api/client'
import { Button, EmptyState, Select, StatusBadge } from '../components'
import { addable } from './policyView'
import { EditSetting } from './SettingsEdit'
import { showValue } from './settingsView'

type Props = {
  registry: SettingsRegistry
  fields: Record<string, unknown>
  editable: boolean
  /** The field the server refused, and why. */
  failed?: { key: string; detail?: string }
  emptyTitle: string
  empty: string
  /** Prefix of the data-tour ids. */
  tour: string
  onChange: (fields: Record<string, unknown>) => void
}

/** The policy fields a policy or an override sets, with Change, Remove and Add a field while editing (spec §5.2). */
export function FieldList({ registry, fields, editable, failed, emptyTitle, empty, tour, onChange }: Props) {
  const [editing, setEditing] = useState<SettingDefinition>()
  const [adding, setAdding] = useState('')
  const defOf = (key: string) => registry.settings.find((d) => d.key === key)
  const keys = Object.keys(fields)
  const options = addable(registry.settings, registry.categories, fields)
  return (
    <section>
      <h2>Fields</h2>
      {keys.length === 0 ? (
        <EmptyState title={emptyTitle}>{empty}</EmptyState>
      ) : (
        <ul className="rows" aria-label="Fields" data-tour={`${tour}-fields`}>
          {keys.map((key) => {
            const d = defOf(key)
            return (
              <li key={key} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{d?.label ?? key}</span>
                    {d?.control === 'advisory' && <StatusBadge tone="neutral">Advisory</StatusBadge>}
                  </div>
                  <p className="settings__line">
                    <strong>{d ? showValue({ ...d, sensitive: false }, fields[key]) : JSON.stringify(fields[key])}</strong>
                  </p>
                  {failed?.key === key && <p className="notice notice--error">{failed.detail}</p>}
                  <div className="rows__meta">
                    <code>{key}</code>
                  </div>
                </div>
                {editable && d && (
                  <div className="settings__actions">
                    <Button aria-label={`Change ${d.label}`} onClick={() => setEditing(d)}>
                      Change
                    </Button>
                    <Button
                      variant="ghost"
                      aria-label={`Remove ${d.label}`}
                      onClick={() => {
                        const { [key]: _, ...rest } = fields
                        onChange(rest)
                      }}
                    >
                      Remove
                    </Button>
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {editable && options.length > 0 && (
        <div className="filters">
          <Select label="Add a field" value={adding} onChange={(e) => setAdding(e.target.value)} data-tour={`${tour}-add-field`}>
            <option value="">Choose a field</option>
            {options.map(([c, ds]) => (
              <optgroup key={c.id} label={c.name}>
                {ds.map((d) => (
                  <option key={d.key} value={d.key}>
                    {d.label}
                  </option>
                ))}
              </optgroup>
            ))}
          </Select>
          <Button disabled={!adding} onClick={() => setEditing(defOf(adding))}>
            Add
          </Button>
        </div>
      )}
      {editing && editable && (
        <EditSetting
          key={editing.key}
          def={{ ...editing, sensitive: false }}
          current={editing.key in fields ? { key: editing.key, value: fields[editing.key], changed: false, differs_from_seed: false } : undefined}
          onClose={() => setEditing(undefined)}
          onChange={(change) => {
            if ('value' in change) onChange({ ...fields, [editing.key]: change.value })
            setEditing(undefined)
            setAdding('')
          }}
        />
      )}
    </section>
  )
}
