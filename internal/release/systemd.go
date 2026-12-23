//go:build !windows

package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SystemdUnits is where systemd looks for the units of this machine.
const SystemdUnits = "/etc/systemd/system"

// planRestore has systemd start Restore after LookAfter. The timer stays
// enabled until then, so that an igloo or node that stops before gets its check
// once it runs again: nobody could reach it otherwise.
// Source: https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html
func (p Program) planRestore(ctx context.Context, addr string) error {
	units := map[string]string{
		".service": "[Unit]\nDescription=Puts the " + p.Name + " from before an update back when the new one does not answer\n\n" +
			"[Service]\nType=oneshot\nExecStart=" + strings.Join([]string{p.Previous(), "restore", p.Name, addr}, " ") + "\n",
		".timer": "[Unit]\nDescription=Looks after an update of " + p.Name + "\n\n" +
			"[Timer]\nOnActiveSec=" + strconv.Itoa(int(LookAfter.Seconds())) + "\nAccuracySec=1\n\n[Install]\nWantedBy=timers.target\n",
	}
	for kind, unit := range units {
		if err := os.WriteFile(filepath.Join(p.Units, p.check()+kind), []byte(unit), 0o644); err != nil { //nolint:gosec // G306: a unit without secrets, as systemd wants it
			return err
		}
	}
	timer := p.check() + ".timer"
	return errors.Join(p.systemctl(ctx, "daemon-reload"), p.systemctl(ctx, "enable", timer), p.systemctl(ctx, "restart", timer))
}

func (p Program) systemctl(ctx context.Context, args ...string) error {
	if out, err := p.Run(ctx, "systemctl", args...); err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return nil
}

// swap puts next in the place of the program, which soon looks after it.
func (p Program) swap(ctx context.Context, next, addr string) error {
	_ = os.Remove(p.Previous())
	if err := os.Link(p.Path, p.Previous()); err != nil {
		return err
	}
	if err := p.planRestore(ctx, addr); err != nil {
		return fmt.Errorf("the check after the update cannot be planned: %w", err)
	}
	return os.Rename(next, p.Path)
}

func (p Program) putBack(ctx context.Context) error {
	if err := os.Rename(p.Previous(), p.Path); err != nil {
		return err
	}
	return p.systemctl(ctx, "restart", p.Name)
}

func (p Program) forgetCheck(ctx context.Context) error {
	return p.systemctl(ctx, "disable", "--now", p.check()+".timer")
}

// waitToRestore has nothing to wait for: the timer did.
func waitToRestore() {}
