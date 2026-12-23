import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, handleChangeApproval, sendJSON } from './client'

const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

describe('change approval in the API client', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('asks for a reason when the server needs one and sends the change again with it', async () => {
    const fetch = vi
      .fn()
      .mockResolvedValueOnce(answer(422, { error: 'reason_required', message: 'A reason' }))
      .mockResolvedValueOnce(answer(200, { id: 'p1' }))
    vi.stubGlobal('fetch', fetch)
    const undo = handleChangeApproval(
      async () => ({ reason: 'Needed now & here', emergency: true }),
      () => {},
    )
    await expect(sendJSON('POST', '/api/admin/policies', { name: 'x' })).resolves.toEqual({ id: 'p1' })
    const headers = fetch.mock.calls[1][1].headers as Record<string, string>
    expect(headers['Iglu-Change-Reason']).toBe('Needed%20now%20%26%20here')
    expect(headers['Iglu-Change-Emergency']).toBe('true')
    expect(headers['Content-Type']).toBe('application/json')
    undo()
  })

  it('says whether the change may be an emergency', async () => {
    const ask = vi.fn().mockResolvedValue(undefined)
    const undo = handleChangeApproval(ask, () => {})
    for (const emergency of [true, false]) {
      vi.stubGlobal('fetch', vi.fn().mockResolvedValue(answer(422, { error: 'reason_required', message: 'A reason', details: { emergency } })))
      await sendJSON('POST', '/x', {}).catch(() => {})
    }
    expect(ask.mock.calls).toEqual([[{ emergency: true, changeNumber: false }], [{ emergency: false, changeNumber: false }]])
    undo()
  })

  it('asks again when ServiceNow does not know the change number of an emergency', async () => {
    const fetch = vi
      .fn()
      .mockResolvedValueOnce(answer(422, { error: 'reason_required', message: 'A reason', details: { emergency: true, change_number: true } }))
      .mockResolvedValueOnce(answer(422, { error: 'change_number', message: 'ServiceNow has no change CHG1.' }))
      .mockResolvedValueOnce(answer(200, { id: 'p1' }))
    vi.stubGlobal('fetch', fetch)
    const first = { reason: 'Outage', emergency: true, changeNumber: 'CHG1' }
    const ask = vi.fn().mockResolvedValueOnce(first).mockResolvedValueOnce({ ...first, changeNumber: 'CHG0030001' })
    const undo = handleChangeApproval(ask, () => {})
    await expect(sendJSON('POST', '/x', {})).resolves.toEqual({ id: 'p1' })
    expect(ask.mock.calls).toEqual([[{ emergency: true, changeNumber: true }], [{ emergency: true, changeNumber: true, refused: { why: 'ServiceNow has no change CHG1.', given: first } }]])
    expect(fetch.mock.calls.map((c) => (c[1].headers as Record<string, string>)['Iglu-Change-Ticket'])).toEqual([undefined, 'CHG1', 'CHG0030001'])
    undo()
  })

  it('keeps the refusal when the reason is not given', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(answer(422, { error: 'reason_required', message: 'A reason' })))
    const undo = handleChangeApproval(
      async () => undefined,
      () => {},
    )
    await expect(sendJSON('POST', '/x', {})).rejects.toMatchObject({ status: 422, code: 'reason_required' })
    undo()
  })

  it('reports a change sent for approval and never passes it off as saved', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(answer(202, { change_request: { id: 'cr1' } })))
    const sent = vi.fn()
    const undo = handleChangeApproval(async () => undefined, sent)
    const err = await sendJSON('PUT', '/x', {}).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).code).toBe('change_proposed')
    expect(sent).toHaveBeenCalledWith('cr1')
    undo()
  })

  it('passes other 202 answers through', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(answer(202, { id: 'igloo', status: 'stopping' })))
    await expect(sendJSON('POST', '/api/igloos/i/stop')).resolves.toEqual({ id: 'igloo', status: 'stopping' })
  })
})
