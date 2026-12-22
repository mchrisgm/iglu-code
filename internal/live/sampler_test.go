package live

import (
	"testing"
	"time"
)

func TestAReachLeavesOutBarredOwners(t *testing.T) {
	s := NewSampler(Sources{})
	s.snapshot = Snapshot{SampledAt: time.Now(), Igloos: []Igloo{{ID: "1", OwnerID: "pete"}, {ID: "2", OwnerID: "dave"}}}
	got, err := s.For(t.Context(), Reach{Everywhere: true, Barred: map[string]bool{"pete": true}})
	if err != nil || len(got.Igloos) != 1 || got.Igloos[0].OwnerID != "dave" {
		t.Errorf("igloos = %+v, %v", got.Igloos, err)
	}
}
