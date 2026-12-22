/** One way to use an attached source, ready to paste (spec §8.4). */
export type Snippet = { label: string; code: string }

/**
 * The snippets for a source of this type. Every one signs in through
 * iglu_data or the iglu-data helper, so none holds a secret. A source that
 * signs in with a Microsoft token has no password, so the ways that need one
 * are left out.
 */
export function snippets(type: string, slug: string, authMode: string): Snippet[] {
  const name = slug.toUpperCase().replace(/-/g, '_')
  const env = (v: string) => `IGLU_DATA_${name}_${v}`
  const token = authMode === 'entra_token'
  const py = (label: string, ...lines: string[]): Snippet => ({ label: `Python (${label})`, code: lines.join('\n') })
  const connect = (label: string) =>
    py(label, 'import iglu_data', '', `conn = iglu_data.connect("${slug}")`, 'cursor = conn.cursor()', 'cursor.execute("SELECT 1")', 'print(cursor.fetchone())')
  const alchemy = py('SQLAlchemy', 'import iglu_data', 'import sqlalchemy', '', `engine = iglu_data.engine("${slug}")`, 'with engine.connect() as conn:', '    print(conn.execute(sqlalchemy.text("SELECT 1")).fetchone())')
  const pandas = py('pandas read_sql', 'import iglu_data', '', `df = iglu_data.read("${slug}", "SELECT 1")  # pandas.read_sql`)
  const r: Snippet = {
    label: 'R (DBI/odbc)',
    code: [
      `cred <- jsonlite::fromJSON(paste(system2("iglu-data", c("get", "${slug}"), stdout = TRUE), collapse = "\\n"))`,
      `con <- DBI::dbConnect(odbc::odbc(), dsn = "IGLU_${name}",`,
      `                      uid = cred$${env('USER')}, pwd = cred$${env('PASSWORD')})`,
      'DBI::dbGetQuery(con, "SELECT 1")',
    ].join('\n'),
  }
  const cli = (label: string, command: string): Snippet => ({ label: `Command line (${label})`, code: `iglu-data env ${slug} -- ${command}` })
  const database = (driver: string, command: Snippet) => [connect(driver), alchemy, pandas, ...(token ? [] : [r, command])]
  switch (type) {
    case 'mssql':
      return database('pyodbc', cli('sqlcmd', `sqlcmd -S "$${env('HOST')},$${env('PORT')}" -d "$${env('DATABASE')}"`))
    case 'postgres':
      return database('psycopg', cli('psql', `psql service=${slug}`))
    case 'mysql':
      // The user name is only in the helper's environment, so a shell there reads it.
      return database('PyMySQL', cli('mysql', `sh -c 'mysql --defaults-group-suffix=-iglu-${slug} -u "$${env('USER')}"'`))
    case 'odbc_generic':
      return token ? [connect('pyodbc')] : [connect('pyodbc'), r]
    case 'oracle':
      return [
        py('oracledb', 'import iglu_data', 'import oracledb', '', `cred = iglu_data.credential("${slug}")`, `conn = oracledb.connect(user=cred["${env('USER')}"], password=cred["${env('PASSWORD')}"], dsn="IGLU_${name}")`),
      ]
    case 'snowflake':
    case 'databricks':
      return [connect(`${type} connector`)]
    case 's3':
      return [py('boto3', 'import boto3', '', `s3 = boto3.Session(profile_name="iglu-${slug}").client("s3")`)]
    case 'azure_blob':
    case 'adls':
      return [
        py(
          'azure-storage-blob',
          'import json',
          '',
          'import iglu_data',
          ...(token ? ['from azure.core.credentials import AccessToken'] : []),
          'from azure.storage.blob import ContainerClient',
          '',
          `with open(iglu_data.settings("${slug}")["config"]) as f:`,
          '    conf = json.load(f)',
          `cred = iglu_data.credential("${slug}")`,
          ...(token
            ? ['', 'class Token:', '    def get_token(self, *scopes, **kwargs):', `        return AccessToken(cred["${env('TOKEN')}"], 2**31)`, '', 'credential = Token()']
            : [`credential = cred.get("${env('TOKEN')}") or cred.get("${env('PASSWORD')}")`]),
          'url = conf.get("endpoint") or f"https://{conf[\'account\']}.blob.core.windows.net"',
          'container = ContainerClient(url, conf["container"], credential=credential)',
          'print([blob.name for blob in container.list_blobs()][:10])',
        ),
      ]
    case 'http_api':
      return [cli('curl', `sh -c 'curl -H "Authorization: Bearer $${env('TOKEN')}" "$${env('URL')}"'`)]
    case 'smb':
    case 'nfs':
      return [{ label: 'Command line (ls)', code: `ls /mnt/drives/${slug}` }]
    default:
      return []
  }
}
