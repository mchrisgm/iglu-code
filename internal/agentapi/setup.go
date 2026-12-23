package agentapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// SetupStep is POST /run-setup (spec §11.1): one setup step of a repository
// cloned into the work folder. Iglu names the step and never its command:
// the agent reads the command from the clone's own file, and only when that
// file is the one Iglu checked. The step then runs as a job does, with its
// log, its reports and its cancelling.
type SetupStep struct {
	// ID is the run's; the unit is JobUnit(ID).
	ID string `json:"id"`
	// Dir is the clone's folder in the work folder, and File the file in it
	// that has the steps.
	Dir  string `json:"dir"`
	File string `json:"file"`
	// SHA256 is the file's, as Iglu checked it.
	SHA256 string `json:"sha256"`
	// Step counts from 0.
	Step int `json:"step"`
	// MemoryBytes is the most memory the step may use.
	MemoryBytes int64 `json:"memory_bytes"`
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Check refuses a step the agent must not look for.
func (s SetupStep) Check() error {
	switch {
	case !JobRunID.MatchString(s.ID):
		return errors.New("the step has no usable id")
	case !ValidDir(s.Dir):
		return errors.New("the folder must be one plain name")
	case !sha256Hex.MatchString(s.SHA256):
		return errors.New("the file's SHA-256 is missing")
	case s.Step < 0 || s.MemoryBytes < 1:
		return errors.New("the step needs a number and a memory limit")
	}
	return nil
}

// RunSetup implements POST /run-setup. Refused with 409 when the clone's
// file is not the one Iglu checked.
func (c *Client) RunSetup(ctx context.Context, s SetupStep) error {
	return c.do(ctx, http.MethodPost, "/run-setup", s, nil)
}

// MaxEnvValue bounds a value of Config.Env (spec §11.1).
const MaxEnvValue = 1 << 10

var repoEnvName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// CheckEnv refuses variables a repository may not give the igloo's shells:
// Iglu sets some itself, some change which programs run, and some would
// switch command audit (spec §12.13) off for everyone who uses the repository.
func CheckEnv(env map[string]string) error {
	for k, v := range env {
		switch {
		case !repoEnvName.MatchString(k):
			return fmt.Errorf("a variable's name is upper-case letters, digits and underscores, not %q", k)
		case reservedEnv[k], strings.HasPrefix(k, "LD_"), strings.HasPrefix(k, "IGLU_"), strings.HasPrefix(k, "GIT_"), strings.HasPrefix(k, "HIST"), strings.HasSuffix(k, "_PROXY"):
			return fmt.Errorf("a repository may not set %s", k)
		case len(v) > MaxEnvValue:
			return fmt.Errorf("the value of %s is over 1 KB", k)
		case strings.ContainsRune(v, 0):
			return fmt.Errorf("the value of %s holds a NUL character", k)
		}
	}
	return nil
}

var reservedEnv = map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "ENV": true, "IFS": true, "BASH_ENV": true,
	"BASHOPTS": true, "SHELLOPTS": true, "PROMPT_COMMAND": true, "PS4": true, "NODE_OPTIONS": true, "PYTHONSTARTUP": true, "POSIXLY_CORRECT": true, "ZDOTDIR": true}
