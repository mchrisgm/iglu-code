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
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// ErrRefused means Iglu refused the enrolment. Iglu says no more; the reason
// is in its audit log.
var ErrRefused = errors.New("the enrolment was refused by Iglu")

// ofAnyIgloo is what a copy keeps of the agent's folder. In Windows that has what an
// igloo enrols with, what its team template kept for its user, and the agent's log, which
// is open. Linux has these elsewhere.
var ofAnyIgloo = []string{"mac", keptHome, LogFile, path.Base(agentapi.EnrolKeyFile), path.Base(agentapi.BuildIDFile)}

// Claim makes the state in dir belong to the igloo with this MAC address. The
// disk of a duplicate is a clone of another igloo's (spec §25.1), and that of a
// virtual machine made from a backup is another's as it was: what that one's
// agent kept, such as its tokens, SSH host keys and job records, goes, and the
// new igloo enrols as itself. What is named as elsewhere goes too.
func Claim(dir, mac string, elsewhere ...string) error {
	name := filepath.Join(dir, "mac")
	was, err := os.ReadFile(name) //nolint:gosec // dir is the agent's own state directory
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if string(was) == mac {
		return nil
	}
	if err == nil {
		// dir itself stays: the unit file may have made it. The mac file goes
		// last, so a start that is cut short does this again.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !slices.Contains(ofAnyIgloo, e.Name()) {
				elsewhere = append(elsewhere, filepath.Join(dir, e.Name()))
			}
		}
		for _, name := range elsewhere {
			if err := os.RemoveAll(name); err != nil {
				return fmt.Errorf("the state of the igloo this one was copied from cannot be removed: %w", err)
			}
		}
		if err := os.Truncate(filepath.Join(dir, LogFile), 0); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFile(name, []byte(mac))
}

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
