package guac

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
)

const (
	// streams is how many guacd has in each direction. They count from 0.
	streams = 64
	// ownStreams is the first number of a stream that Iglu opens to the browser.
	ownStreams = 10000
	// transfers is how many files may leave at once.
	transfers = 4
	// chunk is a piece of a file on its way to the browser, and window how
	// many may be on their way at once.
	chunk, window = 48 << 10, 8
)

// The status codes this package sends.
// Source: https://guacamole.apache.org/doc/1.6.0/gug/protocol-reference.html#status-codes
const (
	success         = "0"
	clientForbidden = "771" // 0x0303
	clientTooMany   = "797" // 0x031D
)

// Notice is the opcode of a message from Iglu to its own page, about
// something the protocol has no word for.
const Notice = "iglu"

// Browser is the browser's end: a WebSocket whose messages are instructions.
type Browser interface {
	// Read returns an error once Close was called.
	Read() ([]byte, error)
	// Write gives up on a browser that takes nothing for too long.
	Write(message []byte) error
	Close()
}

// File is a file on its way out, after the checks.
type File struct {
	Body io.ReadCloser
	Size int64
	// Refused says why it may not leave, or is empty.
	Refused string
}

// Rules are what a session may do beyond drawing and typing. guacd was told
// the same, and what it should not do is stopped here again.
type Rules struct {
	// Opened is an instruction that the browser gets before the desktop's first.
	Opened      []byte
	Copy, Paste bool
	// Joined is one more view of someone else's desktop, whose size is not its
	// to change, and Watch one that only shows it.
	Joined, Watch bool
	// Check holds a file that the desktop sends to the browser to the download
	// rules. Nil means no files, in either direction.
	Check func(ctx context.Context, name string, body io.Reader) (File, error)
	// Drawn hears that the desktop finished a picture, and guacd's time for it.
	// guacd writes the same to the recording, if there is one.
	Drawn func(at int64)
	// Worked hears that the person used the keyboard, the mouse or the like.
	Worked func()
}

// Relay carries instructions between guacd and the browser until either ends
// or ctx does, and closes both. It returns the *Problem guacd reported last, if
// it did.
func (c *Conn) Relay(ctx context.Context, b Browser, rules Rules) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	x := &relay{Conn: c, b: b, rules: rules, leaving: map[string]*transfer{}, acks: map[string]chan string{}, entering: map[int]bool{}, busy: make(chan struct{}, transfers)}
	closed := make(chan struct{})
	context.AfterFunc(ctx, func() {
		defer close(closed)
		_ = c.Close()
		b.Close()
	})
	up := make(chan error, 1)
	go func() {
		defer cancel()
		up <- x.up()
	}()
	err := b.Write(append(Encode("", c.ID), rules.Opened...)) // the first opens the browser's tunnel
	if err == nil {
		err = x.down(ctx)
	}
	cancel()
	upErr := <-up
	x.files.Wait()
	<-closed // the browser is told why first
	if x.problem != nil {
		return x.problem
	}
	if errors.Is(err, errMalformed) {
		return err
	}
	if errors.Is(upErr, errMalformed) {
		return upErr
	}
	return nil // one of them left
}

type relay struct {
	*Conn
	b     Browser
	rules Rules

	leaving map[string]*transfer // streams from guacd that the browser does not see
	problem *Problem
	files   sync.WaitGroup
	busy    chan struct{}

	mu   sync.Mutex
	next int
	acks map[string]chan string // of Iglu's own streams, by their number

	entering map[int]bool // the browser's open streams that guacd sees
}

// down brings what the desktop shows to the browser.
func (x *relay) down(ctx context.Context) error {
	defer func() {
		for _, t := range x.leaving {
			t.end(io.ErrUnexpectedEOF)
		}
	}()
	var message []byte
	for {
		in, err := x.r.Next()
		if err != nil {
			return err
		}
		message = message[:0]
		over := false
		for _, i := range in {
			pass, err := x.shows(ctx, i)
			if err != nil {
				return err
			}
			if pass {
				message = append(message, i.Raw...)
			}
			over = over || i.Opcode == "disconnect"
		}
		if len(message) > 0 {
			if err := x.b.Write(message); err != nil {
				return err
			}
		}
		if over {
			return nil
		}
	}
}

// shows says whether the browser gets an instruction of guacd. The ones about
// a file go to Iglu's own check first.
func (x *relay) shows(ctx context.Context, i Instruction) (bool, error) {
	switch i.Opcode {
	case "error":
		x.problem = ProblemOf(i.Raw)
		return !x.rules.Joined, nil // it is about someone else's sign-in
	case "sync":
		if x.rules.Drawn != nil {
			x.rules.Drawn(drawnAt(i.Raw))
		}
	case "filesystem", "undefine": // the browser gets no list of files to ask from
		return false, nil
	case "body", "pipe", "argv", "file", "clipboard":
		if i.Opcode == "clipboard" && x.rules.Copy {
			return true, nil
		}
		args, err := Args(i.Raw)
		if err != nil || len(args) == 0 {
			return false, errMalformed
		}
		if i.Opcode == "body" { // the folder it is from comes first
			args = args[1:]
		}
		if len(args) == 0 {
			return false, errMalformed
		}
		x.leaving[args[0]].end(io.ErrUnexpectedEOF) // a refused file has no end of its own
		x.leaving[args[0]] = nil
		if i.Opcode == "file" && len(args) > 2 {
			x.leaving[args[0]] = x.take(ctx, args[0], args[2])
		}
		return false, nil
	case "img", "audio", "video", "blob", "end":
		if len(x.leaving) == 0 {
			return true, nil
		}
		args, err := Args(i.Raw)
		if err != nil || len(args) == 0 {
			return false, errMalformed
		}
		t, ours := x.leaving[args[0]]
		if !ours {
			return true, nil
		}
		switch i.Opcode {
		case "end":
			delete(x.leaving, args[0])
			t.end(io.EOF)
			return false, nil
		case "img", "audio", "video": // guacd uses the number of a refused file again
			delete(x.leaving, args[0])
			t.end(io.ErrUnexpectedEOF)
			return true, nil
		}
		if len(args) < 2 {
			return false, errMalformed
		}
		data, err := base64.StdEncoding.DecodeString(args[1])
		if err != nil {
			return false, errMalformed
		}
		t.add(data)
		return false, nil
	}
	return true, nil
}

// up brings what the person does to the desktop, and nothing else that a
// changed page may send: only these instructions are Iglu's to pass on.
func (x *relay) up() error {
	for {
		message, err := x.b.Read()
		if err != nil {
			return err
		}
		in, err := Split(message)
		if err != nil {
			return err
		}
		out := message[:0]
		for _, i := range in {
			pass, err := x.takes(i)
			if err != nil {
				return err
			}
			if pass {
				out = append(out, i.Raw...)
			}
		}
		if err := x.write(out); err != nil {
			return err
		}
	}
}

func (x *relay) takes(i Instruction) (bool, error) {
	switch i.Opcode {
	case "sync", "nop", "disconnect":
		return true, nil
	case "size":
		return !x.rules.Joined, nil
	case "key", "mouse", "touch":
		if x.rules.Watch {
			return false, nil
		}
		x.worked()
		return true, nil
	}
	args, err := Args(i.Raw)
	if err != nil {
		return false, err
	}
	if len(args) == 0 {
		return false, nil
	}
	stream, err := strconv.Atoi(args[0])
	theirs := err == nil && stream >= 0 && stream < streams
	switch i.Opcode {
	case "": // the browser asks whether the line is alive
		if args[0] == "ping" {
			return false, x.b.Write(i.Raw)
		}
	case "ack":
		if stream < ownStreams {
			return theirs, nil
		}
		status := clientForbidden
		if len(args) > 2 {
			status = args[2]
		}
		x.mu.Lock()
		defer x.mu.Unlock()
		if ch := x.acks[args[0]]; ch != nil {
			select {
			case ch <- status:
			default: // more than were sent
			}
		}
	case "clipboard":
		if x.rules.Paste && theirs {
			x.entering[stream] = true
			x.worked()
			return true, nil
		}
	case "file":
		if x.rules.Check != nil && theirs && len(args) > 2 {
			x.entering[stream] = true
			x.worked()
			return true, nil
		}
		return false, x.b.Write(Encode("ack", args[0], "Moving files is off.", clientForbidden))
	case "blob":
		return theirs && x.entering[stream], nil
	case "end":
		pass := theirs && x.entering[stream]
		delete(x.entering, stream)
		return pass, nil
	}
	return false, nil
}

// drawnAt reads the time of a sync, or 0.
func drawnAt(raw []byte) int64 {
	args, err := Args(raw)
	if err != nil || len(args) == 0 {
		return 0
	}
	at, _ := strconv.ParseInt(args[0], 10, 64)
	return at
}

func (x *relay) worked() {
	if x.rules.Worked != nil {
		x.rules.Worked()
	}
}

// transfer is a file leaving the desktop, on its way to the check.
type transfer struct {
	pieces chan []byte
	once   sync.Once
	over   atomic.Bool
	err    error // why there is no more; read after pieces is closed
}

// add hands on a piece. guacd waits for each to be acknowledged, so a full
// queue means that it does not, and the file is given up.
func (t *transfer) add(p []byte) {
	if t == nil || t.over.Load() {
		return
	}
	select {
	case t.pieces <- p:
	default:
		t.end(errMalformed)
	}
}

func (t *transfer) end(err error) {
	if t != nil {
		t.once.Do(func() {
			t.err = err
			t.over.Store(true)
			close(t.pieces)
		})
	}
}

// held reads a transfer and tells guacd to go on after each piece.
type held struct {
	*transfer
	stream string
	x      *relay
	left   []byte
}

func (h *held) Read(p []byte) (int, error) {
	for len(h.left) == 0 {
		piece, ok := <-h.pieces
		if !ok {
			return 0, h.err
		}
		h.left = piece
		if err := h.x.Send("ack", h.stream, "OK", success); err != nil {
			return 0, err
		}
	}
	n := copy(p, h.left)
	h.left = h.left[n:]
	return n, nil
}

// take answers for the browser when the desktop sends a file: it is held until
// the download rules let it go, and only then does the browser hear of it.
func (x *relay) take(ctx context.Context, stream, name string) *transfer {
	refuse := func(message, status string) *transfer {
		_ = x.Send("ack", stream, message, status) // a lost connection ends down's loop
		return nil
	}
	if x.rules.Check == nil {
		return refuse("Moving files is off.", clientForbidden)
	}
	select {
	case x.busy <- struct{}{}:
	default:
		return refuse("Too many files at once.", clientTooMany)
	}
	t := &transfer{pieces: make(chan []byte, window)}
	x.files.Go(func() {
		defer func() { <-x.busy }()
		if err := x.Send("ack", stream, "OK", success); err != nil {
			return
		}
		f, err := x.rules.Check(ctx, name, &held{transfer: t, stream: stream, x: x})
		if err == nil && f.Refused == "" {
			err = x.give(ctx, name, f)
		}
		if ctx.Err() != nil || err == nil && f.Refused == "" {
			return
		}
		if !t.over.Load() { // guacd waits for the answer to a piece
			_ = x.Send("ack", stream, "The file was refused.", clientForbidden)
		}
		switch {
		case err != nil:
			slog.ErrorContext(ctx, "a file from a desktop was not handed over", "event", "desktop.file_failed", "error", err.Error())
			_ = x.b.Write(Encode(Notice, "file-failed", name))
		default:
			_ = x.b.Write(Encode(Notice, "file-refused", name, f.Refused))
		}
	})
	return t
}

// give sends a checked file to the browser on a stream of Iglu's own.
func (x *relay) give(ctx context.Context, name string, f File) error {
	defer func() { _ = f.Body.Close() }()
	acks := make(chan string, window+1)
	x.mu.Lock()
	stream := strconv.Itoa(ownStreams + x.next)
	x.next++
	x.acks[stream] = acks
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		delete(x.acks, stream)
		x.mu.Unlock()
	}()
	if err := x.b.Write(Encode("file", stream, "application/octet-stream", name)); err != nil {
		return err
	}
	onWay := 1 // the browser acknowledges the start too
	buf := make([]byte, chunk)
	for {
		n, err := io.ReadFull(f.Body, buf)
		if n > 0 {
			for onWay >= window {
				select {
				case status := <-acks:
					if status != success {
						return errors.New("the browser refused it with status " + status)
					}
					onWay--
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if err := x.b.Write(Encode("blob", stream, base64.StdEncoding.EncodeToString(buf[:n]))); err != nil {
				return err
			}
			onWay++
		}
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return x.b.Write(Encode("end", stream))
		case err != nil:
			return err
		}
	}
}
