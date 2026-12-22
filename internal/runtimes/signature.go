package runtimes

import (
	"bufio"
	"bytes"
	"embed"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
)

// keyFiles are upstream's release signing keys, fetched from each project's
// own published key source; signature_test.go pins their fingerprints.
//
//go:embed keys/*.asc
var keyFiles embed.FS

// Signer is how one upstream signs its releases with OpenPGP: the keys it
// signs with, and whether it signs a SHASUMS256.txt listing the artifacts
// (Node.js) rather than each artifact (a detached signature).
type Signer struct {
	Keys openpgp.EntityList
	Sums bool
}

// UpstreamSigners are the upstreams that sign their releases (spec §12.22):
// Node.js (a signed SHASUMS256.txt), Adoptium Temurin, Rust and Go (a
// signature per artifact; Go's by Google's Linux package signing key). The
// others publish no OpenPGP signature.
func UpstreamSigners() map[string]Signer {
	return map[string]Signer{
		"node": {Keys: keys("keys/node.asc"), Sums: true},
		"java": {Keys: keys("keys/java.asc")},
		"rust": {Keys: keys("keys/rust.asc")},
		"go":   {Keys: keys("keys/go.asc")},
	}
}

func keys(name string) openpgp.EntityList {
	f, err := keyFiles.Open(name)
	if err != nil {
		panic(err)
	}
	defer func() { _ = f.Close() }()
	list, err := openpgp.ReadArmoredKeyRing(f)
	if err != nil {
		panic(fmt.Sprintf("runtimes: %s: %v", name, err))
	}
	return list
}

// maxSignature caps a downloaded signature or signed checksum list.
const maxSignature = 1 << 20

// checkSums verifies a signed SHASUMS256.txt and that it lists the
// artifact at link with checksum sum.
func checkSums(signer Signer, signed []byte, link *url.URL, sum string) error {
	block, _ := clearsign.Decode(signed)
	if block == nil {
		return &Refusal{"signature_invalid", "The signature file is not a signed checksum list."}
	}
	if _, err := block.VerifySignature(signer.Keys, nil); err != nil {
		return &Refusal{"signature_invalid", "The checksum list's signature does not check out against upstream's release keys: " + err.Error() + "."}
	}
	name, err := url.PathUnescape(path.Base(link.Path))
	if err != nil {
		return &Refusal{"invalid", "The download address has a malformed file name."}
	}
	lines := bufio.NewScanner(bytes.NewReader(block.Plaintext))
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			if strings.ToLower(fields[0]) != sum {
				return &Refusal{"signature_invalid", "The signed checksum list gives " + name + " the SHA-256 " + fields[0] + ", not " + sum + "."}
			}
			return nil
		}
	}
	return &Refusal{"signature_invalid", "The signed checksum list does not list " + name + "."}
}

// checkDetached verifies a detached signature, armored or binary, over the
// artifact in file.
func checkDetached(signer Signer, signature []byte, file *os.File) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	check := openpgp.CheckDetachedSignature
	if bytes.HasPrefix(bytes.TrimSpace(signature), []byte("-----BEGIN PGP")) {
		check = openpgp.CheckArmoredDetachedSignature
	}
	if _, err := check(signer.Keys, file, bytes.NewReader(signature), nil); err != nil {
		return &Refusal{"signature_invalid", "The artifact's signature does not check out against upstream's release keys: " + err.Error() + "."}
	}
	return nil
}
