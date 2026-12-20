import { describe, expect, it } from 'vitest'
import { emptyPost, postRequest } from './statusView'

describe('postRequest', () => {
  it('sends an incident with its impact and lets the server start it now', () => {
    expect(
      postRequest({
        ...emptyPost,
        title: '  Slow sign-in ',
        components: ['sign-in'],
        impact: 'outage',
      }),
    ).toEqual({
      kind: 'incident',
      title: 'Slow sign-in',
      body: '',
      components: ['sign-in'],
      impact: 'outage',
    })
  })

  it('sends maintenance with its window and no impact', () => {
    const got = postRequest({
      ...emptyPost,
      kind: 'maintenance',
      title: 'Upgrade',
      start: '2030-01-01T20:00',
      end: '2030-01-01T22:00',
    })
    expect(got.impact).toBeUndefined()
    expect(got.starts_at).toBe(new Date('2030-01-01T20:00').toISOString())
    expect(got.ends_at).toBe(new Date('2030-01-01T22:00').toISOString())
  })
})
