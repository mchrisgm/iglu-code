package api

import (
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// An import brings the runtime catalogue's metadata, and publishes nothing
// (spec §13.4).
func TestImportBringsBackTheRuntimeCatalogueUnpublished(t *testing.T) {
	s, pool := changeServer(t)
	s.runtimes = runtimes.New(pool)
	carol := signIn(t, s, "microsoft", "carol")
	ctx := t.Context()
	q := store.New(pool)
	sha := "0000000000000000000000000000000000000000000000000000000000000001"
	if err := q.UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: "python", Version: "3.12.8", ArtifactRef: sha, Sha256: sha,
		SignatureOk: true, Notes: "The firm default.", ScanJson: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE runtimes SET status = 'current', published_at = now()"); err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["runtimes"]}`, carol).Body.Bytes()
	if _, err := pool.Exec(ctx, "DELETE FROM runtimes"); err != nil {
		t.Fatal(err)
	}

	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	if len(v.Objects) != 1 || v.Objects[0].Path != "runtimes/python" || v.Objects[0].Action != "create" || len(v.Warnings) != 1 {
		t.Fatalf("validation = %+v %v", v.Objects, v.Warnings)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","mirror":true}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	var got, notes string
	var published, signed bool
	var artifact string
	if err := pool.QueryRow(ctx, "SELECT sha256, notes, published_at IS NOT NULL, signature_ok, artifact_ref FROM runtimes").
		Scan(&got, &notes, &published, &signed, &artifact); err != nil || got != sha || notes != "The firm default." || published || signed || artifact != "" {
		t.Errorf("the version = %q %q published=%v signed=%v artifact=%q, %v", got, notes, published, signed, artifact, err)
	}
	// Without its artifact it cannot be published.
	if rec := send(s, http.MethodPut, "/api/admin/runtimes/python/3.12.8/status", `{"status":"current"}`, carol); rec.Code == http.StatusOK {
		t.Errorf("published without an artifact: %s", rec.Body)
	}
}
