package agent

import (
	"context"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestApplyDataWritesConnectionFilesAndRemovesThemWhenDetached(t *testing.T) {
	root := t.TempDir()
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join(root, p)) //nolint:gosec // a file under the test's own temp folder
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if err := os.MkdirAll(filepath.Join(root, "home/dev"), 0o750); err != nil {
		t.Fatal(err)
	}
	// The template's own MySQL settings are not the agent's to remove.
	own := filepath.Join(root, mysqlConfDir, "template.cnf")
	if err := os.MkdirAll(filepath.Dir(own), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("[client]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The PostgreSQL driver is installed and registered; SQL Server's is installed only.
	for p, body := range map[string]string{odbcinstINI: "[PostgreSQL Unicode]\nDriver = /usr/lib/x86_64-linux-gnu/odbc/psqlodbcw.so\n",
		"/opt/microsoft/msodbcsql18/lib64/libmsodbcsql-18.5.so.1.1": "elf"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	sources := []agentapi.DataSource{
		{Slug: "sales-dw", Name: "Sales warehouse", Type: "mssql", Environment: "prod", Classification: "confidential", Mode: "read", AuthMode: "entra_token",
			Host: "sql01.firm.example", Port: 1433, Database: "Sales", Settings: map[string]string{"encrypt": "Strict"}},
		{Slug: "risk", Name: "Risk", Type: "postgres", Environment: "uat", Classification: "internal", Mode: "read_write", AuthMode: "user_password",
			Host: "pg.firm.example", Port: 5432, Database: "risk"},
		{Slug: "crm", Name: "CRM", Type: "mysql", Environment: "dev", Classification: "internal", Mode: "read", AuthMode: "service",
			Host: "my.firm.example", Port: 3306, Database: "crm", Settings: map[string]string{"tls_mode": "VERIFY_IDENTITY"}},
		{Slug: "lake", Name: "Lake", Type: "s3", Environment: "prod", Classification: "internal", Mode: "read", AuthMode: "service",
			Settings: map[string]string{"bucket": "lake", "region": "eu-west-2"}},
		{Slug: "prices", Name: "Prices", Type: "http_api", Environment: "prod", Classification: "public", Mode: "read", AuthMode: "anonymous",
			URLs: []string{"https://prices.firm.example/v1"}},
	}
	if err := writeData(root, sources); err != nil {
		t.Fatal(err)
	}

	odbc := read(odbcINI)
	for _, want := range []string{"[IGLU_SALES_DW]", "Driver = ODBC Driver 18 for SQL Server", "Server = tcp:sql01.firm.example,1433",
		"Encrypt = strict", "ApplicationIntent = ReadOnly", "[IGLU_RISK]", "SSLmode = verify-full\npqopt = sslrootcert=/etc/ssl/certs/ca-certificates.crt\n",
		"DATABASE = crm\nFORCETLS = 1\nSSLCA = /etc/ssl/certs/ca-certificates.crt\nSSLVERIFY = 1\n"} {
		if !strings.Contains(odbc, want) {
			t.Errorf("odbc.ini lacks %q:\n%s", want, odbc)
		}
	}
	if inst := read(odbcinstINI); strings.Count(inst, "[PostgreSQL Unicode]") != 1 ||
		!strings.Contains(inst, "[ODBC Driver 18 for SQL Server]\nDescription = ODBC Driver 18 for SQL Server, added by iglu-agent\nDriver = /opt/microsoft/msodbcsql18/lib64/libmsodbcsql-18.5.so.1.1\n") ||
		strings.Contains(inst, "MariaDB") {
		t.Errorf("odbcinst.ini:\n%s", inst)
	}
	if pg := read(pgService); !strings.Contains(pg, "[risk]\nhost=pg.firm.example\nport=5432\ndbname=risk\nsslmode=verify-full\nsslrootcert=/etc/ssl/certs/ca-certificates.crt\n") {
		t.Errorf("pg_service.conf:\n%s", pg)
	}
	if cnf := read(filepath.Join(mysqlConfDir, "iglu-crm.cnf")); !strings.Contains(cnf, "[client-iglu-crm]\nhost=my.firm.example\nport=3306\ndatabase=crm\nssl-ca=/etc/ssl/certs/ca-certificates.crt\nssl-verify-server-cert=1\n") {
		t.Errorf("iglu-crm.cnf:\n%s", cnf)
	}
	if aws := read(awsConfig); !strings.Contains(aws, "[profile iglu-lake]\ncredential_process = /usr/local/bin/iglu-data aws-credentials lake\nregion = eu-west-2\n") {
		t.Errorf("aws-config:\n%s", aws)
	}
	env := read(dataProfile)
	for _, want := range []string{"export IGLU_DATA_SALES_DW_DSN='IGLU_SALES_DW'", "export IGLU_DATA_RISK_MODE='read_write'", "export IGLU_DATA_RISK_TYPE='postgres'",
		"export IGLU_DATA_CRM_TLS_MODE='VERIFY_IDENTITY'", "export IGLU_DATA_LAKE_BUCKET='lake'", "export IGLU_DATA_PRICES_URL='https://prices.firm.example/v1'", "export PGSERVICEFILE="} {
		if !strings.Contains(env, want) {
			t.Errorf("iglu-data.sh lacks %q:\n%s", want, env)
		}
	}
	md := read(dataReadme)
	for _, want := range []string{"## Sales warehouse (`sales-dw`)", "**PROD · confidential**", "as you, with your Microsoft sign-in",
		"The source sees Iglu's service account", "psql service=risk"} {
		if !strings.Contains(md, want) {
			t.Errorf("README lacks %q", want)
		}
	}
	if strings.Contains(md+env+odbc, "password=") {
		t.Error("a data file carries a credential")
	}

	// The helpers' credential cache is dev's alone.
	if fi, err := os.Stat(filepath.Join(root, dataCache)); err != nil || fi.Mode().Perm() != 0o700 || !fi.IsDir() {
		t.Fatalf("credential cache %v, %v", fi, err)
	}
	for _, slug := range []string{"crm", "risk"} {
		if err := os.WriteFile(filepath.Join(root, dataCache, slug+".env"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Detaching the MySQL source removes its file and cached credential;
	// detaching all removes the rest.
	if err := writeData(root, sources[:2]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, dataCache, "crm.env")); !os.IsNotExist(err) {
		t.Error("the detached source's cached credential stayed")
	}
	if _, err := os.Stat(filepath.Join(root, dataCache, "risk.env")); err != nil {
		t.Error("an attached source's cached credential was removed")
	}
	if _, err := os.Stat(filepath.Join(root, mysqlConfDir, "iglu-crm.cnf")); !os.IsNotExist(err) {
		t.Error("the detached source's MySQL file stayed")
	}
	if err := writeData(root, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{odbcINI, pgService, awsConfig, dataProfile, dataReadme, dataCache + "/risk.env"} {
		if _, err := os.Stat(filepath.Join(root, p)); !os.IsNotExist(err) {
			t.Errorf("%s stayed with nothing attached", p)
		}
	}
	if _, err := os.Stat(own); err != nil {
		t.Error("the template's MySQL settings were removed")
	}
	if !strings.Contains(read(odbcinstINI), "ODBC Driver 18") {
		t.Error("a driver entry was removed")
	}
}

func TestApplyDataLinksEachDriveIntoTheHome(t *testing.T) {
	root := t.TempDir()
	drives := filepath.Join(root, devHome, "drives")
	if err := os.MkdirAll(drives, 0o750); err != nil {
		t.Fatal(err)
	}
	// What the person put there themselves is left alone.
	if err := os.Symlink("/srv/mine", filepath.Join(drives, "mine")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(drives, "taken"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	drive := func(slug string) agentapi.DataSource {
		return agentapi.DataSource{Slug: slug, Type: "smb", Mode: "read"}
	}
	links := func() map[string]string {
		entries, err := os.ReadDir(drives)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, e := range entries {
			got[e.Name()], _ = os.Readlink(filepath.Join(drives, e.Name()))
		}
		return got
	}
	if err := writeData(root, []agentapi.DataSource{drive("research"), drive("taken")}); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"research": "/mnt/drives/research", "mine": "/srv/mine", "taken": ""}
	if got := links(); !maps.Equal(got, want) {
		t.Errorf("links %q", got)
	}
	if err := writeData(root, nil); err != nil {
		t.Fatal(err)
	}
	delete(want, "research")
	if got := links(); !maps.Equal(got, want) {
		t.Errorf("after detach %q", got)
	}
}

func TestApplyDataRefusesValuesThatBreakOutOfTheFiles(t *testing.T) {
	good := agentapi.DataSource{Slug: "risk", Name: "Risk", Type: "postgres", Environment: "uat", Classification: "internal", Mode: "read", AuthMode: "service", Host: "pg.firm.example", Port: 5432}
	if p := good.Problem(); p != "" {
		t.Fatal(p)
	}
	bad := map[string]func(*agentapi.DataSource){
		"slug":      func(s *agentapi.DataSource) { s.Slug = "../etc" },
		"type":      func(s *agentapi.DataSource) { s.Type = "shell" },
		"host":      func(s *agentapi.DataSource) { s.Host = "pg;rm -rf" },
		"name":      func(s *agentapi.DataSource) { s.Name = "x'\nexport PATH=/tmp" },
		"database":  func(s *agentapi.DataSource) { s.Database = "a'b" },
		"setting":   func(s *agentapi.DataSource) { s.Settings = map[string]string{"sslmode": "require\n[evil]"} },
		"key":       func(s *agentapi.DataSource) { s.Settings = map[string]string{"a b": "x"} },
		"url":       func(s *agentapi.DataSource) { s.URLs = []string{"file:///etc/passwd"} },
		"mode":      func(s *agentapi.DataSource) { s.Mode = "read'" },
		"port":      func(s *agentapi.DataSource) { s.Port = 70000 },
		"backslash": func(s *agentapi.DataSource) { s.Name = `a\` },
	}
	for name, change := range bad {
		s := good
		change(&s)
		if s.Problem() == "" {
			t.Errorf("%s: accepted", name)
		}
	}

	addr, pin, _ := serve(t, netip.MustParseAddr("127.0.0.1"))
	c := agentapi.NewClient(addr, pin, control)
	s := good
	s.Host = "pg;id"
	if err := c.ApplyData(context.Background(), agentapi.Data{Sources: []agentapi.DataSource{s}}); err == nil {
		t.Error("the agent wrote a source with a bad host")
	}
	if err := c.ApplyData(context.Background(), agentapi.Data{}); err != nil { // nothing attached: nothing to write
		t.Error(err)
	}
}
