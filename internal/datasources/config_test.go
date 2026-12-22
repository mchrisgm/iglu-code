package datasources

import (
	"net/netip"
	"slices"
	"testing"
)

func TestEachTypeIsCheckedAndSaysWhereItConnects(t *testing.T) {
	ok := []struct {
		typ  string
		c    Config
		want []Target
	}{
		{"smb", Config{UNC: `\\files01.firm.example\research\shared`, SubpathsAllowed: []string{`\Quant`}}, []Target{{Host: "files01.firm.example", Port: 445}}},
		{"nfs", Config{Server: "10.20.0.5", Export: "/exports/research", Options: []string{"ro", "nosuid"}}, []Target{{Host: "10.20.0.5", Port: 2049}}},
		{"mssql", Config{Host: "sql01.firm.example", Database: "Trades"}, []Target{{Host: "sql01.firm.example", Port: 1433}}},
		{"postgres", Config{Host: "10.30.1.9", Port: 6432, Database: "risk"}, []Target{{Host: "10.30.1.9", Port: 6432}}},
		{"oracle", Config{Host: "ora.firm.example", ServiceName: "LEDGER"}, []Target{{Host: "ora.firm.example", Port: 1521}}},
		{"odbc_generic", Config{Host: "kdb.firm.example", Port: 5001, Driver: "ODBC Driver 18 for SQL Server", DSN: map[string]string{"Server": "kdb.firm.example,5001", "encrypt": "yes"}}, []Target{{Host: "kdb.firm.example", Port: 5001}}},
		{"snowflake", Config{Account: "Firm-Prod"}, []Target{{Host: "firm-prod.snowflakecomputing.com", Port: 443, Proxied: true}}},
		{"adls", Config{Account: "firmlake", Container: "curated"}, []Target{{Host: "firmlake.dfs.core.windows.net", Port: 443, Proxied: true}}},
		{"s3", Config{Endpoint: "https://minio.firm.example:9000", Bucket: "research"}, []Target{{Host: "minio.firm.example", Port: 9000}}},
		{"http_api", Config{BaseURLs: []string{"https://api.vendor.example/v1", "https://api.vendor.example/v2"}}, []Target{{Host: "api.vendor.example", Port: 443, Proxied: true}}},
	}
	for _, tc := range ok {
		c := tc.c
		got, p := check(tc.typ, &c)
		if p != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, %v; want %v", tc.typ, got, p, tc.want)
		}
	}

	// Defaults are the secure choice.
	smb := Config{UNC: `\\f\s`}
	pg := Config{Host: "h", Database: "d"}
	ms := Config{Host: "h", Database: "d"}
	for typ, c := range map[string]*Config{"smb": &smb, "postgres": &pg, "mssql": &ms} {
		if _, p := check(typ, c); p != nil {
			t.Fatalf("%s: %v", typ, p)
		}
	}
	if smb.MinDialect != "3.1.1" || pg.SSLMode != "verify-full" || ms.Encrypt != "Strict" {
		t.Errorf("defaults: smb %q, postgres %q, mssql %q", smb.MinDialect, pg.SSLMode, ms.Encrypt)
	}

	bad := []struct {
		typ, field string
		c          Config
	}{
		{"smb", "config.unc", Config{UNC: `\\files01\research\..\hr`}},
		{"smb", "config.unc", Config{UNC: `\\files01\re,search`}}, // a comma would add mount options
		{"smb", "config.min_dialect", Config{UNC: `\\f\s`, MinDialect: "2.1"}},
		{"nfs", "config.options", Config{Server: "f", Export: "/e", Options: []string{"exec"}}},
		{"mssql", "config.encrypt", Config{Host: "h", Database: "d", Encrypt: "Optional"}},
		{"postgres", "config.sslmode", Config{Host: "h", Database: "d", SSLMode: "disable"}},
		{"odbc_generic", "config.dsn", Config{Host: "h", Port: 1, Driver: "PostgreSQL Unicode", DSN: map[string]string{"PWD": "hunter2"}}},
		{"odbc_generic", "config.driver", Config{Host: "h", Port: 1, Driver: "KDB ODBC"}},
		{"odbc_generic", "config.dsn", Config{Host: "h", Port: 1, Driver: "PostgreSQL Unicode", DSN: map[string]string{"ConnSettings": "set role admin"}}},
		{"odbc_generic", "config.dsn", Config{Host: "h", Port: 1, Driver: "MariaDB Unicode", DSN: map[string]string{"Encrypt": "yes"}}}, // another driver's key
		{"s3", "config.endpoint", Config{Endpoint: "http://minio:9000", Bucket: "b"}},
		{"http_api", "config.base_urls", Config{BaseURLs: []string{"https://me:pw@api.example"}}}, //nolint:gosec // G101: a refused address, no secret
		{"mysql", "config.host", Config{Host: "db; rm -rf /", Database: "d"}},
	}
	for _, tc := range bad {
		c := tc.c
		if _, p := check(tc.typ, &c); p == nil || p.Field != tc.field {
			t.Errorf("%s %+v: %v, want a problem on %s", tc.typ, tc.c, p, tc.field)
		}
	}
}

func TestDirectTargetsMustBeInsideTheDataNetworks(t *testing.T) {
	allowed := []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}
	targets := []Target{
		{Host: "10.20.3.4", Port: 1433},
		{Host: "10.99.0.1", Port: 5432},
		{Host: "sql.firm.example", Port: 1433},       // checked when resolved
		{Host: "52.1.2.3", Port: 443, Proxied: true}, // the egress proxy's business
	}
	if got := Outside(targets, allowed); !slices.Equal(got, []string{"10.99.0.1:5432"}) {
		t.Errorf("Outside = %v", got)
	}
	if got := Outside(targets[:1], nil); len(got) != 1 {
		t.Errorf("no networks should allow nothing: %v", got)
	}
}

func TestOnlyTheTypesOwnSettingsAreKept(t *testing.T) {
	c := Config{Host: "trades.db.firm.example", Database: "trades", UNC: `\\x\y`, NFSVersion: "4.2", Bucket: "b", DSN: map[string]string{"A": "b"}}
	if _, p := check("postgres", &c); p != nil {
		t.Fatal(p)
	}
	want := Config{Host: "trades.db.firm.example", Port: 5432, Database: "trades", SSLMode: "verify-full"}
	if got := keep("postgres", c); got.UNC != "" || got.NFSVersion != "" || got.Bucket != "" || got.DSN != nil || got.Host != want.Host || got.Port != 5432 || got.SSLMode != want.SSLMode {
		t.Errorf("kept %+v", got)
	}
	for typ, c := range map[string]Config{
		"snowflake":  {Account: "firm-prod", Schema: "a;b"},
		"databricks": {Host: "adb.example", HTTPPath: "/sql/1.0/warehouses/x", Catalog: "c d"},
		"adls":       {Account: "firmlake", Container: "curated", Prefix: "../up"},
		"s3":         {Endpoint: "https://minio.firm.example", Bucket: "r", Region: "eu west"},
	} {
		if _, p := check(typ, &c); p == nil {
			t.Errorf("%s: %+v accepted", typ, c)
		}
	}
}
