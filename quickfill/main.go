package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/eventlog"
)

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
			Flush()
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func Flush() {}

func free() (n uint64) {
	at, _ := windows.UTF16PtrFromString(`C:\`)
	_ = windows.GetDiskFreeSpaceEx(at, &n, nil, nil)
	return n
}

func logs() {
	out, err := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "newlogs.ps1").CombinedOutput()
	fmt.Println("new logs", err, strings.TrimSpace(string(out)))
}

var step = windows.NewLazySystemDLL("wevtapi.dll").NewProc("EvtIntSysprepCleanup")

func cleanup(when string) {
	r, _, _ := step.Call()
	fmt.Printf("SYSPREP %s -> 0x%x\n", when, uint32(r))
}

func main() {
	limit, _ := strconv.ParseUint(os.Args[1], 10, 64)
	if n := free(); n > 3<<30 {
		f, err := os.Create(`C:\filler`)
		if err == nil {
			err = errors.Join(f.Truncate(int64(n-3<<30)), f.Close())
		}
		fmt.Println("filler", err, free()>>20, "MB free")
	}
	for round := 1; round <= 3; round++ {
		logs()
		end, events, failed := make(chan struct{}), 0, 0
		least := uint64(1 << 60)
		var wg sync.WaitGroup
		if limit > 0 {
			wg.Go(func() {
				for {
					select {
					case <-end:
						return
					case <-time.After(5 * time.Millisecond):
					}
					n := free()
					least = min(least, n)
					if n >= limit {
						continue
					}
					if l, err := eventlog.Open("iglu-test"); err == nil {
						if l.Info(1, strings.Repeat("x", 4000)) == nil {
							events++
						} else {
							failed++
						}
						_ = l.Close()
					}
				}
			})
		}
		began := time.Now()
		_ = os.MkdirAll(`C:\quickfill`, 0o700)
		err := errors.Join(fill(`C:\quickfill`), os.RemoveAll(`C:\quickfill`))
		close(end)
		wg.Wait()
		info, _ := os.Stat(`C:\Windows\System32\winevt\Logs\Application.evtx`)
		fmt.Printf("ROUND %d: %d events, %d failed, least free %d, Application.evtx %v, %s, %v\n", round, events, failed, least, info.Size(), time.Since(began).Round(time.Second), err)
		cleanup(fmt.Sprintf("round %d after the full disk", round))
		logs()
		cleanup(fmt.Sprintf("round %d IN THE END", round))
	}
}
