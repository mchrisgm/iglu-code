import type { AssistantRight, CliToken, McpCall, McpLevel } from '../api/client'

const words = (name: string): string => name.replaceAll('_', ' ')
const capital = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1)

/** What a person's policies let an AI assistant do (spec §26.4, extension spec §52). */
export const levelText: Record<McpLevel, string> = {
  off: 'Your policies don’t let AI assistants use Iglu.',
  read: 'An AI assistant can look at your igloos, sites and jobs, but change nothing.',
  actions: 'An AI assistant can look at your igloos, sites and jobs, start and finish igloos, run jobs and ask for access. Iglu shows it a preview before each change.',
  full: 'An AI assistant can do in Iglu what you can: make igloos, write and run code in them, publish and share.',
}

type RightText = { label: string; note?: string }

/** What a right gives an assistant, at the level of the person's policies (extension spec §52). */
export function rightText(right: AssistantRight, level: McpLevel, atHome = false): RightText {
  if (right === 'mcp:work')
    return {
      label: 'Make, change and delete igloos, and write and run code in them',
      note: atHome
        ? 'Also publish sites. Iglu shows it a preview before a change that is hard to undo.'
        : 'Also publish sites, and share or transfer your work. Iglu shows it a preview before a change that reaches other people or is hard to undo.',
    }
  if (right === 'mcp:admin' && atHome) return { label: 'Change how Iglu is set up', note: 'Such as features, templates and settings. Never the passcode, Proxmox or GitHub.' }
  if (right === 'mcp:admin') return { label: 'Use your admin access', note: 'Before an admin change, you confirm on your profile that it is you.' }
  return level === 'read' ? { label: 'See your igloos, sites and jobs' } : { label: 'See your igloos, sites and jobs, start and finish igloos, and run jobs' }
}

/** What an assistant may do, in a few words for a list. */
export const rightsLine = (scopes: string[], atHome = false): string =>
  [scopes.includes('mcp:work') ? 'Works in Iglu as you' : 'Sees and starts what you have', scopes.includes('mcp:admin') && (atHome ? 'and changes how it is set up' : 'with your admin access')].filter(Boolean).join(', ')

/** The rights to send: admin work goes through the tools to work with, so it needs that right too. */
export const givenRights = (offered: AssistantRight[], unticked: AssistantRight[]): AssistantRight[] =>
  offered.filter((r) => !unticked.includes(r) && (r !== 'mcp:admin' || !unticked.includes('mcp:work')))

export const assistantName = (t: Pick<CliToken, 'machine'>): string => t.machine || 'Unnamed assistant'

/** Where an answer goes: the person's own computer, or the host of an address. */
export const answersTo = (r: { redirect_uri: string; on_this_computer: boolean }): string =>
  r.on_this_computer ? 'A program on this computer' : new URL(r.redirect_uri).host

type Setup = { id: string; name: string; before: string; what: string; text: (address: string) => string; after: string }

/** How the common assistants are pointed at Iglu, from their own documentation in December 2026. */
export const setups: Setup[] = [
  {
    id: 'claude-code',
    name: 'Claude Code',
    before: 'Run this in a terminal on your computer.',
    what: 'command',
    text: (address) => `claude mcp add --scope user --transport http iglu ${address}`,
    after: 'Then type /mcp in Claude Code, pick iglu and sign in. Your browser opens Iglu, where you choose what it may do.',
  },
  {
    id: 'codex',
    name: 'Codex',
    before: 'Add these lines to ~/.codex/config.toml.',
    what: 'configuration',
    text: (address) => `[mcp_servers.iglu]\nurl = "${address}"`,
    after: 'Then run codex mcp login iglu. Your browser opens Iglu, where you choose what it may do.',
  },
  {
    id: 'vscode',
    name: 'VS Code',
    before: 'Run MCP: Open User Configuration from the Command Palette, and add this server.',
    what: 'configuration',
    text: (address) => JSON.stringify({ servers: { iglu: { type: 'http', url: address } } }, null, 2),
    after: 'When VS Code starts the server, your browser opens Iglu, where you choose what it may do.',
  },
  {
    id: 'other',
    name: 'Another assistant',
    before: 'Add Iglu as a remote MCP server (Streamable HTTP) with this address.',
    what: 'address',
    text: (address) => address,
    after: 'Your browser opens Iglu to sign in. If the assistant can’t do that, make a key for it. One that runs in the cloud reaches Iglu only if your Iglu is open to the internet.',
  },
]

export type KeyDraft = { name: string; days: string; unticked: AssistantRight[] }
export const newKey: KeyDraft = { name: '', days: '90', unticked: ['mcp:admin'] }
export const keyLifetimes = ['7', '30', '90', '365']

/** What was being done on the page when the person had to sign in again: a key half made, or an assistant to confirm. */
export function keptWork(kept: unknown): { key?: KeyDraft; confirm?: string } {
  if (typeof kept !== 'object' || kept === null) return {}
  const { assistantKey: key, confirmAssistant: confirm } = kept as { assistantKey?: Partial<KeyDraft>; confirmAssistant?: unknown }
  if (typeof confirm === 'string') return { confirm }
  if (typeof key?.name === 'string' && typeof key.days === 'string' && Array.isArray(key.unticked)) return { key: key as KeyDraft }
  return {}
}

/** What a call was for in plain words: list_igloos is List igloos, and an operation goes by its own name, so createIglooSite is Create igloo site. */
export const callTitle = (c: Pick<McpCall, 'tool' | 'arguments'>): string =>
  capital(c.tool === 'call_operation' && c.arguments.operation ? c.arguments.operation.replace(/[A-Z]/g, (l) => ` ${l.toLowerCase()}`) : words(c.tool))

/** How a call went. A refusal is named by its reason. */
export function callResult(c: Pick<McpCall, 'result' | 'action'>): { tone: 'success' | 'info' | 'neutral' | 'danger'; text: string } {
  if (c.result === 'preview') return { tone: 'info', text: 'Previewed' }
  if (c.result !== 'ok') return { tone: 'danger', text: `Refused: ${words(c.result)}` }
  return c.action ? { tone: 'success', text: 'Done' } : { tone: 'neutral', text: 'Read' }
}

/** What the tool was given, as one line. How the call went says whether it was confirmed, and its title which operation it was. */
export const callArguments = ({ tool, arguments: given }: Pick<McpCall, 'tool' | 'arguments'>): string =>
  Object.entries(given)
    .filter(([name]) => name !== 'confirm' && !(tool === 'call_operation' && name === 'operation'))
    .map(([name, value]) => `${words(name)}: ${value.replace(/[{}"]/g, '')}`)
    .join(', ')
