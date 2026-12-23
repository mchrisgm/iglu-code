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
	"slices"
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

	mu      sync.Mutex
	next    int
	screens map[string]*screen // by the id of their first connection
}

var fakeParameters = []string{"hostname", "port", "username", "password", "security", "ignore-cert", "cert-tofu", "cert-fingerprints",
	"disable-copy", "disable-paste", "enable-printing", "enable-audio-input", "enable-sftp", "enable-drive", "drive-name", "drive-path", "create-drive-path",
	"resize-method", "read-only", "enable-font-smoothing", "client-name", "recording-path", "recording-name", "create-recording-path", "recording-write-existing", "recording-include-keys"}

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

// screen is one desktop, which any number of views show.
type screen struct {
	turn sync.Mutex // held while something a browser sent is answered

	mu            sync.Mutex // held while writing
	views         []*view
	record        *os.File
	width, height int
	stop          chan struct{}
	moving        sync.Once // starts tick, once there is a picture

	copies   bool
	clip     string // the clipboard inside
	file     string // the last file that came in, by name
	received []byte
	download []byte // what is left to send of a file on its way out
	streams  map[string]string
	ctrl     bool
	typed    string
}

// view is one connection to a screen.
type view struct {
	*screen
	c      net.Conn
	params map[string]string
}

const fakeStream = "1" // the only stream the fake has open to the browser

// draw shows the instructions in every view. One that is gone ends itself.
func (s *screen) draw(instructions ...[]byte) error {
	all := bytes.Join(instructions, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.record != nil {
		if _, err := s.record.Write(all); err != nil {
			return err
		}
	}
	s.tell(all)
	return nil
}

// tell sends b to every view. The caller holds mu.
func (s *screen) tell(b []byte) {
	for _, v := range s.views {
		_, _ = v.c.Write(b)
	}
}

// say answers this view alone.
func (v *view) say(b []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, err := v.c.Write(b)
	return err
}

// enter adds v to the screen with an id, or to a new one for "rdp".
func (f *Fake) enter(v *view, what string, size []string) (id string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, v.screen = what, f.screens[what]
	if v.screen == nil {
		f.next++
		id = "$practice-desktop-" + strconv.Itoa(f.next)
		v.screen = &screen{streams: map[string]string{}, width: 1024, height: 768, stop: make(chan struct{}), copies: v.params["disable-copy"] != "true"}
		v.resize(size)
		if name := v.params["recording-name"]; name != "" {
			file, err := os.OpenFile(filepath.Join(v.params["recording-path"], filepath.Base(name)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640) //nolint:gosec // G302: as guacd makes it
			if err == nil {
				v.record = file
			}
		}
		if f.screens == nil {
			f.screens = map[string]*screen{}
		}
		f.screens[id] = v.screen
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.views = append(v.views, v)
	// guacd greets a page with a sync that its recording does not have.
	if _, err := v.c.Write(append(Encode("ready", id), Encode("sync", now())...)); err != nil {
		return id, err
	}
	return id, nil
}

// leave ends a screen with its last view.
func (f *Fake) leave(v *view, id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	v.views = slices.DeleteFunc(v.views, func(o *view) bool { return o == v })
	if len(v.views) > 0 {
		return
	}
	delete(f.screens, id)
	close(v.stop)
	if v.record != nil {
		_ = v.record.Close()
		v.record = nil
	}
}

func (f *Fake) session(c net.Conn) error {
	r := NewReader(c)
	hello := map[string][]string{}
	names := append([]string{"VERSION_1_5_0"}, fakeParameters...)
	for _, l := range f.Lacks {
		names = deleteName(names, l)
	}
	what := ""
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
			if i.Opcode != "select" || len(args) == 0 {
				continue
			}
			answer := Encode(append([]string{"args"}, names...)...)
			what = args[0]
			f.mu.Lock()
			gone := strings.HasPrefix(what, "$") && f.screens[what] == nil
			f.mu.Unlock()
			if gone {
				answer = Encode("error", "Connection does not exist", "516")
			}
			if _, err := c.Write(answer); err != nil || gone {
				return err
			}
		}
	}
	v := &view{c: c, params: map[string]string{}}
	for i, value := range hello["connect"] {
		if i < len(names) {
			v.params[names[i]] = value
		}
	}
	if f.Asked != nil {
		f.Asked(v.params)
	}
	id, err := f.enter(v, what, hello["size"])
	defer f.leave(v, id)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(what, "$") && (v.params["username"] == "" || v.params["password"] == "") {
		return v.say(Encode("error", "The sign-in failed.", "769"))
	}
	v.turn.Lock()
	err = v.paint()
	v.turn.Unlock()
	if err != nil {
		return err
	}
	v.moving.Do(func() { go v.tick(f.Every) })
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
			v.turn.Lock()
			err = v.answer(i.Opcode, args)
			v.turn.Unlock()
			if err != nil {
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
func (s *screen) tick(every time.Duration) {
	if every <= 0 {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for i := 0; ; i++ {
		select {
		case <-s.stop:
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

func (v *view) answer(opcode string, args []string) error {
	if v.params["read-only"] == "true" {
		return nil
	}
	switch opcode {
	case "size":
		v.mu.Lock()
		v.resize(args)
		v.mu.Unlock()
		return v.paint()
	case "mouse":
		if len(args) > 2 && args[2] == "1" {
			x, _ := strconv.Atoi(args[0])
			y, _ := strconv.Atoi(args[1])
			if x >= 24 && x < 72 && y >= 24 && y < 80 {
				return v.send()
			}
		}
	case "key":
		if len(args) < 2 {
			return nil
		}
		return v.key(args[0], args[1] == "1")
	case "clipboard", "file":
		if len(args) > 1 {
			v.streams[args[0]], v.received = opcode, nil
			if opcode == "file" && len(args) > 2 {
				v.file = strings.Map(func(r rune) rune {
					if r == '/' || r == '\\' {
						return '_'
					}
					return r
				}, args[2])
			}
			return v.say(Encode("ack", args[0], "OK", success))
		}
	case "blob":
		if len(args) > 1 && v.streams[args[0]] != "" {
			data, err := base64.StdEncoding.DecodeString(args[1])
			if err != nil {
				return err
			}
			v.received = append(v.received, data...)
			return v.say(Encode("ack", args[0], "OK", success))
		}
	case "end":
		if len(args) > 0 {
			return v.arrived(args[0])
		}
	case "ack":
		if len(args) > 2 && args[0] == fakeStream && v.download != nil {
			return v.more(args[2])
		}
	}
	return nil
}

func (v *view) arrived(stream string) error {
	kind := v.streams[stream]
	delete(v.streams, stream)
	switch kind {
	case "clipboard":
		if v.params["disable-paste"] != "true" {
			v.clip = string(v.received)
		}
	case "file":
		if v.params["enable-drive"] == "true" && v.file != "" {
			if err := os.WriteFile(filepath.Join(v.params["drive-path"], v.file), v.received, 0o600); err != nil {
				return err
			}
			v.typed = "received " + v.file
			return v.draw(v.line(), Encode("sync", now()))
		}
	}
	return nil
}

func (v *view) key(sym string, down bool) error {
	switch {
	case sym == ctrlLeft || sym == ctrlRight:
		v.ctrl = down
		return nil
	case !down:
		return nil
	case v.ctrl && sym == keyC:
		if !v.copies || v.typed == "" {
			return nil
		}
		v.mu.Lock() // guacd tells every view what was copied
		defer v.mu.Unlock()
		v.tell(bytes.Join([][]byte{Encode("clipboard", "2", "text/plain"), Encode("blob", "2", base64.StdEncoding.EncodeToString([]byte(v.typed))), Encode("end", "2")}, nil))
		return nil
	case v.ctrl && sym == keyV:
		v.typed += v.clip
	case sym == backspace:
		if r := []rune(v.typed); len(r) > 0 {
			v.typed = string(r[:len(r)-1])
		}
	default:
		if n, err := strconv.Atoi(sym); err == nil && n >= 0x20 && n < 0x7f {
			v.typed += string(rune(n))
		}
	}
	return v.draw(v.line(), Encode("sync", now()))
}

// send starts to send the last file that came in, or one of its own.
func (v *view) send() error {
	if v.params["enable-drive"] != "true" || v.download != nil {
		return nil
	}
	name, body := "practice.csv", []byte("month,amount\n2026-10,120\n2026-11,135\n")
	if v.file != "" {
		if b, err := os.ReadFile(filepath.Join(v.params["drive-path"], v.file)); err == nil { //nolint:gosec // G304: the name has no folder in it
			name, body = v.file, b
		}
	}
	v.download = body
	return v.say(Encode("file", fakeStream, "application/octet-stream", name))
}

// more sends the next piece of a file once the last was acknowledged.
func (v *view) more(status string) error {
	if status != success {
		v.download = nil
		return nil
	}
	if len(v.download) == 0 {
		v.download = nil
		return v.say(Encode("end", fakeStream))
	}
	n := min(len(v.download), 4096)
	piece := v.download[:n]
	v.download = v.download[n:]
	return v.say(Encode("blob", fakeStream, base64.StdEncoding.EncodeToString(piece)))
}
