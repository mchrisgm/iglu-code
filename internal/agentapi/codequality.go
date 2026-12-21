package agentapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
)

// CodeQualityDir is where the agent writes the firm's code-quality files
// (spec §12.21): the pre-commit config, ruff.toml and prettierrc.json.
// It is root-owned and readable by everyone, so the hook dispatcher reads
// the firm's rules and the igloo's user cannot change them.
const CodeQualityDir = "/etc/iglu/code-quality"

// HooksSpool is the dev-writable folder where the commit hook dispatcher
// notes each blocked commit, one UTC timestamp a line in "blocks".
const HooksSpool = "/var/spool/iglu-hooks"

// HookBlockDays is how many days of block counts the agent reports.
const HookBlockDays = 8

// CodeQualityModes (spec §12.21): off runs nothing, warn reports, enforce
// stops the commit.
var CodeQualityModes = []string{"off", "warn", "enforce"}

// HooksRequest is POST /hooks/apply: the firm's checks for the igloo's
// commit hook dispatcher, as Iglu generated them from the igloo's profile.
type HooksRequest struct {
	Mode            string `json:"mode"`
	PreCommitConfig string `json:"pre_commit_config"`
	RuffTOML        string `json:"ruff_toml"`
	Prettierrc      string `json:"prettierrc"`
	// Fixes is what the dispatcher prints when a check fails: one line per
	// check, its name and the command that fixes it.
	Fixes string `json:"fixes"`
	// SecretMode is hygiene.secret_scanning (spec §12.12): off, warn or
	// block. SecretRules is the gitleaks config, with the firm's rules.
	SecretMode  string `json:"secret_mode"`
	SecretRules string `json:"secret_rules"`
}

// SecretEvent is one secret-scanning finding as the hook notes it (spec
// §12.12): where it is and what found it, never the secret. ID is the
// hook's own, unique within the igloo.
type SecretEvent struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Hook    string `json:"hook"`    // pre-commit or pre-push
	Outcome string `json:"outcome"` // warned or blocked
	Repo    string `json:"repo"`
	Rule    string `json:"rule"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Commit  string `json:"commit,omitempty"`
}

// MaxSecretEvents caps the findings one status reports.
const MaxSecretEvents = 200

// SecretModes are hygiene.secret_scanning's values.
var SecretModes = []string{"off", "warn", "block"}

// HooksHash names r's content, so Iglu sends it again only when the
// agent's copy differs (GET /status reports the agent's HooksHash).
func HooksHash(r HooksRequest) string {
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ApplyHooks implements POST /hooks/apply.
func (c *Client) ApplyHooks(ctx context.Context, r HooksRequest) error {
	return c.do(ctx, http.MethodPost, "/hooks/apply", r, nil)
}
