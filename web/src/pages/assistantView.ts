import type { McpCall, McpLevel } from '../api/client'

const words = (name: string): string => name.replaceAll('_', ' ')
const capital = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1)

/** What a person's policies let an AI assistant do with iglu mcp (spec §26.4). */
export const levelText: Record<McpLevel, string> = {
  off: 'Your policies don’t let AI assistants use Iglu.',
  read: 'Your policies let an AI assistant look at your igloos, sites and jobs, but change nothing.',
  actions: 'Your policies let an AI assistant look at your igloos, sites and jobs, start and finish igloos, run jobs and ask for access. Iglu shows it a preview before each change.',
}

/** A tool by its name in plain words: list_igloos is List igloos. */
export const toolTitle = (tool: string): string => capital(words(tool))

/** How a call went. A refusal is named by its reason. */
export function callResult(c: Pick<McpCall, 'result' | 'action'>): { tone: 'success' | 'info' | 'neutral' | 'danger'; text: string } {
  if (c.result === 'preview') return { tone: 'info', text: 'Previewed' }
  if (c.result !== 'ok') return { tone: 'danger', text: `Refused: ${words(c.result)}` }
  return c.action ? { tone: 'success', text: 'Done' } : { tone: 'neutral', text: 'Read' }
}

/** What the tool was given, as one line. How the call went says whether it was confirmed. */
export const callArguments = (given: McpCall['arguments']): string =>
  Object.entries(given)
    .filter(([name]) => name !== 'confirm')
    .map(([name, value]) => `${words(name)}: ${value}`)
    .join(', ')
