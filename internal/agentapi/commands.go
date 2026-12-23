package agentapi

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	// CommandSocket is where the shell hook sends each command typed in a
	// terminal: dev may write to it, and only the agent reads it (spec §12.13).
	CommandSocket = "/run/iglu/commands.sock"
	// CommandEvery is how often the agent reports commands.
	CommandEvery = 10 * time.Second
	// CommandFlushAt is how many it reports without waiting.
	CommandFlushAt = 50
	// MaxCommandEvents is the most one report holds.
	MaxCommandEvents = 200
	// MaxCommandLine is the longest command line, terminal name or folder in
	// a report, in characters.
	MaxCommandLine = 4096
)

// CommandEvents is the body of POST /internal/command-events.
type CommandEvents struct {
	Events []CommandEvent `json:"events"`
	// Lost is how many commands the agent could not keep while Iglu did not
	// answer.
	Lost int `json:"lost,omitempty"`
}

// CommandEvent is one command typed in a terminal, already redacted.
type CommandEvent struct {
	// ID is the agent's own, so that a report sent twice is stored once.
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	TTY      string    `json:"tty"`
	Dir      string    `json:"cwd"`
	ExitCode int       `json:"exit_code"`
	Command  string    `json:"command"`
	// SessionUser is the user's id when it was typed in a terminal that a
	// guest or support staff have of their own (spec §12.19).
	SessionUser string `json:"session_user,omitempty"`
}

// DefaultRedaction are the command-audit redaction rules Iglu starts with
// (spec §12.13): password=, token= and --password style arguments keep their
// name and lose their value, as do a URL's password and an Authorization
// header.
var DefaultRedaction = []string{
	`(?i)--?(?:password|passwd|pwd|token|secret|api[-_]?key|access[-_]?key)(?:=|\s+)(?P<value>"[^"]*"|'[^']*'|[^\s;&|]+)`,
	`(?i)(?:password|passwd|pwd|token|secret|api[-_]?key|access[-_]?key)=(?P<value>"[^"]*"|'[^']*'|[^\s;&|]+)`,
	`(?i)[a-z][a-z0-9+.-]*://[^\s/:@]*:(?P<value>[^\s/@]+)@`,
	`(?i)\bauthorization:\s*(?:\w+\s+)?(?P<value>[^\s"']+)`,
}

// Redactor masks what its rules find in a command line.
type Redactor []*regexp.Regexp

// NewRedactor reads rules, regular expressions in Go's syntax. A rule masks
// what its group named "value" matched, or all it matched when it has none.
func NewRedactor(rules []string) (Redactor, error) {
	out := make(Redactor, len(rules))
	for i, rule := range rules {
		re, err := regexp.Compile(rule)
		if err != nil {
			return nil, fmt.Errorf("redaction rule %d: %w", i+1, err)
		}
		out[i] = re
	}
	return out, nil
}

// Redact masks what the rules find in s.
func (r Redactor) Redact(s string) string {
	for _, re := range r {
		group := max(re.SubexpIndex("value"), 0)
		var b strings.Builder
		done := 0
		for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
			from, to := m[2*group], m[2*group+1]
			if from == to { // it found nothing to mask
				continue
			}
			b.WriteString(s[done:from])
			b.WriteString(Masked)
			done = to
		}
		s = b.String() + s[done:]
	}
	return s
}
