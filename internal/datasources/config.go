// Package datasources keeps the firm's data source catalogue (spec §8.1) and
// works out where each source lives on the network.
package datasources

import (
	"fmt"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Types are the kinds of data source Iglu can deliver (§8.1).
var Types = []string{"smb", "nfs", "mssql", "postgres", "mysql", "oracle", "odbc_generic",
	"snowflake", "databricks", "azure_blob", "adls", "s3", "http_api"}

// AuthModes are how a source's connections authenticate (§8.2). Kerberos is
// not implemented (§8.2), so it is not offered.
var AuthModes = []string{"service", "user_password", "entra_token", "anonymous"}

// modesFor is which authentication modes make sense for each type (§8.2):
// Entra tokens only where Microsoft issues them, anonymous only for APIs and
// NFS with export-level controls.
var modesFor = map[string][]string{
	"smb":          {"service", "user_password"},
	"nfs":          {"service", "anonymous"},
	"mssql":        {"service", "user_password", "entra_token"},
	"postgres":     {"service", "user_password"},
	"mysql":        {"service", "user_password"},
	"oracle":       {"service", "user_password"},
	"odbc_generic": {"service", "user_password"},
	"snowflake":    {"service", "user_password", "entra_token"},
	"databricks":   {"service", "entra_token"},
	"azure_blob":   {"service", "entra_token"},
	"adls":         {"service", "entra_token"},
	"s3":           {"service"},
	"http_api":     {"service", "user_password", "entra_token", "anonymous"},
}

// Config is a source's type-specific settings (§8.1). One struct holds every
// type's fields; check keeps only those its type uses.
type Config struct {
	// smb
	UNC             string   `json:"unc,omitempty"`
	Domain          string   `json:"domain,omitempty"`
	MinDialect      string   `json:"min_dialect,omitempty"` // 3.0, 3.02 or 3.1.1
	Seal            bool     `json:"seal,omitempty"`
	DFS             bool     `json:"dfs,omitempty"`
	SubpathsAllowed []string `json:"subpaths_allowed,omitempty"` // smb and nfs
	// nfs
	Server     string   `json:"server,omitempty"`
	Export     string   `json:"export,omitempty"`
	NFSVersion string   `json:"nfs_version,omitempty"` // 4.1 or 4.2
	Options    []string `json:"options,omitempty"`
	// databases
	Host               string            `json:"host,omitempty"`
	Port               int               `json:"port,omitempty"`
	Database           string            `json:"database,omitempty"`
	Encrypt            string            `json:"encrypt,omitempty"` // mssql: Strict or Mandatory
	TrustServerCert    bool              `json:"trust_server_certificate,omitempty"`
	ReadOnlyIntent     bool              `json:"read_only_intent,omitempty"`
	AzureSQL           bool              `json:"azure_sql,omitempty"`
	CABundle           string            `json:"ca_bundle,omitempty"` // a CA bundle id (§9.1)
	SSLMode            string            `json:"sslmode,omitempty"`   // postgres
	TargetSessionAttrs string            `json:"target_session_attrs,omitempty"`
	TLSMode            string            `json:"tls_mode,omitempty"` // mysql
	ServiceName        string            `json:"service_name,omitempty"`
	Driver             string            `json:"driver,omitempty"` // odbc_generic
	DSN                map[string]string `json:"dsn,omitempty"`
	// warehouses, storage and APIs
	Account   string   `json:"account,omitempty"`
	Warehouse string   `json:"warehouse,omitempty"`
	Catalog   string   `json:"catalog,omitempty"`
	Schema    string   `json:"schema,omitempty"`
	HTTPPath  string   `json:"http_path,omitempty"`
	Container string   `json:"container,omitempty"`
	Prefix    string   `json:"prefix,omitempty"`
	Endpoint  string   `json:"endpoint,omitempty"`
	Bucket    string   `json:"bucket,omitempty"`
	Region    string   `json:"region,omitempty"`
	RoleARN   string   `json:"role_arn,omitempty"`
	BaseURLs  []string `json:"base_urls,omitempty"`
	AuthStyle string   `json:"auth_style,omitempty"` // http_api: bearer, header or none
	Header    string   `json:"header,omitempty"`
	// TokenScope is the Entra scope an entra_token is asked for, where it
	// depends on the firm (Snowflake's External OAuth app, an API's app).
	TokenScope string `json:"token_scope,omitempty"`
}

// Target is one place a source's connections go.
type Target struct {
	Host string `json:"host"` // a name or an address
	Port int    `json:"port"`
	// Proxied targets are HTTPS through the egress proxy (§7), not firewall
	// rules, so DATA_ALLOWED_CIDRS does not apply to them.
	Proxied bool `json:"proxied"`
}

var (
	hostname   = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	plainName  = regexp.MustCompile(`^[A-Za-z0-9_.$-]{1,128}$`)
	dsnKey     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	headerName = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	account    = regexp.MustCompile(`^[a-z0-9]{3,24}$`) // an Azure storage account
	// shareSeg is one part of a UNC path: no slashes, colons or the characters
	// mount options and shells care about.
	shareSeg  = regexp.MustCompile(`^[^\\/:*?"<>|,\s\x00-\x1f]{1,80}$`)
	nfsExport = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+/?$`)
)

// DSN keys each ODBC driver may be given (spec §8.1), in lower case. None of
// them carries a credential or runs a statement.
var (
	mssqlKeys    = []string{"server", "database", "encrypt", "trustservercertificate", "hostnameincertificate", "applicationintent", "multisubnetfailover", "app"}
	postgresKeys = []string{"servername", "port", "database", "sslmode", "protocol", "readonly", "usedeclarefetch", "fetch"}
	mariadbKeys  = []string{"server", "port", "database", "charset", "sslca", "sslverify", "forcetls", "tlsversion", "tcpip"}
	driverKeys   = map[string][]string{
		"ODBC Driver 18 for SQL Server": mssqlKeys,
		"PostgreSQL Unicode":            postgresKeys,
		"PostgreSQL ANSI":               postgresKeys,
		"MariaDB Unicode":               mariadbKeys,
		"Oracle 23 ODBC driver":         {"dbq", "servername", "fetchbuffersize"},
	}
)

// nfsOptions is §8.1's allowlist.
var nfsOptions = []string{"ro", "rw", "nosuid", "nodev", "noexec", "sec=sys", "sec=krb5"}

// prefixPath is a path inside a container or bucket.
var prefixPath = regexp.MustCompile(`^[A-Za-z0-9_.=/-]*$`)

// keep returns only typ's own settings from a checked c, so a field another
// type uses never reaches an igloo's files.
func keep(typ string, c Config) Config {
	switch typ {
	case "smb":
		return Config{UNC: c.UNC, Domain: c.Domain, MinDialect: c.MinDialect, Seal: c.Seal, DFS: c.DFS, SubpathsAllowed: c.SubpathsAllowed}
	case "nfs":
		return Config{Server: c.Server, Export: c.Export, NFSVersion: c.NFSVersion, Options: c.Options, SubpathsAllowed: c.SubpathsAllowed}
	case "mssql":
		return Config{Host: c.Host, Port: c.Port, Database: c.Database, CABundle: c.CABundle, Encrypt: c.Encrypt,
			TrustServerCert: c.TrustServerCert, ReadOnlyIntent: c.ReadOnlyIntent, AzureSQL: c.AzureSQL}
	case "postgres":
		return Config{Host: c.Host, Port: c.Port, Database: c.Database, CABundle: c.CABundle, SSLMode: c.SSLMode, TargetSessionAttrs: c.TargetSessionAttrs}
	case "mysql":
		return Config{Host: c.Host, Port: c.Port, Database: c.Database, CABundle: c.CABundle, TLSMode: c.TLSMode}
	case "oracle":
		return Config{Host: c.Host, Port: c.Port, CABundle: c.CABundle, ServiceName: c.ServiceName}
	case "odbc_generic":
		return Config{Host: c.Host, Port: c.Port, Driver: c.Driver, DSN: c.DSN}
	case "snowflake":
		return Config{Account: c.Account, Warehouse: c.Warehouse, Database: c.Database, Schema: c.Schema, TokenScope: c.TokenScope}
	case "databricks":
		return Config{Host: c.Host, HTTPPath: c.HTTPPath, Catalog: c.Catalog, Schema: c.Schema}
	case "azure_blob", "adls":
		return Config{Account: c.Account, Container: c.Container, Prefix: c.Prefix}
	case "s3":
		return Config{Endpoint: c.Endpoint, Bucket: c.Bucket, Region: c.Region, Prefix: c.Prefix, RoleARN: c.RoleARN}
	case "http_api":
		return Config{BaseURLs: c.BaseURLs, AuthStyle: c.AuthStyle, Header: c.Header, TokenScope: c.TokenScope}
	}
	return Config{}
}

// entraScopes are the Entra scopes of the resources Microsoft names for
// everyone: Azure SQL, Azure Storage and Azure Databricks (its documented
// application ID). Snowflake and APIs take the source's token_scope.
var entraScopes = map[string]string{
	"mssql":      "https://database.windows.net/.default",
	"azure_blob": "https://storage.azure.com/.default",
	"adls":       "https://storage.azure.com/.default",
	"databricks": "2ff814a6-3304-4ab8-85cb-cd0e6f879c1d/.default",
}

// EntraScope is the scope the broker asks Microsoft for, for src.
func EntraScope(src Source) string {
	if s, ok := entraScopes[src.Type]; ok {
		return s
	}
	return src.Config.TokenScope
}

var tokenScope = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{2,199}$`)

// defaultPorts fill in a port left out.
var defaultPorts = map[string]int{"mssql": 1433, "postgres": 5432, "mysql": 3306, "oracle": 1521}

// check validates c for typ, fills in defaults and returns where the source's
// connections go. The message names the field at fault.
func check(typ string, c *Config) ([]Target, *Problem) {
	bad := func(field, format string, a ...any) ([]Target, *Problem) {
		return nil, invalid("config."+field, fmt.Sprintf(format, a...))
	}
	if c.Port == 0 {
		c.Port = defaultPorts[typ]
	}
	if c.Port < 0 || c.Port > 65535 {
		return bad("port", "Use a port from 1 to 65535.")
	}
	host := func() *Problem {
		if !validHost(c.Host) {
			return invalid("config.host", "Use a host name or an IP address.")
		}
		return nil
	}
	// names are optional plain names, such as a schema or a region.
	names := func(fields map[string]string) *Problem {
		for field, v := range fields {
			if v != "" && !plainName.MatchString(v) {
				return invalid("config."+field, "Use letters, digits, dots, dashes and underscores.")
			}
		}
		return nil
	}
	prefix := func() *Problem {
		if len(c.Prefix) > 512 || !prefixPath.MatchString(c.Prefix) || slices.Contains(strings.Split(c.Prefix, "/"), "..") {
			return invalid("config.prefix", "Use a path inside the container, such as curated/2026.")
		}
		return nil
	}
	caBundle := func() *Problem {
		if c.CABundle != "" && !slug.MatchString(c.CABundle) {
			return invalid("config.ca_bundle", "Name a CA bundle by its id.")
		}
		return nil
	}
	switch typ {
	case "smb":
		parts := strings.Split(strings.TrimPrefix(c.UNC, `\\`), `\`)
		if !strings.HasPrefix(c.UNC, `\\`) || len(parts) < 2 || !validHost(parts[0]) || slices.ContainsFunc(parts[1:], badSegment) {
			return bad("unc", `Use a UNC path such as \\server\share\folder.`)
		}
		if c.MinDialect == "" {
			c.MinDialect = "3.1.1"
		}
		if !slices.Contains([]string{"3.0", "3.02", "3.1.1"}, c.MinDialect) {
			return bad("min_dialect", "Choose SMB 3.0, 3.02 or 3.1.1: older dialects are not allowed.")
		}
		if c.Domain != "" && !plainName.MatchString(c.Domain) {
			return bad("domain", "Use the domain's short or DNS name.")
		}
		for _, p := range c.SubpathsAllowed {
			if !strings.HasPrefix(p, `\`) || slices.ContainsFunc(strings.Split(p[1:], `\`), badSegment) {
				return bad("subpaths_allowed", `Write each narrower path from the share, such as \Research\Shared.`)
			}
		}
		return []Target{{Host: parts[0], Port: 445}}, nil
	case "nfs":
		if !validHost(c.Server) {
			return bad("server", "Use the NFS server's host name or IP address.")
		}
		if !nfsExport.MatchString(c.Export) || slices.Contains(strings.Split(c.Export, "/"), "..") {
			return bad("export", "Use the export's path, such as /exports/research.")
		}
		if c.NFSVersion == "" {
			c.NFSVersion = "4.2"
		}
		if c.NFSVersion != "4.1" && c.NFSVersion != "4.2" {
			return bad("nfs_version", "Choose NFS 4.1 or 4.2.")
		}
		for _, o := range c.Options {
			if !slices.Contains(nfsOptions, o) {
				return bad("options", "Use only %s.", strings.Join(nfsOptions, ", "))
			}
		}
		for _, p := range c.SubpathsAllowed {
			if !nfsExport.MatchString(p) || slices.Contains(strings.Split(p, "/"), "..") {
				return bad("subpaths_allowed", "Write each narrower path from the export, such as /shared.")
			}
		}
		return []Target{{Host: c.Server, Port: 2049}}, nil
	case "mssql", "postgres", "mysql", "oracle":
		if p := host(); p != nil {
			return nil, p
		}
		if p := caBundle(); p != nil {
			return nil, p
		}
		if typ != "oracle" && !plainName.MatchString(c.Database) {
			return bad("database", "Name the database.")
		}
		switch typ {
		case "mssql":
			if c.Encrypt == "" {
				c.Encrypt = "Strict"
			}
			if c.Encrypt != "Strict" && c.Encrypt != "Mandatory" {
				return bad("encrypt", "Choose Strict or Mandatory: unencrypted connections are not allowed.")
			}
		case "postgres":
			if c.SSLMode == "" {
				c.SSLMode = "verify-full"
			}
			if !slices.Contains([]string{"verify-full", "verify-ca", "require"}, c.SSLMode) {
				return bad("sslmode", "Choose verify-full, verify-ca or require.")
			}
			if c.TargetSessionAttrs != "" && !slices.Contains([]string{"any", "read-write", "read-only", "primary", "standby", "prefer-standby"}, c.TargetSessionAttrs) {
				return bad("target_session_attrs", "Choose any, read-write, read-only, primary, standby or prefer-standby.")
			}
		case "mysql":
			if c.TLSMode == "" {
				c.TLSMode = "VERIFY_IDENTITY"
			}
			if !slices.Contains([]string{"VERIFY_IDENTITY", "VERIFY_CA", "REQUIRED"}, c.TLSMode) {
				return bad("tls_mode", "Choose VERIFY_IDENTITY, VERIFY_CA or REQUIRED.")
			}
		case "oracle":
			if !plainName.MatchString(c.ServiceName) {
				return bad("service_name", "Name the Oracle service.")
			}
		}
		return []Target{{Host: c.Host, Port: c.Port}}, nil
	case "odbc_generic":
		if p := host(); p != nil {
			return nil, p
		}
		if c.Port == 0 {
			return bad("port", "Give the port the driver connects to.")
		}
		keys, known := driverKeys[c.Driver]
		if !known {
			return bad("driver", "Use one of these drivers: %s.", strings.Join(slices.Sorted(maps.Keys(driverKeys)), ", "))
		}
		for k, v := range c.DSN {
			if !dsnKey.MatchString(k) || strings.ContainsAny(v, "{};\n\x00") || len(v) > 500 {
				return bad("dsn", "Use plain keys and values without braces or semicolons.")
			}
			if l := strings.ToLower(k); l == "pwd" || l == "password" || l == "uid" || l == "user" {
				return bad("dsn", "Leave credentials out: Iglu's broker supplies them.")
			}
			if !slices.Contains(keys, strings.ToLower(k)) {
				return bad("dsn", "%s is not a setting of this driver. Use %s.", k, strings.Join(keys, ", "))
			}
		}
		return []Target{{Host: c.Host, Port: c.Port}}, nil
	case "snowflake":
		if !hostname.MatchString(c.Account) || strings.Contains(c.Account, ".snowflakecomputing.com") {
			return bad("account", "Use the account identifier, such as myorg-myaccount.")
		}
		if c.Warehouse != "" && !plainName.MatchString(c.Warehouse) {
			return bad("warehouse", "Name the warehouse.")
		}
		if p := names(map[string]string{"database": c.Database, "schema": c.Schema}); p != nil {
			return nil, p
		}
		return []Target{{Host: strings.ToLower(c.Account) + ".snowflakecomputing.com", Port: 443, Proxied: true}}, nil
	case "databricks":
		if p := host(); p != nil {
			return nil, p
		}
		if !strings.HasPrefix(c.HTTPPath, "/") || strings.ContainsAny(c.HTTPPath, " ?#\n") {
			return bad("http_path", "Use the SQL warehouse's HTTP path, such as /sql/1.0/warehouses/abc.")
		}
		if p := names(map[string]string{"catalog": c.Catalog, "schema": c.Schema}); p != nil {
			return nil, p
		}
		return []Target{{Host: c.Host, Port: 443, Proxied: true}}, nil
	case "azure_blob", "adls":
		if !account.MatchString(c.Account) {
			return bad("account", "Use the storage account's name: 3 to 24 lower-case letters and digits.")
		}
		if !plainName.MatchString(c.Container) {
			return bad("container", "Name the container.")
		}
		if p := prefix(); p != nil {
			return nil, p
		}
		suffix := ".blob.core.windows.net"
		if typ == "adls" {
			suffix = ".dfs.core.windows.net"
		}
		return []Target{{Host: c.Account + suffix, Port: 443, Proxied: true}}, nil
	case "s3":
		u, err := url.Parse(c.Endpoint)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
			return bad("endpoint", "Use the endpoint's https address, such as https://minio.firm.example:9000.")
		}
		if !plainName.MatchString(c.Bucket) {
			return bad("bucket", "Name the bucket.")
		}
		if p := names(map[string]string{"region": c.Region}); p != nil {
			return nil, p
		}
		if p := prefix(); p != nil {
			return nil, p
		}
		if c.RoleARN != "" && !strings.HasPrefix(c.RoleARN, "arn:") {
			return bad("role_arn", "Use the role's ARN, such as arn:aws:iam::123456789012:role/research-read.")
		}
		t, p := urlTarget(u)
		if p != nil {
			return bad("endpoint", "Use the endpoint's https address, such as https://minio.firm.example:9000.")
		}
		return []Target{t}, nil
	case "http_api":
		if len(c.BaseURLs) == 0 {
			return bad("base_urls", "Give at least one base address.")
		}
		var targets []Target
		for _, raw := range c.BaseURLs {
			u, err := url.Parse(raw)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return bad("base_urls", "Use https addresses without user names or queries.")
			}
			t, p := urlTarget(u)
			if p != nil {
				return bad("base_urls", "Use https addresses without user names or queries.")
			}
			t.Proxied = true
			if !slices.Contains(targets, t) {
				targets = append(targets, t)
			}
		}
		if c.AuthStyle == "" {
			c.AuthStyle = "bearer"
		}
		switch c.AuthStyle {
		case "bearer", "none":
		case "header":
			if !headerName.MatchString(c.Header) {
				return bad("header", "Name the header the API reads its key from.")
			}
		default:
			return bad("auth_style", "Choose bearer, header or none.")
		}
		return targets, nil
	}
	return nil, invalid("type", "Choose one of "+strings.Join(Types, ", ")+".")
}

func urlTarget(u *url.URL) (Target, *Problem) {
	port := 443
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return Target{}, invalid("config", "bad port")
		}
		port = n
	}
	if !validHost(u.Hostname()) {
		return Target{}, invalid("config", "bad host")
	}
	return Target{Host: u.Hostname(), Port: port}, nil
}

// HostName reports whether h is a plain DNS name.
func HostName(h string) bool { return len(h) <= 253 && hostname.MatchString(h) }

func validHost(h string) bool {
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	return HostName(h)
}

func badSegment(s string) bool { return s == ".." || s == "." || !shareSeg.MatchString(s) }

// Outside lists the direct targets given as addresses that lie outside every
// allowed network (DATA_ALLOWED_CIDRS, §8.1). Names are checked when the
// gateway resolves them.
func Outside(targets []Target, allowed []netip.Prefix) []string {
	var out []string
	for _, t := range targets {
		a, err := netip.ParseAddr(t.Host)
		if t.Proxied || err != nil {
			continue
		}
		if !slices.ContainsFunc(allowed, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) }) {
			out = append(out, net.JoinHostPort(t.Host, strconv.Itoa(t.Port)))
		}
	}
	return out
}
