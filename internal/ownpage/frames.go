package ownpage

import "encoding/binary"

// heartbeatBytes is the largest WebSocket message taken for a heartbeat.
//
// shortcut: a size rule, not the app's protocol. VS Code's keep-alive and
// acknowledgement messages are 13-byte headers with no body (a little more
// when compressed), while a keystroke or a command is a message of tens of
// bytes at least. Decode the messages per app if an app's heartbeats grow.
const heartbeatBytes = 24

// Frames follows the client-to-server half of a WebSocket stream (RFC 6455
// §5.2) and notes data frames larger than a heartbeat. Pings, pongs, closes
// and heartbeats are not someone working (spec §20).
type Frames struct {
	head [14]byte
	n    int    // header bytes read so far
	need int    // header length, once the second byte is in
	skip uint64 // payload bytes still to pass over
}

// Feed reads the next bytes of the stream and says whether a frame that
// counts as activity began in them.
func (f *Frames) Feed(p []byte) (active bool) {
	for len(p) > 0 {
		if f.skip > 0 {
			k := min(uint64(len(p)), f.skip)
			f.skip -= k
			p = p[k:]
			continue
		}
		f.head[f.n] = p[0]
		f.n++
		p = p[1:]
		if f.n == 2 {
			f.need = 2
			switch f.head[1] & 0x7f {
			case 126:
				f.need += 2
			case 127:
				f.need += 8
			}
			if f.head[1]&0x80 != 0 {
				f.need += 4 // the mask
			}
		}
		if f.n < 2 || f.n < f.need {
			continue
		}
		length := uint64(f.head[1] & 0x7f)
		switch length {
		case 126:
			length = uint64(binary.BigEndian.Uint16(f.head[2:4]))
		case 127:
			length = binary.BigEndian.Uint64(f.head[2:10])
		}
		// Opcodes 0-2 carry data; 8 and up are control frames.
		if f.head[0]&0x0f < 8 && length > heartbeatBytes {
			active = true
		}
		f.skip, f.n, f.need = length, 0, 0
	}
	return active
}
