package proxmox

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAnHAStartWaitsUntilTheGuestRuns(t *testing.T) {
	var checks atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/tasks/"):
			_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
		case r.URL.Path == "/api2/json/nodes/pve1/lxc/20001/status/current":
			if checks.Add(1) < 3 {
				_, _ = io.WriteString(w, `{"data":{"status":"stopped"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":{"status":"running"}}`)
		default:
			t.Errorf("asked for %s", r.URL.Path)
		}
	})
	if err := c.Wait(context.Background(), "UPID:pve1:1:1:1:hastart:20001:iglu@pve!api:"); err != nil {
		t.Fatal(err)
	}
	if checks.Load() != 3 {
		t.Errorf("status checks = %d", checks.Load())
	}
}

func TestAnHAMigrationWaitsUntilTheGuestLeftItsNode(t *testing.T) {
	var checks atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/tasks/"):
			_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
		case r.URL.Path == "/api2/json/cluster/resources":
			node := "pve1"
			if checks.Add(1) >= 2 {
				node = "pve2"
			}
			_, _ = io.WriteString(w, `{"data":[{"type":"lxc","vmid":20002,"node":"pve1"},{"type":"lxc","vmid":20001,"node":"`+node+`"}]}`)
		default:
			t.Errorf("asked for %s", r.URL.Path)
		}
	})
	if err := c.Wait(context.Background(), "UPID:pve1:1:1:1:hamigrate:20001:iglu@pve!api:"); err != nil {
		t.Fatal(err)
	}
	if checks.Load() != 2 {
		t.Errorf("resource checks = %d", checks.Load())
	}
}

func TestAddHAResourceMarksItAsIglus(t *testing.T) {
	var got string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.Method + " " + r.URL.Path + " " + r.PostForm.Encode()
		_, _ = io.WriteString(w, `{"data":null}`)
	})
	if err := c.AddHAResource(context.Background(), 20001, "started"); err != nil {
		t.Fatal(err)
	}
	want := "POST /api2/json/cluster/ha/resources comment=iglu&max_relocate=1&max_restart=1&sid=ct%3A20001&state=started"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if err := c.DeleteHAResource(context.Background(), 20001); err != nil {
		t.Fatal(err)
	}
	if got != "DELETE /api2/json/cluster/ha/resources/ct:20001 " {
		t.Errorf("delete: %s", got)
	}
}

func TestTheFakeKeepsHAResources(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	if err := f.AddHAResource(ctx, 1, "started"); err == nil {
		t.Error("added a guest that does not exist")
	}
	if err := f.AddHAResource(ctx, 9000, "stopped"); err != nil {
		t.Fatal(err)
	}
	if err := f.AddHAResource(ctx, 9000, "stopped"); err == nil {
		t.Error("added it twice")
	}
	got, _ := f.HAResources(ctx)
	if len(got) != 1 || got[0] != (HAResource{SID: "ct:9000", State: "stopped", Comment: HAComment}) {
		t.Errorf("resources = %+v", got)
	}
	if err := f.DeleteHAResource(ctx, 9000); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.HAResources(ctx); len(got) != 0 {
		t.Errorf("left %+v", got)
	}
}
