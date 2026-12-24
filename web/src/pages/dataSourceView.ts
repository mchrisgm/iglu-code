import type { components } from '../api/schema'

export type DataSource = components['schemas']['DataSource']
export type DataSourceType = components['schemas']['DataSourceType']
export type DataAuthMode = components['schemas']['DataAuthMode']
export type DataSourceConfig = components['schemas']['DataSourceConfig']
export type DataSourceProbe = components['schemas']['DataSourceProbe']
export type DataAccessHolder = components['schemas']['DataAccessHolder']
export type DataAccessReportRow = components['schemas']['DataAccessReportRow']

type ConfigKey = keyof DataSourceConfig

/** One setting of a type's form: text, a number, a yes/no, one of a list, lines of a list, key=value lines, or a CA bundle. */
export type ConfigField = {
  key: ConfigKey
  label: string
  kind: 'text' | 'number' | 'bool' | 'choice' | 'lines' | 'pairs' | 'bundle'
  choices?: string[]
  required?: boolean
  help?: string
  placeholder?: string
}

const bundle: ConfigField = { key: 'ca_bundle', label: 'CA bundle', kind: 'bundle', help: 'Optional. The CA that signed the server’s certificate, when it is not a public one.' }
const host: ConfigField = { key: 'host', label: 'Host', kind: 'text', required: true, placeholder: 'trades.db.firm.example' }
const port = (usual: number): ConfigField => ({ key: 'port', label: 'Port', kind: 'number', help: `Leave empty for ${usual}.` })
const database: ConfigField = { key: 'database', label: 'Database', kind: 'text', required: true }
const tokenScope: ConfigField = {
  key: 'token_scope',
  label: 'Entra token scope',
  kind: 'text',
  help: 'Only for Entra sign-in: the scope of the app that accepts the tokens, such as api://snowflake/session:role-any.',
}

/** The settings each type takes (spec §8.1), as the server keeps them. */
export const configFields: Record<DataSourceType, ConfigField[]> = {
  smb: [
    { key: 'unc', label: 'UNC path', kind: 'text', required: true, placeholder: '\\\\fileserver\\research\\desk' },
    { key: 'domain', label: 'Domain', kind: 'text', help: 'Optional. The domain’s short or DNS name.' },
    { key: 'min_dialect', label: 'Lowest SMB version', kind: 'choice', choices: ['3.1.1', '3.02', '3.0'], help: 'Signing is always required.' },
    { key: 'seal', label: 'Encrypt traffic (seal)', kind: 'bool' },
    { key: 'dfs', label: 'Follow DFS referrals', kind: 'bool' },
    { key: 'subpaths_allowed', label: 'Narrower paths people may ask for', kind: 'lines', help: 'Optional. One folder under the share per line.' },
  ],
  nfs: [
    { key: 'server', label: 'Server', kind: 'text', required: true, placeholder: 'nas.firm.example' },
    { key: 'export', label: 'Export', kind: 'text', required: true, placeholder: '/exports/research' },
    { key: 'nfs_version', label: 'NFS version', kind: 'choice', choices: ['4.2', '4.1'] },
    { key: 'options', label: 'Mount options', kind: 'lines', help: 'Optional, one per line: ro, rw, nosuid, nodev, noexec, sec=sys or sec=krb5.' },
    { key: 'subpaths_allowed', label: 'Narrower paths people may ask for', kind: 'lines', help: 'Optional. One folder under the export per line.' },
  ],
  mssql: [
    host,
    port(1433),
    database,
    { key: 'encrypt', label: 'Encryption', kind: 'choice', choices: ['Strict', 'Mandatory'] },
    { key: 'trust_server_certificate', label: 'Trust the server’s certificate without checking it', kind: 'bool', help: 'Leave off unless the server cannot present a checkable certificate.' },
    { key: 'read_only_intent', label: 'Connect with ApplicationIntent=ReadOnly', kind: 'bool' },
    { key: 'azure_sql', label: 'Azure SQL', kind: 'bool' },
    bundle,
  ],
  postgres: [
    host,
    port(5432),
    database,
    { key: 'sslmode', label: 'TLS mode (sslmode)', kind: 'choice', choices: ['verify-full', 'verify-ca', 'require'] },
    { key: 'target_session_attrs', label: 'Target session', kind: 'choice', choices: ['', 'any', 'read-write', 'read-only', 'primary', 'standby', 'prefer-standby'] },
    bundle,
  ],
  mysql: [host, port(3306), database, { key: 'tls_mode', label: 'TLS mode', kind: 'choice', choices: ['VERIFY_IDENTITY', 'VERIFY_CA', 'REQUIRED'] }, bundle],
  oracle: [host, port(1521), { key: 'service_name', label: 'Service name', kind: 'text', required: true }, bundle],
  odbc_generic: [
    host,
    { key: 'port', label: 'Port', kind: 'number', required: true },
    {
      key: 'driver',
      label: 'Driver',
      kind: 'choice',
      choices: ['ODBC Driver 18 for SQL Server', 'PostgreSQL Unicode', 'PostgreSQL ANSI', 'MariaDB Unicode', 'Oracle 23 ODBC driver'],
      help: 'A driver installed in the template.',
    },
    { key: 'dsn', label: 'DSN settings', kind: 'pairs', help: 'One key=value per line, such as Server=db1. Only settings the driver is known to take. Never a user name or password: those come from the broker.' },
  ],
  snowflake: [
    { key: 'account', label: 'Account', kind: 'text', required: true, placeholder: 'myorg-myaccount' },
    { key: 'warehouse', label: 'Warehouse', kind: 'text' },
    { key: 'database', label: 'Database', kind: 'text' },
    { key: 'schema', label: 'Schema', kind: 'text' },
    tokenScope,
  ],
  databricks: [
    { key: 'host', label: 'Workspace host', kind: 'text', required: true, placeholder: 'adb-1234.5.azuredatabricks.net' },
    { key: 'http_path', label: 'HTTP path', kind: 'text', required: true, placeholder: '/sql/1.0/warehouses/abc' },
    { key: 'catalog', label: 'Catalog', kind: 'text' },
    { key: 'schema', label: 'Schema', kind: 'text' },
  ],
  azure_blob: [
    { key: 'account', label: 'Storage account', kind: 'text', required: true },
    { key: 'container', label: 'Container', kind: 'text', required: true },
    { key: 'prefix', label: 'Path prefix', kind: 'text', help: 'Optional, such as curated/2026.' },
  ],
  adls: [
    { key: 'account', label: 'Storage account', kind: 'text', required: true },
    { key: 'container', label: 'File system', kind: 'text', required: true },
    { key: 'prefix', label: 'Path prefix', kind: 'text', help: 'Optional, such as curated/2026.' },
  ],
  s3: [
    { key: 'endpoint', label: 'Endpoint', kind: 'text', required: true, placeholder: 'https://minio.firm.example:9000' },
    { key: 'bucket', label: 'Bucket', kind: 'text', required: true },
    { key: 'region', label: 'Region', kind: 'text' },
    { key: 'prefix', label: 'Path prefix', kind: 'text' },
    { key: 'role_arn', label: 'Role to assume', kind: 'text', help: 'Optional. Sessions are named after the person.', placeholder: 'arn:aws:iam::123456789012:role/research-read' },
  ],
  http_api: [
    { key: 'base_urls', label: 'Base addresses', kind: 'lines', required: true, help: 'One https address per line.', placeholder: 'https://prices.firm.example/v2' },
    { key: 'auth_style', label: 'How the credential is sent', kind: 'choice', choices: ['bearer', 'header', 'none'] },
    { key: 'header', label: 'Header name', kind: 'text', help: 'Only when the credential goes in a header of its own.' },
    tokenScope,
  ],
}

/** The words for each type, as people know them. */
export const typeNames: Record<DataSourceType, string> = {
  smb: 'Windows file share (SMB)',
  nfs: 'NFS share',
  mssql: 'SQL Server',
  postgres: 'PostgreSQL',
  mysql: 'MySQL',
  oracle: 'Oracle',
  odbc_generic: 'Other ODBC database',
  snowflake: 'Snowflake',
  databricks: 'Databricks',
  azure_blob: 'Azure Blob Storage',
  adls: 'Azure Data Lake Storage',
  s3: 'S3 or MinIO',
  http_api: 'HTTP API',
}

/** The ways each type can sign in (spec §8.2), as the server allows them. */
export const authModesFor: Record<DataSourceType, DataAuthMode[]> = {
  smb: ['service', 'user_password'],
  nfs: ['service', 'anonymous'],
  mssql: ['service', 'user_password', 'entra_token'],
  postgres: ['service', 'user_password'],
  mysql: ['service', 'user_password'],
  oracle: ['service', 'user_password'],
  odbc_generic: ['service', 'user_password'],
  snowflake: ['service', 'user_password', 'entra_token'],
  databricks: ['service', 'entra_token'],
  azure_blob: ['service', 'entra_token'],
  adls: ['service', 'entra_token'],
  s3: ['service'],
  http_api: ['service', 'user_password', 'entra_token', 'anonymous'],
}

export const authModeNames: Record<DataAuthMode, string> = {
  service: 'Service account',
  user_password: 'Each person’s own sign-in',
  entra_token: 'Entra sign-in (token)',
  anonymous: 'No sign-in',
}

/** The ways a source may sign in, in words. An Entra token is nothing anybody can get without Microsoft sign-in (extension spec §38.2). */
export const authModesText = (modes: DataAuthMode[], microsoft: boolean) =>
  modes.map((m) => (m === 'entra_token' && !microsoft ? `${authModeNames[m]}: needs a Microsoft account` : authModeNames[m])).join(', ')

/** Whether nobody can use a source here, since it takes Entra tokens only. */
export const needsMicrosoft = (modes: DataAuthMode[], microsoft: boolean) => !microsoft && modes.every((m) => m === 'entra_token')

/** The warning under the sign-in ways (spec §8.2), or null without "No sign-in". */
export function anonymousWarning(modes: DataAuthMode[]): string | null {
  return modes.includes('anonymous')
    ? 'With no sign-in, the source cannot tell who is connecting. Use it only for public APIs, or exports that limit which machines may mount them.'
    : null
}

/** What the form holds: every value as typed. Config values are strings, or booleans for yes/no settings. */
export type DataSourceDraft = {
  slug: string
  name: string
  description: string
  type: DataSourceType
  environment: string
  classification: string
  config: Record<string, string | boolean>
  auth_modes: DataAuthMode[]
  secret_read: string
  secret_read_write: string
  owners: { id: string; name: string }[]
  steward: string
  discoverable: boolean
  barrier_side: string
  tags: string
  docs_url: string
  review_due: string
  owner_can_grant: boolean
  enabled: boolean
}

/** A slug from a name: lower case, words joined by dashes, at most 48 characters. */
export const slugFrom = (name: string) =>
  name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48)
    .replace(/-+$/, '')

function configDraft(type: DataSourceType, config: DataSourceConfig = {}): Record<string, string | boolean> {
  const out: Record<string, string | boolean> = {}
  for (const f of configFields[type]) {
    const v = config[f.key]
    if (f.kind === 'bool') out[f.key] = v === true
    else if (f.kind === 'lines') out[f.key] = Array.isArray(v) ? v.join('\n') : ''
    else if (f.kind === 'pairs')
      out[f.key] =
        v && typeof v === 'object'
          ? Object.entries(v as Record<string, string>)
              .map(([k, x]) => `${k}=${x}`)
              .join('\n')
          : ''
    else if (f.kind === 'choice') out[f.key] = v === undefined ? (f.choices?.[0] ?? '') : String(v)
    else out[f.key] = v === undefined ? '' : String(v)
  }
  return out
}

/** The form for a source, or for a new one owned by `me`. */
export function draftOf(s: DataSource | undefined, me: { id: string; name: string }): DataSourceDraft {
  if (!s)
    return {
      slug: '',
      name: '',
      description: '',
      type: 'postgres',
      environment: 'dev',
      classification: 'internal',
      config: configDraft('postgres'),
      auth_modes: ['service'],
      secret_read: '',
      secret_read_write: '',
      owners: [me],
      steward: '',
      discoverable: true,
      barrier_side: '',
      tags: '',
      docs_url: '',
      review_due: '',
      owner_can_grant: false,
      enabled: true,
    }
  return {
    slug: s.slug,
    name: s.name,
    description: s.description,
    type: s.type,
    environment: s.environment,
    classification: s.classification,
    config: configDraft(s.type, s.config),
    auth_modes: [...s.auth_modes],
    secret_read: s.secrets.read ?? '',
    secret_read_write: s.secrets.read_write ?? '',
    owners: s.owners.map((id) => ({ id, name: s.people?.[id] ?? id })),
    steward: s.steward ?? '',
    discoverable: s.discoverable,
    barrier_side: s.barrier_side,
    tags: s.tags.join(', '),
    docs_url: s.docs_url,
    review_due: s.review_due ? s.review_due.slice(0, 10) : '',
    owner_can_grant: s.owner_can_grant,
    enabled: s.enabled,
  }
}

/** A new type takes the type's own settings and drops sign-in ways it does not offer. */
export function withType(d: DataSourceDraft, type: DataSourceType): DataSourceDraft {
  const modes = d.auth_modes.filter((m) => authModesFor[type].includes(m))
  return { ...d, type, config: configDraft(type), auth_modes: modes.length ? modes : [authModesFor[type][0]] }
}

/** Restricted sources are hidden unless granted (spec §8.1), so choosing restricted turns discovery off. */
export function withClassification(d: DataSourceDraft, classification: string): DataSourceDraft {
  return { ...d, classification, discoverable: classification === 'restricted' ? false : d.discoverable }
}

const split = (s: string, by: RegExp) =>
  s
    .split(by)
    .map((x) => x.trim())
    .filter(Boolean)

/** The config the API takes: only the type's settings, typed, and empty ones left out so the server fills its defaults. */
export function configBody(type: DataSourceType, config: Record<string, string | boolean>): DataSourceConfig {
  const out: Record<string, unknown> = {}
  for (const f of configFields[type]) {
    const v = config[f.key]
    if (f.kind === 'bool') {
      if (v === true) out[f.key] = true
      continue
    }
    const text = typeof v === 'string' ? v.trim() : ''
    if (!text) continue
    if (f.kind === 'number') out[f.key] = Number(text)
    else if (f.kind === 'lines') out[f.key] = split(text, f.key === 'options' ? /[\n,]/ : /\n/)
    else if (f.kind === 'pairs')
      out[f.key] = Object.fromEntries(
        split(text, /\n/).map((l) => {
          const at = l.indexOf('=')
          return at < 0 ? [l, ''] : [l.slice(0, at).trim(), l.slice(at + 1).trim()]
        }),
      )
    else out[f.key] = text
  }
  return out as DataSourceConfig
}

/** The create or change body for a draft. */
export function bodyOf(d: DataSourceDraft) {
  const secrets: { read?: string; read_write?: string } = {}
  if (d.secret_read.trim()) secrets.read = d.secret_read.trim()
  if (d.secret_read_write.trim()) secrets.read_write = d.secret_read_write.trim()
  return {
    name: d.name.trim(),
    description: d.description.trim(),
    type: d.type,
    environment: d.environment,
    classification: d.classification,
    owners: d.owners.map((o) => o.id),
    ...(d.steward ? { steward: d.steward } : {}),
    config: configBody(d.type, d.config),
    auth_modes: d.auth_modes,
    secrets,
    discoverable: d.discoverable,
    barrier_side: d.barrier_side.trim(),
    tags: split(d.tags, /[\n,]/),
    docs_url: d.docs_url.trim(),
    ...(d.review_due ? { review_due: `${d.review_due}T00:00:00Z` } : {}),
    owner_can_grant: d.owner_can_grant,
    enabled: d.enabled,
  }
}

/** How a person came to hold access, in words. */
export function viaText(h: DataAccessHolder): string {
  if (h.via === 'owner_grant') return 'Granted by an owner'
  if (h.via === 'request') return h.approved_by.length ? `Request approved by ${h.approved_by.map((p) => p.name).join(' and ')}` : 'Request approved'
  return h.rule ? `Policy ${h.rule.policy}${h.rule.group ? ` through ${h.rule.group}` : ''}` : 'A policy'
}

const units = ['B', 'KB', 'MB', 'GB', 'TB']

/** Bytes as people read them: 1.5 GB. */
export function bytesText(n: number | undefined): string {
  if (!n) return 'None'
  let v = n
  let u = 0
  while (v >= 1000 && u < units.length - 1) {
    v /= 1000
    u++
  }
  return `${v.toLocaleString(undefined, { maximumFractionDigits: v < 10 && u > 0 ? 1 : 0 })} ${units[u]}`
}

export type ReportFilters = { owner: string; classification: string; environment: string }

/** The report's address with only the filters that are set; `csv` asks for the same rows as a file. */
export function reportPath(f: ReportFilters, csv = false): string {
  const q = new URLSearchParams()
  for (const k of ['owner', 'classification', 'environment'] as const) if (f[k]) q.set(k, f[k])
  if (csv) q.set('format', 'csv')
  const s = q.toString()
  return '/api/admin/data-access-report' + (s ? `?${s}` : '')
}

/** The report's rows, which come by source then person, as one group per source. */
export function reportBySource(rows: DataAccessReportRow[]): { source: DataAccessReportRow['source']; holders: DataAccessHolder[] }[] {
  const groups: { source: DataAccessReportRow['source']; holders: DataAccessHolder[] }[] = []
  for (const r of rows) {
    const last = groups[groups.length - 1]
    if (last?.source.slug === r.source.slug) last.holders.push(r.holder)
    else groups.push({ source: r.source, holders: [r.holder] })
  }
  return groups
}
