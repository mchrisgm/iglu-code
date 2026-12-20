package runtimes

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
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
	signer, detached, sums := testSigner(t)
	rust := []byte("rust 1.84.0 build")
	rustSum := sha256.Sum256(rust)
	node := []byte("node 24.1.0 build")
	nodeSum := sha256.Sum256(node)
	dotnet := []byte("dotnet 10.0.405 build")
	dotnet256, dotnet512 := sha256.Sum256(dotnet), sha512.Sum512(dotnet)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/python.tar.gz":
			_, _ = w.Write(artifact)
		case "/moved":
			http.Redirect(w, r, "/python.tar.gz", http.StatusFound)
		case "/rust.tar.xz":
			_, _ = w.Write(rust)
		case "/rust.tar.xz.asc":
			_, _ = w.Write(detached(rust))
		case "/forged.asc":
			_, _ = w.Write(detached([]byte("something else")))
		case "/node.tar.xz":
			_, _ = w.Write(node)
		case "/SHASUMS256.txt.asc":
			_, _ = w.Write(sums(hex.EncodeToString(nodeSum[:]) + "  node.tar.xz\n"))
		case "/dotnet.tar.gz":
			_, _ = w.Write(dotnet)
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
	s.Signers = map[string]Signer{"rust": signer, "node": {Keys: signer.Keys, Sums: true}}
	scanFails := false
	s.Scanner = func(_ context.Context, artifact string) (json.RawMessage, error) {
		if scanFails {
			return nil, errors.New("trivy is not installed on the Iglu host")
		}
		if _, err := os.Stat(artifact); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"scanner":"trivy","counts":{},"fixable":{},"top":[]}`), nil
	}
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
	var no *Refusal
	if _, err := New(pool).Import(ctx, in, src); !errors.As(err, &no) || no.Code != "no_scanner" {
		t.Errorf("without a scanner: %v", err)
	}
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

	scanFails = true
	refused("scan_failed", in, src)
	if n := count(t, s); n != 0 {
		t.Errorf("%d versions after a failed scan", n)
	}
	scanFails = false
	ref, err := s.Import(ctx, in, src)
	if err != nil || ref != good {
		t.Fatalf("import = %q, %v", ref, err)
	}
	kept, err := os.ReadFile(filepath.Join(dir, good)) //nolint:gosec // a test folder
	if err != nil || string(kept) != string(artifact) {
		t.Errorf("stored %q, %v", kept, err)
	}
	all, _ := s.List(ctx)
	if len(all) != 1 || all[0].Sha256 != good || all[0].ArtifactRef != good || all[0].PublishedAt.Valid || !all[0].ScannedAt.Valid || len(all[0].ScanJson) == 0 {
		t.Errorf("catalogue %+v", all)
	}

	if _, err := s.SetStatus(ctx, "python", "3.13.1", "supported", ""); err != nil {
		t.Fatal(err)
	}
	refused("published", in, src)

	rustIn := Import{Lang: "rust", Version: "1.84.0", URL: at("/rust.tar.xz"), SHA256: hex.EncodeToString(rustSum[:])}
	refused("signature_missing", rustIn, src)
	forged := rustIn
	forged.SignatureURL = at("/forged.asc")
	refused("signature_invalid", forged, src)
	if _, err := os.Stat(filepath.Join(dir, rustIn.SHA256)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an artifact with a bad signature is kept: %v", err)
	}
	rustIn.SignatureURL = at("/rust.tar.xz.asc")
	nodeIn := Import{Lang: "node", Version: "24.1.0", URL: at("/node.tar.xz"), SHA256: hex.EncodeToString(nodeSum[:]), SignatureURL: at("/SHASUMS256.txt.asc")}
	dotnetIn := Import{Lang: "dotnet", Version: "10.0.405", URL: at("/dotnet.tar.gz"), SHA512: hex.EncodeToString(dotnet512[:])}
	both := dotnetIn
	both.SHA256 = hex.EncodeToString(dotnet256[:])
	refused("invalid", both, src)
	refused("invalid", Import{Lang: "dotnet", Version: "10.0.405", URL: dotnetIn.URL}, src)
	refused("invalid", Import{Lang: "dotnet", Version: "10.0.405", URL: dotnetIn.URL, SHA512: good}, src)
	wrong512 := dotnetIn
	wrong512.SHA512 = hex.EncodeToString(make([]byte, 64))
	refused("checksum_mismatch", wrong512, src)
	for _, in := range []Import{rustIn, nodeIn, dotnetIn} {
		if _, err := s.Import(ctx, in, src); err != nil {
			t.Fatalf("%s: %v", in.Lang, err)
		}
	}
	all, _ = s.List(ctx)
	for _, r := range all {
		if r.Lang == "dotnet" && (r.Sha256 != hex.EncodeToString(dotnet256[:]) || r.ArtifactRef != r.Sha256) {
			t.Errorf(".NET kept as %+v, want its SHA-256", r)
		}
		if r.SignatureOk != (r.Lang == "rust" || r.Lang == "node") {
			t.Errorf("%s %s signature_ok = %v", r.Lang, r.Version, r.SignatureOk)
		}
	}
}

func count(t *testing.T, s *Service) int {
	t.Helper()
	all, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(all)
}
