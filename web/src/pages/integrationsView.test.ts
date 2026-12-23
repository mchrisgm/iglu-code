import { describe, expect, it } from 'vitest'
import {
  connectionBody,
  connectionDraft,
  keptConnection,
  keptMapping,
  kindName,
  mappingBody,
  mappingDraft,
  mappingText,
  previewFields,
  queueNote,
  signIns,
  takeConnection,
  twice,
  type Mapping,
  type TicketConnection,
} from './integrationsView'

const snow: TicketConnection = {
  id: 'servicenow',
  provider: 'servicenow',
  name: 'ServiceNow',
  base_url: 'https://firm.service-now.com',
  auth: 'oauth',
  username: 'iglu',
  cloud_id: '',
  secret_ref: 'ticketing-secret',
  webhook_secret_ref: 'ticketing-webhooks',
  webhook_ips: ['203.0.113.0/24', '198.51.100.7/32'],
  enabled: true,
  version: 3,
  updated_at: '2026-12-23T10:00:00Z',
}
const jira: TicketConnection = { ...snow, id: 'jira', provider: 'jira_cloud', name: 'Jira' }
const unwritten: Mapping = {
  kind: 'access_request',
  create_ticket: false,
  connection: '',
  target: '',
  category: '',
  fields: {},
  approval_source: 'iglu',
  state_field: '',
  approved_states: [],
  rejected_states: [],
  closed_state: '',
  close_fields: {},
  version: 0,
}

describe('a connection', () => {
  it('goes through the form and back unchanged', () => {
    const { id: _id, provider: _provider, version: _version, updated_at: _at, ...kept } = snow
    expect(connectionBody(connectionDraft(snow))).toEqual(kept)
  })
  it('sends nothing that its way of signing in does not use', () => {
    const draft = { ...connectionDraft(jira), cloudID: 'c0ffee00-0000-4000-8000-000000000000', username: 'iglu' }
    expect(connectionBody({ ...draft, auth: 'basic' })).toMatchObject({ cloud_id: '', username: 'iglu' })
    expect(connectionBody({ ...draft, provider: 'jira_dc', auth: 'token' })).toMatchObject({ cloud_id: '', username: '' })
    expect(connectionBody({ ...draft, auth: 'oauth' })).toMatchObject({ cloud_id: draft.cloudID })
  })
  it('offers each tool its own ways to sign in', () => {
    expect(signIns.servicenow).toEqual(['oauth', 'basic'])
    expect(signIns.jira_dc).toEqual(['token', 'basic'])
  })
  it('comes back after signing in again, unless something else was kept', () => {
    expect(keptConnection(connectionDraft(snow))).toEqual(connectionDraft(snow))
    for (const other of [undefined, 'x', { name: 'x' }, { ...connectionDraft(snow), provider: 'other' }]) expect(keptConnection(other)).toBeUndefined()
  })
})

describe('a mapping', () => {
  it('starts with the usual fields of the tool that takes its tickets', () => {
    const d = takeConnection(mappingDraft(unwritten), 'access_request', snow, [snow, jira])
    expect(d).toMatchObject({ connection: 'servicenow', target: 'sc_request', stateField: 'approval', approved: 'approved', rejected: 'rejected' })
    expect(d.fields.map((f) => f.name)).toEqual(['short_description', 'description'])
    const j = takeConnection(d, 'access_request', jira, [snow, jira])
    expect(j).toMatchObject({ connection: 'jira', target: '', category: 'Task', stateField: '', approved: 'Approved', rejected: 'Rejected' })
    expect(j.fields.map((f) => f.name)).toEqual(['summary', 'description'])
  })
  it('reports problems as incidents', () => {
    expect(takeConnection(mappingDraft({ ...unwritten, kind: 'problem_report' }), 'problem_report', snow, [snow]).target).toBe('incident')
  })
  it('keeps what someone wrote when the connection changes to one of the same tool', () => {
    const d = { ...takeConnection(mappingDraft(unwritten), 'access_request', snow, [snow]), target: 'u_requests' }
    expect(takeConnection(d, 'access_request', { ...snow, id: 'other' }, [snow, { ...snow, id: 'other' }])).toEqual({ ...d, connection: 'other' })
  })
  it('sends its fields by name and its states as a list', () => {
    const d = { ...takeConnection(mappingDraft(unwritten), 'access_request', snow, [snow]), createTicket: true, approved: 'approved\nyes, ok', closeFields: [{ name: 'work_notes', value: '{outcome}' }, { name: ' ', value: '' }] }
    expect(mappingBody(d)).toMatchObject({
      create_ticket: true,
      connection: 'servicenow',
      fields: { short_description: '{request.type}: {request.summary}' },
      approved_states: ['approved', 'yes, ok'],
      rejected_states: ['rejected'],
      close_fields: { work_notes: '{outcome}' },
    })
  })
  it('notices a field that is there twice, which would lose one of them', () => {
    expect(twice([{ name: 'a', value: '1' }, { name: 'b', value: '2' }])).toBeUndefined()
    expect(twice([{ name: 'a', value: '1' }, { name: ' a', value: '2' }])).toBe('a')
  })
  it('comes back after signing in again, unless something else was kept', () => {
    const d = takeConnection(mappingDraft(unwritten), 'access_request', snow, [snow])
    expect(keptMapping(d)).toEqual(d)
    for (const other of [undefined, { ...d, fields: 'x' }, { ...d, fields: [{ name: 1 }] }, connectionDraft(snow)]) expect(keptMapping(other)).toBeUndefined()
  })
  it('is said in words', () => {
    const made: Mapping = { ...unwritten, create_ticket: true, connection: 'servicenow', target: 'sc_request', approval_source: 'ticket', version: 1 }
    expect(mappingText(unwritten, [snow])).toBe('No tickets')
    expect(mappingText(made, [snow])).toBe('sc_request in ServiceNow. Decided in the ticket.')
    expect(mappingText({ ...made, approval_source: 'either' }, [snow])).toBe('sc_request in ServiceNow. Decided in either, whichever comes first.')
    expect(mappingText({ ...made, approval_source: 'iglu' }, [snow])).toBe('sc_request in ServiceNow. Decided in Iglu.')
    expect(mappingText({ ...made, kind: 'problem_report', approval_source: 'iglu' }, [snow])).toBe('sc_request in ServiceNow.')
    expect(mappingText(made, [{ ...snow, enabled: false }])).toBe('No tickets while ServiceNow is turned off')
  })
  it('names every kind of request', () => {
    expect(Object.values(kindName).every(Boolean)).toBe(true)
  })
})

describe('previewFields', () => {
  it('shows text as it is and anything else as JSON', () => {
    expect(previewFields({ summary: 'A line', priority: { name: 'High' } })).toEqual([
      ['summary', 'A line'],
      ['priority', '{"name":"High"}'],
    ])
  })
})

describe('queueNote', () => {
  it('says what waits, without the request itself', () => {
    expect(queueNote({ kind: 'transfer', connection_name: 'ServiceNow' })).toBe('Transfer: not in ServiceNow yet')
    expect(queueNote({ kind: 'problem_report', number: 'INC0010001', connection_name: 'ServiceNow' })).toBe('Problem report: INC0010001 in ServiceNow')
  })
})
