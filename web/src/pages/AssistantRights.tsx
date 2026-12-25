import type { AssistantRight, McpLevel } from '../api/client'
import { Checkbox } from '../components'
import { rightText } from './assistantView'

type Props = { offered: AssistantRight[]; level: McpLevel; unticked: AssistantRight[]; onChange: (unticked: AssistantRight[]) => void; disabled?: boolean }

/** What an assistant will be able to do, each part of which the person can untick (extension spec §51.1). */
export function AssistantRights({ offered, level, unticked, onChange, disabled }: Props) {
  const off = (r: AssistantRight) => unticked.includes(r) || (r === 'mcp:admin' && unticked.includes('mcp:work'))
  return (
    <fieldset className="checks" data-tour="assistant-rights">
      <legend>It will be able to</legend>
      {offered.map((r) => (
        <Checkbox
          key={r}
          {...rightText(r, level)}
          checked={!off(r)}
          // Without the first there is nothing to connect, and admin work is done with the tools to work with.
          disabled={disabled || r === 'mcp' || (r === 'mcp:admin' && unticked.includes('mcp:work'))}
          onChange={(e) => onChange(e.target.checked ? unticked.filter((u) => u !== r) : [...unticked, r])}
          data-tour={`assistant-right-${r.replace(':', '-')}`}
        />
      ))}
    </fieldset>
  )
}
