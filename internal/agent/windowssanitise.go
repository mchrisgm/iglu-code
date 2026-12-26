package agent

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// How the copy of a Windows igloo becomes a team template (spec §12.16). The next
// igloo's user is another account to Windows. So the account goes with its folders and
// its part of the registry, and what colleagues can use of the folders waits in keptHome
// until there is a new user (moveIn).

// keptHome is that folder, in the agent's own.
const keptHome = "home"

// documents are the folders that Windows makes for people's own files.
var documents = []string{"3D Objects", "Contacts", "Desktop", "Documents", "Downloads", "Favorites", "Links", "Music", "OneDrive*", "Pictures", "Saved Games", "Searches", "Videos"}

// programFolders are what stays of documents and of AppData, where programs keep
// sign-ins, histories and copies of files next to what they installed: the places
// that package managers, R and Office have for programs, packages and add-ins.
var programFolders = []string{
	"Documents/PowerShell", "Documents/WindowsPowerShell",
	"AppData/Local/Microsoft/WinGet/Links", "AppData/Local/Microsoft/WinGet/Packages", "AppData/Local/Programs", "AppData/Local/R",
	"AppData/Local/miniconda3", "AppData/Local/pipx", "AppData/Local/pnpm",
	"AppData/Roaming/Python", "AppData/Roaming/npm", "AppData/Roaming/uv/data/python", "AppData/Roaming/uv/data/tools", "AppData/Roaming/jupyter/kernels",
	"AppData/Roaming/Microsoft/AddIns", "AppData/Roaming/Microsoft/Excel/XLSTART", "AppData/Roaming/Microsoft/Word/STARTUP",
	"AppData/Roaming/Microsoft/Windows/Start Menu/Programs",
}

// clean is what Server.clean does in a Linux igloo.
func (w *Windows) clean(ctx context.Context, s *Server, req agentapi.SanitiseRequest) (none agentapi.SanitiseReport, _ error) {
	w.applying.Lock()
	defer w.applying.Unlock()
	if err := w.Machine.EndUser(ctx, agentapi.DesktopUser, w.Home); err != nil {
		return none, err
	}
	if err := errors.Join(w.applySecrets(ctx, agentapi.Secrets{}), w.applyData(ctx, agentapi.Data{}), s.unapply(ctx)); err != nil {
		return none, err
	}
	home, err := os.OpenRoot(w.Home)
	if err != nil {
		return none, err
	}
	c := newCleaning(home, filepath.VolumeName(w.Home)+string(filepath.Separator))
	err = c.inHome(s, req.KeepWork)
	if err == nil {
		err = c.keepPrograms(w.Home, filepath.Join(w.State, keptHome))
	}
	if err = errors.Join(err, home.Close()); err != nil { // open, it could not go with the account
		return none, err
	}
	if err := w.Machine.RemoveUser(ctx, agentapi.DesktopUser, w.Home, req.CA); err != nil {
		return none, err
	}
	for _, dir := range []string{"$Recycle.Bin", `ProgramData\Iglu\hooks`} {
		if err := c.empty(agentapi.CleanTemp, w.onDrive(dir)); err != nil {
			return none, err
		}
	}
	// The system's own, some of which Windows is using.
	for _, dir := range []string{`Windows\Temp`, `Windows\SystemTemp`, `Windows\Prefetch`, `ProgramData\Microsoft\Windows\WER`, `ProgramData\Microsoft\Search\Data`} {
		if err := c.empty(agentapi.CleanTemp, w.onDrive(dir)); err != nil {
			slog.Warn("a temporary file stays", "error", err.Error())
		}
	}
	// The agent's own state, but for its log, which is open.
	if err := c.empty(agentapi.CleanAgent, w.State, "mac", keptHome, LogFile); err != nil {
		return none, err
	}
	if err := os.Truncate(filepath.Join(w.State, LogFile), 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return none, err
	}
	for name, text := range map[string]string{agentapi.EnrolKeyFile: req.EnrolKey, agentapi.BuildIDFile: req.BuildID} {
		if _, err := replace(filepath.Join(w.State, path.Base(name)), []byte(text), 0o600); err != nil {
			return none, err
		}
	}
	// Now, because a file that Windows makes later can take such a place on the disk and
	// leave what it does not need of it as it was. And at the end, for what goes until then.
	if err := w.Machine.Overwrite(ctx); err != nil {
		return none, err
	}
	report := c.report(req.KeepWork)
	if report.Contents, err = w.Machine.Contents(ctx); err != nil {
		return none, err
	}
	if err := w.Machine.Generalise(ctx); err != nil {
		return none, err
	}
	return report, w.Machine.Overwrite(ctx)
}

// keepPrograms moves what stays of the user's folders from there to kept, and counts and
// removes the rest but for the registry's files, which go with the account.
func (c *cleaning) keepPrograms(from, kept string) error {
	names, err := c.match(".", "*")
	if err != nil {
		return err
	}
	var stays []string
	for _, n := range names {
		info, err := c.home.Lstat(n)
		if err != nil {
			return err
		}
		apart := slices.ContainsFunc(append([]string{"AppData", "NTUSER*"}, documents...), func(p string) bool {
			ok, _ := path.Match(strings.ToLower(p), strings.ToLower(n))
			return ok
		})
		if !apart && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 { // Windows makes its own links for each user
			stays = append(stays, n)
		}
	}
	for _, p := range programFolders {
		there, err := c.match(path.Dir(p), path.Base(p))
		if err != nil {
			return err
		}
		stays = append(stays, there...)
	}
	for _, p := range stays {
		to := filepath.Join(kept, p)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(from, p), to); err != nil {
			return err
		}
	}
	for _, d := range documents {
		there, err := c.match(".", d)
		if err != nil {
			return err
		}
		for _, n := range there {
			if err := c.remove(agentapi.CleanWork, n); err != nil {
				return err
			}
		}
	}
	return c.remove(agentapi.CleanPrograms, "AppData")
}

// moveIn gives a new user's folders what keepPrograms kept. What is there already stays.
// Nobody is signed in yet, and the agent alone can write to from.
func moveIn(from, to string) error {
	names, err := os.ReadDir(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, n := range names {
		mine, theirs := filepath.Join(from, n.Name()), filepath.Join(to, n.Name())
		there, err := os.Lstat(theirs)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err = os.Rename(mine, theirs)
		case err == nil && there.IsDir() && n.IsDir():
			err = moveIn(mine, theirs)
		}
		if err != nil {
			return err
		}
	}
	return os.RemoveAll(from)
}
