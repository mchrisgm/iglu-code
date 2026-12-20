package agentapi

import (
	"strings"
	"testing"
)

// firmAptKey is a throwaway ed25519 public key made with gpg for these tests.
const firmAptKey = `-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEayfE0xYJKwYBBAHaRw8BAQdAFwgS7SySod6ppUk8UMOO2VNCDNyujO0ttMKG
ZwNwQuq0G0Zpcm0gYXB0IDxhcHRAZmlybS5leGFtcGxlPoiTBBMWCgA7FiEEpmKo
GH1PJgQfHX/dZl8uMpYgf/UFAmsnxNMCGwMFCwkIBwICIgIGFQoJCAsCBBYCAwEC
HgcCF4AACgkQZl8uMpYgf/VqsQEAvmofmehvCrsa62RsapA8WD0+ebzbXrObtqGZ
z7QwyMgBAP9bDCt2Y93U9Y8HP8w3gmHq63Rs+XeG7hKxSOzKQuYJ
=qbvD
-----END PGP PUBLIC KEY BLOCK-----
`

func TestAptKeyTakesOnlyAnArmoredPublicKey(t *testing.T) {
	if !AptKey(firmAptKey) {
		t.Fatal("a public key was refused")
	}
	if !AptKey(strings.TrimSuffix(firmAptKey, "\n")) {
		t.Fatal("a public key without the last newline was refused")
	}
	noSum := strings.Replace(firmAptKey, "=qbvD\n", "", 1)
	if !AptKey(noSum) {
		t.Fatal("a public key without a checksum was refused")
	}
	secret := strings.Replace(noSum, "mDME", "lDME", 1) // tag 5: a secret key
	for name, s := range map[string]string{
		"empty":          "",
		"private block":  strings.ReplaceAll(firmAptKey, "PUBLIC KEY", "PRIVATE KEY"),
		"secret packet":  secret,
		"bad checksum":   strings.Replace(firmAptKey, "=qbvD", "=AAAA", 1),
		"not base64":     strings.Replace(firmAptKey, "mDME", "m!ME", 1),
		"two blocks":     firmAptKey + firmAptKey,
		"text before":    "hello\n" + firmAptKey,
		"carriage feeds": strings.ReplaceAll(firmAptKey, "\n", "\r\n"),
		"too big":        strings.Replace(firmAptKey, "\n\n", "\n\n"+strings.Repeat("A", 64<<10)+"\n", 1),
	} {
		if AptKey(s) {
			t.Errorf("%s: accepted", name)
		}
	}
	for path, ok := range map[string]bool{
		"/etc/apt/keyrings/iglu-firm-apt.asc": true,
		"/etc/apt/keyrings/iglu-.asc":         false,
		"/etc/apt/keyrings/iglu-../x.asc":     false,
		"/etc/apt/keyrings/docker.asc":        false,
		"/etc/apt/keyrings/iglu-firm.gpg":     false,
	} {
		if AptKeyPath.MatchString(path) != ok {
			t.Errorf("%s: match should be %v", path, ok)
		}
	}
}
