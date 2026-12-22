package datasources

import (
	"slices"
	"strings"
	"testing"
)

func TestEachSourceTypeOffersItsOwnWaysIn(t *testing.T) {
	db := func(driver, cli string) []string {
		return []string{"Python (" + driver + ")", "Python (SQLAlchemy)", "Python (pandas read_sql)", "R (DBI/odbc)", "Command line (" + cli + ")"}
	}
	for _, c := range []struct {
		typ, auth string
		want      []string
	}{
		{"mssql", "service", db("pyodbc", "sqlcmd")},
		{"postgres", "service", db("psycopg", "psql")},
		{"mysql", "service", db("PyMySQL", "mysql")},
		{"mssql", "entra_token", []string{"Python (pyodbc)", "Python (SQLAlchemy)", "Python (pandas read_sql)"}},
		{"odbc_generic", "service", []string{"Python (pyodbc)", "R (DBI/odbc)"}},
		{"odbc_generic", "entra_token", []string{"Python (pyodbc)"}},
		{"oracle", "service", []string{"Python (oracledb)"}},
		{"snowflake", "service", []string{"Python (snowflake connector)"}},
		{"databricks", "service", []string{"Python (databricks connector)"}},
		{"s3", "service", []string{"Python (boto3)"}},
		{"azure_blob", "service", []string{"Python (azure-storage-blob)"}},
		{"adls", "service", []string{"Python (azure-storage-blob)"}},
		{"http_api", "service", []string{"Command line (curl)"}},
		{"smb", "service", []string{"Command line (ls)"}},
		{"nfs", "service", []string{"Command line (ls)"}},
		{"", "service", nil},
	} {
		var got []string
		for _, s := range Snippets(c.typ, "trades-uat", c.auth) {
			got = append(got, s.Label)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s %s = %q", c.typ, c.auth, got)
		}
	}
	if got := Snippets("postgres", "trades-uat", "service")[3].Code; !strings.Contains(got, "cred$IGLU_DATA_TRADES_UAT_PASSWORD") {
		t.Errorf("R: %s", got)
	}
	want := `iglu-data env trades-uat -- sqlcmd -S "$IGLU_DATA_TRADES_UAT_HOST,$IGLU_DATA_TRADES_UAT_PORT" -d "$IGLU_DATA_TRADES_UAT_DATABASE"`
	if got := Snippets("mssql", "trades-uat", "service")[4].Code; got != want {
		t.Errorf("sqlcmd: %s", got)
	}
	if got := Snippets("adls", "lake", "entra_token")[0].Code; !strings.Contains(got, `AccessToken(cred["IGLU_DATA_LAKE_TOKEN"]`) {
		t.Errorf("adls: %s", got)
	}
}
