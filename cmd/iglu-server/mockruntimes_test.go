package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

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
	const link = "https://nodejs.org/dist/v24.0.0/node-v24.0.0-linux-x64.tar.xz"
	sum := sha256.Sum256([]byte("iglu mock runtime " + link))
	in := runtimes.Import{Lang: "node", Version: "24.0.0", URL: link, SHA256: hex.EncodeToString(sum[:]), SignatureURL: link + ".asc"}
	if _, err := svc.Import(ctx, in, runtimes.Source{Dir: src.Dir, Hosts: []string{"nodejs.org"}}); err != nil {
		t.Fatal(err)
	}
	const rust = "https://static.rust-lang.org/dist/rust-1.84.0-x86_64-unknown-linux-gnu.tar.xz"
	sum = sha256.Sum256([]byte("iglu mock runtime " + rust))
	signed := runtimes.Import{Lang: "rust", Version: "1.84.0", URL: rust, SHA256: hex.EncodeToString(sum[:]), SignatureURL: rust + ".asc"}
	if _, err := svc.Import(ctx, signed, runtimes.Source{Dir: src.Dir, Hosts: []string{"static.rust-lang.org"}}); err != nil {
		t.Fatal(err)
	}
}
