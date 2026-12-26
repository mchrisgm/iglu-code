import { expect, test } from 'vitest'
import { answersTo, callArguments, callResult, callTitle, givenRights, keptWork, newKey, rightsLine, rightText, setups } from './assistantView'

test('a call is told in plain words', () => {
  const looked = { tool: 'job_log_tail', arguments: { confirm: 'true', igloo: 'risk', data_source: 'share' } }
  expect(callTitle(looked)).toBe('Job log tail')
  expect(callArguments(looked)).toBe('igloo: risk, data source: share')
  const published = { tool: 'call_operation', arguments: { operation: 'createIglooSite', path: '{"id":"babb190f"}' } }
  expect(callTitle(published)).toBe('Create igloo site')
  expect(callArguments(published)).toBe('path: id:babb190f')
  expect(callArguments({ tool: 'list_igloos', arguments: {} })).toBe('')
})

test('a change, a preview, a look and a refusal are told apart', () => {
  expect(callResult({ result: 'ok', action: true })).toEqual({ tone: 'success', text: 'Done' })
  expect(callResult({ result: 'ok', action: false })).toEqual({ tone: 'neutral', text: 'Read' })
  expect(callResult({ result: 'preview', action: false })).toEqual({ tone: 'info', text: 'Previewed' })
  expect(callResult({ result: 'rate_limited', action: false })).toEqual({ tone: 'danger', text: 'Refused: rate limited' })
})

test('admin access is given only with the tools to work with', () => {
  const all = ['mcp', 'mcp:work', 'mcp:admin'] as const
  expect(givenRights([...all], [])).toEqual(all)
  expect(givenRights([...all], ['mcp:admin'])).toEqual(['mcp', 'mcp:work'])
  expect(givenRights([...all], ['mcp:work'])).toEqual(['mcp'])
  expect(rightsLine(['mcp', 'mcp:work', 'mcp:admin'])).toBe('Works in Iglu as you, with your admin access')
  expect(rightsLine(['mcp'])).toBe('Sees and starts what you have')
  expect(rightText('mcp', 'read').label).not.toContain('start')
})

test('the page says where the answer goes', () => {
  expect(answersTo({ redirect_uri: 'http://127.0.0.1:4711/callback', on_this_computer: true })).toBe('A program on this computer')
  expect(answersTo({ redirect_uri: 'https://claude.ai/api/mcp/auth_callback', on_this_computer: false })).toBe('claude.ai')
})

test('what was being done comes back after signing in again, and nothing else does', () => {
  expect(keptWork({ confirmAssistant: 'x' })).toEqual({ confirm: 'x' })
  expect(keptWork({ assistantKey: newKey })).toEqual({ key: newKey })
  for (const other of [undefined, null, 'x', { public_key: 'ssh-ed25519 AAAA' }, { assistantKey: { name: 1 } }]) expect(keptWork(other)).toEqual({})
})

test('every setup has the address', () => {
  for (const s of setups) expect(s.text('https://iglu.firm.example/mcp')).toContain('https://iglu.firm.example/mcp')
})
