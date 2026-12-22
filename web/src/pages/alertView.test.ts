import { describe, expect, it } from 'vitest'
import { countsText } from './alertView'

describe('alert counts', () => {
  it('names each severity there is, worst first', () => {
    expect(countsText({ low: 1, medium: 0, high: 2, critical: 1 })).toBe('1 critical, 2 high, 1 low')
    expect(countsText({ low: 0, medium: 0, high: 0, critical: 0 })).toBe('None')
  })
})
