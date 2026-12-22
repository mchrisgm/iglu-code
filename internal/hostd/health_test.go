package hostd

import (
	"errors"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

func TestADriveThatFailsOrHangsIsStaleAndAHungOneIsNotAskedAgain(t *testing.T) {
	release := make(chan struct{})
	probe := func(path string) (uint64, error) {
		switch path {
		case "/hung":
			<-release
		case "/gone":
			return 0, errors.New("host is down")
		}
		return 7, nil
	}
	var p probes
	mounts := []hostapi.Mount{{Path: "/ok"}, {Path: "/gone"}, {Path: "/hung"}}
	p.stale(probe, mounts, 50*time.Millisecond)
	if mounts[0].Stale || !mounts[1].Stale || !mounts[2].Stale {
		t.Fatalf("first check %+v", mounts)
	}
	if mounts[0].FreeBytes == nil || *mounts[0].FreeBytes != 7 || mounts[1].FreeBytes != nil {
		t.Errorf("free space is reported for a drive that answers only: %+v", mounts)
	}
	again := []hostapi.Mount{{Path: "/hung"}}
	p.stale(func(string) (uint64, error) { t.Error("a hung drive was asked again"); return 0, nil }, again, 50*time.Millisecond)
	if !again[0].Stale {
		t.Error("a drive still hanging is not stale")
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for {
		p.mu.Lock()
		left := len(p.pending)
		p.mu.Unlock()
		if left == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	back := []hostapi.Mount{{Path: "/hung"}}
	p.stale(func(string) (uint64, error) { return 0, nil }, back, 50*time.Millisecond)
	if back[0].Stale {
		t.Error("a drive that answers again is still stale")
	}
}
