import { describe, expect, it } from 'vitest'
import { committedText, estimateText, forecastText, requestText, runningText, usedText } from './capacityView'

describe('capacity words', () => {
  it('says what is committed and used', () => {
    const g = { size: 4, limit: 12, committed: 8, used: 1.5 }
    expect(committedText(g, 'cores')).toBe('8 of 12 cores committed')
    expect(usedText(g, 'cores')).toBe('1.5 of 4 cores in use')
    expect(committedText({ size: 0, limit: 0, committed: 3, used: 0 }, 'cores')).toBe('3 cores committed')
    expect(usedText({ size: 0, limit: 0, committed: 3, used: 0 }, 'cores')).toBe('Not sampled yet')
    expect(committedText({ size: 65536, limit: 65536, committed: 8192, used: 0 }, 'GB', 1024)).toBe('8 of 64 GB committed')
    expect(runningText(12, 0)).toBe('12 running, no cap')
    expect(runningText(12, 50)).toBe('12 of 50 running')
  })

  it('words forecasts, queue rows and the estimate', () => {
    expect(forecastText({ resource: 'cpu', days: 7 })).toBe('CPU commitment reaches its limit in about 7 days on the last week’s trend.')
    expect(forecastText({ resource: 'disk', days: 0 })).toBe('Disk commitment is at its limit on the last week’s trend.')
    expect(
      requestText({ action: 'create', cores: 4, memory_mb: 8192 } as Parameters<typeof requestText>[0]),
    ).toBe('New igloo · 4 cores · 8 GB')
    expect(estimateText({ admits: true, waiting: 0 })).toBe('')
    expect(estimateText({ admits: false, waiting: 2, reason: 'Waiting for capacity: the cluster has 94 of 96 cores committed.' })).toBe(
      'Waiting for capacity: the cluster has 94 of 96 cores committed. It would wait behind 2 requests, and starts when there is room.',
    )
  })
})
