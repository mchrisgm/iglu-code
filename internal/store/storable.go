package store

import "bytes"

// Storable is raw text or JSON without what PostgreSQL's text and jsonb refuse:
// broken UTF-8, and NULs written out or escaped.
func Storable(raw []byte) []byte {
	out := bytes.ReplaceAll(bytes.ToValidUTF8(raw, []byte("\uFFFD")), []byte{0}, []byte("\uFFFD"))
	for i := 0; i < len(out)-1; i++ {
		if out[i] != '\\' {
			continue
		}
		if bytes.HasPrefix(out[i:], []byte(`\u0000`)) {
			copy(out[i:], `\ufffd`)
		}
		i++ // the escaped character, which may be a backslash itself
	}
	return out
}
