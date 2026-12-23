import { describe, expect, it } from 'vitest'
import { ticketLines, type RequestTicket } from './ticketView'

const t = (over: Partial<RequestTicket> = {}): RequestTicket => ({ provider: 'servicenow', number: 'REQ0010003', url: 'https://snow.example/x', state: 'New', pending: false, decides: false, ...over })

describe('ticketLines', () => {
  it('says a ticket is pending until the tool has it', () => {
    expect(ticketLines(t({ number: undefined, url: undefined, state: undefined, pending: true }))).toEqual({ name: 'Ticket pending', url: undefined, note: 'ServiceNow does not have it yet. Iglu goes on trying.' })
  })
  it('names the ticket and its state', () => {
    expect(ticketLines(t())).toEqual({ name: 'REQ0010003 in ServiceNow', url: 'https://snow.example/x', note: 'New' })
    expect(ticketLines(t({ provider: 'jira_dc', number: 'OPS-12', state: undefined }))).toEqual({ name: 'OPS-12 in Jira', url: 'https://snow.example/x', note: '' })
  })
  it('says when the decision is made in the ticket', () => {
    expect(ticketLines(t({ decides: true })).note).toBe('New. It is decided there, not in Iglu.')
    expect(ticketLines(t({ decides: true, number: undefined, state: undefined, pending: true })).note).toBe('ServiceNow does not have it yet. Iglu goes on trying. It is decided there, not in Iglu.')
  })
  it('says who decided it there', () => {
    expect(ticketLines(t({ decision: 'approved', decided_by: 'Jane Jones', state: 'Approved' })).note).toBe('Approved there by Jane Jones')
    expect(ticketLines(t({ decision: 'rejected' })).note).toBe('Rejected there')
  })
  it('links only to a web address', () => {
    expect(ticketLines(t({ url: 'javascript:alert(1)' })).url).toBeUndefined()
  })
})
