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
  ) {
    super(`request failed with status ${status}`)
  }
}

async function call(path: string, init?: RequestInit): Promise<Response> {
  const res = await fetch(path, init).catch(() => {
    throw new ApiError(0)
  })
  if (!res.ok) {
    // Errors carry text a person can read (api/openapi.yaml, Error); a proxy's error page does not.
    const body: unknown = await res.json().catch(() => undefined)
    const message = (body as { message?: unknown } | undefined)?.message
    throw new ApiError(res.status, typeof message === 'string' ? message : '')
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
