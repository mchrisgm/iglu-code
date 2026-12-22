package egress

import "testing"

func TestAnIglooCannotFillTheConnectionLogWithNames(t *testing.T) {
	var c Connections
	ig := Igloo{ID: "a", Owner: "b"}
	for i := range maxDestinations + 50 {
		c.Decided(ig, "h"+string(rune(0x4e00+i))+"\x00", 443, "not_allowed")
	}
	if len(c.counts) != maxDestinations+1 {
		t.Fatalf("%d destinations held", len(c.counts))
	}
	if n := c.counts[destination{"a", "b", "", 0, "not_allowed"}]; n != 50 {
		t.Errorf("%d counted as other", n)
	}
}
