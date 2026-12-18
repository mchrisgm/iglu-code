package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// ErrRefused means Iglu refused the enrolment. Iglu says no more; the reason
// is in its audit log.
var ErrRefused = errors.New("the enrolment was refused by Iglu")

// Enrolled returns the stored hash of Iglu's control token, or ok false if
// this igloo has not enrolled yet.
func Enrolled(dir string) (controlHash []byte, ok bool, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, "control.sha256")) //nolint:gosec // dir is the agent's own state directory
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(raw) != 32 {
		return nil, false, fmt.Errorf("%s is damaged; delete the agent's state to enrol again", filepath.Join(dir, "control.sha256"))
	}
	return raw, true, nil
}

// Enrol calls POST /internal/enrol at iglu (the internal listener's URL,
// trusted through the internal CA in the system store) and keeps the result
// in dir: the agent token, and only the hash of the control token. It
// returns that hash.
func Enrol(ctx context.Context, hc *http.Client, iglu string, req agentapi.EnrolRequest, dir string) ([]byte, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, iglu+"/internal/enrol", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("the internal listener cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusForbidden {
		return nil, ErrRefused
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the enrolment was answered with %s", resp.Status)
	}
	var creds agentapi.Credentials
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&creds); err != nil {
		return nil, err
	}
	if creds.Token == "" || creds.Control == "" {
		return nil, errors.New("the enrolment answer has no tokens")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// The token goes first: with it and without the control hash, the next
	// boot enrols again (and is refused), rather than serving with no way in.
	if err := writeFile(filepath.Join(dir, "token"), []byte(creds.Token)); err != nil {
		return nil, err
	}
	hash := agentapi.Hash(creds.Control)
	return hash, writeFile(filepath.Join(dir, "control.sha256"), hash)
}
