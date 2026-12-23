package guac

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Fake is a guacd for mock mode (spec §30). It draws a test pattern, records
// it as guacd does, and answers the keyboard, the mouse, the clipboard and
// files enough to try the page around it.
type Fake struct {
	// Asked hears of the connection parameters that came, by name.
	Asked func(map[string]string)
	// Lacks are parameters it does not know, as an older guacd would not.
	Lacks []string
	// Every is how often the picture changes; 0 means each second.
	Every time.Duration
}

var fakeParameters = []string{"hostname", "port", "username", "password", "security", "ignore-cert", "cert-tofu", "cert-fingerprints",
	"disable-copy", "disable-paste", "enable-printing", "enable-audio-input", "enable-sftp", "enable-drive", "drive-name", "drive-path", "create-drive-path",
	"resize-method", "enable-font-smoothing", "client-name", "recording-path", "recording-name", "create-recording-path", "recording-write-existing", "recording-include-keys"}

// Serve answers on ln until ctx ends.
func (f *Fake) Serve(ctx context.Context, ln net.Listener) error {
	defer context.AfterFunc(ctx, func() { _ = ln.Close() })()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("guac: the practice gateway: %w", err)
		}
		go func() {
			defer context.AfterFunc(ctx, func() { _ = c.Close() })()
			defer func() { _ = c.Close() }()
			if err := f.session(c); err != nil {
				slog.WarnContext(ctx, "a practice desktop ended", "event", "mock.desktop_ended", "error", err.Error())
			}
		}()
	}
}

// screen is one connection to the fake.
type screen struct {
	mu            sync.Mutex
	c             net.Conn
	record        *os.File
	width, height int
	params        map[string]string
	clip          string // the clipboard inside
	file          string // the last file that came in, by name
	received      []byte
	download      []byte // what is left to send of a file on its way out
	streams       map[string]string
	ctrl          bool
	typed         string
}

const fakeStream = "1" // the only stream the fake has open to the browser

func (s *screen) draw(instructions ...[]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := bytes.Join(instructions, nil)
	if s.record != nil {
		if _, err := s.record.Write(all); err != nil {
			return err
		}
	}
	_, err := s.c.Write(all)
	return err
}

func (f *Fake) session(c net.Conn) error {
	r := NewReader(c)
	hello := map[string][]string{}
	names := append([]string{"VERSION_1_5_0"}, fakeParameters...)
	for _, l := range f.Lacks {
		names = deleteName(names, l)
	}
	for hello["connect"] == nil {
		in, err := r.Next()
		if err != nil {
			return nil // as a health check does
		}
		for _, i := range in {
			args, err := Args(i.Raw)
			if err != nil {
				return err
			}
			hello[i.Opcode] = append([]string{}, args...)
			if i.Opcode == "select" {
				if _, err := c.Write(Encode(append([]string{"args"}, names...)...)); err != nil {
					return err
				}
			}
		}
	}
	s := &screen{c: c, params: map[string]string{}, streams: map[string]string{}, width: 1024, height: 768}
	for i, v := range hello["connect"] {
		if i < len(names) {
			s.params[names[i]] = v
		}
	}
	if f.Asked != nil {
		f.Asked(s.params)
	}
	s.resize(hello["size"])
	if name := s.params["recording-name"]; name != "" {
		file, err := os.OpenFile(filepath.Join(s.params["recording-path"], filepath.Base(name)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640) //nolint:gosec // G302: as guacd makes it
		if err == nil {
			s.record = file
			defer func() { _ = file.Close() }()
		}
	}
	// guacd greets a page with a sync that its recording does not have.
	if _, err := c.Write(append(Encode("ready", "$practice-desktop"), Encode("sync", now())...)); err != nil {
		return err
	}
	if s.params["username"] == "" || s.params["password"] == "" {
		_, err := c.Write(Encode("error", "The sign-in failed.", "769"))
		return err
	}
	if err := s.paint(); err != nil {
		return err
	}
	stop := make(chan struct{})
	defer close(stop)
	go s.tick(stop, f.Every)
	for {
		in, err := r.Next()
		if err != nil {
			return nil // the browser left
		}
		for _, i := range in {
			args, err := Args(i.Raw)
			if err != nil {
				return err
			}
			if i.Opcode == "disconnect" {
				return nil
			}
			if err := s.answer(i.Opcode, args); err != nil {
				return err
			}
		}
	}
}

func deleteName(names []string, name string) (out []string) {
	for _, n := range names {
		if n != name {
			out = append(out, n)
		}
	}
	return out
}

func (s *screen) resize(size []string) {
	if len(size) < 2 {
		return
	}
	w, _ := strconv.Atoi(size[0])
	h, _ := strconv.Atoi(size[1])
	s.width, s.height = min(max(w, 320), 4096), min(max(h, 240), 4096)
}

func now() string { return strconv.FormatInt(time.Now().UnixMilli(), 10) }

func rect(x, y, w, h int, c color.RGBA) []byte {
	n := strconv.Itoa
	return append(Encode("rect", "0", n(x), n(y), n(w), n(h)), Encode("cfill", "14", "0", n(int(c.R)), n(int(c.G)), n(int(c.B)), "255")...)
}

var (
	sky   = color.RGBA{0x12, 0x3a, 0x63, 0xff}
	bar   = color.RGBA{0x0b, 0x17, 0x28, 0xff}
	paper = color.RGBA{0xf4, 0xf8, 0xfc, 0xff}
	bars  = []color.RGBA{{0xff, 0xff, 0xff, 0xff}, {0xff, 0xe0, 0x4d, 0xff}, {0x4d, 0xd8, 0xe6, 0xff}, {0x5c, 0xcb, 0x7a, 0xff}, {0xc8, 0x6b, 0xd6, 0xff}, {0xe8, 0x5d, 0x5d, 0xff}, {0x4b, 0x7b, 0xe5, 0xff}}
)

// text draws a line of text on a plain colour, with the stream it uses.
func text(x, y, scale int, line string, on, ink color.RGBA) []byte {
	face := basicfont.Face7x13
	small := image.NewRGBA(image.Rect(0, 0, max(font.MeasureString(face, line).Ceil(), 1), 16))
	for i := range small.Pix {
		small.Pix[i] = [4]uint8{on.R, on.G, on.B, 0xff}[i%4]
	}
	(&font.Drawer{Dst: small, Src: image.NewUniform(ink), Face: face, Dot: fixed.P(0, 12)}).DrawString(line)
	big := image.NewRGBA(image.Rect(0, 0, small.Rect.Dx()*scale, small.Rect.Dy()*scale))
	for py := range big.Rect.Dy() {
		for px := range big.Rect.Dx() {
			big.SetRGBA(px, py, small.RGBAAt(px/scale, py/scale))
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, big) // to memory
	return bytes.Join([][]byte{Encode("img", "3", "14", "0", "image/png", strconv.Itoa(x), strconv.Itoa(y)),
		Encode("blob", "3", base64.StdEncoding.EncodeToString(b.Bytes())), Encode("end", "3")}, nil)
}

func (s *screen) paint() error {
	n := strconv.Itoa
	out := [][]byte{Encode("size", "0", n(s.width), n(s.height)), rect(0, 0, s.width, s.height, sky)}
	each := s.width / len(bars)
	for i, c := range bars {
		out = append(out, rect(i*each, s.height/3, each+1, s.height/3, c))
	}
	out = append(out, rect(0, s.height-40, s.width, 40, bar), rect(24, 24, 48, 56, paper),
		text(88, 28, 2, "Practice Windows desktop", sky, paper), text(88, 64, 1, "This is a test pattern. Click the page on the left to download a file.", sky, paper), s.line(), Encode("sync", now()))
	return s.draw(out...)
}

// line is the taskbar, which shows what was typed last.
func (s *screen) line() []byte {
	return append(rect(0, s.height-40, s.width, 40, bar), text(16, s.height-28, 1, "> "+s.typed+"_", bar, paper)...)
}

// tick moves a mark along the bars, so that a recording has something to play.
func (s *screen) tick(stop <-chan struct{}, every time.Duration) {
	if every <= 0 {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for i := 0; ; i++ {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		w, h := s.width, s.height
		s.mu.Unlock()
		steps := max(w/24, 1)
		if s.draw(rect(0, h*2/3, w, 12, sky), rect(i%steps*24, h*2/3, 24, 12, paper), Encode("sync", now())) != nil {
			return
		}
	}
}

const ctrlLeft, ctrlRight, keyC, keyV, backspace = "65507", "65508", "99", "118", "65288"

func (s *screen) answer(opcode string, args []string) error {
	switch opcode {
	case "size":
		s.mu.Lock()
		s.resize(args)
		s.mu.Unlock()
		return s.paint()
	case "mouse":
		if len(args) > 2 && args[2] == "1" {
			x, _ := strconv.Atoi(args[0])
			y, _ := strconv.Atoi(args[1])
			if x >= 24 && x < 72 && y >= 24 && y < 80 {
				return s.send()
			}
		}
	case "key":
		if len(args) < 2 {
			return nil
		}
		return s.key(args[0], args[1] == "1")
	case "clipboard", "file":
		if len(args) > 1 {
			s.streams[args[0]], s.received = opcode, nil
			if opcode == "file" && len(args) > 2 {
				s.file = strings.Map(func(r rune) rune {
					if r == '/' || r == '\\' {
						return '_'
					}
					return r
				}, args[2])
			}
			return s.say(Encode("ack", args[0], "OK", success))
		}
	case "blob":
		if len(args) > 1 && s.streams[args[0]] != "" {
			data, err := base64.StdEncoding.DecodeString(args[1])
			if err != nil {
				return err
			}
			s.received = append(s.received, data...)
			return s.say(Encode("ack", args[0], "OK", success))
		}
	case "end":
		if len(args) > 0 {
			return s.arrived(args[0])
		}
	case "ack":
		if len(args) > 2 && args[0] == fakeStream && s.download != nil {
			return s.more(args[2])
		}
	}
	return nil
}

func (s *screen) say(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.c.Write(b)
	return err
}

func (s *screen) arrived(stream string) error {
	kind := s.streams[stream]
	delete(s.streams, stream)
	switch kind {
	case "clipboard":
		if s.params["disable-paste"] != "true" {
			s.clip = string(s.received)
		}
	case "file":
		if s.params["enable-drive"] == "true" && s.file != "" {
			if err := os.WriteFile(filepath.Join(s.params["drive-path"], s.file), s.received, 0o600); err != nil {
				return err
			}
			s.typed = "received " + s.file
			return s.draw(s.line(), Encode("sync", now()))
		}
	}
	return nil
}

func (s *screen) key(sym string, down bool) error {
	switch {
	case sym == ctrlLeft || sym == ctrlRight:
		s.ctrl = down
		return nil
	case !down:
		return nil
	case s.ctrl && sym == keyC:
		if s.params["disable-copy"] == "true" || s.typed == "" {
			return nil
		}
		return s.say(bytes.Join([][]byte{Encode("clipboard", "2", "text/plain"), Encode("blob", "2", base64.StdEncoding.EncodeToString([]byte(s.typed))), Encode("end", "2")}, nil))
	case s.ctrl && sym == keyV:
		s.typed += s.clip
	case sym == backspace:
		if r := []rune(s.typed); len(r) > 0 {
			s.typed = string(r[:len(r)-1])
		}
	default:
		if n, err := strconv.Atoi(sym); err == nil && n >= 0x20 && n < 0x7f {
			s.typed += string(rune(n))
		}
	}
	return s.draw(s.line(), Encode("sync", now()))
}

// send starts to send the last file that came in, or one of its own.
func (s *screen) send() error {
	if s.params["enable-drive"] != "true" || s.download != nil {
		return nil
	}
	name, body := "practice.csv", []byte("month,amount\n2026-10,120\n2026-11,135\n")
	if s.file != "" {
		if b, err := os.ReadFile(filepath.Join(s.params["drive-path"], s.file)); err == nil { //nolint:gosec // G304: the name has no folder in it
			name, body = s.file, b
		}
	}
	s.download = body
	return s.say(Encode("file", fakeStream, "application/octet-stream", name))
}

// more sends the next piece of a file once the last was acknowledged.
func (s *screen) more(status string) error {
	if status != success {
		s.download = nil
		return nil
	}
	if len(s.download) == 0 {
		s.download = nil
		return s.say(Encode("end", fakeStream))
	}
	n := min(len(s.download), 4096)
	piece := s.download[:n]
	s.download = s.download[n:]
	return s.say(Encode("blob", fakeStream, base64.StdEncoding.EncodeToString(piece)))
}
