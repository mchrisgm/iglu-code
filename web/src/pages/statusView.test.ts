import { describe, expect, it } from 'vitest'
import { bannerText, dotLabel, emptyPost, postRequest, type StatusPage } from './statusView'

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

describe('the header dot and banner', () => {
  it('names the state, with a plain sentence when all works', () => {
    expect(dotLabel('operational')).toBe('Iglu is working. Open the status page')
    expect(dotLabel('outage')).toBe('Iglu status: Down. Open the status page')
  })

  it('banners incidents in force, newest first, in one line, and maintenance that is near', () => {
    const post: StatusPage['incidents']['active'][number] = {
      id: '1',
      kind: 'incident',
      title: 'Slow sign-in',
      body: '',
      components: [],
      impact: 'degraded',
      starts_at: '2030-01-01T10:00:00Z',
      updates: [],
      version: 1,
      created_at: '',
      updated_at: '',
    }
    const page = (active: StatusPage['incidents']['active']): StatusPage => ({ status: 'degraded', updated_at: '', components: [], incidents: { active, upcoming: [], past: [] } })
    const maintenance = { ...post, id: '2', kind: 'maintenance' as const, title: 'Patching', impact: 'maintenance' as const }
    const at = Date.parse(maintenance.starts_at)
    expect(bannerText(page([maintenance]), at)).toBe('Maintenance: Patching')
    const soon = page([])
    soon.incidents.upcoming = [maintenance]
    expect(bannerText(soon, at - 16 * 60_000)).toBeUndefined()
    expect(bannerText(soon, at - 14 * 60_000)).toMatch(/^Maintenance at .*: Patching$/)
    expect(bannerText(page([post, maintenance]))).toBe('Slow sign-in')
    const later = { ...post, id: '3', title: 'Git is down', starts_at: '2030-01-01T11:00:00Z' }
    expect(bannerText(page([post, later]))).toBe('Git is down, and 1 more incident')
    expect(bannerText(page([post, later, { ...post, id: '4' }]))).toBe('Git is down, and 2 more incidents')
  })
})
