package runtimes

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
)

// The release keys as each project publishes them: Node.js's keys.list in
// github.com/nodejs/release-keys (less one key that expired in 2021, which
// verifies nothing now), Rust's rust-key.gpg.ascii and Adoptium's key from
// its "verify binaries" guide.
var wantKeys = map[string][]string{
	"node": {
		"108F52B48DB57BB0CC439B2997B01419BD92F80A", "114F43EE0176B71C7BC219DD50A3051F888C628D", "141F07595B7B3FFE74309A937405533BE57C7D57",
		"1C050899334244A8AF75E53792EF661D867B9DFA", "4ED778F539E3634C779C87C6D7062848A1AB005C", "56730D5401028683275BD23C23EFEFE93C4CFFFE",
		"5BE8A3F6C8A5C01D106C0AD820B1A390B168D356", "61FC681DFB92A079F1685E77973F295594EC4689", "655F3B5C1FB3FA8D1A0CA6BDE4A7D232B936D2FD",
		"71DCFD284A79C3B38668286BC97EC7A07EDE3FC1", "74F12602B6F1C4E913FAA37AD3A89613643B6201", "77984A986EBC2AA786BC0F66B01FBB92821C587A",
		"7937DFD2AB06298B2293C3187D33FF9D0246406D", "890C08DB8579162FEE0DF9DB8BEAB4DFCF555EF4", "8FCCA13FEF1D0C2E91008E09770F7A9A5AE15600",
		"93C7E9E91B49E432C2F75674B0A78B0A6C481CF6", "94AE36675C464D64BAFA68DD7434390BDBE9B9C5", "9554F04D7259F04124DE6B476D5A82AC7E37093B",
		"A363A499291CBBC940DD62E41F10027AF002F8B0", "B9AE9905FFD7803F25714661B63B535A4C206CA9", "B9E2F5981AA6E0CD28160D9FF13993A75599653C",
		"C0D6248439F1D5604AAFFB4021D900FFDB233756", "C4F0DFFF4E8C1A8236409D08E73BC641CC11F4C8", "C82FA3AE1CBEDC6BE46B9360C43CEC45C17AB93C",
		"CC68F5A3106FF448322E48ED27F5E38D5B0A215F", "DD792F5973C6DE52C432CBDAC77ABFA00DDBF2B7", "DD8F2338BAE7501E3DD5AC78C273792F7D83545D",
		"F97B429D4DB00B9643F6A4C645D265CD0412B8B5", "FD3A5288F042B6850C66B31F09FE44734EB7990E",
	},
	"rust": {"108F66205EAEB0AAA8DD5E1C85AB96E6FA1BE5FE"},
	"java": {"3B04D753C9050D9A5D343F39843C48A565F8F04B"},
	// https://www.google.com/linuxrepositories/
	"go": {"EB4C1BFD4F042F6DDDCCEC917721F63BD38B4796"},
}

func TestTheEmbeddedKeysAreUpstreamsPublishedKeys(t *testing.T) {
	for lang, signer := range UpstreamSigners() {
		var got []string
		for _, e := range signer.Keys {
			got = append(got, fmt.Sprintf("%X", e.PrimaryKey.Fingerprint))
		}
		slices.Sort(got)
		want := slices.Sorted(slices.Values(wantKeys[lang]))
		if !slices.Equal(got, want) {
			t.Errorf("%s keys %v, want %v", lang, got, want)
		}
	}
}

func TestARealNodeChecksumListChecksOut(t *testing.T) {
	signed, err := os.ReadFile("testdata/node-v22.12.0-SHASUMS256.txt.asc")
	if err != nil {
		t.Fatal(err)
	}
	node := UpstreamSigners()["node"]
	link, _ := url.Parse("https://nodejs.org/dist/v22.12.0/node-v22.12.0-linux-x64.tar.xz")
	const sum = "22982235e1b71fa8850f82edd09cdae7e3f32df1764a9ec298c72d25ef2c164f"
	if err := checkSums(node, signed, link, sum); err != nil {
		t.Errorf("the published list: %v", err)
	}
	refused := func(what string, err error) {
		t.Helper()
		var no *Refusal
		if !errors.As(err, &no) || no.Code != "signature_invalid" {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("another checksum", checkSums(node, signed, link, strings.Repeat("0", 64)))
	other, _ := url.Parse("https://nodejs.org/dist/v22.12.0/node-v22.12.0-plan9.tar.xz")
	refused("an unlisted file", checkSums(node, signed, other, sum))
	refused("an edited list", checkSums(node, bytes.Replace(signed, []byte("22982235"), []byte("22982236"), 1), link, "22982236"+sum[8:]))
	refused("another upstream's keys", checkSums(UpstreamSigners()["rust"], signed, link, sum))
	refused("not a signed list", checkSums(node, []byte("hello"), link, sum))
}

// testSigner makes a throwaway signing key and functions that sign with it.
func testSigner(t *testing.T) (Signer, func([]byte) []byte, func(string) []byte) {
	t.Helper()
	key, err := openpgp.NewEntity("Test upstream", "", "release@example.org", nil)
	if err != nil {
		t.Fatal(err)
	}
	detached := func(data []byte) []byte {
		var out bytes.Buffer
		if err := openpgp.ArmoredDetachSign(&out, key, bytes.NewReader(data), nil); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	sums := func(text string) []byte {
		var out bytes.Buffer
		w, err := clearsign.Encode(&out, key.PrivateKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(text))
		_ = w.Close()
		return out.Bytes()
	}
	return Signer{Keys: openpgp.EntityList{key}}, detached, sums
}
