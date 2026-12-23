package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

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

// KeepFor empties the agent's state in dir when it was kept for an igloo with
// another network card: a virtual machine restored from a backup as a new igloo
// holds the old one's certificate and tokens. It then enrols as any new one.
func KeepFor(dir, mac string) error {
	file := filepath.Join(dir, "mac")
	was, err := os.ReadFile(file) //nolint:gosec // dir is the agent's own state directory
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if string(was) == mac {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if was != nil {
		kept, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, k := range kept {
			if k.Name() == "mac" { // replaced last, so a crash half way starts over
				continue
			}
			if err := os.RemoveAll(filepath.Join(dir, k.Name())); err != nil {
				return err
			}
		}
	}
	return writeFile(file, []byte(mac))
}

const (
	againPause = 5 * time.Second
	againTries = 60 // five minutes, as the network may come up after the agent
)

// AskAgain asks Iglu for new credentials, and swaps them in when it gets them.
// An igloo that goes back to a save point, or a virtual machine restored from
// a backup, has the tokens from then, and every start since has replaced them
// (spec §12.3). Iglu answers only while it expects that, so the agent asks at
// every boot, and when Iglu calls with a token it does not know: a save point
// with the programs running does not boot.
func (s *Server) AskAgain(ctx context.Context) {
	pause := cmp.Or(s.askPause, againPause)
	if s.Again == nil || !s.asking.TryLock() {
		return
	}
	defer s.asking.Unlock()
	if time.Since(s.asked) < pause {
		return
	}
	for range againTries {
		hash, err := s.Again(ctx)
		s.asked = time.Now()
		if errors.Is(err, ErrRefused) {
			return
		}
		if err == nil {
			s.control.Lock()
			defer s.control.Unlock()
			s.ControlHash, s.prevHash = hash, nil
			if err := os.Remove(filepath.Join(s.Dir, prevControlFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Error("the old control hash was not removed", "err", err)
			}
			slog.Info("the igloo enrolled again")
			return
		}
		slog.Warn("Iglu could not be asked for new credentials", "error", err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}
