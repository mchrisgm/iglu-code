package igloos

import (
	"testing"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// §8.4: the Data section's free space is the node's, per attached drive.
func TestAnIgloosDrivesReportTheSpaceLeftOnThem(t *testing.T) {
	fake := hostapi.NewFake()
	for _, d := range []hostapi.Drive{
		{Source: "research", Mode: "ro"},
		{Source: "home", Mode: "rw", Igloo: "00000000-0000-0000-0000-000000000000"},
		{Source: "theirs", Mode: "rw", Igloo: "11111111-1111-1111-1111-111111111111"},
	} {
		if _, err := fake.Mount(t.Context(), hostapi.MountRequest{Drive: d, Type: "nfs", Remote: "s:/e"}); err != nil {
			t.Fatal(err)
		}
	}
	ig := Igloo{Node: "pve"}
	ig.ID.Valid = true
	s := &Service{Drives: &datasources.Drives{Hosts: fake.Hosts()}}
	free := s.DriveFree(t.Context(), ig)
	if len(free) != 2 || free["research"] != 512<<30 || free["home"] != 512<<30 {
		t.Errorf("free %v", free)
	}
}
