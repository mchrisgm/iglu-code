package ownpage

import (
	"encoding/binary"
	"testing"
)

// wsFrame is one client-to-server WebSocket frame: masked, as browsers send.
func wsFrame(opcode byte, payload int) []byte {
	b := []byte{0x80 | opcode}
	switch {
	case payload < 126:
		b = append(b, 0x80|byte(payload)) //nolint:gosec // G115: payload < 126 here
	case payload < 1<<16:
		b = append(b, 0x80|126, byte(payload>>8), byte(payload)) //nolint:gosec // G115: payload < 65536 here
	default:
		b = append(b, 0x80|127)
		b = binary.BigEndian.AppendUint64(b, uint64(payload))
	}
	b = append(b, 1, 2, 3, 4)
	return append(b, make([]byte, payload)...)
}

func TestOnlyDataFramesBeyondHeartbeatsCountAsActivity(t *testing.T) {
	for _, c := range []struct {
		name   string
		stream []byte
		want   bool
	}{
		{"a keystroke", wsFrame(2, 80), true},
		{"text", wsFrame(1, 40), true},
		{"a ping", wsFrame(9, 4), false},
		{"a pong", wsFrame(10, 4), false},
		{"an app keep-alive", wsFrame(2, 13), false},
		{"a close", wsFrame(8, 2), false},
		{"pings, then a large message", append(append(wsFrame(9, 0), wsFrame(2, 13)...), wsFrame(2, 70000)...), true},
		{"a message of 300 bytes", wsFrame(2, 300), true},
	} {
		var whole, bytewise Frames
		got := whole.Feed(c.stream)
		one := false
		for _, b := range c.stream {
			one = bytewise.Feed([]byte{b}) || one
		}
		if got != c.want || one != c.want {
			t.Errorf("%s: whole %v, byte by byte %v, want %v", c.name, got, one, c.want)
		}
	}
}
