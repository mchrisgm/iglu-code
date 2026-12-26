import { ApiError } from '../api/client'

/** What each scope lets the command do, in the words the person approves (spec §24.7). */
const scopeText: Record<string, string> = {
  tunnel: 'Open tunnels from that computer to the ports your igloos may expose, and start those igloos',
  'igloos:read': 'List your igloos and their hosted sites',
  mcp: 'Let AI assistants on that computer use Iglu as you, as far as your policies allow. What they read goes to the AI service they use',
  'mcp:work': 'Let those assistants make, change and delete igloos, write and run code in them, publish and share, if your policies allow it',
}

/** A scope this page has no words for is shown by its name, never left out. */
export const scopeWords = (scope: string): string => (Object.hasOwn(scopeText, scope) && scopeText[scope]) || scope

/** The code as the terminal shows it, from what someone typed: capitals, with the dash in the middle. */
export function shownCode(typed: string): string {
  const letters = typed.toUpperCase().replace(/[^A-Z]/g, '').slice(0, 8)
  return letters.length > 4 ? `${letters.slice(0, 4)}-${letters.slice(4)}` : letters
}

/** Why a code could not be opened, approved or refused. */
export function codeProblem(error: unknown): string {
  const { status, detail } = error instanceof ApiError ? error : new ApiError(0)
  if (status === 404) return 'That code isn’t waiting for approval. Codes last 10 minutes and work once. Check it against your terminal, or run iglu login again.'
  if (status === 429) return 'Too many attempts. Wait a minute and try again.'
  if (status === 403 && detail) return detail
  return 'Unable to reach Iglu. Check your connection and try again.'
}

/** The name of a signed-in computer: what it calls itself, or its system when it gave no name. */
export const machineName = (m: { machine: string; os: string }): string => m.machine || m.os || 'Unnamed computer'
