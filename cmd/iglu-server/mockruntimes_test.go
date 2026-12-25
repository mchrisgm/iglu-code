package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestTheMockImportsRuntimesWithNothingExternal(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", t.TempDir())
	svc := runtimes.New(pool)
	if err := mockRuntimeImports(ctx, config, svc); err != nil {
		t.Fatal(err)
	}
	var src runtimes.Source
	if err := config.Decode("runtimes.store_dir", &src.Dir); err != nil || src.Dir == "" {
		t.Fatalf("store_dir %q, %v", src.Dir, err)
	}
	if err := config.Decode("runtimes.download_hosts", &src.Hosts); err != nil {
		t.Fatal(err)
	}
	const link = "https://nodejs.org/dist/v24.0.0/node-v24.0.0-linux-x64.tar.xz"
	sum := sha256.Sum256([]byte("iglu mock runtime " + link))
	in := runtimes.Import{Lang: "node", Version: "24.0.0", URL: link, SHA256: hex.EncodeToString(sum[:]), SignatureURL: "https://nodejs.org/dist/v24.0.0/SHASUMS256.txt.asc"}
	if _, err := svc.Import(ctx, in, src); err != nil {
		t.Fatal(err)
	}

	// Check for updates offers versions of each language for Linux and for
	// Windows, and each imports.
	found, problems, err := svc.CheckForUpdates(ctx, src, true, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC))
	if err != nil || len(problems) != 0 || len(found) != 16 {
		t.Fatalf("found %+v, problems %+v, %v", found, problems, err)
	}
	for _, a := range found {
		if a.SHA256 == "" && a.SHA512 == "" { // R: the admin brings the checksum
			a.SHA256 = mockSum(a.URL)
		}
		if _, err := svc.Import(ctx, runtimes.Import{Lang: a.Lang, Version: a.Version, Windows: a.Windows, URL: a.URL, SHA256: a.SHA256, SHA512: a.SHA512, SignatureURL: a.SignatureURL}, src); err != nil {
			t.Errorf("%s %s: %v", a.Lang, a.Version, err)
		}
	}
}
