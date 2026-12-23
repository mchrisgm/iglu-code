package downloads

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/klauspost/compress/zstd"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// exporting is a service with an owner, an approver, a helper and an igloo.
type exporting struct {
	*Service
	pool                     *pgxpool.Pool
	ana, boss, helper, igloo string
	now                      time.Time
	rules                    Rules
	ended                    []Request
}

func newExporting(t *testing.T) *exporting {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	x := &exporting{Service: New(pool, t.TempDir(), func() time.Duration { return 72 * time.Hour }), pool: pool, now: time.Now()}
	for name, id := range map[string]*string{"Ana": &x.ana, "Boss": &x.boss, "Helper": &x.helper} {
		if err := pool.QueryRow(t.Context(), `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(t.Context(), `INSERT INTO igloos (owner_id, name) VALUES ($1, 'models') RETURNING id::text`, x.ana).Scan(&x.igloo); err != nil {
		t.Fatal(err)
	}
	x.rules = Rules{Approvers: []string{"user:" + x.boss}, MinApprovals: 1, SelfApproveBelowKB: 1 << 20, MaxFileMB: 1, AllowedExtensions: []string{".csv"},
		BlockedExtensions: []string{".env", ".pem"}, DLPScan: "secrets", LinkExpiryHours: 4, LinkMaxUses: 5}
	x.Now, x.Notify = func() time.Time { return x.now }, notify.New(pool)
	x.Policy = func(_ context.Context, who, field string) (Rules, []string, error) {
		if who != x.ana || field != "features.export" {
			t.Errorf("read the rules of %s for %s", who, field)
		}
		return x.rules, nil, nil
	}
	return x
}

func (x *exporting) ask() WorkAsk {
	return WorkAsk{IglooID: x.igloo, IglooName: "models", OwnerID: x.ana, RequesterID: x.ana, Reason: " For the new team ", Without: []string{"node_modules", ".venv"},
		Ended: func(_ context.Context, r Request) { x.ended = append(x.ended, r) }}
}

// entry is one entry of a work folder's tar: a folder ends in /, a link's
// body is where it points.
type entry struct {
	name, body string
	mode       int64
}

func (e entry) header() *tar.Header {
	h := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg, ModTime: time.Unix(1_700_000_000, 0)}
	switch {
	case strings.HasSuffix(e.name, "/"):
		h.Typeflag = tar.TypeDir
	case e.mode == 0o777:
		h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.body, 0
	}
	return h
}

func workOf(entries ...entry) OpenWork {
	return func(context.Context) (io.ReadCloser, int64, error) {
		var buf bytes.Buffer
		var size int64
		tw := tar.NewWriter(&buf)
		for _, e := range entries {
			h := e.header()
			_ = tw.WriteHeader(h)
			if h.Typeflag == tar.TypeReg {
				_, _ = io.WriteString(tw, e.body)
				size += h.Size
			}
		}
		_ = tw.Close()
		return io.NopCloser(&buf), size, nil
	}
}

// unpacked are the entries of a .tar.zst, each as "mode name: content".
func unpacked(t *testing.T, archive []byte) []string {
	t.Helper()
	zr, err := zstd.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var out []string
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		out = append(out, h.FileInfo().Mode().String()+" "+h.Name+": "+h.Linkname+string(body))
	}
}

func code(err error) string {
	if p, ok := errors.AsType[*Problem](err); ok {
		return strings.TrimSpace(p.Code + " " + p.Field)
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestAnExportPacksTheWorkFolderForAnApprover(t *testing.T) {
	ctx := t.Context()
	x := newExporting(t)
	secret := "TOKEN = \"ghp_" + "8kQ2mZ7xV4nR1tY6uW3pL9sD5fH0jC2bA7eG\"\n"
	hold := make(chan struct{})
	work := workOf(entry{"notes.md", "# Notes\n", 0o644}, entry{"run.sh", "echo hi\n", 0o755}, entry{"repo/", "", 0o755}, entry{"repo/.git/", "", 0o755}, entry{"repo/.git/refs/", "", 0o755},
		entry{"repo/.env", "PASS=1", 0o600}, entry{"repo/curve.py", secret, 0o644}, entry{"repo/keys.zip", zipOf(t, "in/server.pem", "x"), 0o644}, entry{"repo/big.csv", strings.Repeat("1", 1<<20+1), 0o644},
		entry{"repo/node_modules/", "", 0o755}, entry{"repo/node_modules/a.js", "x", 0o644}, entry{"repo/latest", "curve.py", 0o777}, entry{"repo/up", "../notes.md", 0o777}, entry{"repo/passwd", "../../../etc/passwd", 0o777}, entry{"etc", "/etc", 0o777})
	open := func(ctx context.Context) (io.ReadCloser, int64, error) { <-hold; return work(ctx) }

	if _, err := x.Export(ctx, WorkAsk{IglooID: x.igloo, OwnerID: x.ana, RequesterID: x.ana, Reason: " "}, open); code(err) != "invalid justification" {
		t.Errorf("without a reason: %v", err)
	}
	req, err := x.Export(ctx, x.ask(), open)
	if err != nil || req.Status != "preparing" || req.Kind != Work || req.Justification != "For the new team" {
		t.Fatalf("Export = %+v, %v", req, err)
	}
	if _, err := x.Export(ctx, x.ask(), open); code(err) != "already_asked" {
		t.Errorf("a second at the same time: %v", err)
	}
	if got, err := x.Approvals(ctx, Approver{UserID: x.boss}); err != nil || len(got) != 0 {
		t.Errorf("an approver is asked before there is anything to look at: %v, %v", got, err)
	}
	if _, err := x.Decide(ctx, req.ID, Approver{UserID: x.boss}, true, ""); code(err) != "decided" {
		t.Errorf("deciding while it is being made: %v", err)
	}
	close(hold)
	x.Wait()

	if req, err = x.Get(ctx, req.ID); err != nil || req.Status != "pending" || req.AutoApproved || len(req.Files) != 1 || !req.ExpiresAt.After(x.now.Add(71*time.Hour)) {
		t.Fatalf("made: %+v, %v", req, err)
	}
	if f := req.Files[0]; f.Path != "igloo-models-work.tar.zst" || f.MIME != "application/zstd" || f.Size == 0 || f.Size != req.TotalBytes || len(f.SHA256) != 64 {
		t.Errorf("the archive is %+v of %d bytes", f, req.TotalBytes)
	}
	w := req.Checks.Work
	if w == nil || w.Files != 3 || w.Bytes != int64(len("# Notes\n")+len("echo hi\n")+len(secret)) || w.LeftOut != 5 || len(w.LeftOutFirst) != 5 || !slices.Equal(w.Without, []string{"node_modules", ".venv"}) {
		t.Fatalf("it says %+v", w)
	}
	if len(req.Checks.Findings) != 1 || req.Checks.Findings[0].File != "repo/curve.py" || strings.Contains(req.Checks.Findings[0].Masked, "8kQ2") {
		t.Errorf("findings %+v", req.Checks.Findings)
	}
	if len(x.ended) != 1 || x.ended[0].Status != "pending" {
		t.Errorf("told of %+v", x.ended)
	}

	// The manifest names every file, with why some are not in it.
	var names []string
	for after, more := int64(0), true; more; {
		page, next, err := x.Manifest(ctx, req, after, 3, false)
		if err != nil || len(page) > 3 {
			t.Fatalf("manifest from %d: %v, %v", after, page, err)
		}
		for _, m := range page {
			names = append(names, m.Path+" "+m.LeftOut)
			if (m.LeftOut == "") != (len(m.SHA256) == 64) {
				t.Errorf("%+v", m)
			}
		}
		after, more = next, next != 0
	}
	want := []string{"notes.md ", "run.sh ", "repo/.env Files of type .env are blocked.", "repo/curve.py ", "repo/keys.zip It holds in/server.pem, a blocked file type.", "repo/big.csv It is larger than 1 MB.",
		"repo/passwd It is a link to somewhere outside the work folder.", "etc It is a link to somewhere outside the work folder."}
	if !slices.Equal(names, want) {
		t.Errorf("manifest:\n%s\nwant:\n%s", strings.Join(names, "\n"), strings.Join(want, "\n"))
	}
	if page, next, err := x.Manifest(ctx, req, 0, 100, true); err != nil || next != 0 || len(page) != 5 {
		t.Errorf("what was left out: %v, %d, %v", page, next, err)
	}
	if _, _, err := x.Manifest(ctx, req, 7, 100, false); code(err) != "invalid after" {
		t.Errorf("from the middle of a line: %v", err)
	}
	if _, err := x.Preview(ctx, req, 0); code(err) != "not_found" {
		t.Errorf("a preview of an archive: %v", err)
	}

	// Approved, it is taken once whatever the policy says of links.
	if got, err := x.Approvals(ctx, Approver{UserID: x.boss}); err != nil || len(got) != 1 {
		t.Fatalf("the approver sees %v, %v", got, err)
	}
	if req, err = x.Decide(ctx, req.ID, Approver{UserID: x.boss}, true, "Fine"); err != nil || *req.UsesLeft != 1 {
		t.Fatalf("Decide = %+v, %v", req, err)
	}
	taken, err := x.Take(ctx, req.ID, x.ana)
	if err != nil || taken.Name != "igloo-models-work.tar.zst" || !taken.Last {
		t.Fatalf("Take = %+v, %v", taken, err)
	}
	var archive bytes.Buffer
	if _, err := taken.WriteTo(&archive); err != nil {
		t.Fatal(err)
	}
	got := unpacked(t, archive.Bytes())
	if want := []string{"-rw-r--r-- notes.md: # Notes\n", "-rwxr-xr-x run.sh: echo hi\n", "drwxr-xr-x repo/: ", "drwxr-xr-x repo/.git/: ", "drwxr-xr-x repo/.git/refs/: ", "-rw-r--r-- repo/curve.py: " + secret,
		"Lrwxrwxrwx repo/latest: curve.py", "Lrwxrwxrwx repo/up: ../notes.md"}; !slices.Equal(got, want) {
		t.Errorf("the archive holds\n%q\nwant\n%q", got, want)
	}
	if _, err := x.Take(ctx, req.ID, x.ana); code(err) != "link_spent" {
		t.Errorf("a second time: %v", err)
	}
	if err := x.Unstage(ctx, req.ID); err != nil {
		t.Fatal(err)
	}
	if req, err = x.Get(ctx, req.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := x.Manifest(ctx, req, 0, 3, false); code(err) != "unstaged" {
		t.Errorf("the manifest after the files are gone: %v", err)
	}
}

func TestStaffExportsAreReadyAtOnce(t *testing.T) {
	ctx := t.Context()
	x := newExporting(t)
	x.rules.Approvers = nil // nobody has to approve
	ask := x.ask()
	ask.RequesterID, ask.Staff = x.helper, true
	req, err := x.Export(ctx, ask, workOf(entry{"notes.md", "# Notes\n", 0o644}))
	if err != nil {
		t.Fatal(err)
	}
	x.Wait()
	if req, err = x.Get(ctx, req.ID); err != nil || req.Status != "approved" || req.AutoApproved || req.DecidedAt == nil || *req.UsesLeft != 1 || !req.LinkExpiresAt.Equal(x.now.Add(4*time.Hour).Truncate(time.Microsecond)) {
		t.Fatalf("made: %+v, %v", req, err)
	}
	if _, err := x.Export(ctx, ask, workOf()); code(err) != "already_asked" {
		t.Errorf("another while the first waits to be taken: %v", err)
	}
	var title string
	if err := x.pool.QueryRow(ctx, `SELECT title FROM notifications WHERE user_id = $1`, x.helper).Scan(&title); err != nil || title != "Your export of models is ready" {
		t.Errorf("the helper was told %q, %v", title, err)
	}
	if _, err := x.Take(ctx, req.ID, x.helper); err != nil {
		t.Error(err)
	}

	// An owner needs someone to ask.
	if _, err := x.Export(ctx, x.ask(), workOf()); code(err) != "no_approvers" {
		t.Errorf("with nobody to approve: %v", err)
	}
}

func TestAnExportThatFailsSaysWhyAndLeavesNothing(t *testing.T) {
	ctx := t.Context()
	x := newExporting(t)
	broken := func(context.Context) (io.ReadCloser, int64, error) {
		all, size, _ := workOf(entry{"a.txt", strings.Repeat("a", 4096), 0o644})(ctx)
		return io.NopCloser(io.LimitReader(all, 2048)), size, nil
	}
	large := func(context.Context) (io.ReadCloser, int64, error) {
		return io.NopCloser(strings.NewReader("")), 1 << 40, nil
	}
	quiet := func(context.Context) (io.ReadCloser, int64, error) { // an agent that says less than it sends
		all, _, _ := workOf(entry{"a.txt", strings.Repeat("a", 600<<10), 0o644}, entry{"b.txt", strings.Repeat("b", 600<<10), 0o644})(ctx)
		return all, 1, nil
	}
	for name, c := range map[string]struct {
		open OpenWork
		max  int64
		want string
	}{
		"no agent": {func(context.Context) (io.ReadCloser, int64, error) {
			return nil, 0, errors.New("dial tcp 10.0.0.9: refused")
		}, 1 << 20, "agent did not answer"},
		"refused": {func(context.Context) (io.ReadCloser, int64, error) {
			return nil, 0, &agentapi.Refused{Status: 422, Message: "the work folder cannot be read"}
		}, 1 << 20, "the work folder cannot be read"},
		"cut off":    {broken, 1 << 20, "agent did not answer"},
		"too large":  {large, 1 << 20, "at most 1 MB"},
		"undeclared": {quiet, 1 << 20, "at most 1 MB"},
		"escaping":   {workOf(entry{"../x", "x", 0o644}), 1 << 20, "not a name in the work folder"},
		"by a link":  {workOf(entry{"d", "notes", 0o777}, entry{"d/x", "x", 0o644}), 1 << 20, "not a name in the work folder"},
	} {
		ask := x.ask()
		x.ExportMax = func() int64 { return c.max }
		req, err := x.Export(ctx, ask, c.open)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		x.Wait()
		if req, err = x.Get(ctx, req.ID); err != nil || req.Status != "failed" || req.Staged || req.Checks.Work == nil || !strings.Contains(req.Checks.Work.Problem, c.want) || strings.Contains(req.Checks.Work.Problem, "10.0.0.9") {
			t.Errorf("%s: %+v %+v, %v", name, req, req.Checks.Work, err)
		}
		if _, err := os.Stat(filepath.Join(x.Dir, req.ID)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left files: %v", name, err)
		}
	}
	if len(x.ended) != 7 || x.ended[0].Status != "failed" {
		t.Errorf("told of %d", len(x.ended))
	}
	var n int
	if err := x.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1 AND severity = 'warning' AND title = 'Your export of models failed'`, x.ana).Scan(&n); err != nil || n != 7 {
		t.Errorf("the owner heard of %d, %v", n, err)
	}
}

// An export ends with the right to it, and when the server that made it is gone.
func TestAnExportNobodyMakesOrMayHaveEnds(t *testing.T) {
	ctx := t.Context()
	x := newExporting(t)
	stuck := func(ctx context.Context) (io.ReadCloser, int64, error) { <-ctx.Done(); return nil, 0, ctx.Err() }
	x.beat = 10 * time.Millisecond
	req, err := x.Export(ctx, x.ask(), stuck)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if req, err = x.Get(ctx, req.ID); err != nil || req.Status != "preparing" {
		t.Fatalf("a sweep ended it: %+v, %v", req, err)
	}
	if _, err := x.pool.Exec(ctx, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, x.ana); err != nil {
		t.Fatal(err)
	}
	if err := x.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	x.Wait() // the heartbeat finds the request ended and stops the work
	if req, err = x.Get(ctx, req.ID); err != nil || req.Status != "expired" || req.Staged {
		t.Errorf("after the suspension: %+v, %v", req, err)
	}

	if _, err := x.pool.Exec(ctx, `UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1`, x.ana); err != nil {
		t.Fatal(err)
	}
	var lost string
	if err := x.pool.QueryRow(ctx, `INSERT INTO download_requests (kind, status, igloo_id, igloo_name, requester_id, files, total_bytes, rules, expires_at)
		VALUES ('work', 'preparing', $1, 'models', $2, '[]', 0, '{}', $3) RETURNING id::text`, x.igloo, x.ana, x.now.Add(-time.Second)).Scan(&lost); err != nil {
		t.Fatal(err)
	}
	if err := x.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if req, err = x.Get(ctx, lost); err != nil || req.Status != "failed" || req.Staged || !strings.Contains(req.Checks.Work.Problem, "Iglu stopped") {
		t.Errorf("one whose server is gone: %+v, %v", req, err)
	}
}
