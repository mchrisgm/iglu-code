package agentapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// SanitiseTimeout bounds POST /sanitise: it reads the names of every file in
// the home folder.
const SanitiseTimeout = 15 * time.Minute

// Where the template keeps what an igloo enrols with. BuildIDFile, when it is
// there, wins over the id in the unit file: a team template has it.
const (
	EnrolKeyFile = "/etc/iglu/enrol.key"
	BuildIDFile  = "/etc/iglu/build-id"
	// InternalCAFile is the pin on Iglu's internal listener, in the system's
	// trust store.
	InternalCAFile = "/usr/local/share/ca-certificates/iglu-internal-ca.crt"
)

// SanitiseRequest makes the working copy of an igloo ready to become a team
// template (spec §12.16).
type SanitiseRequest struct {
	// MAC is the working copy's address. The agent of any other igloo refuses.
	MAC string `json:"mac"`
	// KeepWork keeps /home/dev/work and the clones in the home folder, without
	// their remotes.
	KeepWork bool `json:"keep_work"`
	// BuildID and EnrolKey are the team template's own.
	BuildID  string `json:"build_id"`
	EnrolKey string `json:"enrol_key"`
	// CA is Iglu's internal CA, which takes the place of the one in the copy.
	CA string `json:"ca"`
}

var buildID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// Check refuses a request that would leave a template nobody can start.
func (r SanitiseRequest) Check() error {
	switch {
	case r.MAC == "":
		return errors.New("the working copy is not named")
	case !buildID.MatchString(r.BuildID):
		return errors.New("the build id is not one")
	case len(r.EnrolKey) < 32 || len(r.EnrolKey) > 512 || strings.ContainsAny(r.EnrolKey, " \t\r\n\x00"):
		return errors.New("the enrolment key is not one")
	case r.CA == "":
		return errors.New("the certificate authority of Iglu is missing")
	}
	return nil
}

// What a SanitiseItem removed.
const (
	CleanHistory    = "history"          // shell and program histories
	CleanSSH        = "ssh"              // ~/.ssh
	CleanGit        = "git_credentials"  // git's saved credentials and the person's git identity
	CleanSignIns    = "sign_ins"         // other programs' saved sign-ins
	CleanDotfiles   = "dotfiles"         // ~/.dotfiles and the links into it
	CleanEditor     = "editor_settings"  // what settings sync carries, and the editor's own memory
	CleanSecrets    = "personal_secrets" // personal secrets and the person's scheduled work
	CleanAgent      = "agent_token"      // the agent's tokens and keys, and Iglu's CA pin
	CleanTemp       = "temporary_files"  // /tmp, caches, logs, and Docker's and Podman's containers
	CleanWork       = "work"             // /home/dev/work and clones elsewhere in the home folder
	CleanGitRemotes = "git_remotes"      // the settings of clones that stay, their remotes among them
)

// SanitiseItem is what was removed of one kind. It has no names: they would
// tell the approvers what the person kept there.
type SanitiseItem struct {
	What  string `json:"what"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// SanitiseReport is what the agent did, kinds in a fixed order, with one entry
// for each kind it looked for.
type SanitiseReport struct {
	Items    []SanitiseItem `json:"items"`
	KeptWork bool           `json:"kept_work"`
}

// Sanitise implements POST /sanitise. It removes files for good, so it is for
// a working copy alone, never for a person's igloo.
func (c *Client) Sanitise(ctx context.Context, req SanitiseRequest) (SanitiseReport, error) {
	long := *c.hc
	long.Timeout = SanitiseTimeout
	var out SanitiseReport
	err := c.call(ctx, &long, http.MethodPost, "/sanitise", req, &out)
	return out, err
}
