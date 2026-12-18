package entitlements

import (
	"testing"
	"time"
)

func TestCacheKeepsNothingComputedBeforeAFlush(t *testing.T) {
	c := cache{entries: map[string]entry{}}
	now := time.Now()
	later := entry{fields: map[string]Field{}, until: now.Add(time.Minute)}
	c.put("anna", 0, later)
	if _, _, ok := c.get("anna", now); ok {
		t.Error("kept an entry while not listening")
	}
	c.flush(true)
	_, gen, _ := c.get("anna", now)
	c.flush(true) // a change lands while Anna's entitlements are worked out
	c.put("anna", gen, later)
	if _, _, ok := c.get("anna", now); ok {
		t.Error("kept a result computed before the latest change")
	}
	_, gen, _ = c.get("anna", now)
	c.put("anna", gen, later)
	if _, _, ok := c.get("anna", now); !ok {
		t.Error("did not keep a fresh result")
	}
	if _, _, ok := c.get("anna", now.Add(2*time.Minute)); ok {
		t.Error("served an entry past its end")
	}
}
