package notify

import (
	"context"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newService(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return New(pool), pool
}

func person(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestNoticesArriveListAndMarkRead(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	ann, bob := person(t, pool, "Ann"), person(t, pool, "Bob")
	for i := range 3 {
		n := Notice{Kind: AccessRequestDecided, Title: "Your request was approved", Link: "/profile/access"}
		if i == 2 {
			n.Title = "Newest"
		}
		if sent, err := s.Send(ctx, []string{ann}, n); err != nil || sent != 1 {
			t.Fatalf("send = %d %v", sent, err)
		}
	}
	if sent, err := s.Send(ctx, []string{bob, ann}, Notice{Kind: AccessRequestPending, Title: "A request waits"}); err != nil || sent != 2 {
		t.Fatalf("send to two = %d %v", sent, err)
	}

	page, err := s.List(ctx, ann, "", 2)
	if err != nil || len(page) != 2 || page[0].Title != "A request waits" || page[1].Title != "Newest" || page[0].Severity != "info" {
		t.Fatalf("first page = %+v %v", page, err)
	}
	rest, err := s.List(ctx, ann, page[1].ID, 10)
	if err != nil || len(rest) != 2 {
		t.Fatalf("next page = %+v %v", rest, err)
	}
	if n, _ := s.Unread(ctx, ann); n != 4 {
		t.Fatalf("unread = %d, want 4", n)
	}
	if n, err := s.MarkRead(ctx, ann, []string{page[0].ID}); err != nil || n != 1 {
		t.Fatalf("mark one = %d %v", n, err)
	}
	// Someone else's notice is not theirs to mark.
	other, _ := s.List(ctx, bob, "", 1)
	if n, err := s.MarkRead(ctx, ann, []string{other[0].ID}); err != nil || n != 0 {
		t.Fatalf("mark another's = %d %v", n, err)
	}
	if n, err := s.MarkRead(ctx, ann, nil); err != nil || n != 3 {
		t.Fatalf("mark all = %d %v", n, err)
	}
	if n, _ := s.Unread(ctx, ann); n != 0 {
		t.Fatalf("unread after = %d", n)
	}
	if n, _ := s.Unread(ctx, bob); n != 1 {
		t.Fatalf("bob's unread = %d, want 1", n)
	}
}

func TestMutedKindsStayQuietExceptCriticalOnes(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	ann := person(t, pool, "Ann")
	if err := s.SetMute(ctx, ann, AccessRequestPending, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMute(ctx, ann, AuditChainBroken, true); err == nil {
		t.Fatal("muted a critical kind")
	}
	if err := s.SetMute(ctx, ann, "made.up", true); err == nil {
		t.Fatal("muted an unknown kind")
	}
	if sent, _ := s.Send(ctx, []string{ann}, Notice{Kind: AccessRequestPending, Title: "Waits"}); sent != 0 {
		t.Fatalf("a muted kind arrived")
	}
	if sent, _ := s.Send(ctx, []string{ann}, Notice{Kind: AuditChainBroken, Title: "Broken"}); sent != 1 {
		t.Fatalf("a critical kind did not arrive")
	}
	list, _ := s.List(ctx, ann, "", 10)
	if len(list) != 1 || list[0].Severity != "critical" {
		t.Fatalf("list = %+v", list)
	}
	if muted, _ := s.Mutes(ctx, ann); len(muted) != 1 || muted[0] != AccessRequestPending {
		t.Fatalf("mutes = %v", muted)
	}
	if err := s.SetMute(ctx, ann, AccessRequestPending, false); err != nil {
		t.Fatal(err)
	}
	if sent, _ := s.Send(ctx, []string{ann}, Notice{Kind: AccessRequestPending, Title: "Waits"}); sent != 1 {
		t.Fatalf("an unmuted kind did not arrive")
	}
}

func TestSuspendedPeopleAndBadNoticesGetNothing(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	ann := person(t, pool, "Ann")
	if _, err := pool.Exec(ctx, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, ann); err != nil {
		t.Fatal(err)
	}
	if sent, err := s.Send(ctx, []string{ann}, Notice{Kind: AccessRequestPending, Title: "Waits"}); err != nil || sent != 0 {
		t.Fatalf("send to suspended = %d %v", sent, err)
	}
	for _, bad := range []Notice{{Kind: "made.up", Title: "x"}, {Kind: AccessRequestPending}, {Kind: AccessRequestPending, Title: "x", Link: "https://evil.example"}, {Kind: AccessRequestPending, Title: "x", Link: "/"}} {
		if _, err := s.Send(ctx, []string{ann}, bad); err == nil {
			t.Errorf("sent %+v", bad)
		}
	}
}

func TestATimedNoticeGoesOutOnce(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	ann := person(t, pool, "Ann")
	n := Notice{Kind: GrantExpiring, Title: "Your temporary access ends tomorrow"}
	for i, want := range []bool{true, false} {
		sent, err := s.SendOnce(ctx, "grant:1/24h", []string{ann}, n)
		if err != nil || sent != want {
			t.Fatalf("send %d: sent = %v %v, want %v", i, sent, err, want)
		}
	}
	if got, _ := s.List(ctx, ann, "", 10); len(got) != 1 {
		t.Errorf("Ann got %d notices, want 1", len(got))
	}
	// A bad notice claims nothing, so it can go out once it is fixed.
	if _, err := s.SendOnce(ctx, "grant:2/24h", []string{ann}, Notice{Kind: "no.such", Title: "x"}); err == nil {
		t.Fatal("an unknown kind was sent")
	}
	if sent, err := s.SendOnce(ctx, "grant:2/24h", []string{ann}, n); err != nil || !sent {
		t.Errorf("after a failed send: sent = %v %v", sent, err)
	}
}

// A sender may build a title or body from text a person wrote; too long a
// one is cut, never refused, or everyone on the list would miss the notice.
func TestALongNoticeIsCutNotRefused(t *testing.T) {
	s, pool := newService(t)
	bob := person(t, pool, "Bob")
	long := strings.Repeat("é", 3000)
	if n, err := s.Send(t.Context(), []string{bob}, Notice{Kind: DownloadPending, Title: long, Body: long}); err != nil || n != 1 {
		t.Fatalf("send = %d, %v", n, err)
	}
	got, err := s.List(t.Context(), bob, "", 1)
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if utf8.RuneCountInString(got[0].Title) != 200 || utf8.RuneCountInString(got[0].Body) != 2000 || !strings.HasSuffix(got[0].Body, "é…") {
		t.Errorf("title %d, body %d characters", utf8.RuneCountInString(got[0].Title), utf8.RuneCountInString(got[0].Body))
	}
}

// The administrator's guide lists every kind, and none that is gone.
func TestTheGuideListsEveryKind(t *testing.T) {
	guide, err := os.ReadFile("../../docs/admin/notifications.md")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_.]+)` \\|").FindAllStringSubmatch(string(guide), -1) {
		listed[m[1]] = true
	}
	for _, k := range Kinds {
		if !listed[k.ID] {
			t.Errorf("docs/admin/notifications.md does not list %s", k.ID)
		}
		delete(listed, k.ID)
	}
	if len(listed) != 0 {
		t.Errorf("docs/admin/notifications.md lists kinds that do not exist: %v", slices.Collect(maps.Keys(listed)))
	}
}
