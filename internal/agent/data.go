package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// The files apply-data owns (spec §8.6). Each is written whole from what
// Iglu sent, and removed when nothing needs it.
const (
	odbcINI      = "/etc/odbc.ini"
	pgService    = "/etc/iglu/data/pg_service.conf"
	tnsNames     = "/etc/iglu/data/oracle/tnsnames.ora"
	awsConfig    = "/etc/iglu/data/aws-config"
	dataProfile  = "/etc/profile.d/iglu-data.sh"
	mysqlConfDir = "/etc/mysql/conf.d"
	dataJSONDir  = "/home/dev/.iglu/data"
	dataReadme   = "/home/dev/data/README.md"
	// dataHelper is the template's iglu-data CLI, which fetches credentials
	// from the data broker (6g).
	dataHelper = "/usr/local/bin/iglu-data"
	// dataCache is where the helpers keep credentials until they expire:
	// /run is tmpfs, so they go when the igloo stops.
	dataCache = "/run/iglu/data"
)

// odbcDrivers are the ODBC drivers the template ships (msodbcsql18,
// odbc-postgresql, odbc-mariadb), by source type.
var odbcDrivers = map[string]string{"mssql": "ODBC Driver 18 for SQL Server", "postgres": "PostgreSQL Unicode", "mysql": "MariaDB Unicode"}

// oracleDriver is what a source's settings call Oracle's (internal/datasources).
const oracleDriver = "Oracle 23 ODBC driver"

// systemCAs is the igloo's trust store in one file, with Iglu's CA bundles
// (§9.1). Debian 12's libpq has no "system", and without a file named the
// Postgres clients look for ~/.postgresql/root.crt and refuse to connect.
const systemCAs = "/etc/ssl/certs/ca-certificates.crt"

// driverLibs is where each driver's library is installed, as a glob.
var driverLibs = map[string]string{
	"ODBC Driver 18 for SQL Server": "/opt/microsoft/msodbcsql18/lib64/libmsodbcsql-18.*.so*",
	"PostgreSQL Unicode":            "/usr/lib/*/odbc/psqlodbcw.so",
	"MariaDB Unicode":               "/usr/lib/*/odbc/libmaodbc.so",
}

const odbcinstINI = "/etc/odbcinst.ini"

func (s *Server) applyData(w http.ResponseWriter, r *http.Request) {
	var d agentapi.Data
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		http.Error(w, "the data sources cannot be read", http.StatusBadRequest)
		return
	}
	for _, src := range d.Sources {
		if p := src.Problem(); p != "" {
			http.Error(w, p, http.StatusBadRequest)
			return
		}
	}
	if err := writeData(s.Files.Root, d.Sources); err != nil {
		slog.Error("the data sources were not applied", "error", err.Error())
		http.Error(w, "the data sources were not applied", http.StatusInternalServerError)
		return
	}
	if s.Drives != nil {
		if err := s.Drives.Set(d.Sources); err != nil {
			slog.Error("the network drives were not noted", "error", err.Error())
			http.Error(w, "the network drives were not noted", http.StatusInternalServerError)
			return
		}
		go s.Drives.Bring(context.WithoutCancel(r.Context())) // which waits for file servers
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeData makes the data files under root what sources need.
func writeData(root string, sources []agentapi.DataSource) error {
	want := dataFiles(sources)
	owned := []string{odbcINI, pgService, tnsNames, awsConfig, dataProfile, dataReadme}
	names, err := filepath.Glob(filepath.Join(root, mysqlConfDir, "*"))
	if err != nil {
		return err
	}
	for _, n := range names {
		if base := filepath.Base(n); strings.HasPrefix(base, "iglu-") && strings.HasSuffix(base, ".cnf") { // not the template's own MySQL settings
			owned = append(owned, filepath.Join(mysqlConfDir, base))
		}
	}
	home, err := openHome(root)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	jsonRel, _ := inHome(dataJSONDir)
	// onlyFolder: a pipe dev put at the folder's name is refused, not waited on.
	if d, err := home.OpenFile(jsonRel, os.O_RDONLY|onlyFolder, 0); err == nil {
		names, err = d.Readdirnames(-1)
		if err := errors.Join(err, d.Close()); err != nil {
			return err
		}
		for _, n := range names {
			owned = append(owned, filepath.Join(dataJSONDir, n))
		}
	}
	for p := range want {
		owned = append(owned, p)
	}
	if err := ensureDrivers(root, sources); err != nil {
		return err
	}
	if err := cache(root, sources); err != nil {
		return err
	}
	if len(want) > 0 {
		if err := devDirs(root, "data", ".iglu", ".iglu/data"); err != nil {
			return err
		}
	}
	slices.Sort(owned)
	for _, p := range slices.Compact(owned) {
		content, ok := want[p]
		// Files in dev's home go through the home's os.Root (#320).
		if rel, mine := inHome(p); mine {
			if !ok {
				_, err = removeIn(home, rel)
			} else {
				_, err = replaceIn(home, rel, []byte(content), 0o644)
			}
		} else if !ok {
			_, err = remove(filepath.Join(root, p))
		} else {
			_, err = replace(filepath.Join(root, p), []byte(content), 0o644)
		}
		if err != nil {
			return err
		}
	}
	return linkDrives(root, home, sources)
}

// linkDrives keeps ~/drives/<slug> pointing at each attached drive (spec
// §8.1). Only links to DrivesRoot are the agent's to remove, and a name the
// person already uses is left as it is.
func linkDrives(root string, home *os.Root, sources []agentapi.DataSource) error {
	const dir = "drives"
	var want []string
	for _, s := range sources {
		if s.Type == "smb" || s.Type == "nfs" {
			want = append(want, s.Slug)
		}
	}
	if len(want) > 0 {
		if err := devDirs(root, dir); err != nil {
			slog.Warn("the drive links were not made", "error", err.Error())
			return nil
		}
	}
	// onlyFolder: as above, a pipe at the name is not waited on.
	d, err := home.OpenFile(dir, os.O_RDONLY|onlyFolder, 0)
	if err != nil {
		return nil // no drives folder, so no links
	}
	names, err := d.Readdirnames(-1)
	if err := errors.Join(err, d.Close()); err != nil {
		return err
	}
	for _, n := range names {
		name := filepath.Join(dir, n)
		if to, err := home.Readlink(name); err == nil && strings.HasPrefix(to, hostapi.DriveMount+"/") && !slices.Contains(want, n) {
			if err := home.Remove(name); err != nil {
				return err
			}
		}
	}
	for _, slug := range want {
		if err := home.Symlink(hostapi.DriveMount+"/"+slug, filepath.Join(dir, slug)); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// cache keeps the iglu-data helpers' credential cache (spec §8.6: tmpfs,
// 0600 dev): the folder is dev's, mode 0700, while sources are attached, and
// a detached source's cached credential is deleted at once.
func cache(root string, sources []agentapi.DataSource) error {
	dir := filepath.Join(root, dataCache)
	names, err := filepath.Glob(filepath.Join(dir, "*.env"))
	if err != nil {
		return err
	}
	for _, n := range names {
		slug := strings.TrimSuffix(filepath.Base(n), ".env")
		if !slices.ContainsFunc(sources, func(s agentapi.DataSource) bool { return s.Slug == slug }) {
			if err := os.Remove(n); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	if len(sources) == 0 {
		return nil
	}
	info, err := os.Stat(filepath.Join(root, "/home/dev"))
	if err != nil {
		return err
	}
	uid, gid, _ := ownerOf(info)
	// /run/iglu also holds the socket, which dev reaches: it stays 0755.
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil { //nolint:gosec // listed by everyone; the socket and cache guard themselves
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: a folder needs x for its owner; only dev can open it
		return err
	}
	return os.Chown(dir, uid, gid)
}

// ensureDrivers adds the driver entry of each ODBC driver the sources use to
// /etc/odbcinst.ini when the driver's package did not. It only adds: other
// entries, such as a generic source's driver, are the template's.
func ensureDrivers(root string, sources []agentapi.DataSource) error {
	name := filepath.Join(root, odbcinstINI)
	old, err := os.ReadFile(name) //nolint:gosec // a fixed system path under the agent's root
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	text := string(old)
	for _, s := range sources {
		driver := odbcDrivers[s.Type]
		if driver == "" || strings.Contains(text, "["+driver+"]") {
			continue
		}
		libs, err := filepath.Glob(filepath.Join(root, driverLibs[driver]))
		if err != nil || len(libs) == 0 {
			continue // not installed in this template: the DSN says which driver it needs
		}
		slices.Sort(libs)
		rel, err := filepath.Rel(root, libs[len(libs)-1]) // the newest version
		if err != nil {
			return err
		}
		lib := "/" + rel
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += fmt.Sprintf("[%s]\nDescription = %s, added by iglu-agent\nDriver = %s\nUsageCount = 1\n", driver, driver, lib)
	}
	if text == string(old) {
		return nil
	}
	_, err = replace(name, []byte(text), 0o644)
	return err
}

// slugEnv is a slug as it appears in variable and DSN names.
func slugEnv(slug string) string { return strings.ToUpper(strings.ReplaceAll(slug, "-", "_")) }

func yesNo(v string) string {
	if v == "true" || v == "yes" {
		return "yes"
	}
	return "no"
}

// pqRoot is the ODBC line that names the CAs a verifying Postgres sslmode needs.
func pqRoot(sslmode string) string {
	if !strings.HasPrefix(sslmode, "verify-") {
		return ""
	}
	return "pqopt = sslrootcert=" + systemCAs + "\n"
}

// dataFiles is every data file's content by path.
func dataFiles(sources []agentapi.DataSource) map[string]string {
	const head = "# Written by iglu-agent from the igloo's attached data sources (spec §8.6). Changes here are replaced.\n"
	files := map[string]string{}
	var odbc, pg, tns, aws strings.Builder
	for _, s := range sources {
		name, set := slugEnv(s.Slug), s.Settings
		switch s.Type {
		case "mssql":
			intent := "ReadWrite"
			if s.Mode == "read" || set["read_only_intent"] == "true" {
				intent = "ReadOnly"
			}
			encrypt := "yes"
			if set["encrypt"] == "Strict" {
				encrypt = "strict"
			}
			fmt.Fprintf(&odbc, "[%s]\nDescription = %s\nDriver = %s\nServer = tcp:%s,%d\nDatabase = %s\nEncrypt = %s\nTrustServerCertificate = %s\nApplicationIntent = %s\n\n",
				"IGLU_"+name, s.Name, odbcDrivers["mssql"], s.Host, s.Port, s.Database, encrypt, yesNo(set["trust_server_certificate"]), intent)
		case "postgres":
			sslmode := cmp.Or(set["sslmode"], "verify-full")
			fmt.Fprintf(&odbc, "[%s]\nDescription = %s\nDriver = %s\nServername = %s\nPort = %d\nDatabase = %s\nSSLmode = %s\n%s\n",
				"IGLU_"+name, s.Name, odbcDrivers["postgres"], s.Host, s.Port, s.Database, sslmode, pqRoot(sslmode))
			fmt.Fprintf(&pg, "[%s]\nhost=%s\nport=%d\ndbname=%s\nsslmode=%s\n", s.Slug, s.Host, s.Port, s.Database, sslmode)
			if strings.HasPrefix(sslmode, "verify-") {
				pg.WriteString("sslrootcert=" + systemCAs + "\n")
			}
			if v := set["target_session_attrs"]; v != "" {
				fmt.Fprintf(&pg, "target_session_attrs=%s\n", v)
			}
			pg.WriteString("\n")
		case "mysql":
			// The templates' MariaDB driver and client refuse a server without TLS
			// only when they also check its certificate and name, so VERIFY_CA
			// checks both here; iglu_data tells the two apart.
			odbcTLS, cnfTLS := "SSLCA = "+systemCAs+"\nSSLVERIFY = 1\n", "ssl-ca="+systemCAs+"\nssl-verify-server-cert=1\n"
			if set["tls_mode"] == "REQUIRED" {
				odbcTLS, cnfTLS = "", "ssl\nssl-verify-server-cert=0\n"
			}
			fmt.Fprintf(&odbc, "[%s]\nDescription = %s\nDriver = %s\nSERVER = %s\nPORT = %d\nDATABASE = %s\nFORCETLS = 1\n%s\n",
				"IGLU_"+name, s.Name, odbcDrivers["mysql"], s.Host, s.Port, s.Database, odbcTLS)
			cnf := fmt.Sprintf("%s# Use it with: mysql --defaults-group-suffix=-iglu-%s\n[client-iglu-%s]\nhost=%s\nport=%d\ndatabase=%s\n", head, s.Slug, s.Slug, s.Host, s.Port, s.Database)
			files[path.Join(mysqlConfDir, "iglu-"+s.Slug+".cnf")] = cnf + cnfTLS
		case "oracle":
			fmt.Fprintf(&tns, "IGLU_%s =\n  (DESCRIPTION = (ADDRESS = (PROTOCOL = TCP)(HOST = %s)(PORT = %d))\n    (CONNECT_DATA = (SERVICE_NAME = %s)))\n\n", name, s.Host, s.Port, s.Database)
		case "odbc_generic":
			fmt.Fprintf(&odbc, "[%s]\nDescription = %s\nDriver = %s\n", "IGLU_"+name, s.Name, set["driver"])
			for _, k := range sortedKeys(set) {
				if k != "driver" {
					fmt.Fprintf(&odbc, "%s = %s\n", k, set[k])
				}
				if strings.HasPrefix(set["driver"], "PostgreSQL") && strings.EqualFold(k, "sslmode") {
					odbc.WriteString(pqRoot(strings.ToLower(set[k])))
				}
			}
			odbc.WriteString("\n")
		case "s3":
			fmt.Fprintf(&aws, "[profile iglu-%s]\ncredential_process = %s aws-credentials %s\n", s.Slug, dataHelper, s.Slug)
			for _, k := range []string{"region", "endpoint_url"} {
				if v := set[strings.TrimSuffix(k, "_url")]; v != "" {
					fmt.Fprintf(&aws, "%s = %s\n", k, v)
				}
			}
			aws.WriteString("\n")
		case "snowflake", "databricks", "azure_blob", "adls":
			doc := map[string]string{"source": s.Slug, "name": s.Name, "type": s.Type, "mode": s.Mode, "auth_mode": s.AuthMode}
			for k, v := range set {
				doc[k] = v
			}
			if s.Host != "" {
				doc["host"] = s.Host
			}
			if s.Database != "" {
				doc["database"] = s.Database
			}
			b, _ := json.MarshalIndent(doc, "", "  ")
			files[path.Join(dataJSONDir, s.Slug+".json")] = string(b) + "\n"
		}
	}
	if odbc.Len() > 0 {
		files[odbcINI] = head + odbc.String()
	}
	if pg.Len() > 0 {
		files[pgService] = head + pg.String()
	}
	if tns.Len() > 0 {
		files[tnsNames] = head + tns.String()
	}
	if aws.Len() > 0 {
		files[awsConfig] = head + aws.String()
	}
	if len(sources) > 0 {
		var env strings.Builder
		for _, v := range dataVars(sources, files) {
			if v[0] == awsConfigVar {
				// shortcut: it replaces ~/.aws/config for shells that do not set AWS_CONFIG_FILE themselves; profiles there need copying in.
				env.WriteString(`: "${AWS_CONFIG_FILE:=` + awsConfig + `}"` + "\nexport AWS_CONFIG_FILE\n")
				continue
			}
			fmt.Fprintf(&env, "export %s='%s'\n", v[0], v[1])
		}
		files[dataProfile] = head + env.String()
		files[dataReadme] = readme(sources)
	}
	return files
}

const awsConfigVar = "AWS_CONFIG_FILE"

// dataVars are the variables of the attached sources, as name and value, and
// those that name the files written for them.
func dataVars(sources []agentapi.DataSource, files map[string]string) (out [][2]string) {
	for _, s := range sources {
		for _, v := range s.Vars() {
			out = append(out, [2]string{"IGLU_DATA_" + slugEnv(s.Slug) + "_" + v[0], v[1]})
		}
	}
	for _, f := range [][3]string{{pgService, "PGSERVICEFILE", pgService}, {tnsNames, "TNS_ADMIN", path.Dir(tnsNames)}, {awsConfig, awsConfigVar, awsConfig}} {
		if files[f[0]] != "" {
			out = append(out, [2]string{f[1], f[2]})
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// readme is ~/data/README.md: what is attached and how to connect.
func readme(sources []agentapi.DataSource) string {
	var b strings.Builder
	b.WriteString("# Data in this igloo\n\nIglu writes this file whenever the attached data sources change; edits here are replaced.\n")
	b.WriteString("Credentials are never stored in files: the `iglu-data` helper and the `iglu_data` Python module fetch them when you connect.\n")
	for _, s := range sources {
		name := slugEnv(s.Slug)
		fmt.Fprintf(&b, "\n## %s (`%s`)\n\n", s.Name, s.Slug)
		banner := strings.ToUpper(s.Environment) + " · " + s.Classification
		if s.Environment == "prod" || s.Classification == "confidential" || s.Classification == "restricted" {
			banner = "**" + banner + "**: handle this data as your firm's rules require."
		}
		fmt.Fprintf(&b, "%s\n\n- Type: %s\n- Access: %s, %s\n", banner, s.Type, strings.ReplaceAll(s.Mode, "_", "-"), authWords(s.AuthMode))
		if s.AuthMode == "service" {
			b.WriteString("- The source sees Iglu's service account, not you; Iglu's log records who connected.\n")
		}
		switch s.Type {
		case "mssql", "postgres", "mysql", "odbc_generic":
			fmt.Fprintf(&b, "- ODBC data source: `IGLU_%s`\n\n```python\nimport iglu_data\nconn = iglu_data.connect(%q)\n```\n", name, s.Slug)
			switch s.Type {
			case "mssql":
				fmt.Fprintf(&b, "\n```sh\niglu-data env %s -- sqlcmd -S \"$IGLU_DATA_%s_HOST,$IGLU_DATA_%s_PORT\" -d \"$IGLU_DATA_%s_DATABASE\"\n```\n", s.Slug, name, name, name)
			case "postgres":
				fmt.Fprintf(&b, "\n```sh\niglu-data env %s -- psql service=%s\n```\n", s.Slug, s.Slug)
			case "mysql":
				fmt.Fprintf(&b, "\n```sh\niglu-data env %s -- mysql --defaults-group-suffix=-iglu-%s\n```\n", s.Slug, s.Slug)
			}
		case "oracle":
			fmt.Fprintf(&b, "- TNS name: `IGLU_%s` (Instant Client, template flavour data-plus)\n", name)
		case "s3":
			fmt.Fprintf(&b, "- AWS profile: `iglu-%s`\n\n```python\nimport boto3\ns3 = boto3.Session(profile_name=\"iglu-%s\").client(\"s3\")\n```\n", s.Slug, s.Slug)
		case "snowflake", "databricks", "azure_blob", "adls":
			fmt.Fprintf(&b, "- Settings: `~/.iglu/data/%s.json`\n\n```python\nimport iglu_data\nconn = iglu_data.connect(%q)\n```\n", s.Slug, s.Slug)
		case "http_api":
			fmt.Fprintf(&b, "- Base URL: `$IGLU_DATA_%s_URL`\n\n```sh\niglu-data env %s -- curl \"$IGLU_DATA_%s_URL\"\n```\n", name, s.Slug, name)
		case "smb", "nfs":
			when := ", after the igloo's next restart"
			if len(s.Shares) > 0 { // the agent mounts it now
				when = ""
			}
			fmt.Fprintf(&b, "- Drive: `/mnt/drives/%s`, also `~/drives/%s`%s\n", s.Slug, s.Slug, when)
		}
	}
	return b.String()
}

func authWords(mode string) string {
	switch mode {
	case "service":
		return "through a service account"
	case "user_password":
		return "with your own sign-in for this source (Profile → Data credentials)"
	case "entra_token":
		return "as you, with your Microsoft sign-in"
	}
	return "without credentials"
}

// dataCredential relays an iglu-data helper's request to Iglu's data broker
// with the agent's token, which dev cannot read. Iglu checks everything; the
// agent only refuses malformed requests and passes Iglu's answer on.
func (s *Server) dataCredential(w http.ResponseWriter, r *http.Request) {
	answer := func(code int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body + "\n"))
	}
	var req agentapi.DataCredentialRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || !req.Valid() || req.Purpose == agentapi.DriveMountPurpose {
		answer(http.StatusBadRequest, `{"error":"invalid","message":"Name a data source by its slug and the purpose in one lower-case word."}`)
		return
	}
	if s.Broker == nil {
		answer(http.StatusServiceUnavailable, `{"error":"not_ready","message":"This igloo cannot reach Iglu's data broker."}`)
		return
	}
	code, body, err := s.Broker(r.Context(), req)
	if err != nil {
		answer(http.StatusBadGateway, `{"error":"unreachable","message":"Iglu cannot be reached. Try again in a minute."}`)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

// DefaultBroker relays to POST /internal/data-credential at iglu with the
// token from the agent's state folder.
func DefaultBroker(iglu, state string, hc *http.Client) func(context.Context, agentapi.DataCredentialRequest) (int, []byte, error) {
	return func(ctx context.Context, r agentapi.DataCredentialRequest) (int, []byte, error) {
		return relay(ctx, iglu+"/internal/data-credential", state, hc, r)
	}
}

// DefaultTutorials relays to POST /internal/tutorial-events at iglu with the
// token from the agent's state folder.
func DefaultTutorials(iglu, state string, hc *http.Client) func(context.Context, agentapi.TutorialEvent) (int, []byte, error) {
	return func(ctx context.Context, e agentapi.TutorialEvent) (int, []byte, error) {
		return relay(ctx, iglu+"/internal/tutorial-events", state, hc, e)
	}
}

// tutorialEvent relays an in-workspace tutorial step for in-igloo clients.
func (s *Server) tutorialEvent(w http.ResponseWriter, r *http.Request) {
	answer := func(code int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body + "\n"))
	}
	var e agentapi.TutorialEvent
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&e); err != nil || !e.Valid() {
		answer(http.StatusBadRequest, `{"error":"invalid","message":"Name a walkthrough and a step, each in lower-case words joined by hyphens."}`)
		return
	}
	if s.Tutorials == nil {
		answer(http.StatusServiceUnavailable, `{"error":"not_ready","message":"This igloo cannot reach Iglu."}`)
		return
	}
	code, body, err := s.Tutorials(r.Context(), e)
	if err != nil {
		answer(http.StatusBadGateway, `{"error":"unreachable","message":"Iglu cannot be reached. Try again in a minute."}`)
		return
	}
	if code == http.StatusNoContent {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

// relay posts v to url with the agent's token, returning Iglu's answer.
func relay(ctx context.Context, url, state string, hc *http.Client, v any) (int, []byte, error) {
	token, err := os.ReadFile(filepath.Join(state, "token")) //nolint:gosec // the agent's own state folder
	if err != nil {
		return 0, nil, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, body, err
}
