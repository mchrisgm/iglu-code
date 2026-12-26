import type { components } from './schema'

export type AuthProviders = components['schemas']['AuthProviders']
export type Identity = components['schemas']['Identity']
export type AdoPushLink = components['schemas']['AdoPushLink']
export type Me = components['schemas']['Me']
export type MockPerson = components['schemas']['MockPerson']
export type SignInTest = components['schemas']['SignInTest']
export type CompanySignIn = components['schemas']['CompanySignIn']
export type SignInFindings = components['schemas']['SignInFindings']
export type ProviderID = components['schemas']['ProviderID']
export type ScimDirectory = components['schemas']['ScimDirectory']
export type ScimToken = components['schemas']['ScimToken']
export type DirectoryGroup = components['schemas']['DirectoryGroup']
export type SessionInfo = components['schemas']['SessionInfo']

/** A failed API call. `status` is 0 when the server could not be reached. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    /** The server's explanation, when it sent one. */
    readonly detail = '',
    /** The server's stable code for the failure, such as `conflict`. */
    readonly code = '',
    /** What the server adds for this code, such as the reason by field. */
    readonly details: Record<string, unknown> = {},
  ) {
    super(`request failed with status ${status}`)
  }
}

/** What a governed change carries when it is saved (spec §13.1): the author's reason, and for an admin whether it applies now as an emergency, under which ServiceNow change. */
export type ChangeReason = { reason: string; emergency: boolean; changeNumber?: string }

/** What the server lets the author choose: some changes always wait, and an emergency can need a ServiceNow change number (§13.5). After a refused number it says why, and what was given. */
export type ChangeQuestion = { emergency: boolean; changeNumber: boolean; refused?: { why: string; given: ChangeReason } }

type AskReason = (question: ChangeQuestion) => Promise<ChangeReason | undefined>
let askReason: AskReason | undefined
let proposed: ((changeRequestID: string) => void) | undefined

/**
 * Lets the page ask for a reason when the server needs one, and hear when a
 * change was sent for approval instead of applied. Returns the undo.
 */
export function handleChangeApproval(ask: AskReason, sent: (changeRequestID: string) => void): () => void {
  askReason = ask
  proposed = sent
  return () => {
    askReason = undefined
    proposed = undefined
  }
}

let source: string | undefined

/**
 * Tags the changes sent until the undo with where the action came from, such
 * as an editor's deep link (spec §12.20): the server adds it to their audit
 * events. Returns the undo.
 */
export function tagSource(from: string): () => void {
  source = from
  return () => {
    source = undefined
  }
}

/** Heard on the window when the server answers that the session has ended, so the frame can say it once for every page. */
export const sessionEnded = 'iglu:session-ended'

/** When the person last did something on this page. Opening it counts. */
let used = Date.now()
if (typeof window !== 'undefined') {
  for (const what of ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchmove', 'focus']) window.addEventListener(what, () => (used = Date.now()), { capture: true, passive: true })
}

/**
 * Longer than the pages' slowest timer, so that something they do in a minute
 * goes along with its next request.
 */
const nobody = 65_000

const fetched = (path: string, init?: RequestInit) => {
  const own: Record<string, string> = {}
  const changes = init?.method && init.method !== 'GET'
  if (source && changes) own['Iglu-Source'] = source
  // What the page asks by itself does not keep the session from its idle timeout (spec §4.1).
  if (!changes && Date.now() - used > nobody) own['Iglu-Background'] = '1'
  const tagged = Object.keys(own).length ? { ...init, headers: { ...(init?.headers as Record<string, string> | undefined), ...own } } : init
  return fetch(path, tagged).catch(() => {
    throw new ApiError(0)
  })
}

async function call(path: string, init?: RequestInit): Promise<Response> {
  let res = await fetched(path, init)
  // A change that needs a second person needs a reason: ask, then send it again with one.
  for (let given: ChangeReason | undefined; askReason && res.status === 422; ) {
    const refusal = (await res.clone().json().catch(() => undefined)) as { error?: string; message?: string; details?: { emergency?: boolean; change_number?: boolean } } | undefined
    if (refusal?.error === 'reason_required') given = await askReason({ emergency: refusal.details?.emergency !== false, changeNumber: refusal.details?.change_number === true })
    else if (refusal?.error === 'change_number' && given) given = await askReason({ emergency: true, changeNumber: true, refused: { why: refusal.message ?? '', given } })
    else break
    if (!given) break
    const headers: Record<string, string> = { ...(init?.headers as Record<string, string> | undefined), 'Iglu-Change-Reason': encodeURIComponent(given.reason) }
    if (given.emergency) headers['Iglu-Change-Emergency'] = 'true'
    if (given.emergency && given.changeNumber) headers['Iglu-Change-Ticket'] = given.changeNumber
    res = await fetched(path, { ...init, headers })
  }
  // Sent for approval, not applied (202 with a change request; other 202s, such as an igloo starting, are answers as usual).
  const sent = res.status === 202 ? ((await res.clone().json().catch(() => undefined)) as { change_request?: { id?: string } } | undefined)?.change_request : undefined
  if (sent) {
    proposed?.(sent.id ?? '')
    throw new ApiError(202, 'Sent for approval. It applies when a second person approves it.', 'change_proposed', { change_request: sent.id ?? '' })
  }
  if (!res.ok) {
    // Errors carry a code and text a person can read (api/openapi.yaml, Error); a proxy's error page does not.
    const body = ((await res.json().catch(() => undefined)) ?? {}) as { error?: unknown; message?: unknown; details?: unknown }
    if (res.status === 401 && body.error === 'unauthenticated' && typeof window !== 'undefined') window.dispatchEvent(new Event(sessionEnded))
    // A home whose owner wants HTTPS only: that page takes the device there (home spec §48).
    if (body.error === 'https_only' && typeof window !== 'undefined') window.location.replace(`/https?to=${encodeURIComponent(window.location.pathname + window.location.search)}`)
    throw new ApiError(
      res.status,
      typeof body.message === 'string' ? body.message : '',
      typeof body.error === 'string' ? body.error : '',
      body.details && typeof body.details === 'object' ? (body.details as Record<string, unknown>) : {},
    )
  }
  return res
}

export const getJSON = async <T>(path: string, headers?: Record<string, string>): Promise<T> => (await call(path, headers && { headers })).json()

/** Reads an answer that is plain text, such as a job's log. */
export const getText = async (path: string): Promise<string> => (await call(path)).text()

/** Reads an answer that is a file, such as a recording. */
export const getBlob = async (path: string, headers: Record<string, string>): Promise<Blob> => (await call(path, { headers })).blob()

/** Sends a request that changes something. The server checks its Origin. */
export const post = async (path: string): Promise<void> => {
  await call(path, { method: 'POST' })
}

/** Sends a POST and returns the JSON answer. The server checks its Origin. */
export const postJSON = async <T>(path: string): Promise<T> => (await call(path, { method: 'POST' })).json()

/** Sends a DELETE and returns the JSON answer. The server checks its Origin. */
export const deleteJSON = async <T>(path: string): Promise<T> => (await call(path, { method: 'DELETE' })).json()

export type CliToken = components['schemas']['CliToken']
export type McpCall = components['schemas']['McpCall']
export type McpLevel = components['schemas']['McpLevel']
export type AssistantRight = components['schemas']['AssistantRight']
export type ConnectRequest = components['schemas']['ConnectRequest']
export type SshKey = components['schemas']['SshKey']
export type DeviceRequest = components['schemas']['DeviceRequest']
export type PermissionCategory = components['schemas']['PermissionCategory']
export type Role = components['schemas']['Role']
export type RoleImpact = components['schemas']['RoleImpact']

/** Sends a change with a JSON body and returns the JSON answer, or nothing for an empty one. The server checks its Origin. */
export async function sendJSON<T>(method: 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const res = await call(path, { method, headers: { 'Content-Type': 'application/json', ...headers }, body: body === undefined ? undefined : JSON.stringify(body) })
  return (res.status === 204 ? undefined : await res.json()) as T
}

/** A new Idempotency-Key. Not crypto.randomUUID, which browsers keep from pages without HTTPS. */
export const newKey = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('')

/**
 * Sends a request that must not happen twice. Until it succeeds, sending the
 * same request again keeps its Idempotency-Key, so a retry after a lost answer
 * is not a second igloo. The server forgets the keys of requests it refused.
 */
export function sendOnce() {
  let last: { request: string; key: string } | undefined
  return async <T>(method: 'POST' | 'PUT', path: string, body?: unknown): Promise<T> => {
    const request = JSON.stringify([method, path, body])
    if (last?.request !== request) last = { request, key: newKey() }
    const answer = await sendJSON<T>(method, path, body, { 'Idempotency-Key': last.key })
    last = undefined
    return answer
  }
}

export type AssignmentScope = components['schemas']['AssignmentScope']
export type RoleAssignment = components['schemas']['RoleAssignment']
export type Group = components['schemas']['Group']
export type NamedRef = components['schemas']['NamedRef']
export type GroupDetail = components['schemas']['GroupDetail']
export type GroupMember = components['schemas']['GroupMember']
export type GroupLink = components['schemas']['GroupLink']
export type GroupImport = components['schemas']['GroupImport']
export type GroupImportRow = components['schemas']['GroupImportRow']
export type Person = components['schemas']['Person']
export type EligibleRole = components['schemas']['EligibleRole']
export type MyPermissions = components['schemas']['MyPermissions']
export type AccessDecision = components['schemas']['AccessDecision']
export type Admin = components['schemas']['Admin']
export type AdminRole = components['schemas']['AdminRole']
export type AdminUser = components['schemas']['AdminUser']
export type AdminWarning = components['schemas']['AdminWarning']
export type HeldWay = components['schemas']['HeldWay']
export type SettingCategory = components['schemas']['SettingCategory']
export type SettingDefinition = components['schemas']['SettingDefinition']
export type SettingValue = components['schemas']['SettingValue']
export type EnvironmentSetting = components['schemas']['EnvironmentSetting']
export type Policy = components['schemas']['Policy']
export type EgressSet = components['schemas']['EgressSet']
export type PackageProfile = components['schemas']['PackageProfile']
export type CodeQualityProfile = components['schemas']['CodeQualityProfile']
export type CodeQualityHook = components['schemas']['CodeQualityHook']
export type CodeQualityBlockCount = components['schemas']['CodeQualityBlockCount']
export type AIProvider = components['schemas']['AIProvider']
export type PendingUser = components['schemas']['PendingUser']
export type FirstDay = components['schemas']['FirstDay']
export type PendingMember = components['schemas']['PendingMember']
export type PendingImportRow = components['schemas']['PendingImportRow']
export type AIUsage = components['schemas']['AIUsage']
export type PackageFile = components['schemas']['PackageFile']
export type PackageRegistry = components['schemas']['PackageRegistry']
export type CABundle = components['schemas']['CABundle']
export type PersonalSecret = components['schemas']['PersonalSecret']
export type DataCredential = components['schemas']['DataCredential']
export type DataCredentialSource = components['schemas']['DataCredentialSource']
export type CatalogSecret = components['schemas']['CatalogSecret']
export type RegistryTest = components['schemas']['RegistryTest']
export type CACertificate = components['schemas']['CACertificate']
export type TemplateVersion = components['schemas']['TemplateVersion']
export type TemplateStatus = components['schemas']['TemplateStatus']
export type SeverityCounts = components['schemas']['SeverityCounts']
export type RuntimeVersion = components['schemas']['RuntimeVersion']
export type RuntimeStatus = components['schemas']['RuntimeStatus']
export type AvailableRuntime = components['schemas']['AvailableRuntime']
export type RuntimeRollout = components['schemas']['RuntimeRollout']
export type RuntimeGroupUse = components['schemas']['RuntimeGroupUse']
export type RuntimeIglooAtRisk = components['schemas']['RuntimeIglooAtRisk']
export type PackageEcosystem = components['schemas']['PackageEcosystem']
export type PackageRegistryAuth = components['schemas']['PackageRegistryAuth']
export type SettingGroupValue = components['schemas']['SettingGroupValue']
export type UserOverride = components['schemas']['UserOverride']
export type PolicyKind = components['schemas']['PolicyKind']
export type SettingsRegistry = components['schemas']['SettingsRegistry']
export type Entitlement = components['schemas']['Entitlement']
export type EntitlementStep = components['schemas']['EntitlementStep']
export type AccessRequest = components['schemas']['AccessRequest']
export type PendingAccessRequest = components['schemas']['PendingAccessRequest']
export type AuditEvent = components['schemas']['AuditEvent']

/** Sends a JSON POST and returns the open answer, for a stream the caller reads itself. The server checks its Origin. */
export const openStream = (path: string, body: unknown, signal: AbortSignal): Promise<Response> =>
  call(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal })

/** Opens a GET whose answer the caller reads as a stream. */
export const readStream = (path: string, signal: AbortSignal): Promise<Response> => call(path, { signal })

export type ExportSelection = components['schemas']['ExportSelection']
export type ImportValidation = components['schemas']['ImportValidation']
export type ImportRequest = components['schemas']['ImportRequest']
export type ImportResult = components['schemas']['ImportResult']
export type ConfigBackups = components['schemas']['ConfigBackups']
export type ConfigGit = components['schemas']['ConfigGit']
export type IglooDefinition = components['schemas']['IglooDefinition']

/** Sends a file (a zip, or YAML) as the body of a POST and returns the JSON answer. The server checks its Origin. */
export const sendFile = async <T>(path: string, file: Blob, type: string, headers?: Record<string, string>): Promise<T> =>
  (await call(path, { method: 'POST', headers: { ...headers, 'Content-Type': type }, body: file })).json()

/** Sends a JSON POST whose answer is a file, and returns the file with the name the server gave it. */
export async function downloadJSON(path: string, body: unknown): Promise<{ blob: Blob; name: string }> {
  const res = await call(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const name = /filename="?([^";]+)"?/.exec(res.headers.get('Content-Disposition') ?? '')?.[1] ?? 'download'
  return { blob: await res.blob(), name }
}
export type Barrier = components['schemas']['Barrier']
export type BarrierCrossing = components['schemas']['BarrierCrossing']
export type BarrierSuspension = components['schemas']['BarrierSuspension']
export type BarrierEvent = components['schemas']['BarrierEvent']
