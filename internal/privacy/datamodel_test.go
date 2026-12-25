package privacy

import (
	"context"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var update = flag.Bool("update", false, "rewrite the generated part of docs/data-model.md")

const (
	dataModel     = "../../docs/data-model.md"
	dataModelFrom = "<!-- Generated below: go test ./internal/privacy -run TestEveryTableIsInTheDataModel -update -->\n"
)

// purposes says what the tables without personal data are for; Tables says it
// for the others.
var purposes = map[string]string{
	"ai_providers":               "The AI assistants an igloo may use, and the hosts each needs",
	"anomaly_rules":              "The rules that raise alerts",
	"barrier_sides":              "The groups on each side of an information barrier",
	"ca_bundles":                 "Certificate authorities igloos and package tools trust",
	"capacity_nodes":             "The last reading of each Proxmox node",
	"capacity_samples":           "How full the nodes were over time",
	"change_approval_state":      "When change approval was last switched on or off",
	"code_quality_profiles":      "The checks run on each commit",
	"config_signing_keys":        "The public keys that sign configuration bundles",
	"custom_tutorials":           "Tutorials admins wrote",
	"dlp_patterns":               "Patterns the download check looks for",
	"external_groups":            "Which groups each sign-in account is in, as its provider says",
	"first_start_imports":        "Environment values imported once",
	"group_external_links":       "Which directory groups fill which Iglu groups",
	"home_ports":                 "The port of each app and site at home (extension spec §47)",
	"desktop_files_gone":         "Files of desktop recordings to delete, because their record was",
	"gpus":                       "The graphics cards of each Proxmox node, and what they are used for",
	"group_parents":              "Nested groups",
	"group_policies":             "Which policies a group has",
	"budget_events":              "The budget alerts each month has already sent",
	"group_spend":                "What each group has spent this month, for its budget",
	"group_quota_samples":        "How much of its pooled quota a group used over time",
	"igloo_orphans":              "Containers on Proxmox that no igloo owns",
	"internal_ca":                "The certificate authority Iglu makes for its own services",
	"naming_rules":               "How new repositories and projects are named",
	"package_profiles":           "Which package registries people with a policy use",
	"package_registries":         "The package registries igloos install from",
	"privacy_purge_runs":         "What each daily purge deleted",
	"branch_protection_profiles": "What a new repository's default branch asks for",
	"repo_locations":             "Where people may make new repositories",
	"repo_templates":             "The files a new repository starts with",
	"role_parents":               "Nested roles",
	"roles":                      "Roles and their permissions",
	"runtime_rollouts":           "Runtime versions being installed in many igloos",
	"scim_errors":                "What the identity provider was refused over SCIM lately",
	"scim_groups":                "The groups the identity provider sends over SCIM",
	"server_keys":                "Data keys that belong to the server",
	"setup_progress":             "Which setup steps are done",
	"site_health_checks":         "The last health checks of hosted sites",
	"status_days":                "How long each component was up on each day",
	"upgrade_checks":             "What the next release of Iglu would change here",
	"upgrades":                   "Each server's upgrades, and the release it ran before",
	"storage_checks":             "Which storages and folders were found encrypted at rest",
	"team_template_groups":       "Which groups each team template is shared with",
	"ticket_integrations":        "The connections to ServiceNow and Jira, with the names of their secrets",
	"ticket_mappings":            "What each kind of request becomes in a ticketing tool",
	"tutorial_images":            "Pictures in custom tutorials",
	"goose_db_version":           "Which migrations have run",
}

// TestEveryTableIsInTheDataModel holds the second half of docs/data-model.md
// against the database the migrations make (spec §32).
func TestEveryTableIsInTheDataModel(t *testing.T) {
	pool, _ := privacyDB(t)
	file, err := os.ReadFile(dataModel)
	if err != nil {
		t.Fatal(err)
	}
	written, have, found := strings.Cut(string(file), dataModelFrom)
	if !found {
		t.Fatalf("%s has no %q", dataModel, strings.TrimSpace(dataModelFrom))
	}
	want := tables(t, pool)
	if *update {
		// 0644: public documentation in the repository.
		if err := os.WriteFile(dataModel, []byte(written+dataModelFrom+want), 0o644); err != nil { //nolint:gosec // G306: see above
			t.Fatal(err)
		}
		return
	}
	if have != want {
		t.Error("docs/data-model.md is out of date; run go test ./internal/privacy -run TestEveryTableIsInTheDataModel -update")
	}
}

var indexDef = regexp.MustCompile(`^CREATE (UNIQUE )?INDEX (\S+) ON \S+ USING (\w+) (.*)$`)

func tables(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	query := func(sql string, args ...any) [][]string {
		rows, err := pool.Query(context.Background(), sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([]string, error) {
			v := make([]string, len(r.FieldDescriptions()))
			p := make([]any, len(v))
			for i := range v {
				p[i] = &v[i]
			}
			return v, r.Scan(p...)
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var b strings.Builder
	for _, row := range query(`SELECT relname::text FROM pg_class
		WHERE relnamespace = 'public'::regnamespace AND relkind IN ('r', 'p') AND NOT relispartition ORDER BY relname COLLATE "C"`) {
		name := row[0]
		purpose := purposes[name]
		if personal, ok := Tables[name]; ok {
			purpose = personal.Purpose
		}
		if purpose == "" {
			t.Errorf("table %s: say what it is for in purposes", name)
		}
		fmt.Fprintf(&b, "\n### Table `%s`\n\n%s.\n\n| Column | Type | Null | Default |\n|---|---|---|---|\n", name, purpose)
		for _, c := range query(`SELECT a.attname::text, format_type(a.atttypid, a.atttypmod), CASE WHEN a.attnotnull THEN 'no' ELSE 'yes' END,
				coalesce(CASE WHEN a.attgenerated <> '' THEN 'generated: ' ELSE '' END || pg_get_expr(d.adbin, d.adrelid), '')
			FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
			WHERE a.attrelid = ('public.' || quote_ident($1))::regclass AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`, name) {
			value := ""
			if c[3] != "" {
				value = "`" + strings.ReplaceAll(strings.Join(strings.Fields(c[3]), " "), "|", `\|`) + "`"
			}
			fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s |\n", c[0], c[1], c[2], value)
		}
		b.WriteString("\n")
		for _, k := range query(`SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid = ('public.' || quote_ident($1))::regclass AND contype IN ('p', 'f') ORDER BY contype DESC, 1`, name) {
			fmt.Fprintf(&b, "- `%s`\n", k[0])
		}
		for _, i := range query(`SELECT pg_get_indexdef(indexrelid) FROM pg_index
			WHERE indrelid = ('public.' || quote_ident($1))::regclass AND NOT indisprimary ORDER BY 1`, name) {
			m := indexDef.FindStringSubmatch(i[0])
			if m == nil {
				t.Fatalf("index definition %q", i[0])
			}
			kind := "Index"
			if m[1] != "" {
				kind = "Unique index"
			}
			if m[3] != "btree" {
				kind += " (" + m[3] + ")"
			}
			fmt.Fprintf(&b, "- %s `%s`: `%s`\n", kind, m[2], m[4])
		}
	}
	return b.String()
}
