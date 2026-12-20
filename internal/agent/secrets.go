package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// applySecrets is POST /apply-secrets (spec §12.10). Values never reach a
// log line, an error or the answer.
func (s *Server) applySecrets(w http.ResponseWriter, r *http.Request) {
	var in agentapi.Secrets
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "the secrets cannot be read", http.StatusBadRequest)
		return
	}
	if err := checkSecrets(in.Secrets); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Files.secrets(in.Secrets); err != nil {
		slog.Error("the secrets were not written", "error", err.Error())
		http.Error(w, "the secrets were not written", http.StatusInternalServerError)
		return
	}
	slog.Info("secrets applied", "count", len(in.Secrets))
	w.WriteHeader(http.StatusNoContent)
}

// checkSecrets refuses what a shell could not hold: a name outside the rule,
// the same name twice, or a NUL byte in a value. The error names the
// variable only.
func checkSecrets(list []agentapi.Secret) error {
	seen := map[string]bool{}
	for _, sec := range list {
		switch {
		case !agentapi.SecretName.MatchString(sec.Name):
			return fmt.Errorf("%q is not a variable name", sec.Name)
		case seen[sec.Name]:
			return fmt.Errorf("%s is sent twice", sec.Name)
		case strings.ContainsRune(sec.Value, 0):
			return fmt.Errorf("the value of %s holds a NUL byte", sec.Name)
		}
		seen[sec.Name] = true
	}
	return nil
}

// secrets writes the variables to the secrets file for the dev user and
// the file secrets under PersonalDir, removing what is no longer sent. The
// secrets file is shell: /etc/profile.d/iglu-secrets.sh sources it for new
// shells, so nothing restarts and open sessions keep running.
func (f Files) secrets(list []agentapi.Secret) error {
	path := filepath.Join(f.Root, agentapi.SecretsFile)
	personal := filepath.Join(f.Root, agentapi.PersonalDir)
	var vars, files []agentapi.Secret
	for _, sec := range list {
		if sec.File {
			files = append(files, sec)
		} else {
			vars = append(vars, sec)
		}
	}
	if len(vars) == 0 {
		if _, err := remove(path); err != nil {
			return err
		}
	}
	if len(files) == 0 {
		if err := os.RemoveAll(personal); err != nil {
			return err
		}
	}
	if len(list) == 0 {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // /run/iglu holds only files with their own modes
		return err
	}
	if f.Tmpfs == nil {
		return errors.New("no check that the secrets folder is in memory")
	}
	if err := f.Tmpfs(dir); err != nil {
		return err
	}
	home, err := os.Stat(f.Home)
	if err != nil {
		return fmt.Errorf("the dev user's home folder: %w", err)
	}
	st, ok := home.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("the dev user's home folder has no owner")
	}
	uid, gid := int(st.Uid), int(st.Gid)
	if len(vars) > 0 {
		var b strings.Builder
		b.WriteString("# Written by iglu-agent: the igloo's secrets (spec §12.10). Changes here are replaced.\n")
		for _, sec := range vars {
			fmt.Fprintf(&b, "export %s='%s'\n", sec.Name, strings.ReplaceAll(sec.Value, "'", `'\''`))
		}
		if err := writeOwned(path, b.String(), uid, gid); err != nil {
			return err
		}
	}
	if len(files) == 0 {
		return nil
	}
	if err := os.MkdirAll(personal, 0o700); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(personal, 0o700), os.Chown(personal, uid, gid), f.Tmpfs(personal)); err != nil { //nolint:gosec // G302: a folder needs x for its owner; only dev can open it
		return err
	}
	keep := map[string]bool{}
	for _, sec := range files {
		keep[sec.Name] = true
		if err := writeOwned(filepath.Join(personal, sec.Name), sec.Value, uid, gid); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(personal)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			if err := os.RemoveAll(filepath.Join(personal, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeOwned writes content to path as uid's, mode 0600, through a new
// temporary file renamed into place.
func writeOwned(path, content string, uid, gid int) error {
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a fixed path under Files.Root
	if err != nil {
		return err
	}
	_, werr := file.WriteString(content)
	cerr := file.Close()
	if err := errors.Join(werr, cerr, os.Chown(tmp, uid, gid)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// onTmpfs refuses a folder that is not in memory, so a secret never lands
// on a disk that snapshots and backups copy.
func onTmpfs(dir string) error {
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		return err
	}
	if fs.Type != unix.TMPFS_MAGIC {
		return fmt.Errorf("%s is not on tmpfs, so secrets would reach the disk", dir)
	}
	return nil
}
