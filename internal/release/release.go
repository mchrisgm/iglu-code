// Package release is how Iglu's programs outside the server are updated
// (spec §15.4): the agent in every igloo, and iglu-hostd on every node. A new
// program comes with a signature made where it was built. The program that
// is replaced checks it with the key it was built with, so neither Iglu's server
// nor anything between can give an igloo another program.
package release

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Key is the Ed25519 public key, in base64, that updates must be signed for.
// It is set at build time (make build RELEASE_KEY=…). Without it a program
// takes no update.
var Key string

// The programs that are updated.
const (
	Agent = "iglu-agent"
	Hostd = "iglu-hostd"
)

// MaxSize is the largest program that is taken.
const MaxSize = 200 << 20

// File is one signed program: what scripts/sign-release.sh writes next to it.
type File struct {
	Program   string `json:"program"`
	Version   string `json:"version"`
	Platform  string `json:"platform"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

// message is what the signature is over. scripts/sign-release.sh writes the
// same bytes.
func (f File) message() []byte {
	return []byte("iglu release\n" + f.Program + "\n" + f.Version + "\n" + f.Platform + "\n" + f.SHA256 + "\n")
}

// Verify checks the signature with the public key.
func (f File) Verify(key string) error {
	if key == "" {
		return errors.New("this program was built without a release key, so it takes no update")
	}
	pub, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("the release key this program was built with is not an Ed25519 key")
	}
	sig, err := base64.StdEncoding.DecodeString(f.Signature)
	if err != nil || !ed25519.Verify(pub, f.message(), sig) {
		return errors.New("the signature is not from the release key this program was built with")
	}
	return nil
}

// version is set at build time where Go cannot see the repository, as in
// the Dockerfile.
var version string

// Version is the version of the running program as the Go toolchain stamped it: a
// release's tag, or a version made of the commit.
func Version() string {
	if version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	v := info.Main.Version
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && (v == "" || v == "(devel)") && len(s.Value) >= 12 {
			v = "commit " + s.Value[:12]
		}
	}
	return v
}

// versionPattern is what Go calls a version of a program: v1.2.3, a
// pre-release of it, or a commit after it.
var versionPattern = regexp.MustCompile(`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})(-[0-9A-Za-z.-]{1,100})?(\+[0-9A-Za-z.-]{1,100})?$`)

// Newer says whether version a comes after b. A version that is not one, such as
// "dev", comes before every other.
// shortcut: pre-releases compare as text, so rc.10 comes before rc.9; name them rc.01.
func Newer(a, b string) bool {
	x, y := versionPattern.FindStringSubmatch(a), versionPattern.FindStringSubmatch(b)
	if x == nil || y == nil {
		return x != nil
	}
	for i := 1; i <= 3; i++ {
		n, _ := strconv.Atoi(x[i])
		m, _ := strconv.Atoi(y[i])
		if n != m {
			return n > m
		}
	}
	if x[4] == "" || y[4] == "" {
		return x[4] == "" && y[4] != ""
	}
	return x[4] > y[4]
}

// Programs are signed programs, by where each is.
type Programs map[string]File

// Platform is what igloos and nodes run on.
// shortcut: 64-bit Intel and AMD only, like the templates; look for the igloo's own platform when there are others.
const Platform = "linux/amd64"

// AnyPlatform is what the editor extensions of a release are for (spec §12.20).
const AnyPlatform = "any"

// With are the editor extensions that come with the agent f, in order of name.
func (p Programs) With(f File) []File {
	out := []File{}
	for _, c := range p {
		if c.Platform == AnyPlatform && c.Version == f.Version {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b File) int { return strings.Compare(a.Program, b.Program) })
	return out
}

// Find is a program for igloos or nodes and where it is; "" when there is none.
func (p Programs) Find(program string) (string, File) {
	for path, f := range p {
		if f.Program == program && f.Platform == Platform {
			return path, f
		}
	}
	return "", File{}
}

// Path is where the program with this checksum is, or "".
func (p Programs) Path(sum string) string {
	for path, f := range p {
		if f.SHA256 == sum {
			return path
		}
	}
	return ""
}

// Dir finds the signed programs in a folder, each with its checksum checked.
// A folder that is not there has none.
func Dir(dir string) (Programs, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	out := Programs{}
	for _, name := range names {
		raw, err := os.ReadFile(name) //nolint:gosec // the administrator's own folder
		if err != nil {
			return nil, err
		}
		var f File
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		path := strings.TrimSuffix(name, ".json")
		sum, err := sumFile(path)
		if err != nil {
			return nil, err
		}
		if sum != f.SHA256 || !versionPattern.MatchString(f.Version) {
			return nil, fmt.Errorf("%s does not describe the program next to it", name)
		}
		out[path] = f
	}
	return out, nil
}

func sumFile(path string) (string, error) {
	in, err := os.Open(path) //nolint:gosec // as above
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, in); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Refused is an update that was not taken; the program goes on as it was.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

// Program is a running program that can replace itself.
type Program struct {
	Name    string // Agent or Hostd
	Version string
	Path    string // where it is installed
	Key     string
	Units   string // the folder of systemd's units, SystemdUnits outside tests
	// Run starts a program and gives what it prints (exec outside tests).
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Previous is where the program that an update replaced is kept.
func (p Program) Previous() string { return p.Path + ".previous" }

// Check says whether an update may be taken, before anything of it is read.
func (p Program) Check(f File) error {
	if err := f.Verify(p.Key); err != nil {
		return &Refused{err.Error()}
	}
	switch {
	case f.Program != p.Name:
		return &Refused{"this is " + p.Name + ", and the update is for " + f.Program}
	case f.Platform != runtime.GOOS+"/"+runtime.GOARCH:
		return &Refused{"this is " + runtime.GOOS + "/" + runtime.GOARCH + ", and the update is for " + f.Platform}
	case !Newer(f.Version, p.Version):
		return &Refused{"version " + f.Version + " is not newer than " + p.Version}
	}
	return nil
}

// Install puts the update that body holds in the place of the program. It
// checks it first, tries that it runs, and keeps the program it replaces,
// which soon looks whether the new one answers at addr (Restore). The caller
// then ends, and systemd starts what is there.
func (p Program) Install(ctx context.Context, f File, body io.Reader, addr string) error {
	if err := p.Check(f); err != nil {
		return err
	}
	next := p.Path + ".next"
	defer func() { _ = os.Remove(next) }() // gone after the rename
	if err := f.Save(next, body, 0o755); err != nil {
		return err
	}
	out, err := p.Run(ctx, next, "-version")
	if err != nil || strings.TrimSpace(string(out)) != f.Version {
		return &Refused{"the new program does not run here"}
	}
	_ = os.Remove(p.Previous())
	if err := os.Link(p.Path, p.Previous()); err != nil {
		return err
	}
	if err := p.planRestore(ctx, addr); err != nil {
		return fmt.Errorf("the check after the update cannot be planned: %w", err)
	}
	return os.Rename(next, p.Path)
}

// SystemdUnits is where systemd looks for the units of this machine.
const SystemdUnits = "/etc/systemd/system"

// LookAfter is how long a new program has to start before the one it
// replaced looks for it.
const LookAfter = 90 * time.Second

// check is the name of the units that start Restore.
func (p Program) check() string { return p.Name + "-check" }

// planRestore has systemd start Restore after LookAfter. The timer stays
// enabled until then, so that an igloo or node that stops before gets its check
// once it runs again: nobody could reach it otherwise.
// Source: https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html
func (p Program) planRestore(ctx context.Context, addr string) error {
	units := map[string]string{
		".service": "[Unit]\nDescription=Puts the " + p.Name + " from before an update back when the new one does not answer\n\n" +
			"[Service]\nType=oneshot\nExecStart=" + strings.Join([]string{p.Previous(), "restore", p.Name, addr}, " ") + "\n",
		".timer": "[Unit]\nDescription=Looks after an update of " + p.Name + "\n\n" +
			"[Timer]\nOnActiveSec=" + strconv.Itoa(int(LookAfter.Seconds())) + "\nAccuracySec=1\n\n[Install]\nWantedBy=timers.target\n",
	}
	for kind, unit := range units {
		if err := os.WriteFile(filepath.Join(p.Units, p.check()+kind), []byte(unit), 0o644); err != nil { //nolint:gosec // G306: a unit without secrets, as systemd wants it
			return err
		}
	}
	timer := p.check() + ".timer"
	return errors.Join(p.systemctl(ctx, "daemon-reload"), p.systemctl(ctx, "enable", timer), p.systemctl(ctx, "restart", timer))
}

func (p Program) systemctl(ctx context.Context, args ...string) error {
	if out, err := p.Run(ctx, "systemctl", args...); err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return nil
}

// Restore is what the replaced program does then: when nothing takes
// connections at addr, it puts itself back and has systemd start it. Without
// this a bad release would leave an igloo that nothing can reach any more.
func (p Program) Restore(ctx context.Context, addr string, every time.Duration) error {
	up := 0
	for i := range 3 { // one that keeps ending is up for a moment too
		if i > 0 {
			time.Sleep(every)
		}
		if c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr); err == nil {
			_ = c.Close()
			up++
		}
	}
	if up < 3 {
		if err := os.Rename(p.Previous(), p.Path); err != nil {
			return err
		}
		if err := p.systemctl(ctx, "restart", p.Name); err != nil {
			return err
		}
	}
	return p.systemctl(ctx, "disable", "--now", p.check()+".timer") // decided
}

// RestoreIfAsked is Restore, for a program that Install had started with
// "restore <name> <address>". It says whether this one was.
func RestoreIfAsked(ctx context.Context, args []string) (bool, error) {
	if len(args) != 4 || args[1] != "restore" {
		return false, nil
	}
	path, err := os.Executable()
	if err != nil {
		return true, err
	}
	p := Program{Name: args[2], Path: strings.TrimSuffix(path, ".previous"), Run: Exec}
	if p.Path == path {
		return true, errors.New("only a program that an update replaced can put itself back")
	}
	return true, p.Restore(ctx, args[3], 5*time.Second)
}

// Exec runs a program and gives everything it prints.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // the names are in this file: systemd's tools and the checked update
}

// Save writes what body holds to path, and keeps it only if it is what was signed.
func (f File) Save(path string, body io.Reader, mode os.FileMode) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode) //nolint:gosec // the caller's own path; only root writes there
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(body, MaxSize))
	if err = errors.Join(err, out.Sync(), out.Close()); err == nil && hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		err = &Refused{"what came is not what was signed"}
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
