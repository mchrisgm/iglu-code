package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	if err := errors.Join(checkSecrets(in.Secrets), checkCreds(in.Creds)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Files.secrets(in.Secrets, in.Creds); err != nil {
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

// checkCreds refuses a credential file outside CredNames, or one sent twice.
func checkCreds(list []agentapi.Cred) error {
	seen := map[string]bool{}
	for _, c := range list {
		switch {
		case !slices.Contains(agentapi.CredNames, c.Name):
			return fmt.Errorf("%q is not a credential file", c.Name)
		case seen[c.Name]:
			return fmt.Errorf("%s is sent twice", c.Name)
		}
		seen[c.Name] = true
	}
	return nil
}

// secrets writes the variables to the secrets file for the dev user and
// the file secrets under PersonalDir and the registry credentials under
// CredsDir, removing what is no longer sent. The
// secrets file is shell: /etc/profile.d/iglu-secrets.sh sources it for new
// shells, so nothing restarts and open sessions keep running.
func (f Files) secrets(list []agentapi.Secret, creds []agentapi.Cred) error {
	path := filepath.Join(f.Root, agentapi.SecretsFile)
	var vars []agentapi.Secret
	files, credFiles := map[string]string{}, map[string]string{}
	for _, sec := range list {
		if sec.File {
			files[sec.Name] = sec.Value
		} else {
			vars = append(vars, sec)
		}
	}
	for _, c := range creds {
		credFiles[c.Name] = c.Content
	}
	if len(vars) == 0 {
		if _, err := remove(path); err != nil {
			return err
		}
	}
	scan := map[string]string{}
	if c := personalScan(list); c != "" {
		scan["gitleaks.toml"] = c
	}
	dirs := map[string]map[string]string{filepath.Join(f.Root, agentapi.PersonalDir): files, filepath.Join(f.Root, agentapi.CredsDir): credFiles,
		filepath.Join(f.Root, agentapi.ScanDir): scan}
	for dir, content := range dirs {
		if len(content) == 0 {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	if len(list) == 0 && len(creds) == 0 {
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
	for dir, content := range dirs {
		if len(content) > 0 {
			if err := f.ownedDir(dir, content, uid, gid); err != nil {
				return err
			}
		}
	}
	return nil
}

// ownedDir makes dir a folder only uid can open, on tmpfs, holding exactly
// the named files, each 0600.
func (f Files) ownedDir(dir string, files map[string]string, uid, gid int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(dir, 0o700), os.Chown(dir, uid, gid), f.Tmpfs(dir)); err != nil { //nolint:gosec // G302: a folder needs x for its owner; only dev can open it
		return err
	}
	for name, content := range files {
		if err := writeOwned(filepath.Join(dir, name), content, uid, gid); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if _, keep := files[e.Name()]; !keep {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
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
	// Chown through the open file: dev may own the folder, and a name can be swapped for a link (#320).
	if err := errors.Join(werr, file.Chown(uid, gid), file.Close()); err != nil {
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

// personalScan is the gitleaks config that flags the owner's personal
// secrets if committed (spec §12.10): the firm's config extended with one
// rule per value, matched literally. "" when there is nothing to flag.
// A value of 4 to 7 characters, and the lines of a multi-line secret with no
// line of 20, are matched only as whole words.
// shortcut: values under 4 characters and PEM armour lines are not matched,
// as they would flag ordinary code.
func personalScan(list []agentapi.Secret) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) } // a string always marshals
	word := func(v string) string { return `(?:^|[^0-9A-Za-z_])` + regexp.QuoteMeta(v) + `(?:[^0-9A-Za-z_]|$)` }
	var b strings.Builder
	for _, sec := range list {
		if !sec.Personal {
			continue
		}
		var parts []string
		if v := strings.TrimSpace(sec.Value); !strings.Contains(v, "\n") {
			if len(v) >= 8 {
				parts = []string{regexp.QuoteMeta(v)}
			} else if len(v) >= 4 {
				parts = []string{word(v)}
			}
		} else {
			var short []string
			for _, line := range strings.Split(v, "\n") {
				switch line = strings.TrimSpace(line); {
				case strings.HasPrefix(line, "-----"):
				case len(line) >= 20:
					parts = append(parts, regexp.QuoteMeta(line))
				case len(line) >= 4:
					short = append(short, word(line))
				}
			}
			if len(parts) == 0 {
				parts = short
			}
		}
		for i, part := range parts {
			fmt.Fprintf(&b, "\n[[rules]]\nid = %s\ndescription = %s\nregex = %s\n",
				q(fmt.Sprintf("personal-secret-%s", strings.ReplaceAll(strings.ToLower(sec.Name), "_", "-"))),
				q(fmt.Sprintf("The value of your personal secret %s (part %d)", sec.Name, i+1)), q(part))
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "# Written by iglu-agent: your personal secrets, flagged if committed (spec §12.10).\n[extend]\npath = " +
		q(agentapi.CodeQualityDir+"/gitleaks.toml") + "\n" + b.String()
}
