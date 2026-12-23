package workspace

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// activeEvery is how often an igloo's last_active_at is written at most.
const activeEvery = time.Minute

// heartbeatBytes is the largest WebSocket message taken for a heartbeat.
//
// shortcut: a size rule, not the app's protocol. VS Code's keep-alive and
// acknowledgement messages are 13-byte headers with no body (a little more
// when compressed), while a keystroke or a command is a message of tens of
// bytes at least. Decode the messages per app if an app's heartbeats grow.
const heartbeatBytes = 24

// frames follows the client-to-server half of a WebSocket stream (RFC 6455
// §5.2) and notes data frames larger than a heartbeat. Pings, pongs, closes
// and heartbeats are not someone working (spec §20).
type frames struct {
	head [14]byte
	n    int    // header bytes read so far
	need int    // header length, once the second byte is in
	skip uint64 // payload bytes still to pass over
}

// feed reads the next bytes of the stream and says whether a frame that
// counts as activity began in them.
func (f *frames) feed(p []byte) (active bool) {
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

// watched is the browser's side of a proxied WebSocket, read through frames.
type watched struct {
	net.Conn
	frames frames
	active func()
	closed chan struct{}
	once   sync.Once
	gone   func() // forgets the socket once it closes; may be nil
}

func (c *watched) Close() error {
	c.once.Do(func() {
		close(c.closed)
		if c.gone != nil {
			c.gone()
		}
	})
	return c.Conn.Close()
}

// keepChecking calls end once still says a connection's cookie no longer lets
// it in, until done closes. It asks every so often, and when changed says so.
func keepChecking[T any](done <-chan T, every time.Duration, changed func() <-chan struct{}, still func() bool, end func()) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	news := changed()
	for {
		select {
		case <-done:
			return
		case <-news:
			news = changed() // before it looks, so a change meanwhile is not missed
		case <-tick.C:
		}
		if !still() {
			end()
			return
		}
	}
}

// WriteTo hides the connection's own WriteTo, which io.Copy would use to
// move the bytes without Read seeing them.
func (c *watched) WriteTo(w io.Writer) (int64, error) {
	return io.Copy(w, struct{ io.Reader }{c})
}

func (c *watched) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.frames.feed(p[:n]) {
		c.active()
	}
	return n, err
}

// hijackWatch hands the reverse proxy a watched connection when it takes
// over the browser's connection for a WebSocket.
type hijackWatch struct {
	http.ResponseWriter
	active func()
	still  func() bool // whether the cookie still lets the browser in
	every  time.Duration
	// changed gives a channel that closes when still may have changed.
	changed func() <-chan struct{}
	open    func(c *watched) (gone func()) // records the open socket; may be nil
}

func (w hijackWatch) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, brw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	wc := &watched{Conn: c, active: w.active, closed: make(chan struct{})}
	if w.open != nil {
		wc.gone = w.open(wc)
	}
	go keepChecking(wc.closed, w.every, w.changed, w.still, func() { _ = wc.Close() })
	return wc, brw, nil
}

func (w hijackWatch) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// touch records that someone used ig's workspace now, at most once a
// minute per igloo from this instance.
func (s *Service) touch(ctx context.Context, ig store.Igloo) {
	now := s.Now()
	s.mu.Lock()
	if last, ok := s.active[ig.ID]; ok && now.Sub(last) < activeEvery {
		s.mu.Unlock()
		return
	}
	s.active[ig.ID] = now
	s.mu.Unlock()
	if err := store.New(s.pool).MarkIglooUsed(ctx, store.MarkIglooUsedParams{ID: ig.ID, At: at(now)}); err != nil {
		slog.ErrorContext(ctx, "an igloo's activity was not recorded", "event", "workspace.activity_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

// polls are requests apps make on their own, which are not activity.
func polls(p string) bool {
	return p == "/healthz" || strings.HasSuffix(p, "/api/status")
}

// refusal is why a workspace request is not passed on, if it is not:
// previewed ports need hosting, and reading files through code-server or
// downloading them from JupyterLab needs downloads to be on (spec §20, §12.15).
// Only the owner gets either.
func (s *Service) refusal(r *http.Request, ig store.Igloo, v Visitor, rest string) (string, error) {
	query := r.URL.Query()
	if why := s.refused(r.Context(), ig, v, rest, query); why != "" || v.App != "jupyterlab" || v.Role == Owner {
		return why, nil
	}
	return s.jupyterRefusal(r, ig, v, rest)
}

func (s *Service) refused(ctx context.Context, ig store.Igloo, v Visitor, rest string, query url.Values) string {
	p := strings.ToLower(path.Clean("/" + rest))
	if v.App == "jupyterlab" {
		// JupyterLab hands out whole files at /files/, converted notebooks at
		// /nbconvert/ and any of them with ?download (spec §12.15). Opening a
		// file to work on it reads /api/contents, which stays.
		if !downloadsOn(ig) && (strings.HasPrefix(p, "/files/") || strings.HasPrefix(p, "/nbconvert/") || query.Has("download")) {
			return "Downloading files is not part of your access, so this file cannot be downloaded here."
		}
		return ""
	}
	if v.App != "vscode" {
		return ""
	}
	if strings.HasPrefix(p, "/proxy/") || strings.HasPrefix(p, "/absproxy/") {
		if v.Role != Owner {
			return "Only the igloo's owner opens its ports here."
		}
		if s.Hosting == nil || !s.Hosting(ctx, ig.OwnerID.String()) {
			return "Previewing ports is not part of your access. Ask for hosting to use it."
		}
	}
	if strings.HasSuffix(p, "/vscode-remote-resource") && !downloadsOn(ig) {
		// VS Code serves any file named by path here; with downloads off only
		// code-server's own files, such as built-in extensions' icons, may go.
		files := query["path"]
		own := func(folder string) bool { return len(files) == 1 && strings.HasPrefix(path.Clean(files[0]), folder) }
		if !own(codeServerFiles) && (v.Role == Owner || !own(agentapi.CollabExtensions+"/")) {
			return "Downloading files is not part of your access, so this file cannot be read here."
		}
	}
	return ""
}

// leaves says whether an app's answer is a file of the owner's going to their
// browser, its name, and whether it is saved there rather than shown.
func leaves(app string, res *http.Response) (name string, saved, ok bool) {
	if res.StatusCode != http.StatusOK || res.Request == nil || res.Request.Method == http.MethodHead {
		return "", false, false
	}
	p := path.Clean("/" + res.Request.URL.Path)
	if d := res.Header.Get("Content-Disposition"); isAttachment(d) {
		name = path.Base(p)
		if _, params, err := mime.ParseMediaType(d); err == nil && params["filename"] != "" {
			name = path.Base(params["filename"])
		}
		return name, true, true
	}
	lower := strings.ToLower(p)
	switch {
	case app == "jupyterlab" && (strings.HasPrefix(lower, "/files/") || strings.HasPrefix(lower, "/nbconvert/")):
		return path.Base(p), true, true
	case app == "vscode" && strings.HasSuffix(lower, "/vscode-remote-resource"):
		files := res.Request.URL.Query()["path"]
		if len(files) == 0 {
			return "", false, false
		}
		file := path.Clean(files[len(files)-1])
		own := len(files) == 1 && (strings.HasPrefix(file, codeServerFiles) || strings.HasPrefix(file, extensionFiles) || strings.HasPrefix(file, agentapi.CollabExtensions+"/"))
		return path.Base(file), false, !own
	}
	return "", false, false
}

func isAttachment(disposition string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(disposition)), "attachment")
}

// extensionFiles is where code-server keeps the owner's extensions, whose
// icons and pages it serves like any other file.
const extensionFiles = "/home/dev/.local/share/code-server/extensions/"

// codeServerFiles is where code-server is installed in Iglu's templates.
const codeServerFiles = "/usr/lib/code-server/"

// downloadsOn says whether ig's settings let files leave it freely. With
// approval the only way out is Iglu's Downloads panel (spec §16).
func downloadsOn(ig store.Igloo) bool {
	var v struct {
		Download string `json:"features.file_download"`
	}
	if err := json.Unmarshal(ig.SettingsJson, &v); err != nil {
		return false
	}
	return v.Download == "on"
}
