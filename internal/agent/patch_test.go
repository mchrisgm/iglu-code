package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// aptRun plays dpkg and apt: the upgrade moves the installed list from
// before to after, or fails with fail.
type aptRun struct {
	ran           []string
	before, after string
	fail          string
	upgraded      bool
}

func (a *aptRun) run(_ context.Context, argv []string) ([]byte, error) {
	a.ran = append(a.ran, argv[0])
	switch argv[0] {
	case "dpkg-query":
		if a.upgraded {
			return []byte(a.after), nil
		}
		return []byte(a.before), nil
	case "unattended-upgrade":
		if a.fail != "" {
			return []byte(a.fail), errors.New("exit status 1")
		}
		a.upgraded = true
	}
	return nil, nil
}

func servePatch(t *testing.T, a *aptRun) *agentapi.Client {
	t.Helper()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now, Patch: Patcher{Run: a.run}}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
}

func TestPatchRunsTheSecurityUpgradeAndReportsWhatChanged(t *testing.T) {
	a := &aptRun{
		before: "openssl\t3.0.11-1\nzlib1g:amd64\t1:1.2.13-1\ncurl\t7.88.1-10\n",
		after:  "openssl\t3.0.15-1\nzlib1g:amd64\t1:1.2.13-1\ncurl\t7.88.1-10+deb12u8\nlibnew1\t1.0-1\n",
	}
	got, err := servePatch(t, a).Patch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []agentapi.PackageChange{{Name: "curl", From: "7.88.1-10", To: "7.88.1-10+deb12u8"}, {Name: "libnew1", To: "1.0-1"}, {Name: "openssl", From: "3.0.11-1", To: "3.0.15-1"}}
	if !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("changed = %+v, want %+v", got.Changed, want)
	}
	if strings.Join(a.ran, " ") != "dpkg-query apt-get unattended-upgrade dpkg-query" {
		t.Errorf("ran %v", a.ran)
	}
}

func TestPatchReportsAFailedUpgrade(t *testing.T) {
	a := &aptRun{before: "openssl\t3.0.11-1\n", fail: "E: Could not get lock /var/lib/dpkg/lock-frontend"}
	_, err := servePatch(t, a).Patch(context.Background())
	var refused *agentapi.Refused
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, "Could not get lock") {
		t.Errorf("Patch = %v, want the upgrade's error", err)
	}
	// Nothing changed is an empty list, never null.
	a = &aptRun{before: "openssl\t3.0.11-1\n", after: "openssl\t3.0.11-1\n"}
	if got, err := servePatch(t, a).Patch(context.Background()); err != nil || got.Changed == nil || len(got.Changed) != 0 {
		t.Errorf("no change = %+v, %v", got, err)
	}
}
