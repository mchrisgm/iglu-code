package proxmox

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
)

// HAResources implements API.
func (f *Fake) HAResources(_ context.Context) ([]HAResource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]HAResource, 0, len(f.ha))
	for _, vmid := range slices.Sorted(maps.Keys(f.ha)) {
		out = append(out, f.ha[vmid])
	}
	return out, nil
}

// AddHAResource implements API. Like Proxmox it refuses a guest that does
// not exist or is already a resource.
func (f *Fake) AddHAResource(_ context.Context, vmid int, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := "POST /cluster/ha/resources"
	c, ok := f.containers[vmid]
	if !ok {
		return &Error{Kind: NotFound, Op: op, Status: http.StatusInternalServerError, Message: "no such guest " + strconv.Itoa(vmid)}
	}
	sid := HASID(vmid, c.VM)
	if _, ok := f.ha[vmid]; ok {
		return &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: "resource ID '" + sid + "' already defined"}
	}
	if f.ha == nil {
		f.ha = map[int]HAResource{}
	}
	f.ha[vmid] = HAResource{SID: sid, State: state, Comment: HAComment}
	return nil
}

// DeleteHAResource implements API.
func (f *Fake) DeleteHAResource(_ context.Context, vmid int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.ha[vmid]; !ok {
		return &Error{Kind: NotFound, Op: "DELETE /cluster/ha/resources", Status: http.StatusInternalServerError, Message: "no such resource " + strconv.Itoa(vmid)}
	}
	delete(f.ha, vmid)
	return nil
}

// SetHA puts a resource in the Fake as an admin would, for tests.
func (f *Fake) SetHA(r HAResource, vmid int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ha == nil {
		f.ha = map[int]HAResource{}
	}
	f.ha[vmid] = r
}
