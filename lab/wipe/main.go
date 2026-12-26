//go:build windows

// It overwrites the free space as the agent does, or as it did.
package main

import (
	"context"
	"encoding/binary"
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
	if os.Args[1] == "high" {
		if err := high(os.Args[2]); err != nil {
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

// high makes a copy of a file whose entry is at the end of NTFS's list of files.
func high(file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	const at = `C:\high`
	if err := os.MkdirAll(at, 0o700); err != nil {
		return err
	}
	c, err := windows.CreateFile(windows.StringToUTF16Ptr(`\\.\C:`), windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	var about [128]byte
	var n uint32
	if err := windows.DeviceIoControl(c, 0x00090064, nil, 0, &about[0], uint32(len(about)), &n, nil); err != nil { // FSCTL_GET_NTFS_VOLUME_DATA
		return err
	}
	records := binary.LittleEndian.Uint64(about[56:]) / 1024 // MftValidDataLength
	for i := 0; i < 1000000; i++ {
		f, err := os.Create(filepath.Join(at, strconv.Itoa(i)))
		if err != nil {
			return err
		}
		var is windows.ByHandleFileInformation
		err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &is)
		record := (uint64(is.FileIndexHigh)<<32 | uint64(is.FileIndexLow)) & (1<<48 - 1)
		if err == nil && record > records*19/20 && record < records {
			_, err = f.Write(data)
			log.Printf("record %d of %d, after %d files", record, records, i)
			return errors.Join(err, f.Close(), os.Rename(f.Name(), `C:\high.sys`))
		}
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return errors.New("no such place")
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
