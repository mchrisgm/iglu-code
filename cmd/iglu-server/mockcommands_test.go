package main

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// §30: a mock igloo with command audit on has commands to read, once, sent
// the way a real agent sends them.
func TestAMockIglooWithCommandAuditTypesOnce(t *testing.T) {
	var sent []agentapi.CommandEvents
	editors := &mockEditors{dir: t.TempDir(), typed: func(_ context.Context, igloo string, b agentapi.CommandEvents) error {
		if igloo != "ig-1" {
			t.Errorf("commands of %q", igloo)
		}
		sent = append(sent, b)
		return nil
	}}
	t.Cleanup(editors.close)
	agent := editors.dial(netip.AddrPort{}, "", "")
	for _, recorded := range []bool{false, true, true} {
		if err := agent.SetEditor(t.Context(), agentapi.EditorInfo{IglooID: "ig-1", CommandsRecorded: recorded}); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 1 || len(sent[0].Events) != len(mockCommands) {
		t.Fatalf("sent %d reports: %+v", len(sent), sent)
	}
}

func TestTheMockContractorHasRecordedCommands(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for range 2 { // a second start adds nothing
		if err := seedMockCommands(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	var all string
	if err := pool.QueryRow(ctx, `SELECT count(*), string_agg(command, E'\n') FROM command_events e JOIN users u ON u.id = e.user_id
		WHERE u.display_name = 'Hugo Hale' AND e.at < now()`).Scan(&n, &all); err != nil {
		t.Fatal(err)
	}
	if n != 3*len(mockCommands) || !strings.Contains(all, "[masked]") || strings.Contains(all, "demo-only") {
		t.Errorf("%d commands:\n%s", n, all)
	}
}
