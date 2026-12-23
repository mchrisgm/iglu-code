package agentapi

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Data is POST /apply-data: the data sources attached to the igloo now
// (spec §8.6). It never holds a secret: credentials come from the data
// broker. A source not sent is gone, and its files with it.
type Data struct {
	Sources []DataSource `json:"sources"`
}

// DataSource is one attached source as the igloo's files describe it.
type DataSource struct {
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	Environment    string `json:"environment"`
	Classification string `json:"classification"`
	Mode           string `json:"mode"`      // read or read_write
	AuthMode       string `json:"auth_mode"` // service, user_password, entra_token or anonymous
	Host           string `json:"host,omitempty"`
	Port           int    `json:"port,omitempty"`
	// Database is the database, or Oracle's service name.
	Database string `json:"database,omitempty"`
	// Settings are the type's other connection settings, never secrets:
	// ODBC keywords (Encrypt, TrustServerCertificate, ApplicationIntent,
	// sslmode, a generic driver's keys), and driver, bucket, prefix,
	// region, endpoint, account, container, warehouse, http_path and
	// header where the type has them.
	Settings map[string]string `json:"settings,omitempty"`
	// URLs are an HTTP API's base URLs.
	URLs []string `json:"urls,omitempty"`
	// Shares are the folders of a network drive for the agent to mount, in an
	// igloo that is a Linux virtual machine (spec §8.5, §12.18).
	Shares []DriveShare `json:"shares,omitempty"`
}

// DriveShare is one folder of a file server that the agent mounts at
// /mnt/drives/<slug>, or at Sub below it.
type DriveShare struct {
	Sub    string `json:"sub,omitempty"`
	Remote string `json:"remote"` // //server/share[/folder]
	// Version is the oldest SMB version allowed, Seal asks for encryption, and
	// NoDFS keeps to the server named.
	Version string `json:"version"`
	Seal    bool   `json:"seal,omitempty"`
	NoDFS   bool   `json:"no_dfs,omitempty"`
}

// DataTypes are the source types the agent writes files for (§8.1).
var DataTypes = []string{"smb", "nfs", "mssql", "postgres", "mysql", "oracle", "odbc_generic", "snowflake", "databricks", "azure_blob", "adls", "s3", "http_api"}

var (
	dataSlug  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	dataKey   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	dataHost  = regexp.MustCompile(`^[A-Za-z0-9.:-]{1,253}$`)
	dataValue = regexp.MustCompile(`^[^\x00-\x1f\x7f"'\x60\\;{}\[\]]{0,512}$`)
	dataURL   = regexp.MustCompile(`^https?://[^\s"'\x60$\\]+$`)
)

// Problem says what is wrong with s, or "" when the agent may write it: the
// values go into ini files and shell lines, so none may break out of them.
func (s DataSource) Problem() string {
	words := []string{s.Mode, s.AuthMode, s.Environment, s.Classification}
	switch {
	case !dataSlug.MatchString(s.Slug):
		return "the slug " + s.Slug + " is not a slug"
	case !slices.Contains(DataTypes, s.Type):
		return s.Slug + ": unknown type " + s.Type
	case s.Host != "" && !dataHost.MatchString(s.Host):
		return s.Slug + ": the host is not a host name or address"
	case s.Port < 0 || s.Port > 65535:
		return s.Slug + ": the port is out of range"
	case !dataValue.MatchString(s.Name) || !dataValue.MatchString(s.Database) || strings.Contains(s.Name+s.Database, "\n"):
		return s.Slug + ": the name or database holds characters files cannot carry"
	}
	for _, w := range words {
		if !dataSlug.MatchString(strings.ReplaceAll(w, "_", "-")) {
			return s.Slug + ": " + w + " is not a plain word"
		}
	}
	for k, v := range s.Settings {
		if !dataKey.MatchString(k) || !dataValue.MatchString(v) {
			return s.Slug + ": the setting " + k + " holds characters files cannot carry"
		}
	}
	for _, f := range s.Shares { // the agent makes folders of these names; hostd.MountArgs checks the rest
		if s.Type != "smb" || f.Sub != "" && !dataSlug.MatchString(f.Sub) {
			return s.Slug + ": " + f.Sub + " is not the name of a folder of a drive"
		}
	}
	for _, u := range s.URLs {
		if len(u) > 2000 || !dataURL.MatchString(u) {
			return s.Slug + ": " + u + " is not an http(s) URL"
		}
	}
	return ""
}

// Vars are the source's IGLU_DATA_<SLUG>_<name> shell variables, as name and
// value: what the agent exports and editors may name (§12.20). None is a
// secret.
func (s DataSource) Vars() [][2]string {
	all := [][2]string{{"TYPE", s.Type}, {"MODE", s.Mode}, {"AUTH", s.AuthMode}, {"HOST", s.Host}}
	if s.Port != 0 {
		all = append(all, [2]string{"PORT", strconv.Itoa(s.Port)})
	}
	all = append(all, [2]string{"DATABASE", s.Database})
	switch s.Type {
	case "mssql", "postgres", "mysql", "odbc_generic":
		all = append(all, [2]string{"DSN", "IGLU_" + strings.ToUpper(strings.ReplaceAll(s.Slug, "-", "_"))})
		if s.Type == "mysql" {
			all = append(all, [2]string{"TLS_MODE", s.Settings["tls_mode"]}) // PyMySQL reads no settings file
		}
	case "s3":
		all = append(all, [2]string{"BUCKET", s.Settings["bucket"]}, [2]string{"PREFIX", s.Settings["prefix"]}, [2]string{"PROFILE", "iglu-" + s.Slug})
	case "snowflake", "databricks", "azure_blob", "adls":
		all = append(all, [2]string{"CONFIG", "/home/dev/.iglu/data/" + s.Slug + ".json"})
	case "http_api":
		if len(s.URLs) > 0 {
			all = append(all, [2]string{"URL", s.URLs[0]})
		}
		all = append(all, [2]string{"HEADER", s.Settings["header"]})
	}
	return slices.DeleteFunc(all, func(v [2]string) bool { return v[1] == "" })
}

// ApplyData implements POST /apply-data.
func (c *Client) ApplyData(ctx context.Context, d Data) error {
	return c.do(ctx, http.MethodPost, "/apply-data", d, nil)
}

// DataTest is GET /data/test?source=: one try of an attached source from
// inside the igloo, with the delivered files and the owner's credential
// (spec §8.4).
type DataTest struct {
	OK        bool   `json:"ok"`
	Check     string `json:"check"`  // what was tried, such as SELECT 1
	Detail    string `json:"detail"` // why it failed
	LatencyMS int64  `json:"latency_ms"`
}

// TestData implements GET /data/test.
func (c *Client) TestData(ctx context.Context, slug string) (DataTest, error) {
	slow := *c.hc
	slow.Timeout = 90 * time.Second // longer than the broker and a driver's own timeouts
	var out DataTest
	err := c.call(ctx, &slow, http.MethodGet, "/data/test?source="+url.QueryEscape(slug), nil, &out)
	return out, err
}

// DataCredentialRequest is POST /v1/data-credential on the agent's socket,
// which the iglu-data helpers call: the agent adds its token and relays it
// to Iglu's data broker (spec §8.6), so the token stays root's.
type DataCredentialRequest struct {
	Source  string `json:"source"`
	Purpose string `json:"purpose"`
}

// DriveMountPurpose is what the agent of a virtual machine gives when it asks for the
// sign-in of a network drive it connects itself (spec §12.18). The user's own
// programs may not give it: the sign-in may be the firm's service account.
const DriveMountPurpose = "mount"

// Valid reports whether r names a source and a purpose in the shapes Iglu
// accepts, so a malformed request never leaves the igloo.
func (r DataCredentialRequest) Valid() bool {
	return dataSlug.MatchString(r.Source) && dataPurpose.MatchString(r.Purpose)
}

var dataPurpose = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// TutorialEvent is a step of an in-workspace tutorial done in the igloo
// (spec §29.3), as an in-igloo client reports it on the socket.
type TutorialEvent struct {
	Walkthrough string `json:"walkthrough"`
	Step        string `json:"step"`
}

var tutorialPart = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Valid reports whether e names a walkthrough and a step in the shape Iglu
// accepts; Iglu checks they exist.
func (e TutorialEvent) Valid() bool {
	return len(e.Walkthrough) <= 60 && len(e.Step) <= 60 && tutorialPart.MatchString(e.Walkthrough) && tutorialPart.MatchString(e.Step)
}
