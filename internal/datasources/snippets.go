package datasources

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Snippet is one way to use an attached source, ready to paste (spec §8.4).
type Snippet struct {
	// Lang is python, r, sql (a database's command line client) or cli.
	Lang, Label, Code string
}

// Snippets are the ways into a source of this type, for the web's Data card
// and the editor extensions (§12.20). Every one signs in through iglu_data
// or the iglu-data helper, so none holds a secret. A source that signs in
// with a Microsoft token has no password, so the ways that need one are left
// out.
func Snippets(typ, slug, authMode string) []Snippet {
	name := strings.ToUpper(strings.ReplaceAll(slug, "-", "_"))
	env := func(v string) string { return "IGLU_DATA_" + name + "_" + v }
	token := authMode == "entra_token"
	// In the templates below, SLUG is the slug.
	text := func(lines ...string) string { return strings.ReplaceAll(strings.Join(lines, "\n"), "SLUG", slug) }
	py := func(label string, lines ...string) Snippet {
		return Snippet{"python", "Python (" + label + ")", text(lines...)}
	}
	connect := func(label string) Snippet {
		return py(label, "import iglu_data", "", `conn = iglu_data.connect("SLUG")`, "cursor = conn.cursor()", `cursor.execute("SELECT 1")`, "print(cursor.fetchone())")
	}
	r := Snippet{"r", "R (DBI/odbc)", text(
		`cred <- jsonlite::fromJSON(paste(system2("iglu-data", c("get", "SLUG"), stdout = TRUE), collapse = "\n"))`,
		`con <- DBI::dbConnect(odbc::odbc(), dsn = "IGLU_`+name+`",`,
		"                      uid = cred$"+env("USER")+", pwd = cred$"+env("PASSWORD")+")",
		`DBI::dbGetQuery(con, "SELECT 1")`)}
	cli := func(lang, label, command string) Snippet {
		return Snippet{lang, "Command line (" + label + ")", "iglu-data env " + slug + " -- " + command}
	}
	database := func(driver, client, command string) []Snippet {
		out := []Snippet{
			connect(driver),
			py("SQLAlchemy", "import iglu_data", "import sqlalchemy", "", `engine = iglu_data.engine("SLUG")`, "with engine.connect() as conn:",
				`    print(conn.execute(sqlalchemy.text("SELECT 1")).fetchone())`),
			py("pandas read_sql", "import iglu_data", "", `df = iglu_data.read("SLUG", "SELECT 1")  # pandas.read_sql`),
		}
		if !token {
			out = append(out, r, cli("sql", client, command))
		}
		return out
	}
	switch typ {
	case "mssql":
		return database("pyodbc", "sqlcmd", `sqlcmd -S "$`+env("HOST")+",$"+env("PORT")+`" -d "$`+env("DATABASE")+`"`)
	case "postgres":
		return database("psycopg", "psql", "psql service="+slug)
	case "mysql":
		// The user name is only in the helper's environment, so a shell there reads it.
		return database("PyMySQL", "mysql", `sh -c 'mysql --defaults-group-suffix=-iglu-`+slug+` -u "$`+env("USER")+`"'`)
	case "odbc_generic":
		if token {
			return []Snippet{connect("pyodbc")}
		}
		return []Snippet{connect("pyodbc"), r}
	case "oracle":
		return []Snippet{py("oracledb", "import iglu_data", "import oracledb", "", `cred = iglu_data.credential("SLUG")`,
			`conn = oracledb.connect(user=cred["`+env("USER")+`"], password=cred["`+env("PASSWORD")+`"], dsn="IGLU_`+name+`")`)}
	case "snowflake", "databricks":
		return []Snippet{connect(typ + " connector")}
	case "s3":
		return []Snippet{py("boto3", "import boto3", "", `s3 = boto3.Session(profile_name="iglu-SLUG").client("s3")`)}
	case "azure_blob", "adls":
		lines := []string{"import json", "", "import iglu_data"}
		if token {
			lines = append(lines, "from azure.core.credentials import AccessToken")
		}
		lines = append(lines, "from azure.storage.blob import ContainerClient", "",
			`with open(iglu_data.settings("SLUG")["config"]) as f:`, "    conf = json.load(f)", `cred = iglu_data.credential("SLUG")`)
		if token {
			lines = append(lines, "", "class Token:", "    def get_token(self, *scopes, **kwargs):",
				`        return AccessToken(cred["`+env("TOKEN")+`"], 2**31)`, "", "credential = Token()")
		} else {
			lines = append(lines, `credential = cred.get("`+env("TOKEN")+`") or cred.get("`+env("PASSWORD")+`")`)
		}
		return []Snippet{py("azure-storage-blob", append(lines,
			`url = conf.get("endpoint") or f"https://{conf['account']}.blob.core.windows.net"`,
			`container = ContainerClient(url, conf["container"], credential=credential)`,
			"print([blob.name for blob in container.list_blobs()][:10])")...)}
	case "http_api":
		return []Snippet{cli("cli", "curl", `sh -c 'curl -H "Authorization: Bearer $`+env("TOKEN")+`" "$`+env("URL")+`"'`)}
	case "smb", "nfs":
		return []Snippet{{"cli", "Command line (ls)", "ls /mnt/drives/" + slug}}
	}
	return nil
}

// Askable is the sources owner may ask for and does not have on the igloo:
// enabled, behind no barrier, with a way in that needs an approval, and no
// grant or open request, as the web's Data card lists them (spec §8.4).
func (d *Delivery) Askable(ctx context.Context, owner, iglooID string) ([]Source, error) {
	v, err := d.Checker.View(ctx, owner)
	if err != nil {
		return nil, err
	}
	mine, err := d.Checker.Access.Mine(ctx, owner)
	if err != nil {
		return nil, err
	}
	attached, err := d.Checker.Access.Attachments(ctx, iglooID)
	if err != nil {
		return nil, err
	}
	var out []Source
	for _, src := range v.Sources {
		granted := len(v.Grants[src.Slug]) > 0
		if !src.Enabled || v.Barred[src.Slug] || granted ||
			!slices.ContainsFunc(v.Options[src.Slug], func(o Option) bool { return o.RequiresApproval != "none" }) ||
			slices.ContainsFunc(mine, func(r Request) bool { return r.Source == src.Slug && r.Status == "pending" }) ||
			slices.ContainsFunc(attached, func(a Attachment) bool { return a.Source == src.Slug }) {
			continue
		}
		out = append(out, src)
	}
	return out, nil
}

// Editor is the igloo's attached sources as the editor extensions show them
// (spec §12.20): metadata, variable names and snippets, never a credential.
// Statuses are those the last Deliver recorded.
func (d *Delivery) Editor(ctx context.Context, iglooID string) ([]agentapi.EditorSource, error) {
	attached, err := d.Checker.Access.Attachments(ctx, iglooID)
	if err != nil {
		return nil, err
	}
	out := make([]agentapi.EditorSource, 0, len(attached))
	for _, at := range attached {
		src, err := d.Checker.Catalog.Get(ctx, at.Source)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		s := agentapi.EditorSource{Slug: src.Slug, Name: src.Name, Kind: src.Type, Environment: src.Environment, Mode: at.Mode, Status: at.Status,
			EnvVars: []string{}, Snippets: map[string]string{}}
		for _, v := range fileOf(src, Use{Mode: at.Mode, AuthMode: at.AuthMode}, "").Vars() {
			s.EnvVars = append(s.EnvVars, "IGLU_DATA_"+strings.ToUpper(strings.ReplaceAll(src.Slug, "-", "_"))+"_"+v[0])
		}
		for _, x := range Snippets(src.Type, src.Slug, at.AuthMode) {
			s.Snippets[x.Lang] = x.Code // of the Python ways the last, pandas, is the one offered
		}
		out = append(out, s)
	}
	return out, nil
}
