package privacy

import (
	"context"
	"os"
	"slices"
	"testing"
)

// TestThePrivacyInventoryIsCurrent fails when docs/privacy.md no longer
// matches the annotations. `make generate` rewrites it.
func TestThePrivacyInventoryIsCurrent(t *testing.T) {
	onDisk, err := os.ReadFile("../../docs/privacy.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != Inventory() {
		t.Error("docs/privacy.md is out of date; run `make generate`")
	}
}

// TestEveryTableIsInTheInventory holds Tables and Impersonal against the
// database, so a new table must say whether it holds personal data.
func TestEveryTableIsInTheInventory(t *testing.T) {
	pool, _ := privacyDB(t)
	rows, err := pool.Query(context.Background(), `SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE' AND table_name <> 'goose_db_version'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		seen[name] = true
		_, personal := Tables[name]
		if impersonal := slices.Contains(Impersonal, name); personal == impersonal {
			t.Errorf("table %s: in Tables %v, in Impersonal %v; it must be in exactly one (spec §21.1)", name, personal, impersonal)
		}
	}
	for name := range Tables {
		if !seen[name] {
			t.Errorf("Tables names %s, which the database does not have", name)
		}
	}
	for _, name := range Impersonal {
		if !seen[name] {
			t.Errorf("Impersonal names %s, which the database does not have", name)
		}
	}
}
