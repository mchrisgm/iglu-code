package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// SystemdUnits is for Linux.
const SystemdUnits = ""

// swap puts next in the place of the program. Windows does not let go of the
// file of a program that runs, but lets it be renamed.
func (p Program) swap(ctx context.Context, next, addr string) error {
	if err := errors.Join(p.clear(p.Previous()), os.Rename(p.Path, p.Previous())); err != nil {
		return err
	}
	err := p.planRestore(ctx, addr)
	if err != nil {
		err = fmt.Errorf("the check after the update cannot be planned: %w", err)
	} else {
		err = os.Rename(next, p.Path)
	}
	if err != nil {
		return errors.Join(err, os.Rename(p.Previous(), p.Path))
	}
	return nil
}

// clear makes way for a file. A program that still runs from it, such as a unit of
// an older agent, keeps it under another name until a later update.
func (p Program) clear(path string) error {
	old, _ := filepath.Glob(p.beside(".old-*"))
	for _, name := range old {
		_ = os.Remove(name)
	}
	if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return os.Rename(path, p.beside(fmt.Sprintf(".old-%d", time.Now().UnixNano())))
}

// planRestore has the Task Scheduler start Restore now, which waits for
// LookAfter itself, and again when Windows starts, in case it stops before.
// Source: https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/schtasks-create
func (p Program) planRestore(ctx context.Context, addr string) error {
	command := `"` + p.Previous() + `" restore ` + p.Name + " " + addr
	return errors.Join(
		p.schtasks(ctx, "/Create", "/F", "/TN", p.check(), "/RU", "SYSTEM", "/RL", "HIGHEST", "/SC", "ONSTART", "/TR", command),
		p.schtasks(ctx, "/Run", "/TN", p.check()))
}

func (p Program) schtasks(ctx context.Context, args ...string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	if out, err := p.Run(ctx, filepath.Join(dir, "schtasks.exe"), args...); err != nil {
		return fmt.Errorf("schtasks %s: %w: %s", args[0], err, out)
	}
	return nil
}

func (p Program) forgetCheck(ctx context.Context) error {
	return p.schtasks(ctx, "/Delete", "/F", "/TN", p.check())
}

// putBack stops the service, puts the program from before in its place and starts
// the service with it.
func (p Program) putBack(ctx context.Context) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer func() { _ = m.Disconnect() }()
	s, err := m.OpenService(p.Name)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	_, _ = s.Control(svc.Stop) // it may have ended by itself
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(time.Second) {
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			break
		}
	}
	failed := p.beside(".failed")
	if err := p.clear(failed); err != nil {
		return err
	}
	if err := os.Rename(p.Path, failed); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(p.Previous(), p.Path); err != nil {
		return err
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	return nil
}

func waitToRestore() { time.Sleep(LookAfter) }
