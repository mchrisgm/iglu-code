package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Journal starts journalctl with args and returns its output.
type Journal func(ctx context.Context, args []string) (io.ReadCloser, error)

// DefaultJournal runs journalctl; it stops when ctx ends.
func DefaultJournal(ctx context.Context, args []string) (io.ReadCloser, error) {
	cmd := exec.CommandContext(ctx, "journalctl", args...) // #nosec G204 G702 -- fixed flags; the unit matched agentapi.LogUnit
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{out, closer(func() error { _ = out.Close(); return cmd.Wait() })}, nil
}

type closer func() error

func (c closer) Close() error { return c() }

// logStream is GET /logs/stream (spec §19.5): an allowlisted unit's journal
// as JSON lines, with every secret the agent injected and common token
// patterns masked.
func (s *Server) logStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	unit := q.Get("unit")
	if !agentapi.LogUnit.MatchString(unit) {
		http.Error(w, "that unit's logs are not available", http.StatusBadRequest)
		return
	}
	if run, ok := strings.CutPrefix(unit, agentapi.JobUnit("")); ok && s.Jobs != nil && agentapi.JobRunID.MatchString(run) {
		s.jobStream(w, r, run, q.Get("follow") == "1")
		return
	}
	args := []string{"--no-pager", "--output=json", "--unit=" + unit + ".service"}
	if v := q.Get("since"); v != "" {
		since, err := time.Parse(time.RFC3339, v)
		if err != nil {
			http.Error(w, "since must be an RFC 3339 time", http.StatusBadRequest)
			return
		}
		args = append(args, "--since=@"+strconv.FormatInt(since.Unix(), 10))
	} else {
		args = append(args, "--lines="+strconv.Itoa(agentapi.LogBacklog))
	}
	if q.Get("follow") == "1" {
		args = append(args, "--follow")
	}
	mask := masker(s.secretValues())
	out, err := s.Journal(r.Context(), args)
	if err != nil {
		slog.Error("journalctl did not start", "error", err.Error())
		http.Error(w, "the journal cannot be read", http.StatusInternalServerError)
		return
	}
	defer func() { _ = out.Close() }()
	w.Header().Set("Content-Type", "application/x-ndjson")
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20) // journalctl sends fields over 4,096 bytes as null
	for sc.Scan() {
		l, ok := journalLine(sc.Bytes(), unit)
		if !ok {
			continue
		}
		l.Msg = mask(l.Msg)
		if enc.Encode(l) != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// journalLine reads one entry of journalctl --output=json. MESSAGE is a
// string, a byte array when it is not printable UTF-8, or null when it is too
// long (systemd's Journal JSON Format).
func journalLine(raw []byte, unit string) (agentapi.LogLine, bool) {
	var e struct {
		Message  json.RawMessage `json:"MESSAGE"`
		Priority string          `json:"PRIORITY"`
		Realtime string          `json:"__REALTIME_TIMESTAMP"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return agentapi.LogLine{}, false
	}
	l := agentapi.LogLine{Unit: unit, Level: priorityLevel(e.Priority), TS: time.Now().UTC()}
	if us, err := strconv.ParseInt(e.Realtime, 10, 64); err == nil {
		l.TS = time.UnixMicro(us).UTC()
	}
	var text string
	var bytes []byte
	switch {
	case string(e.Message) == "null":
		text = "(a message too long for the journal's JSON output)"
	case json.Unmarshal(e.Message, &text) == nil:
	case json.Unmarshal(e.Message, &bytes) == nil:
		text = strings.ToValidUTF8(string(bytes), "\uFFFD")
	default:
		return agentapi.LogLine{}, false // no message, or one of several values
	}
	l.Msg = shortLine(text)
	return l, true
}

// shortLine cuts a message that is too long, and what is not text from it.
func shortLine(text string) string {
	if len(text) > agentapi.MaxLogLine {
		text = strings.ToValidUTF8(text[:agentapi.MaxLogLine], "") + "…"
	}
	return strings.ToValidUTF8(text, "\uFFFD")
}

// priorityLevel maps syslog priorities: 0-3 are errors, 4 a warning, 5-6
// information and 7 debugging.
func priorityLevel(p string) string {
	switch p {
	case "0", "1", "2", "3":
		return "ERROR"
	case "4":
		return "WARN"
	case "7":
		return "DEBUG"
	default:
		return "INFO"
	}
}

// secretFile matches one assignment the agent writes to the secrets file,
// with a single-quoted value in which ' is written '\”.
var secretFile = regexp.MustCompile(`(?s)export [A-Z][A-Z0-9_]*='((?:[^']|'\\'')*)'\n`)

// secretValues are the values in the secrets file, read at each stream so a
// restart or a new secret is masked at once.
func (s *Server) secretValues() []string { return secretValues(s.Files.Root) }

func secretValues(root string) []string {
	raw, err := os.ReadFile(filepath.Join(root, agentapi.SecretsFile)) //nolint:gosec // a fixed path under root
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range secretFile.FindAllSubmatch(raw, -1) {
		out = append(out, strings.ReplaceAll(string(m[1]), `'\''`, `'`))
	}
	return out
}

// minMasked is the shortest secret value masked: a shorter one would mask
// ordinary words and numbers everywhere in the log.
const minMasked = 4

const masked = agentapi.Masked

var tokenPatterns = []*regexp.Regexp{
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]+`), // JWT
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),                           // AWS access key ID
}

// keyedSecrets keep their key and lose their value: password=…, pwd=… in
// connection strings, and a URL's user:password@.
var keyedSecrets = []*regexp.Regexp{
	regexp.MustCompile(`(?i)((?:password|passwd|pwd)\s*=\s*)("[^"]*"|'[^']*'|[^;\s&]+)`),
	regexp.MustCompile(`([a-z][a-z0-9+.-]*://[^:/@\s]+:)([^@/\s]+)(@)`),
}

// masker replaces each secret value, longest first so one inside another
// is not left half shown, and then the token patterns.
func masker(secrets []string) func(string) string {
	secrets = slices.DeleteFunc(slices.Clone(secrets), func(v string) bool { return len(v) < minMasked })
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	return func(s string) string {
		for _, v := range secrets {
			s = strings.ReplaceAll(s, v, masked)
		}
		for _, p := range tokenPatterns {
			s = p.ReplaceAllString(s, masked)
		}
		for _, p := range keyedSecrets {
			s = p.ReplaceAllStringFunc(s, func(m string) string {
				parts := p.FindStringSubmatch(m)
				return parts[1] + masked + strings.Join(parts[3:], "")
			})
		}
		return s
	}
}
