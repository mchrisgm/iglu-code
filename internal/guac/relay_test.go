package guac

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// page is a browser that takes the place of guacamole-common-js.
type page struct {
	send   chan []byte
	closed chan struct{}
	once   sync.Once
	gone   atomic.Bool

	mu  sync.Mutex
	got [][]string // every instruction, with its opcode
	new chan struct{}
}

func newPage() *page {
	return &page{send: make(chan []byte, 64), closed: make(chan struct{}), new: make(chan struct{}, 1)}
}

func (p *page) Read() ([]byte, error) {
	select {
	case b := <-p.send:
		return b, nil
	case <-p.closed:
		return nil, io.EOF
	}
}

func (p *page) Write(message []byte) error {
	in, err := Split(message)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, i := range in {
		args, err := Args(i.Raw)
		if err != nil {
			return err
		}
		p.got = append(p.got, append([]string{i.Opcode}, args...))
		if n, _ := strconv.Atoi(append(args, "0")[0]); n >= ownStreams && (i.Opcode == "file" || i.Opcode == "blob") {
			p.send <- Encode("ack", args[0], "OK", success)
		}
	}
	select {
	case p.new <- struct{}{}:
	default:
	}
	return nil
}

func (p *page) Close() {
	p.once.Do(func() { close(p.closed) })
	time.Sleep(10 * time.Millisecond) // as if it said why
	p.gone.Store(true)
}

func (p *page) says(elements ...string) { p.send <- Encode(elements...) }

// until waits for an instruction that ok accepts.
func (p *page) until(t *testing.T, what string, ok func(i []string) bool) []string {
	t.Helper()
	late := time.After(10 * time.Second)
	for {
		p.mu.Lock()
		at := slices.IndexFunc(p.got, ok)
		var found []string
		if at >= 0 {
			found = p.got[at]
		}
		p.mu.Unlock()
		if found != nil {
			return found
		}
		select {
		case <-p.new:
		case <-late:
			t.Fatalf("no %s in %.2000v", what, p.got)
		}
	}
}

func (p *page) count(opcode string) (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, i := range p.got {
		if i[0] == opcode {
			n++
		}
	}
	return n
}

func opcode(want ...string) func([]string) bool {
	return func(i []string) bool { return len(i) >= len(want) && slices.Equal(i[:len(want)], want) }
}

//nolint:gosec // G101: made up for the test
var windows = Desktop{Host: "10.0.0.9", Port: 3389, User: "iglu", Password: "aA1-secret-of-the-igloo", CertSHA256: strings.Repeat("ab", 32), Width: 1280, Height: 800, DPI: 96, Timezone: "Europe/London"}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func fake(t *testing.T, f *Fake) string {
	t.Helper()
	ln := listen(t)
	go func() { _ = f.Serve(t.Context(), ln) }()
	return ln.Addr().String()
}

// begin dials d and relays it to a page. ended gives what Relay returned.
func begin(t *testing.T, ctx context.Context, address string, d Desktop, rules Rules) (p *page, ended chan error) {
	t.Helper()
	c, err := Dial(ctx, address, d)
	if err != nil {
		t.Fatal(err)
	}
	p, ended = newPage(), make(chan error, 1)
	go func() { ended <- c.Relay(ctx, p, rules) }()
	t.Cleanup(func() {
		p.Close()
		select {
		case <-ended: //nolint:errcheck // the tests that care read it first
		case <-time.After(10 * time.Second):
			t.Error("the relay goes on without a browser")
		}
	})
	return p, ended
}

func TestTheParametersFollowThePolicy(t *testing.T) {
	asked := make(chan map[string]string, 1)
	at := fake(t, &Fake{Asked: func(p map[string]string) { asked <- p }})
	for name, c := range map[string]struct {
		change func(*Desktop)
		want   map[string]string
	}{
		"nothing allowed": {func(*Desktop) {}, map[string]string{"disable-copy": "true", "disable-paste": "true", "enable-drive": "false", "drive-path": "",
			"enable-printing": "false", "recording-path": "", "recording-name": "", "security": "nla", "ignore-cert": "false",
			"cert-fingerprints": "sha256:ab" + strings.Repeat(":ab", 31), "hostname": "10.0.0.9", "port": "3389", "username": "iglu", "password": windows.Password}},
		"copy":      {func(d *Desktop) { d.Copy = true }, map[string]string{"disable-copy": "false", "disable-paste": "true", "enable-drive": "false"}},
		"paste":     {func(d *Desktop) { d.Paste = true }, map[string]string{"disable-copy": "true", "disable-paste": "false", "enable-drive": "false"}},
		"drive":     {func(d *Desktop) { d.Drive = "/shared/drives/1" }, map[string]string{"enable-drive": "true", "drive-path": "/shared/drives/1", "drive-name": "Iglu", "create-drive-path": "false"}},
		"recording": {func(d *Desktop) { d.RecordDir, d.RecordName = "/nowhere", "one" }, map[string]string{"recording-path": "/nowhere", "recording-name": "one", "recording-include-keys": "false", "recording-write-existing": "false"}},
	} {
		d := windows
		c.change(&d)
		conn, err := Dial(t.Context(), at, d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = conn.Close()
		got := <-asked
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%s: %s is %q, want %q", name, k, got[k], v)
			}
		}
	}
}

func TestAGatewayThatIgnoresAControlIsNotUsed(t *testing.T) {
	at := fake(t, &Fake{Lacks: []string{"cert-fingerprints", "disable-copy"}})
	_, err := Dial(t.Context(), at, windows)
	if err == nil || !strings.Contains(err.Error(), "cert-fingerprints, disable-copy") {
		t.Errorf("dialled with %v", err)
	}
	for _, digest := range []string{"", "ab", strings.Repeat("zz", 32)} {
		d := windows
		d.CertSHA256 = digest
		if _, err := Dial(t.Context(), at, d); err == nil {
			t.Errorf("certificate %q was accepted", digest)
		}
	}
	silent := listen(t)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := Dial(ctx, silent.Addr().String(), windows); err == nil {
		t.Error("a gateway that says nothing was used")
	}
}

func TestADesktopDrawsTypesCopiesAndPastes(t *testing.T) {
	var worked sync.WaitGroup
	worked.Add(1)
	d := windows
	d.Copy, d.Paste = true, true
	p, _ := begin(t, t.Context(), fake(t, &Fake{}), d, Rules{Copy: true, Paste: true, Worked: sync.OnceFunc(worked.Done)})
	p.until(t, "picture", opcode("img"))
	if first := p.got[0]; first[0] != "" || first[1] == "" {
		t.Errorf("the browser's tunnel was opened with %q", first)
	}
	p.says("", "ping", "42")
	p.until(t, "ping", opcode("", "ping", "42"))
	p.says("clipboard", "0", "text/plain")
	p.says("blob", "0", base64.StdEncoding.EncodeToString([]byte("pasted")))
	p.says("end", "0")
	for _, k := range []string{keyV, keyC} {
		p.says("key", ctrlLeft, "1")
		p.says("key", k, "1")
		p.says("key", k, "0")
		p.says("key", ctrlLeft, "0")
	}
	p.until(t, "clipboard", opcode("clipboard"))
	p.until(t, "copied text", opcode("blob", "2", base64.StdEncoding.EncodeToString([]byte("pasted"))))
	worked.Wait()
}

// Spec §12.19: guests join a desktop that is open. Who watches changes nothing
// in it, nobody but its first page sets its size, and what is copied stays
// with that page.
func TestOthersJoinADesktop(t *testing.T) {
	asked := make(chan map[string]string, 8)
	at := fake(t, &Fake{Asked: func(p map[string]string) { asked <- p }})
	d := windows
	d.Copy = true
	c, err := Dial(t.Context(), at, d)
	if err != nil {
		t.Fatal(err)
	}
	<-asked
	show := func(c *Conn, rules Rules) *page {
		p, ended := newPage(), make(chan struct{})
		go func() {
			defer close(ended)
			_ = c.Relay(t.Context(), p, rules)
		}()
		t.Cleanup(func() { p.Close(); <-ended })
		p.until(t, "picture", opcode("img"))
		return p
	}
	owner := show(c, Rules{Copy: true})
	join := func(watch bool) *Conn {
		j, err := Join(t.Context(), at, c.ID, watch)
		if err != nil {
			t.Fatal(err)
		}
		got := <-asked
		if want := strconv.FormatBool(watch); got["read-only"] != want || got["disable-copy"] != "true" || got["disable-paste"] != "true" || got["enable-drive"] != "false" || got["password"] != "" {
			t.Errorf("joined with %v", got)
		}
		return j
	}
	pair, watch := show(join(false), Rules{Joined: true}), show(join(false), Rules{Joined: true, Watch: true}) // as if guacd did not listen
	show(join(true), Rules{Joined: true, Watch: true})

	watch.says("size", "500", "500")
	watch.says("key", "120", "1")
	pair.says("size", "500", "500")
	pair.says("key", "97", "1")
	pair.says("key", ctrlLeft, "1")
	pair.says("key", keyC, "1")
	owner.until(t, "copied text", opcode("blob", "2", base64.StdEncoding.EncodeToString([]byte("a"))))
	owner.mu.Lock()
	if slices.ContainsFunc(owner.got, opcode("size", "0", "500", "500")) {
		t.Error("a guest changed the size of the desktop")
	}
	owner.mu.Unlock()
	for name, p := range map[string]*page{"pair": pair, "watcher": watch} {
		pictures := p.count("sync")
		p.until(t, "the next picture", func([]string) bool { return p.syncs() > pictures })
		if p.count("clipboard") != 0 {
			t.Errorf("the %s got what was copied", name)
		}
	}
	for _, id := range []string{"$practice-desktop-99", "ssh", ""} {
		if _, err := Join(t.Context(), at, id, false); err == nil {
			t.Errorf("joined %q", id)
		}
	}
}

func TestTheClipboardAndFilesStayShut(t *testing.T) {
	folder := t.TempDir()
	d := windows
	d.Copy, d.Paste, d.Drive = true, true, folder // as if guacd did not listen
	p, _ := begin(t, t.Context(), fake(t, &Fake{}), d, Rules{})
	p.says("clipboard", "0", "text/plain")
	p.says("blob", "0", base64.StdEncoding.EncodeToString([]byte("pasted")))
	p.says("end", "0")
	p.says("file", "1", "text/plain", "in.txt")
	p.until(t, "refusal", opcode("ack", "1", "Moving files is off.", clientForbidden))
	p.says("blob", "1", "aGk=")
	p.says("end", "1")
	p.says("mouse", "30", "30", "1") // asks for a file
	p.says("key", "120", "1")
	p.says("key", ctrlLeft, "1")
	p.says("key", keyC, "1")
	p.says("size", "800", "600")
	p.until(t, "new size", opcode("size", "0", "800", "600"))
	for _, never := range []string{"clipboard", "file"} {
		if p.count(never) > 0 {
			t.Errorf("the browser got a %s", never)
		}
	}
	if left, _ := os.ReadDir(folder); len(left) > 0 {
		t.Errorf("the drive holds %v", left)
	}
}

// checked is a rule that lets files go, except those named secret.
func checked(ctx context.Context, name string, body io.Reader) (File, error) {
	b, err := io.ReadAll(body)
	if err != nil {
		return File{}, err
	}
	if strings.Contains(name, "secret") {
		return File{Refused: "It holds a secret."}, nil
	}
	return File{Body: io.NopCloser(bytes.NewReader(b)), Size: int64(len(b))}, ctx.Err()
}

func TestFilesGoInAndOutThroughTheRules(t *testing.T) {
	folder := t.TempDir()
	d := windows
	d.Drive = folder
	p, _ := begin(t, t.Context(), fake(t, &Fake{}), d, Rules{Check: checked})
	want := bytes.Repeat([]byte("0123456789abcdef"), 60<<10) // more than one window
	for i, name := range []string{"big.bin", "secret.txt"} {
		stream := strconv.Itoa(i)
		p.says("file", stream, "application/octet-stream", name)
		p.until(t, "ack", opcode("ack", stream, "OK"))
		for piece := range slices.Chunk(want, 90000) {
			p.says("blob", stream, base64.StdEncoding.EncodeToString(piece))
		}
		p.says("end", stream)
		late := time.Now().Add(10 * time.Second)
		for {
			if b, _ := os.ReadFile(filepath.Join(folder, name)); len(b) == len(want) { //nolint:gosec // G304: the test's own folder
				break
			}
			if time.Now().After(late) {
				t.Fatalf("%s did not arrive", name)
			}
			time.Sleep(5 * time.Millisecond)
		}
		p.says("mouse", "30", "30", "1")
		if name == "secret.txt" {
			p.until(t, "refusal", opcode(Notice, "file-refused", name, "It holds a secret."))
			continue
		}
		p.until(t, "end of the file", opcode("end", strconv.Itoa(ownStreams)))
	}
	var got []byte
	p.mu.Lock() // the gateway still draws
	for _, i := range p.got {
		if i[0] == "blob" && i[1] == strconv.Itoa(ownStreams) {
			b, _ := base64.StdEncoding.DecodeString(i[2])
			got = append(got, b...)
		}
	}
	p.mu.Unlock()
	if !bytes.Equal(got, want) || p.count("file") != 1 {
		t.Errorf("%d bytes of %d came out in %d files", len(got), len(want), p.count("file"))
	}
}

// gateway answers one handshake by itself and hands over the connection.
func gateway(t *testing.T) (address string, conn chan net.Conn) {
	t.Helper()
	ln, conn := listen(t), make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		r := NewReader(c)
		_, _ = r.Next()
		_, _ = c.Write(Encode(append([]string{"args", "VERSION_1_5_0"}, fakeParameters...)...))
		for {
			in, err := r.Next()
			if err != nil {
				return
			}
			if in[len(in)-1].Opcode == "connect" {
				break
			}
		}
		_, _ = c.Write(append(Encode("ready", "$x"), Encode("sync", "1")...)) // draws at once
		conn <- c
	}()
	return ln.Addr().String(), conn
}

func TestOnlyWhatAPersonDoesReachesTheGateway(t *testing.T) {
	at, conn := gateway(t)
	p, _ := begin(t, t.Context(), at, windows, Rules{Copy: true, Paste: true, Check: checked})
	c := <-conn
	p.until(t, "first sync", opcode("sync", "1"))
	for _, i := range [][]string{{"argv", "0", "text/plain", "password"}, {"get", "0", "/"}, {"put", "0", "1", "text/plain", "/x"}, {"pipe", "2", "text/plain", "x"},
		{"audio", "3", "audio/L16"}, {"select", "ssh"}, {"connect"}, {"blob", "2", "aGk="}, {"end", "2"}, {"made", "up"}, {"clipboard", "64", "text/plain"}, {"blob", "64", "aGk="}, {"clipboard", "x", "text/plain"},
		{"file", "-1", "text/plain", "x"}, {"nop"}, {"sync", "1"}} { // guacd has 64 streams
		p.says(i...)
	}
	p.says("key", "97", "1")
	var got []string
	r := NewReader(c)
	for !slices.Contains(got, "key") {
		in, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, opcodes(in)...)
	}
	if !slices.Equal(got, []string{"nop", "sync", "key"}) {
		t.Errorf("the gateway got %q", got)
	}
}

// What the browser would ask for by itself stays out, and a gateway that sends
// more than it was asked for ends the file and nothing else.
func TestAFileThatPoursOutIsGivenUp(t *testing.T) {
	at, conn := gateway(t)
	reading, goOn := make(chan struct{}), make(chan struct{})
	p, _ := begin(t, t.Context(), at, windows, Rules{Check: func(ctx context.Context, name string, body io.Reader) (File, error) {
		close(reading)
		<-goOn
		return checked(ctx, name, body)
	}})
	c := <-conn
	_, _ = c.Write(slices.Concat(Encode("body", "0", "7", "text/plain", "/x"), Encode("blob", "7", "aGk="), Encode("end", "7"), Encode("file", "1", "text/plain", "x")))
	<-reading
	for range 3 * window {
		_, _ = c.Write(Encode("blob", "1", "aGk="))
	}
	_, _ = c.Write(Encode("sync", "2"))
	p.until(t, "sync after the file", opcode("sync", "2"))
	close(goOn)
	p.until(t, "notice", opcode(Notice, "file-failed", "x"))
	if n := p.count("blob") + p.count("body") + p.count("end"); n != 0 {
		t.Errorf("the browser saw %q", p.got)
	}
}

func TestTheNumberOfARefusedFileIsUsedAgain(t *testing.T) {
	at, conn := gateway(t)
	p, ended := begin(t, t.Context(), at, windows, Rules{})
	c := <-conn
	for _, i := range [][]string{{"filesystem", "0", "Iglu"}, {"file", "1", "text/plain", "x"}, {"blob", "1", "aGk="}, {"img", "1", "14", "0", "image/png", "0", "0"}, {"blob", "1", "cGljdHVyZQ=="}, {"end", "1"},
		{"error", "Another person signed in.", "521"}} {
		_, _ = c.Write(Encode(i...))
	}
	_ = c.Close()
	p.until(t, "error", opcode("error"))
	var seen []string
	for _, i := range p.got {
		seen = append(seen, i[0])
	}
	if !slices.Equal(seen, []string{"", "sync", "img", "blob", "end", "error"}) || p.got[3][2] != "cGljdHVyZQ==" {
		t.Errorf("the browser saw %q", p.got)
	}
	err := <-ended
	ended <- nil
	if problem, ok := errors.AsType[*Problem](err); !ok || problem.Status != 521 {
		t.Errorf("ended with %v", err)
	}
}

func TestCuttingASessionClosesBothEnds(t *testing.T) {
	at, conn := gateway(t)
	ctx, cut := context.WithCancel(t.Context())
	p, ended := begin(t, ctx, at, windows, Rules{})
	c := <-conn
	p.until(t, "first sync", opcode("sync", "1"))
	cut()
	select {
	case <-p.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the browser's end is open")
	}
	if err := <-ended; err != nil {
		t.Errorf("ended with %v", err)
	}
	if !p.gone.Load() {
		t.Error("the relay ended before the browser was told")
	}
	ended <- nil
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, c); err != nil {
		t.Errorf("the gateway's end is open: %v", err)
	}
}

func TestTheFakeRecordsWhatItDraws(t *testing.T) {
	d := windows
	d.RecordDir, d.RecordName = t.TempDir(), "session"
	p, _ := begin(t, t.Context(), fake(t, &Fake{Every: 10 * time.Millisecond}), d, Rules{})
	p.until(t, "third sync", func(i []string) bool { return p.syncs() > 3 && i[0] == "sync" })
	b, err := os.ReadFile(filepath.Join(d.RecordDir, "session"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := Split(b)
	if err != nil || !slices.Contains(opcodes(in), "img") {
		t.Errorf("recorded %q, %v", opcodes(in), err)
	}
}

// syncs counts pictures; until holds the lock.
func (p *page) syncs() (n int) {
	for _, i := range p.got {
		if i[0] == "sync" {
			n++
		}
	}
	return n
}
