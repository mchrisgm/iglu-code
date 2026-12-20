package agentapi

import (
	"encoding/base64"
	"regexp"
	"strings"
)

// AptKeyPath is where a profile's apt signing key goes (spec §9.3). The key
// is ASCII-armored, which apt reads from a .asc file; the agent removes an
// iglu-*.asc there that was not sent, and leaves other keys alone.
var AptKeyPath = regexp.MustCompile(`^/etc/apt/keyrings/iglu-[a-z0-9][a-z0-9-]{0,62}[a-z0-9]\.asc$`)

// AptKeyDir is AptKeyPath's directory.
const AptKeyDir = "/etc/apt/keyrings/"

const (
	keyBegin = "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	keyEnd   = "-----END PGP PUBLIC KEY BLOCK-----"
)

var armorHeader = regexp.MustCompile(`^[A-Za-z][A-Za-z-]*: [^\x00-\x1f\x7f]*$`)

// AptKey says whether s is one ASCII-armored OpenPGP public key of at most
// 64 KB (RFC 9580 §6): the armor, its checksum when there is one, and a
// public-key packet first. It does not check the key's signatures; apt does.
func AptKey(s string) bool {
	if len(s) > 64<<10 || strings.Contains(s, "\r") {
		return false
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if len(lines) < 4 || lines[0] != keyBegin || lines[len(lines)-1] != keyEnd {
		return false
	}
	lines = lines[1 : len(lines)-1]
	for len(lines) > 0 && lines[0] != "" { // armor headers, then a blank line
		if !armorHeader.MatchString(lines[0]) {
			return false
		}
		lines = lines[1:]
	}
	if len(lines) < 2 {
		return false
	}
	lines = lines[1:]
	var sum string
	if last := lines[len(lines)-1]; strings.HasPrefix(last, "=") {
		sum, lines = last[1:], lines[:len(lines)-1]
	}
	body, err := base64.StdEncoding.DecodeString(strings.Join(lines, ""))
	if err != nil || len(body) == 0 {
		return false
	}
	if sum != "" {
		want, err := base64.StdEncoding.DecodeString(sum)
		c := crc24(body)
		if err != nil || len(want) != 3 || want[0] != byte(c>>16) || want[1] != byte(c>>8) || want[2] != byte(c) {
			return false
		}
	}
	tag := body[0] >> 2 & 0x0f // old packet format
	if body[0]&0x40 != 0 {
		tag = body[0] & 0x3f
	}
	return body[0]&0x80 != 0 && tag == 6
}

// crc24 is the armor checksum (RFC 9580 §6.1.1).
func crc24(b []byte) uint32 {
	c := uint32(0xB704CE)
	for _, x := range b {
		c ^= uint32(x) << 16
		for range 8 {
			c <<= 1
			if c&0x1000000 != 0 {
				c ^= 0x1864CFB
			}
		}
	}
	return c & 0xFFFFFF
}
