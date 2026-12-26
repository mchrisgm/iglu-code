//go:build windows

// It overwrites the free space as the agent does, or in a new way.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"unsafe"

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
	name := filepath.Join(dir, "zeros")
	big, err := os.Create(name) //nolint:gosec // G304: in the agent's own folder
	if err != nil {
		return err
	}
	for zeros := make([]byte, 4<<20); len(zeros) > 0; {
		if _, err := big.Write(zeros); err != nil {
			if !errors.Is(err, windows.ERROR_DISK_FULL) {
				return errors.Join(err, big.Close())
			}
			zeros = zeros[:len(zeros)/2]
		}
	}
	if err := errors.Join(big.Sync(), big.Close(), os.Remove(name)); err != nil {
		return err
	}
	// NTFS keeps small files, and the names of all, in its own list of files, and what
	// it did last in a log. So many small files that the list grows go over both. Not
	// while the disk is full: the list would grow into many small gaps, and Windows does
	// not start from a disk where it is in too many pieces.
	before, err := fileList()
	if err != nil {
		return err
	}
	small := make([]byte, 600)
	for i, now := 0, before; i < 100_000 || now == before; i++ {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), small, 0o600); errors.Is(err, windows.ERROR_DISK_FULL) {
			break // the list has taken what there was
		} else if err != nil {
			return err
		}
		if i%1000 == 0 {
			if now, err = fileList(); err != nil {
				return err
			}
		}
	}
	return nil
}

// fileList is how long NTFS's list of the files on drive C: is.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ns-winioctl-ntfs_volume_data_buffer
func fileList() (int64, error) {
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(`\\.\C:`), windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var v struct {
		_                  [5]int64
		_                  [4]uint32
		MftValidDataLength int64
		_                  [4]int64
	}
	var n uint32
	err = windows.DeviceIoControl(h, windows.FSCTL_GET_NTFS_VOLUME_DATA, nil, 0, (*byte)(unsafe.Pointer(&v)), uint32(unsafe.Sizeof(v)), &n, nil)
	return v.MftValidDataLength, err
}
