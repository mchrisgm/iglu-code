package runtimes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestImportKeepsOnlyAVerifiedArtifact(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}

	artifact := []byte("python 3.13.1 build")
	sum := sha256.Sum256(artifact)
	good := hex.EncodeToString(sum[:])
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/python.tar.gz":
			_, _ = w.Write(artifact)
		case "/moved":
			http.Redirect(w, r, "/python.tar.gz", http.StatusFound)
		case "/elsewhere":
			http.Redirect(w, r, "https://evil.example/python.tar.gz", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	u, _ := url.Parse(upstream.URL)
	at := func(path string) string { return "https://" + u.Hostname() + ":443" + path }
	client := upstream.Client()
	// The test server listens on a random port; send :443 there.
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, u.Host)
	}

	dir := t.TempDir()
	src := Source{Dir: dir, Hosts: []string{u.Hostname()}}
	s := New(pool)
	s.Client = client
	in := Import{Lang: "python", Version: "3.13.1", URL: at("/moved"), SHA256: good}

	refused := func(want string, in Import, src Source) {
		t.Helper()
		_, err := s.Import(ctx, in, src)
		var no *Refusal
		if !errors.As(err, &no) || no.Code != want {
			t.Errorf("%+v: err = %v, want %s", in, err, want)
		}
	}
	refused("no_store", in, Source{Hosts: src.Hosts})
	refused("invalid", Import{Lang: "cobol", Version: "1", URL: in.URL, SHA256: good}, src)
	refused("invalid", Import{Lang: "python", Version: "../x", URL: in.URL, SHA256: good}, src)
	refused("invalid", Import{Lang: "python", Version: "3.13.1", URL: "http://" + u.Hostname() + "/python.tar.gz", SHA256: good}, src)
	refused("host_not_allowed", Import{Lang: "python", Version: "3.13.1", URL: "https://evil.example/python.tar.gz", SHA256: good}, src)
	refused("host_not_allowed", Import{Lang: "python", Version: "3.13.1", URL: at("/elsewhere"), SHA256: good}, src)
	refused("download_failed", Import{Lang: "python", Version: "3.13.1", URL: at("/missing"), SHA256: good}, src)
	bad := Import{Lang: "python", Version: "3.13.1", URL: at("/python.tar.gz"), SHA256: hex.EncodeToString(make([]byte, 32))}
	refused("checksum_mismatch", bad, src)
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("a refused download leaves %v in the store", left)
	}

	ref, err := s.Import(ctx, in, src)
	if err != nil || ref != good {
		t.Fatalf("import = %q, %v", ref, err)
	}
	kept, err := os.ReadFile(filepath.Join(dir, good)) //nolint:gosec // a test folder
	if err != nil || string(kept) != string(artifact) {
		t.Errorf("stored %q, %v", kept, err)
	}
	all, _ := s.List(ctx)
	if len(all) != 1 || all[0].Sha256 != good || all[0].ArtifactRef != good || all[0].PublishedAt.Valid {
		t.Errorf("catalogue %+v", all)
	}

	if _, err := s.SetStatus(ctx, "python", "3.13.1", "supported", ""); err != nil {
		t.Fatal(err)
	}
	refused("published", in, src)
}
