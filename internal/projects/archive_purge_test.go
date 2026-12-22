package projects

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func starter(t *testing.T, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: "README.md", Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPurgeDeletesOnlyOldArchivesNothingNames(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	a := NewArchives(pool, keys)
	save := func(name string) string {
		u, err := a.Save(ctx, starter(t, name), "")
		if err != nil {
			t.Fatal(err)
		}
		return u.Ref
	}
	unused, young, named, proposed, earlier, again := save("unused"), save("young"), save("named"), save("proposed"), save("earlier"), save("again")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE repo_template_archives SET created_at = now() - interval '25 hours' WHERE sha256 <> $1`, young)
	exec(`INSERT INTO repo_templates (id, name, source, ref) VALUES ('mine', 'Mine', 'upload', $1)`, named)
	// A change still waiting for its second approval, and an earlier version
	// that a roll back would bring back.
	exec(`INSERT INTO change_requests (author_provider, kind, operation, method, path, body, status, expires_at)
		VALUES ('microsoft', 'repo_template', 'CreateRepoTemplate', 'POST', '/x', jsonb_build_object('ref', $1::text), 'pending', now() + interval '7 days')`, proposed)
	exec(`INSERT INTO object_versions (object_type, object_id, version, json) VALUES ('repo_template', 'mine', 1, jsonb_build_object('ref', $1::text))`, earlier)
	save("again") // uploaded anew: its day starts over

	gone, err := a.Purge(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gone, []string{unused}) {
		t.Errorf("purged %v, want only %s", gone, unused)
	}
	for what, ref := range map[string]string{"young": young, "named": named, "proposed": proposed, "earlier": earlier, "again": again} {
		if ok, err := a.Exists(ctx, ref); err != nil || !ok {
			t.Errorf("the %s archive is gone (%v)", what, err)
		}
	}
}
