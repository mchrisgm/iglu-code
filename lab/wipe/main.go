//go:build windows

// It overwrites the free space as the agent does, or as it did.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/windows"

	"github.com/mchrisgm/iglu-code/internal/agent"
)

func main() {
	if len(os.Args) < 2 {
		if err := (&agent.System{}).Overwrite(context.Background()); err != nil {
			log.Fatal(err)
		}
		return
	}
	tmp, err := os.MkdirTemp(`C:\ProgramData\Iglu\state`, "free-")
	if err == nil {
		err = errors.Join(fill(tmp), os.RemoveAll(tmp))
	}
	if err != nil {
		log.Fatal(err)
	}
}

func fill(dir string) error {
	big, err := os.Create(filepath.Join(dir, "zeros")) //nolint:gosec // G304: in the agent's own folder
	if err != nil {
		return err
	}
	var size int64
	for zeros := make([]byte, 4<<20); len(zeros) > 0; {
		n, err := big.Write(zeros)
		size += int64(n)
		if err != nil {
			if !errors.Is(err, windows.ERROR_DISK_FULL) {
				return errors.Join(err, big.Close())
			}
			zeros = zeros[:len(zeros)/2]
		}
	}
	// NTFS keeps small files, and the names of all, in its own list of files, and what
	// it did last in a log. Many small files go over both. The folder they are in needs
	// some room.
	const room = 64 << 20
	if err := errors.Join(big.Sync(), big.Truncate(max(0, size-room)), big.Close()); err != nil {
		return err
	}
	small := make([]byte, 600)
	for i := 0; ; i++ {
		err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), small, 0o600)
		if errors.Is(err, windows.ERROR_DISK_FULL) {

			return nil
		}
		if err != nil {
			return err
		}
	}
}
