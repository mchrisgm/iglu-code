import type { components } from './schema'

export type AuthProviders = components['schemas']['AuthProviders']
export type Identity = components['schemas']['Identity']
export type Me = components['schemas']['Me']
export type MockPerson = components['schemas']['MockPerson']
export type ProviderID = components['schemas']['ProviderID']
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

async function call(path: string, init?: RequestInit): Promise<Response> {
  const res = await fetch(path, init).catch(() => {
    throw new ApiError(0)
  })
  if (!res.ok) {
    // Errors carry a code and text a person can read (api/openapi.yaml, Error); a proxy's error page does not.
    const body = ((await res.json().catch(() => undefined)) ?? {}) as { error?: unknown; message?: unknown; details?: unknown }
    throw new ApiError(
      res.status,
      typeof body.message === 'string' ? body.message : '',
      typeof body.error === 'string' ? body.error : '',
      body.details && typeof body.details === 'object' ? (body.details as Record<string, unknown>) : {},
    )
  }
  return res
}

export const getJSON = async <T>(path: string): Promise<T> => (await call(path)).json()

/** Sends a request that changes something. The server checks its Origin. */
export const post = async (path: string): Promise<void> => {
  await call(path, { method: 'POST' })
}

/** Sends a POST and returns the JSON answer. The server checks its Origin. */
export const postJSON = async <T>(path: string): Promise<T> => (await call(path, { method: 'POST' })).json()

/** Sends a DELETE and returns the JSON answer. The server checks its Origin. */
export const deleteJSON = async <T>(path: string): Promise<T> => (await call(path, { method: 'DELETE' })).json()

export type PermissionCategory = components['schemas']['PermissionCategory']
export type Role = components['schemas']['Role']
export type RoleImpact = components['schemas']['RoleImpact']

/** Sends a change with a JSON body and returns the JSON answer, or nothing for an empty one. The server checks its Origin. */
export async function sendJSON<T>(method: 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const res = await call(path, { method, headers: { 'Content-Type': 'application/json', ...headers }, body: body === undefined ? undefined : JSON.stringify(body) })
  return (res.status === 204 ? undefined : await res.json()) as T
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
export type PackageFile = components['schemas']['PackageFile']
export type PackageRegistry = components['schemas']['PackageRegistry']
export type CABundle = components['schemas']['CABundle']
export type RegistryTest = components['schemas']['RegistryTest']
export type CACertificate = components['schemas']['CACertificate']
export type TemplateVersion = components['schemas']['TemplateVersion']
export type TemplateStatus = components['schemas']['TemplateStatus']
export type SeverityCounts = components['schemas']['SeverityCounts']
export type RuntimeVersion = components['schemas']['RuntimeVersion']
export type RuntimeStatus = components['schemas']['RuntimeStatus']
export type AvailableRuntime = components['schemas']['AvailableRuntime']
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
