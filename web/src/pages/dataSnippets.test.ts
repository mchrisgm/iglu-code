import { describe, expect, it } from 'vitest'
import { snippets } from './dataSnippets'

const labels = (type: string, auth = 'service') => snippets(type, 'trades-uat', auth).map((s) => s.label)

describe('snippets', () => {
  it('offers each type its own ways in', () => {
    expect(labels('mssql')).toEqual(['Python (pyodbc)', 'Python (SQLAlchemy)', 'Python (pandas read_sql)', 'R (DBI/odbc)', 'Command line (sqlcmd)'])
    expect(labels('postgres')).toEqual(['Python (psycopg)', 'Python (SQLAlchemy)', 'Python (pandas read_sql)', 'R (DBI/odbc)', 'Command line (psql)'])
    expect(labels('mysql')).toContain('Command line (mysql)')
    expect(labels('odbc_generic')).toEqual(['Python (pyodbc)', 'R (DBI/odbc)'])
    expect(labels('oracle')).toEqual(['Python (oracledb)'])
    expect(labels('snowflake')).toEqual(['Python (snowflake connector)'])
    expect(labels('databricks')).toEqual(['Python (databricks connector)'])
    expect(labels('s3')).toEqual(['Python (boto3)'])
    expect(labels('azure_blob')).toEqual(['Python (azure-storage-blob)'])
    expect(labels('adls')).toEqual(['Python (azure-storage-blob)'])
    expect(labels('http_api')).toEqual(['Command line (curl)'])
    expect(labels('smb')).toEqual(['Command line (ls)'])
    expect(labels('nfs')).toEqual(['Command line (ls)'])
  })
  it('names the source as the igloo knows it', () => {
    expect(snippets('postgres', 'trades-uat', 'service')[3].code).toContain('cred$IGLU_DATA_TRADES_UAT_PASSWORD')
    expect(snippets('mssql', 'trades-uat', 'service')[4].code).toBe('iglu-data env trades-uat -- sqlcmd -S "$IGLU_DATA_TRADES_UAT_HOST,$IGLU_DATA_TRADES_UAT_PORT" -d "$IGLU_DATA_TRADES_UAT_DATABASE"')
  })
  it('offers nothing needing a password to a token sign-in', () => {
    expect(labels('mssql', 'entra_token')).toEqual(['Python (pyodbc)', 'Python (SQLAlchemy)', 'Python (pandas read_sql)'])
    expect(snippets('adls', 'lake', 'entra_token')[0].code).toContain('AccessToken(cred["IGLU_DATA_LAKE_TOKEN"]')
  })
})
