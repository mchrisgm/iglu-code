// Package guac speaks the Guacamole protocol to guacd, Apache Guacamole's
// gateway, which turns a Windows igloo's remote desktop into drawing
// instructions for the browser (spec §12.18).
// Source: https://guacamole.apache.org/doc/1.6.0/gug/guacamole-protocol.html
package guac

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxInstruction is more than any instruction guacd or a browser sends: guacd
// cuts pictures and files into blobs of a few kilobytes.
const maxInstruction = 1 << 20

var errMalformed = errors.New("guac: the instruction is malformed")

// Encode is one instruction: each element with its length in characters.
func Encode(elements ...string) []byte {
	var b bytes.Buffer
	for i, e := range elements {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(utf8.RuneCountInString(e)))
		b.WriteByte('.')
		b.WriteString(e)
	}
	b.WriteByte(';')
	return b.Bytes()
}

// element reads the element at the start of b: its text, how many bytes it
// takes with the mark after it, and that mark, ',' or ';'. It gives n 0 when b
// does not hold all of it.
func element(b []byte) (text []byte, n int, mark byte, err error) {
	dot := bytes.IndexByte(b[:min(len(b), 8)], '.')
	if dot < 0 {
		if len(b) >= 8 {
			return nil, 0, 0, errMalformed
		}
		return nil, 0, 0, nil
	}
	count, err := strconv.ParseUint(string(b[:dot]), 10, 31)
	if err != nil || count > maxInstruction {
		return nil, 0, 0, errMalformed
	}
	at := dot + 1
	for left := int(count); left > 0; { //nolint:gosec // G115: bounded above
		if len(b) < at+left {
			return nil, 0, 0, nil
		}
		chunk := b[at : at+left]
		at += left
		left = 0
		for _, c := range chunk {
			if c&0xc0 == 0x80 { // inside a character that was counted already
				left++
			}
		}
	}
	for at < len(b) && b[at]&0xc0 == 0x80 {
		at++
	}
	if at >= len(b) {
		return nil, 0, 0, nil
	}
	if b[at] != ',' && b[at] != ';' {
		return nil, 0, 0, errMalformed
	}
	return b[dot+1 : at], at + 1, b[at], nil
}

// first is the first instruction in b: its opcode and its length in bytes, 0
// when b does not hold all of it.
func first(b []byte) (opcode []byte, n int, err error) {
	for {
		text, used, mark, err := element(b[n:])
		if err != nil || used == 0 {
			if err == nil && len(b) > maxInstruction {
				err = errMalformed
			}
			return nil, 0, err
		}
		if n == 0 {
			opcode = text
		}
		n += used
		if mark == ';' {
			if !utf8.Valid(b[:n]) { // guacd counts a stray byte as a character, and would see other instructions than Iglu
				return nil, 0, errMalformed
			}
			return opcode, n, nil
		}
	}
}

// Args are the elements of one whole instruction after its opcode.
func Args(raw []byte) (out []string, err error) {
	for i := 0; len(raw) > 0; i++ {
		text, n, _, err := element(raw)
		if err != nil || n == 0 {
			return nil, errMalformed
		}
		if i > 0 {
			out = append(out, string(text))
		}
		raw = raw[n:]
	}
	return out, nil
}

// Instruction is one whole instruction as it came.
type Instruction struct {
	Opcode string
	Raw    []byte
}

// Split takes the instructions of a message apart. Every message of a browser
// holds whole ones.
func Split(message []byte) (out []Instruction, err error) {
	for len(message) > 0 {
		opcode, n, err := first(message)
		if err != nil || n == 0 {
			return nil, errMalformed
		}
		out = append(out, Instruction{string(opcode), message[:n]})
		message = message[n:]
	}
	return out, nil
}

// Reader reads instructions from a stream.
type Reader struct {
	src        io.Reader
	buf        []byte
	start, end int
}

// NewReader reads from src.
func NewReader(src io.Reader) *Reader { return &Reader{src: src, buf: make([]byte, 64<<10)} }

// Next waits for something to come and returns every whole instruction there is.
// They are valid until the next call.
func (r *Reader) Next() (out []Instruction, err error) {
	for {
		for r.start < r.end {
			opcode, n, err := first(r.buf[r.start:r.end])
			if err != nil {
				return nil, err
			}
			if n == 0 {
				break
			}
			out = append(out, Instruction{string(opcode), r.buf[r.start : r.start+n]})
			r.start += n
		}
		if len(out) > 0 {
			return out, nil
		}
		if r.start > 0 {
			r.end = copy(r.buf, r.buf[r.start:r.end])
			r.start = 0
		}
		if r.end == len(r.buf) {
			r.buf = append(r.buf, make([]byte, len(r.buf))...)
		}
		n, err := r.src.Read(r.buf[r.end:])
		r.end += n
		if n == 0 && err != nil {
			return nil, err
		}
	}
}

// Problem is an error that guacd reported, with a status of the protocol.
// Source: https://guacamole.apache.org/doc/1.6.0/gug/protocol-reference.html#status-codes
type Problem struct {
	Status  int
	Message string
}

func (p *Problem) Error() string { return fmt.Sprintf("guacd: %s (%d)", p.Message, p.Status) }

// ProblemOf reads an error instruction.
func ProblemOf(raw []byte) *Problem {
	args, err := Args(raw)
	if err != nil || len(args) < 2 {
		return &Problem{Message: "an error it did not explain"}
	}
	status, _ := strconv.Atoi(args[1])
	return &Problem{Status: status, Message: strings.ToValidUTF8(args[0], "?")}
}
