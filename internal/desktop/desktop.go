// Package desktop opens the desktop of a Windows igloo in its owner's browser
// (spec §12.18): it asks who may, turns the policies into what the desktop may
// do, signs in through guacd so that nobody sees a password, and keeps the
// recording where one is required. Package guac speaks the protocol, and
// package tunnel counts, checks and cuts the connection.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/guac"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

const (
	// App is the desktop's name among the workspace apps (spec §12.15).
	App = "desktop"
	// mostDrive is how much the folder between a browser and a desktop holds.
	// shortcut: it is measured every so often, so a fast copy passes it for a
	// moment; the settings ask for a volume of its own, and a quota there would
	// hold exactly.
	mostDrive = 4 << 30
	// longestName is how much of a file's name the audit log keeps.
	longestName = 255
	// The folders in the one shared with guacd.
	recordings, drives = "recordings", "drives"
)

// ErrNotFound is an igloo that does not exist, has no desktop or is not this
// person's to open.
var ErrNotFound = errors.New("desktop: no such Windows igloo")

// Igloos is what the service needs of the igloos.
type Igloos interface {
	DesktopSignIn(ctx context.Context, ig store.Igloo) (igloos.SignIn, error)
	RenewDesktop(ctx context.Context, ig store.Igloo) error
	SessionRecording(ctx context.Context, ig store.Igloo) (bool, error)
}

// Tunnels holds the open connections: a *tunnel.Service.
type Tunnels interface {
	OpenDesktop(ctx context.Context, user pgtype.UUID, ig store.Igloo, joins pgtype.UUID, check func(ctx context.Context) error, record func(ctx context.Context, opened bool, t tunnel.Tunnel)) (*tunnel.Held, error)
}

// Service opens desktops.
type Service struct {
	pool    *pgxpool.Pool
	Igloos  Igloos
	Tunnels Tunnels
	// May says as what a session's person may use an igloo's desktop, if at
	// all: their own, one they have support access to, or one they are a guest
	// in (spec §12.19).
	May func(ctx context.Context, session identity.Session, ig store.Igloo) (workspace.Visitor, bool, error)
	// Session reads a session again by its key, and Used hears that its person
	// did something.
	Session func(ctx context.Context, key []byte) (identity.Session, error)
	Used    func(ctx context.Context, key []byte) error
	// CheckFile holds a file on its way out to the download rules (spec §16.1).
	CheckFile func(ctx context.Context, owner, name string, body io.Reader) (downloads.Passed, error)
	// Settings are guacd's address, and the folder that Iglu shares with it or
	// an empty text.
	Settings func() (address, folder string, err error)
	// Log writes to the audit log. Recordings are read only once it did.
	Log func(ctx context.Context, events ...audit.Event) error
	Now func() time.Time
	// Every is how often an open desktop's recording and drive are looked at,
	// and Wait how long a recording may take to begin.
	Every, Wait time.Duration
	mostDrive   int64
	renewing    sync.Map // of igloo ids
}

// New returns a Service on pool. The caller sets the other fields.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, Now: time.Now, Every: 10 * time.Second, Wait: 10 * time.Second, mostDrive: mostDrive}
}

// Screen is the browser's window, and where in the world it is.
type Screen struct {
	Width, Height, DPI int
	Timezone           string
}

var timezone = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+/-]{0,63}$`)

func (s Screen) fitted() Screen {
	s.Width, s.Height, s.DPI = min(max(s.Width, 320), 7680), min(max(s.Height, 200), 4320), min(max(s.DPI, 96), 288)
	if !timezone.MatchString(s.Timezone) {
		s.Timezone = ""
	}
	return s
}

// Visitor is who opens a desktop.
type Visitor struct {
	Session identity.Session
	Screen  Screen
	// Audit writes an event with the visitor as its actor.
	Audit func(ctx context.Context, e audit.Event)
}

// Find is the Windows igloo with an id that session's person may open.
func (s *Service) Find(ctx context.Context, session identity.Session, id string) (store.Igloo, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return store.Igloo{}, ErrNotFound
	}
	ig, err := store.New(s.pool).IglooByID(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && ig.WorkspaceKind != entitlements.KindWindowsVM {
		return store.Igloo{}, ErrNotFound
	}
	if err != nil {
		return store.Igloo{}, err
	}
	if _, may, err := s.May(ctx, session, ig); err != nil || !may {
		return store.Igloo{}, errors.Join(err, ErrNotFound)
	}
	return ig, nil
}

// access is what a desktop may do for a person. It is fixed when it opens.
type access struct {
	copy, paste bool // text and files, out and in (spec §12.18)
	record      bool
	role        string // as in workspace.Visitor
	watch       bool   // nothing they type or click goes in
}

// guest says that the desktop is a view of the one that the owner has open.
func (a access) guest() bool { return a.role == workspace.Pair || a.role == workspace.Watch }

// Support staff see and use the desktop, but the owner's files and clipboard
// stay in the igloo, as with its other apps (spec §20), and so for guests. A
// guest who may not open a terminal only watches: a keyboard opens one.
func (s *Service) access(ctx context.Context, session identity.Session, ig store.Igloo) (a access, err error) {
	who, may, err := s.May(ctx, session, ig)
	if err != nil {
		return a, err
	}
	if !may {
		return a, tunnel.Refuse(tunnel.NotAllowed, endings[tunnel.NotAllowed])
	}
	a.role, a.watch = who.Role, !who.Runs
	if a.record, err = s.Igloos.SessionRecording(ctx, ig); err != nil || a.role != workspace.Owner {
		return a, err
	}
	var v struct {
		Download string `json:"features.file_download"`
		Upload   string `json:"features.file_upload"`
	}
	if err := json.Unmarshal(ig.SettingsJson, &v); err != nil {
		return a, fmt.Errorf("desktop: the igloo's settings: %w", err)
	}
	a.copy, a.paste = v.Download == "on", v.Upload == "on"
	return a, nil
}

// again asks the same while the desktop is open.
func (s *Service) again(session identity.Session, igloo pgtype.UUID, was access) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if now, err := s.Session(ctx, session.Key); errors.Is(err, identity.ErrNoSession) || err == nil && now.UserID != session.UserID {
			return tunnel.End(tunnel.SignedOut)
		} else if err != nil {
			return err
		}
		ig, err := store.New(s.pool).IglooByID(ctx, igloo)
		if err != nil {
			return err
		}
		is, err := s.access(ctx, session, ig)
		if err != nil {
			return err
		}
		if is != was {
			return tunnel.End(tunnel.Changed)
		}
		return nil
	}
}

// notReady and ownerAway have the page try again by itself, and so does
// tunnel.OwnerLeft.
const notReady, ownerAway = "not_ready", "owner_away"

// endings are why Iglu ends or refuses a desktop, for the person in front of
// it. The page knows the codes.
var endings = map[string]string{
	tunnel.NotAllowed:  "You may not use this desktop any more.",
	tunnel.SignedOut:   "You are signed out of Iglu.",
	tunnel.Stopping:    "Iglu is restarting.",
	tunnel.Changed:     "What this desktop may do has changed. Connect again to go on.",
	tunnel.NotRecorded: "This desktop must be recorded, and the recording stopped. Connect again, or tell your administrator.",
	tunnel.TooMuch:     "The Iglu drive is full. It is emptied when you connect again.",
	tunnel.Unchecked:   "Iglu could not check that you may still use this desktop. Connect again.",
	tunnel.Unreachable: "Iglu could not open the desktop. Try again.",
	tunnel.OwnerLeft:   "The owner closed the desktop. You see it here again once they open it.",
	ownerAway:          "The owner does not have the desktop open. You see it here once they open it.",
	notReady:           "This desktop is getting ready.",
	"not_running":      "This igloo is not running.",
	"killed":           "This desktop was closed from Iglu's console.",
	"not_owner":        "This igloo is not yours any more.",
	"quarantined":      "This igloo is quarantined. Contact security.",
	"emergency_stop":   "This igloo is under an emergency stop.",
}

// tell ends a browser's page with a code and what a person reads.
func tell(b guac.Browser, code, message string) {
	_ = b.Write(guac.Encode(guac.Notice, "ended", code, message)) // it may be gone
	b.Close()
}

// page is the browser's end of an open desktop: it counts, and says why Iglu
// cut it.
type page struct {
	guac.Browser
	held  *tunnel.Held
	guest bool
}

func (p page) Read() ([]byte, error) {
	b, err := p.Browser.Read()
	p.held.Moved(len(b), 0)
	return b, err
}

func (p page) Write(b []byte) error {
	p.held.Moved(0, len(b))
	return p.Browser.Write(b)
}

func (p page) Close() {
	select {
	case <-p.held.Done():
		why := p.held.Why()
		tell(p.Browser, why, endings[why])
	default:
		if p.guest { // or they left themselves, and hear nothing
			tell(p.Browser, tunnel.OwnerLeft, endings[tunnel.OwnerLeft])
			return
		}
		p.Browser.Close()
	}
}

// Serve shows ig's desktop to v through b until either ends, or ctx does
// because this server stops. What goes wrong is told to b, and errors that are
// not the person's to know are logged.
func (s *Service) Serve(ctx context.Context, v Visitor, ig store.Igloo, b guac.Browser) {
	err := s.serve(ctx, v, ig, b)
	if err == nil {
		return
	}
	if why, ok := tunnel.Refusal(err); ok {
		tell(b, why.Code, why.Message)
		return
	}
	slog.ErrorContext(ctx, "a desktop could not be opened", "event", "desktop.failed", "igloo_id", ig.ID.String(), "error", err.Error())
	tell(b, tunnel.Unreachable, endings[tunnel.Unreachable])
}

func (s *Service) serve(ctx context.Context, v Visitor, ig store.Igloo, b guac.Browser) error {
	address, folder, err := s.Settings()
	if err != nil {
		return err
	}
	may, err := s.access(ctx, v.Session, ig)
	if err != nil {
		return err
	}
	if may.record && !may.guest() && folder == "" {
		return tunnel.Refuse(tunnel.NotRecorded, "This desktop must be recorded, and Iglu has no folder for recordings. Tell your administrator.")
	}
	var user pgtype.UUID
	if err := user.Scan(v.Session.UserID); err != nil {
		return err
	}
	if slices.Contains([]string{"queued", "creating", "starting", "configuring"}, ig.Status) {
		return tunnel.Refuse(notReady, endings[notReady])
	}
	var shown store.OwnersDesktopRow // to a guest
	if may.guest() {
		shown, err = store.New(s.pool).OwnersDesktop(ctx, ig.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return tunnel.Refuse(ownerAway, endings[ownerAway])
		}
		if err != nil {
			return err
		}
	}
	ctx, stop := tunnel.Stop(ctx)
	defer stop()
	held, err := s.Tunnels.OpenDesktop(ctx, user, ig, shown.ID, s.again(v.Session, ig.ID, may), func(ctx context.Context, opened bool, t tunnel.Tunnel) {
		action, details := t.Object()+".close", t.Details()
		if opened {
			action = t.Object() + ".open"
			details["recorded"], details["copy"], details["paste"] = may.record, may.copy, may.paste
		}
		switch {
		case may.guest():
			details["owner"], details["guest"], details["joined"] = ig.OwnerID.String(), may.role, shown.ID.String()
			details["watches"] = may.watch
		case ig.OwnerID != user:
			details["owner"], details["support"] = ig.OwnerID.String(), true
		}
		v.Audit(ctx, audit.Event{Action: action, TargetType: t.Object(), TargetID: t.ID, Outcome: audit.Success, Details: details})
	})
	if err != nil {
		return err
	}
	x := &session{Service: s, held: held, ig: ig, user: user, may: may, folder: folder, shown: shown.GatewayID}
	defer x.clean(context.WithoutCancel(ctx))
	return x.run(ctx, v, address, page{Browser: b, held: held, guest: may.guest()})
}

// session is one open desktop.
type session struct {
	*Service
	held   *tunnel.Held
	ig     store.Igloo
	user   pgtype.UUID
	may    access
	folder string
	shown  string // guacd's id of the connection that a guest joins

	drive, recording string       // of this session; empty for none
	pictures, last   atomic.Int64 // how many were shown, and guacd's time of the last
}

// worked hears that the person did something, and at most once a minute says
// that their session is in use.
func (x *session) worked(ctx context.Context, key []byte) func() {
	var last time.Time
	return func() {
		x.held.Worked()
		if now := x.Now(); now.Sub(last) >= time.Minute {
			last = now
			if err := x.Used(ctx, key); err != nil {
				slog.ErrorContext(ctx, "somebody's activity was not recorded", "event", "desktop.activity_failed", "igloo_id", x.ig.ID.String(), "error", err.Error())
			}
		}
	}
}

// dial opens the desktop, or a guest's view of the one that is open.
func (x *session) dial(ctx context.Context, v Visitor, address string) (*guac.Conn, error) {
	if x.may.guest() {
		// shortcut: each server has a guacd of its own, so with several a guest gets in once their next try reaches the owner's; have the servers pass views on if people wait long.
		con, err := guac.Join(ctx, address, x.shown, x.may.watch)
		if _, gone := errors.AsType[*guac.Problem](err); gone {
			return nil, tunnel.Refuse(tunnel.OwnerLeft, endings[tunnel.OwnerLeft])
		}
		return con, x.unanswered(ctx, err)
	}
	signIn, err := x.Igloos.DesktopSignIn(ctx, x.ig)
	if errors.Is(err, igloos.ErrNoDesktop) {
		return nil, tunnel.Refuse(notReady, endings[notReady])
	}
	if err != nil {
		return nil, err
	}
	screen := v.Screen.fitted()
	d := guac.Desktop{Host: x.ig.Ip.String(), Port: agentapi.DesktopPort, User: agentapi.DesktopUser, Password: signIn.Password, CertSHA256: signIn.CertSHA256,
		Width: screen.Width, Height: screen.Height, DPI: screen.DPI, Timezone: screen.Timezone, Copy: x.may.copy, Paste: x.may.paste}
	if err := x.prepare(ctx, &d); err != nil {
		return nil, err
	}
	con, err := guac.Dial(ctx, address, d)
	if err != nil {
		return nil, x.unanswered(ctx, err)
	}
	if err = x.recorded(ctx); err == nil && x.may.role == workspace.Owner {
		err = x.held.Share(ctx, con.ID)
	}
	if err != nil {
		_ = con.Close()
	}
	return con, err
}

func (x *session) unanswered(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	slog.ErrorContext(ctx, "guacd did not open a desktop", "event", "desktop.gateway_failed", "igloo_id", x.ig.ID.String(), "error", err.Error())
	return tunnel.Refuse("gateway", "Iglu's remote desktop gateway did not answer. Try again, or tell your administrator.")
}

func (x *session) run(ctx context.Context, v Visitor, address string, b page) error {
	con, err := x.dial(ctx, v, address)
	if err != nil {
		return err
	}
	// The relay ends when held does, and not before it: page.Close says why.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var looks sync.WaitGroup
	defer looks.Wait()
	defer cancel()
	looks.Go(func() { x.watch(ctx) })
	looks.Go(func() {
		select {
		case <-x.held.Done():
			cancel()
		case <-ctx.Done():
		}
	})
	rules := guac.Rules{Copy: x.may.copy, Paste: x.may.paste, Joined: x.may.guest(), Watch: x.may.watch, Worked: x.worked(ctx, v.Session.Key), Drawn: x.saw}
	opened := []string{guac.Notice, "opened", x.ig.Name}
	for _, may := range []struct {
		what string
		is   bool
	}{{"copy", x.may.copy}, {"paste", x.may.paste}, {"files", x.drive != ""}, {"recorded", x.may.record}, {"joined", rules.Joined}, {"watch", rules.Watch}} {
		if may.is {
			opened = append(opened, may.what)
		}
	}
	rules.Opened = guac.Encode(opened...)
	if x.drive != "" {
		rules.Check = x.check(v)
	}
	err = con.Relay(ctx, b, rules)
	if p, ok := errors.AsType[*guac.Problem](err); ok {
		if x.may.guest() { // the first view reports it
			return nil
		}
		slog.WarnContext(ctx, "a desktop ended with an error", "event", "desktop.ended", "igloo_id", x.ig.ID.String(), "status", p.Status, "error", p.Message)
		if p.Status == wrongCertificate || p.Status == wrongPassword {
			x.renew(ctx, x.ig)
		}
		return nil // the page heard it from guacd
	}
	return err
}

// The statuses that a new password and certificate may cure.
// Source: https://guacamole.apache.org/doc/1.6.0/gug/protocol-reference.html#status-codes
const (
	wrongCertificate = 519 // also a desktop that does not answer
	wrongPassword    = 769
)

// renew gives a desktop that refused its password or showed another
// certificate new ones. It is not ready until then, and the page tries again.
func (s *Service) renew(ctx context.Context, ig store.Igloo) {
	if _, already := s.renewing.LoadOrStore(ig.ID, true); already {
		return
	}
	go func() {
		defer s.renewing.Delete(ig.ID)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentapi.DesktopTimeout)
		defer cancel()
		if err := s.Igloos.RenewDesktop(ctx, ig); err != nil {
			slog.WarnContext(ctx, "a desktop got no new password", "event", "desktop.renew_failed", "igloo_id", ig.ID.String(), "error", err.Error())
		}
	}()
}

// prepare makes the session's drive and the row of its recording.
func (x *session) prepare(ctx context.Context, d *guac.Desktop) error {
	id := x.held.ID()
	if x.may.copy && x.may.paste && x.folder != "" {
		x.drive = filepath.Join(x.folder, drives, id)
		if err := os.MkdirAll(x.drive, 0o700); err != nil {
			return fmt.Errorf("desktop: the drive: %w", err)
		}
		d.Drive = x.drive
	}
	if !x.may.record {
		return nil
	}
	d.RecordDir, d.RecordName = filepath.Join(x.folder, recordings), id
	if err := os.MkdirAll(d.RecordDir, 0o700); err != nil {
		return fmt.Errorf("desktop: the recordings: %w", err)
	}
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return err
	}
	file := filepath.Join(d.RecordDir, id)
	if err := store.New(x.pool).InsertDesktopSession(ctx, store.InsertDesktopSessionParams{ID: key, IglooID: x.ig.ID, IglooName: x.ig.Name,
		OwnerID: x.ig.OwnerID, UserID: x.user, StartedAt: at(x.Now()), File: file}); err != nil {
		return err
	}
	x.recording = file
	return nil
}

// recorded waits until guacd has begun the recording, if there must be one:
// guacd goes on without it when it cannot write the file.
func (x *session) recorded(ctx context.Context) error {
	if x.recording == "" {
		return nil
	}
	late := time.After(x.Wait)
	for {
		if _, err := os.Stat(x.recording); err == nil {
			return nil
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-late:
			slog.ErrorContext(ctx, "guacd did not record a desktop that must be", "event", "desktop.not_recorded", "igloo_id", x.ig.ID.String(), "file", x.recording)
			return tunnel.Refuse(tunnel.NotRecorded, "This desktop must be recorded, and Iglu's remote desktop gateway could not write the recording. Tell your administrator.")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// saw notes a picture's time. The first is guacd's greeting, which is before
// the desktop's own and not in the recording.
func (x *session) saw(at int64) {
	if x.pictures.Add(1) > 1 {
		x.last.Store(at)
	}
}

// watch ends the session when its recording stops growing or its drive fills.
func (x *session) watch(ctx context.Context) {
	if x.recording == "" && x.drive == "" {
		return
	}
	tick := time.NewTicker(x.Every)
	defer tick.Stop()
	var seen, size int64 // at the last look
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if x.recording != "" {
			now, err := holds(x.recording, size, seen)
			if err != nil {
				slog.ErrorContext(ctx, "the recording of a desktop stopped", "event", "desktop.not_recorded", "igloo_id", x.ig.ID.String(), "file", x.recording, "error", err.Error())
				x.held.End(tunnel.NotRecorded)
				return
			}
			size, seen = now, x.last.Load()
		}
		if x.drive != "" {
			if n, err := weigh(x.drive); err != nil || n > x.mostDrive {
				slog.WarnContext(ctx, "the drive of a desktop is full", "event", "desktop.drive_full", "igloo_id", x.ig.ID.String(), "bytes", n)
				x.held.End(tunnel.TooMuch)
				return
			}
		}
	}
}

// holds says whether a recording that had size bytes has grown since, or else
// holds the picture of a time that the browser has seen for a while. It
// returns its size now.
func holds(file string, size, seen int64) (int64, error) {
	f, err := os.Open(file) //nolint:gosec // G304: Iglu's own name for it
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	now := info.Size()
	if now != size || seen == 0 {
		return now, nil
	}
	last, err := lastPicture(f, now)
	if err == nil && last < seen {
		err = fmt.Errorf("it ends at %d, and the browser saw %d", last, seen)
	}
	return now, err
}

var picture = regexp.MustCompile(`4\.sync,[0-9]{1,2}\.([0-9]{1,18})[,;]`)

// lastPicture finds the time of the last picture in a recording of size bytes.
func lastPicture(f io.ReaderAt, size int64) (int64, error) {
	const step, overlap = 1 << 20, 64 // overlap is more than one sync
	buf := make([]byte, step+overlap)
	for end := size; end > 0; end -= step {
		from := max(end-step, 0)
		n, err := f.ReadAt(buf[:min(end-from+overlap, size-from)], from)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if all := picture.FindAllSubmatch(buf[:n], -1); len(all) > 0 {
			return strconv.ParseInt(string(all[len(all)-1][1]), 10, 64)
		}
	}
	return 0, nil
}

// weigh is how many bytes the files in a folder have.
func weigh(folder string) (total int64, err error) {
	err = filepath.WalkDir(folder, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // moved away while it was counted
			}
			return err
		}
		if info, err := e.Info(); err == nil && !e.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

// check holds a file on its way to the browser to the download rules.
func (x *session) check(v Visitor) func(ctx context.Context, name string, body io.Reader) (guac.File, error) {
	return func(ctx context.Context, name string, body io.Reader) (guac.File, error) {
		owner := x.ig.OwnerID.String()
		passed, err := x.CheckFile(ctx, owner, name, body)
		if err != nil {
			return guac.File{}, err
		}
		if r := []rune(name); len(r) > longestName {
			name = string(r[:longestName])
		}
		v.Audit(context.WithoutCancel(ctx), passed.Event(owner, x.ig.ID.String(), App, name))
		return guac.File{Body: passed.Body, Size: passed.Size, Refused: passed.Refused}, nil
	}
}

// clean closes the connection, empties the drive and finishes the recording.
func (x *session) clean(ctx context.Context) {
	x.held.Close(tunnel.Finished)
	var errs []error
	if x.drive != "" {
		errs = append(errs, os.RemoveAll(x.drive))
	}
	if x.recording != "" {
		q := store.New(x.pool)
		var id pgtype.UUID
		errs = append(errs, id.Scan(x.held.ID()))
		if x.last.Load() == 0 { // nothing was ever shown
			errs = append(errs, q.DeleteDesktopSession(ctx, id))
		} else {
			errs = append(errs, q.EndDesktopSession(ctx, store.EndDesktopSessionParams{ID: id, EndedAt: at(x.Now()), Bytes: sizeOf(x.recording)}))
		}
	}
	if err := errors.Join(errs...); err != nil { // Tend goes on with it
		slog.ErrorContext(ctx, "a desktop was not cleaned up", "event", "desktop.clean_failed", "igloo_id", x.ig.ID.String(), "error", err.Error())
	}
}

func sizeOf(file string) int64 {
	info, err := os.Stat(file)
	if err != nil {
		return 0
	}
	return info.Size()
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
