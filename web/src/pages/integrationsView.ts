import type { components } from '../api/schema'

export type TicketConnection = components['schemas']['TicketConnection']
export type Mapping = components['schemas']['TicketMapping']
export type MappingKind = components['schemas']['TicketKind']
export type Preview = components['schemas']['TicketPreview']
export type WaitingTicket = components['schemas']['WaitingTicket']
type Provider = components['schemas']['TicketProvider']
type Auth = TicketConnection['auth']

/** Where the ticketing connections, mappings and retry queue are in the API. */
export const ticketing = '/api/admin/integrations/ticketing'

/** The tools in full, for choosing one. */
export const tools: Record<Provider, string> = { servicenow: 'ServiceNow', jira_cloud: 'Jira Cloud', jira_dc: 'Jira Data Center' }

/** How Iglu can sign in to each tool, the best first. */
export const signIns: Record<Provider, Auth[]> = { servicenow: ['oauth', 'basic'], jira_cloud: ['oauth', 'basic'], jira_dc: ['token', 'basic'] }

export const authName = (provider: Provider, auth: Auth): string =>
  ({ oauth: 'OAuth client credentials', basic: provider === 'jira_cloud' ? 'Account and API token' : 'Account and password', token: 'Personal access token' })[auth]

/** Whether a sign-in needs the cloud id of the Jira site. */
export const needsCloudID = (d: Pick<ConnectionDraft, 'provider' | 'auth'>) => d.provider === 'jira_cloud' && d.auth === 'oauth'

/** A connection as the form holds it: the addresses as one per line. */
export type ConnectionDraft = {
  id: string
  provider: Provider
  name: string
  baseURL: string
  auth: Auth
  username: string
  cloudID: string
  secretRef: string
  webhookSecretRef: string
  webhookIPs: string
  enabled: boolean
}

export function connectionDraft(c: TicketConnection | undefined): ConnectionDraft {
  if (!c) return { id: '', provider: 'servicenow', name: '', baseURL: '', auth: 'oauth', username: '', cloudID: '', secretRef: '', webhookSecretRef: '', webhookIPs: '', enabled: true }
  return {
    id: c.id,
    provider: c.provider,
    name: c.name,
    baseURL: c.base_url,
    auth: c.auth,
    username: c.username,
    cloudID: c.cloud_id,
    secretRef: c.secret_ref,
    webhookSecretRef: c.webhook_secret_ref,
    webhookIPs: c.webhook_ips.join('\n'),
    enabled: c.enabled,
  }
}

const lines = (text: string) =>
  text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)

/** The request body for a connection. */
export function connectionBody(d: ConnectionDraft) {
  return {
    name: d.name,
    base_url: d.baseURL,
    auth: d.auth,
    username: d.auth === 'token' ? '' : d.username,
    cloud_id: needsCloudID(d) ? d.cloudID : '',
    secret_ref: d.secretRef,
    webhook_secret_ref: d.webhookSecretRef,
    webhook_ips: lines(d.webhookIPs),
    enabled: d.enabled,
  }
}

const strings = (k: Record<string, unknown>, names: string[]) => names.every((n) => typeof k[n] === 'string')

/** A connection's draft kept across a fresh sign-in, if it still has the draft's shape. */
export function keptConnection(kept: unknown): ConnectionDraft | undefined {
  const k = kept as Record<string, unknown> | null | undefined
  if (typeof k !== 'object' || k === null || typeof k.enabled !== 'boolean') return undefined
  if (!strings(k, ['id', 'name', 'baseURL', 'username', 'cloudID', 'secretRef', 'webhookSecretRef', 'webhookIPs'])) return undefined
  return signIns[k.provider as Provider]?.includes(k.auth as Auth) ? (k as unknown as ConnectionDraft) : undefined
}

/** What the pages call each kind of request, in the order the server lists them. */
export const kindName: Record<MappingKind, string> = {
  access_request: 'Access requests',
  data_access_request: 'Data access requests',
  download_request: 'Download requests',
  transfer: 'Transfers',
  change_request: 'Change requests',
  template_publish: 'Team template approvals',
  barrier_crossing: 'Information barrier crossings',
  problem_report: 'Problem reports',
  collab_invite: 'Collaboration invites',
}

/** What waits in the retry queue. */
export const queueNote = (t: Pick<WaitingTicket, 'kind' | 'number' | 'connection_name'>): string =>
  `${kindName[t.kind].slice(0, -1)}: ${t.number ? `${t.number} in ${t.connection_name}` : `not in ${t.connection_name} yet`}`

/** A field of a ticket and the template of its value. */
export type Field = { name: string; value: string }

/** A mapping as the form holds it: the fields in order, the states as one per line. */
export type MappingDraft = {
  createTicket: boolean
  connection: string
  target: string
  category: string
  fields: Field[]
  source: Mapping['approval_source']
  stateField: string
  approved: string
  rejected: string
  closedState: string
  closeFields: Field[]
}

const pairs = (fields: Record<string, string>): Field[] => Object.entries(fields).map(([name, value]) => ({ name, value }))

export function mappingDraft(m: Mapping): MappingDraft {
  return {
    // Whoever maps a kind for the first time wants its tickets.
    createTicket: m.create_ticket || m.version === 0,
    connection: m.connection,
    target: m.target,
    category: m.category,
    fields: pairs(m.fields),
    source: m.approval_source,
    stateField: m.state_field,
    approved: m.approved_states.join('\n'),
    rejected: m.rejected_states.join('\n'),
    closedState: m.closed_state,
    closeFields: pairs(m.close_fields),
  }
}

const about = '{request.summary}\n\nReason: {request.justification}\n\nRequested by {requester.name} ({requester.upn})\nIn Iglu: {link}'

/** What most firms start with in a tool. Everything in it can be changed. */
function usual(kind: MappingKind, provider: Provider): Partial<MappingDraft> {
  const line = '{request.type}: {request.summary}'
  if (provider !== 'servicenow')
    return { target: '', category: 'Task', fields: [{ name: 'summary', value: line }, { name: 'description', value: about }], stateField: '', approved: 'Approved', rejected: 'Rejected' }
  return {
    target: kind === 'problem_report' ? 'incident' : 'sc_request',
    category: '',
    fields: [{ name: 'short_description', value: line }, { name: 'description', value: about }],
    stateField: 'approval',
    approved: 'approved',
    rejected: 'rejected',
  }
}

const isServiceNow = (provider: Provider | undefined) => provider === 'servicenow'

/** The draft with its tickets in another connection: a tool of another make starts from its usual fields, because their names differ. */
export function takeConnection(d: MappingDraft, kind: MappingKind, to: TicketConnection, all: TicketConnection[]): MappingDraft {
  const from = all.find((c) => c.id === d.connection)
  const same = from && isServiceNow(from.provider) === isServiceNow(to.provider)
  return { ...d, ...(!same && { ...usual(kind, to.provider), closedState: '', closeFields: [] }), connection: to.id }
}

const named = (fields: Field[]) => fields.map((f) => ({ ...f, name: f.name.trim() })).filter((f) => f.name || f.value.trim())

/** The name of a field that is there twice, if any. */
export const twice = (fields: Field[]): string | undefined => named(fields).find((f, i, all) => all.findIndex((o) => o.name === f.name) !== i)?.name

/** The request body for a mapping. */
export function mappingBody(d: MappingDraft) {
  const object = (fields: Field[]) => Object.fromEntries(named(fields).map((f) => [f.name, f.value]))
  return {
    create_ticket: d.createTicket,
    connection: d.connection,
    target: d.target,
    category: d.category,
    fields: object(d.fields),
    approval_source: d.source,
    state_field: d.stateField,
    approved_states: lines(d.approved),
    rejected_states: lines(d.rejected),
    closed_state: d.closedState,
    close_fields: object(d.closeFields),
  }
}

const areFields = (v: unknown) => Array.isArray(v) && v.every((f: Record<string, unknown> | null) => typeof f === 'object' && f !== null && strings(f, ['name', 'value']))

/** A mapping's draft kept across a fresh sign-in, if it still has the draft's shape. */
export function keptMapping(kept: unknown): MappingDraft | undefined {
  const k = kept as Record<string, unknown> | null | undefined
  if (typeof k !== 'object' || k === null || typeof k.createTicket !== 'boolean' || !areFields(k.fields) || !areFields(k.closeFields)) return undefined
  return strings(k, ['connection', 'target', 'category', 'source', 'stateField', 'approved', 'rejected', 'closedState']) ? (k as unknown as MappingDraft) : undefined
}

export const sourceText: Record<Mapping['approval_source'], string> = {
  iglu: 'Decided in Iglu.',
  ticket: 'Decided in the ticket.',
  either: 'Decided in either, whichever comes first.',
}

/** What becomes of a kind of request, in a line. */
export function mappingText(m: Mapping, connections: TicketConnection[]): string {
  if (!m.create_ticket) return 'No tickets'
  const c = connections.find((x) => x.id === m.connection)
  if (c && !c.enabled) return `No tickets while ${c.name} is turned off`
  return [`${m.target} in ${c?.name ?? m.connection}.`, m.kind !== 'problem_report' && sourceText[m.approval_source]].filter(Boolean).join(' ')
}

/** A preview's fields as people read them: text as it is, anything else as the JSON the tool gets. */
export const previewFields = (fields: Record<string, unknown>): [string, string][] => Object.entries(fields).map(([k, v]) => [k, typeof v === 'string' ? v : JSON.stringify(v)])
