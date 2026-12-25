import { expect, test } from 'vitest'
import { ApiError } from '../api/client'
import { codeProblem, machineName, scopeWords, shownCode } from './deviceView'

test('a typed code takes the shape the terminal shows', () => {
  expect(shownCode('bcdf ghjk')).toBe('BCDF-GHJK')
  expect(shownCode('bcdf-')).toBe('BCDF')
  expect(shownCode('BCDF-GHJKLM')).toBe('BCDF-GHJK')
  expect(shownCode('')).toBe('')
})

test('a scope without words is still shown', () => {
  expect(scopeWords('tunnel')).toContain('tunnels')
  expect(scopeWords('mcp')).toContain('goes to the AI service')
  expect(scopeWords('mcp:work')).toContain('write and run code')
  expect(scopeWords('something:new')).toBe('something:new')
  expect(scopeWords('constructor')).toBe('constructor')
})

test('each failure says what to do next', () => {
  expect(codeProblem(new ApiError(404))).toContain('iglu login')
  expect(codeProblem(new ApiError(429))).toContain('Wait a minute')
  expect(codeProblem(new ApiError(403, 'The break-glass account cannot approve this.'))).toBe('The break-glass account cannot approve this.')
  expect(codeProblem(new ApiError(0))).toContain('connection')
  expect(codeProblem(new Error('x'))).toContain('connection')
})

test('a computer with no name goes by its system', () => {
  expect(machineName({ machine: 'laptop-7', os: 'Windows' })).toBe('laptop-7')
  expect(machineName({ machine: '', os: 'Windows' })).toBe('Windows')
  expect(machineName({ machine: '', os: '' })).toBe('Unnamed computer')
})
