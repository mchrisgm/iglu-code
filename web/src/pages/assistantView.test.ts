import { expect, test } from 'vitest'
import { callArguments, callResult, toolTitle } from './assistantView'

test('a call is told in plain words', () => {
  expect(toolTitle('job_log_tail')).toBe('Job log tail')
  expect(callArguments({ confirm: 'true', igloo: 'risk', data_source: 'share' })).toBe('igloo: risk, data source: share')
  expect(callArguments({})).toBe('')
})

test('a change, a preview, a look and a refusal are told apart', () => {
  expect(callResult({ result: 'ok', action: true })).toEqual({ tone: 'success', text: 'Done' })
  expect(callResult({ result: 'ok', action: false })).toEqual({ tone: 'neutral', text: 'Read' })
  expect(callResult({ result: 'preview', action: false })).toEqual({ tone: 'info', text: 'Previewed' })
  expect(callResult({ result: 'rate_limited', action: false })).toEqual({ tone: 'danger', text: 'Refused: rate limited' })
})
