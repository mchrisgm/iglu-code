package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/ownpage"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// An igloo has one JupyterLab, which runs as its owner. So what a guest may do
// in it is decided here, by what each request is (spec §12.19). Jupyter Server
// has no roles of its own.

const (
	// jupyterRooms are the WebSockets of JupyterLab's shared documents.
	jupyterRooms = "/api/collaboration/room/"
	// jupyterEvents tells of every document that is opened, with its room.
	jupyterEvents = "/api/events/subscribe"
	jupyterLayout = "/lab/api/workspaces"
	workFolder    = "work"
	// maxContents bounds a file or folder listing that a guest reads, and a
	// message of a shared document.
	maxContents = 32 << 20
)

// checkpoints is what follows a file's path when its saved versions are asked for.
var checkpoints = regexp.MustCompile(`/checkpoints(/[\w-]+)?$`)

// jupyterReads is what every guest may read, with all below it.
var jupyterReads = []string{
	"/lab", "/static", "/kernelspecs", "/custom", "/favicon.ico", jupyterEvents, "/api/me", "/api/status", "/api/config", "/api/nbconvert",
	"/api/kernelspecs", "/api/kernels", "/api/sessions", "/api/terminals", "/api/collaboration/fork", "/lsp/status",
}

// noKernels is what somebody who may not run code is told of the igloo's
// kernels. JupyterLab then starts none and connects to none, and says so.
var noKernels = map[string]string{"/api/kernels": "[]", "/api/sessions": "[]", "/api/kernelspecs": `{"default": "", "kernelspecs": {}}`}

// below returns what p has after prefix, if p is prefix or below it.
func below(p, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(p, prefix)
	return strings.Trim(rest, "/"), ok && (rest == "" || rest[0] == '/')
}

// jupyterRefusal is why somebody else's JupyterLab doesn't do what v asks, if
// it doesn't. It reads a small body, and leaves it as it was checked.
func (s *Service) jupyterRefusal(r *http.Request, ig store.Igloo, v Visitor, p string) (why string, err error) {
	const elsewhere = "This part of JupyterLab is only for the igloo's owner."
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	_, page := below(p, "/terminals")
	if _, api := below(p, "/api/terminals"); page || api && (!read || p != "/api/terminals") { // JupyterLab asks for the list all the time
		return "Open the igloo's terminal instead, which has your own name on it.", nil
	}
	if !v.guest() {
		return "", nil
	}
	clean := path.Clean(p)
	if p != clean && p != clean+"/" {
		return elsewhere, nil
	}
	pair := v.Role == Pair
	if clean == "/" || clean == "/api" {
		return either(read, elsewhere), nil
	}
	if _, ok := below(p, jupyterLayout); ok {
		return "", nil // answered by guestJupyter
	}
	hidden, err := s.Hidden()
	if err != nil {
		return "", err
	}
	var unknown error
	defer func() {
		if unknown != nil {
			why, err = "", unknown
		}
	}()
	visible := func(file string) bool {
		rest, ok := below(file, workFolder)
		if !ok || path.Clean(file) != file || hidden(rest) {
			return false
		}
		if s.Linked == nil {
			return true
		}
		linked, err := s.Linked(r.Context(), ig, rest)
		unknown = errors.Join(unknown, err)
		return !linked
	}
	const unseen = "Only the files in the igloo's work folder are shared with you, without its secrets."
	const watching = "You're watching this session, so you can't change anything in it."
	const runs = "Running code isn't part of your invitation."
	if file, ok := below(p, "/api/contents"); ok {
		switch {
		case (!read || file != "") && !visible(checkpoints.ReplaceAllString(file, "")):
			return unseen, nil
		case read:
			return "", nil
		case !pair:
			return watching, nil
		case r.Method == http.MethodPut:
			return "Uploading files isn't part of a shared session.", nil
		case file == workFolder && r.Method != http.MethodPost:
			return elsewhere, nil
		}
		return onlyNames(r, func(name string) bool { return visible(strings.Trim(name, "/")) }, unseen)
	}
	for _, at := range []string{"/api/collaboration/session", "/api/collaboration/timeline"} {
		if file, ok := below(p, at); ok {
			return either((read || r.Method == http.MethodPut) && file != workFolder && visible(file), unseen), nil
		}
	}
	if strings.HasPrefix(p, jupyterRooms) {
		return either(ownpage.Upgrades(r), elsewhere), nil // a room's id is only told for a file that may be seen
	}
	for _, at := range []string{"/api/collaboration/fork", "/api/collaboration/undo_redo"} {
		if _, ok := below(p, at); ok && !read {
			return either(pair && v.Runs, runs), nil // these change a document past whoever guards it
		}
	}
	_, kernels := below(p, "/api/kernels")
	_, sessions := below(p, "/api/sessions")
	_, servers := below(p, "/lsp/ws")
	if servers || kernels && ownpage.Upgrades(r) || (kernels || sessions) && !read {
		return either(v.Runs, runs), nil
	}
	return either(read && slices.ContainsFunc(jupyterReads, func(at string) bool { _, ok := below(p, at); return ok }), elsewhere), nil
}

func either(may bool, why string) string {
	if may {
		return ""
	}
	return why
}

// onlyNames checks the files that a request to make, copy or rename one names
// in its body, and passes on only what it understood of it.
func onlyNames(r *http.Request, visible func(string) bool, why string) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return "", err
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		var asked map[string]any
		if json.Unmarshal(raw, &asked) != nil {
			return "This request cannot be read.", nil
		}
		known := map[string]any{}
		for _, key := range []string{"path", "copy_from", "type", "ext"} {
			value, ok := asked[key].(string)
			if !ok || value == "" {
				continue
			}
			if (key == "path" || key == "copy_from") && !visible(value) || key == "ext" && strings.ContainsAny(value, "/\\") {
				return why, nil
			}
			known[key] = value
		}
		if raw, err = json.Marshal(known); err != nil {
			return "", err
		}
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	r.Header.Set("Content-Length", strconv.Itoa(len(raw)))
	return "", nil
}

// guestJupyter is the igloo's JupyterLab for a guest.
func (s *Service) guestJupyter(target *url.URL, ig store.Igloo, v Visitor) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, layout := below(r.URL.Path, jupyterLayout)
		switch {
		case layout && r.Method != http.MethodGet:
			w.WriteHeader(http.StatusNoContent) // which windows are open is the owner's, and nothing of a guest's is kept
		case layout:
			var body any = map[string]any{"data": map[string]any{}, "metadata": map[string]string{"id": name}}
			if name == "" {
				body = map[string]any{"workspaces": map[string]any{"ids": []string{}, "values": []string{}}}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
		case !v.Runs && r.Method == http.MethodGet && noKernels[r.URL.Path] != "":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, noKernels[r.URL.Path])
		case ownpage.Upgrades(r) && r.URL.Path == jupyterEvents:
			s.quiet(w, r)
		case ownpage.Upgrades(r) && (v.Role == Watch || !v.Runs) && strings.HasPrefix(r.URL.Path, jupyterRooms):
			s.guestRoom(w, r, target, v)
		default:
			s.reverse(target, ig, v).ServeHTTP(w, r)
		}
	})
}

// guestContents leaves out of a folder's listing what a guest doesn't see, and
// says that a file cannot be changed to one who watches.
func (s *Service) guestContents(res *http.Response, v Visitor) error {
	if _, ok := below(res.Request.URL.Path, "/api/contents"); !ok || res.Request.Method != http.MethodGet || res.StatusCode != http.StatusOK {
		return nil
	}
	hidden, err := s.Hidden()
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxContents+1))
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	res.Header.Del("ETag")
	if len(raw) > maxContents {
		res.StatusCode, res.Status = http.StatusRequestEntityTooLarge, ""
		raw = []byte(`{"message": "This is too large to open in a shared session."}`)
	}
	var model map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&model) == nil && res.StatusCode == http.StatusOK { // a list of checkpoints is no model
		if v.Role == Watch {
			model["writable"] = false
		}
		if items, ok := model["content"].([]any); ok && model["type"] == "directory" {
			model["content"] = slices.DeleteFunc(items, func(item any) bool {
				m, _ := item.(map[string]any)
				file, _ := m["path"].(string)
				rest, ok := below(file, workFolder)
				if v.Role == Watch && m != nil {
					m["writable"] = false
				}
				return !ok || hidden(rest)
			})
		}
		if raw, err = json.Marshal(model); err != nil {
			return err
		}
	}
	res.Body, res.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	res.Header.Set("Content-Length", strconv.Itoa(len(raw)))
	return nil
}

// quiet holds a WebSocket open and says nothing on it.
func (s *Service) quiet(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // ownpage.Asks checked its origin
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	<-conn.CloseRead(context.WithoutCancel(r.Context())).Done()
}

// guestRoom joins a guest who may not run code to a shared document. Nothing
// that somebody who watches sends changes it. What somebody who pairs changes is
// looked at in the igloo: only there is the notebook known that they change, and
// a result with a script in it would run as the owner, in the owner's browser.
func (s *Service) guestRoom(w http.ResponseWriter, r *http.Request, target *url.URL, v Visitor) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	at := *target
	at.Path, at.RawQuery = r.URL.Path, r.URL.RawQuery
	dialing, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	room, answer, err := websocket.Dial(dialing, at.String(), &websocket.DialOptions{HTTPHeader: http.Header{ //nolint:bodyclose // the library's answer has no body to close
		agentapi.JupyterUser: {agentapi.JupyterUserOf(v.ID, v.Name)}, agentapi.JupyterGuard: {"1"},
	}})
	if err != nil {
		slog.WarnContext(ctx, "a shared document could not be reached", "event", "workspace.unreachable", "error", err.Error())
		http.Error(w, "This document cannot be reached just now.", http.StatusBadGateway)
		return
	}
	defer func() { _ = room.CloseNow() }()
	browser, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // ownpage.Asks checked its origin
	if err != nil {
		return
	}
	defer func() { _ = browser.CloseNow() }()
	all, may := func([]byte) bool { return true }, viewOnly
	if v.Role == Pair {
		if may = all; answer.Header.Get(agentapi.JupyterGuard) == "" {
			slog.WarnContext(ctx, "JupyterLab doesn't guard shared documents, so a guest was not let in", "event", "workspace.unguarded")
			_ = browser.Close(1003, `{"reason": "iglu", "errorReason": "In this igloo, only people who may run code can work on files in JupyterLab."}`)
			return
		}
	}
	go func() {
		defer cancel()
		_ = pass(ctx, room, browser, may)
	}()
	err = pass(ctx, browser, room, all)
	if end, ok := errors.AsType[websocket.CloseError](err); ok {
		_ = browser.Close(end.Code, end.Reason) // JupyterLab tells from the code whether to try again
	}
}

// pass copies the messages of one WebSocket to another, those that may go.
func pass(ctx context.Context, to, from *websocket.Conn, may func([]byte) bool) error {
	from.SetReadLimit(maxContents)
	for {
		kind, msg, err := from.Read(ctx)
		if err != nil {
			return err
		}
		if kind != websocket.MessageBinary || !may(msg) {
			continue
		}
		if err := to.Write(ctx, kind, msg); err != nil {
			return err
		}
	}
}

// viewOnly says whether a message to a shared document changes nothing in it
// (the y-websocket protocol, as jupyter-collaboration 5.0 speaks it): asking
// for what is new (0, 0), or telling where one's cursor is (1). Changes are
// (0, 1) and (0, 2), and saving is 2.
func viewOnly(msg []byte) bool {
	return len(msg) > 1 && (msg[0] == 1 || msg[0] == 0 && msg[1] == 0)
}
