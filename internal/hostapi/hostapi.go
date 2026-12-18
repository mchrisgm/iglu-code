// Package hostapi is the contract between Iglu and iglu-hostd, the helper on
// each Proxmox node (spec §8.5): the fixed actions it serves over mutual TLS,
// what they take and answer, and the client Iglu calls them with. Both sides
// import it, so the two cannot drift apart.
package hostapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Port is where iglu-hostd listens, on the management network only (spec §2).
const Port = 8790

// DrivesRoot is the only tree iglu-hostd mounts under or reports on (§8.5).
const DrivesRoot = "/srv/iglu/drives"

// MaxCredential is the largest credential file Iglu may push.
const MaxCredential = 4096

// Mount is one mount under DrivesRoot, as list_mounts reports it.
type Mount struct {
	Path     string `json:"path"`
	Source   string `json:"source"`
	FSType   string `json:"fstype"`
	ReadOnly bool   `json:"read_only"`
}

// Mounts is the answer to list_mounts.
type Mounts struct {
	Mounts []Mount `json:"mounts"`
}

// Credential is put_credential: a mount credentials file (for example SMB's
// username=, password=, domain= lines) kept on tmpfs for the mount that
// needs it. Drop it as soon as that mount is made (§8.5).
type Credential struct {
	ID      string `json:"id"`
	Content string `json:"content"`
}

// CredentialRef is drop_credential.
type CredentialRef struct {
	ID string `json:"id"`
}

var credentialID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ValidCredentialID reports whether id may name a credential file: lower
// case letters, digits and hyphens, so it can never leave the directory.
func ValidCredentialID(id string) bool { return credentialID.MatchString(id) }

// Error is a refusal from iglu-hostd.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("iglu-hostd refused: %d %s", e.Status, e.Message)
}

// Client calls one node's iglu-hostd.
type Client struct {
	base string
	http *http.Client
}

// NewClient returns a client for the iglu-hostd at addr (host:port). It
// presents cert and trusts only ca for the node's certificate.
func NewClient(addr string, ca *x509.CertPool, cert tls.Certificate) *Client {
	return &Client{
		base: "https://" + addr,
		http: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: ca, Certificates: []tls.Certificate{cert},
		}}},
	}
}

// ListMounts reports the mounts under DrivesRoot.
func (c *Client) ListMounts(ctx context.Context) ([]Mount, error) {
	var m Mounts
	err := c.call(ctx, "list_mounts", struct{}{}, &m)
	return m.Mounts, err
}

// PutCredential stores a credentials file on the node's tmpfs.
func (c *Client) PutCredential(ctx context.Context, id, content string) error {
	return c.call(ctx, "put_credential", Credential{ID: id, Content: content}, nil)
}

// DropCredential removes a credentials file; one already gone is fine.
func (c *Client) DropCredential(ctx context.Context, id string) error {
	return c.call(ctx, "drop_credential", CredentialRef{ID: id}, nil)
}

func (c *Client) call(ctx context.Context, action string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/"+action, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return &Error{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
