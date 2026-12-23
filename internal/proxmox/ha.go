package proxmox

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// HAResource is one guest under the Proxmox HA manager (/cluster/ha/resources).
// SID is "ct:<vmid>" for a container and "vm:<vmid>" for a VM. Iglu marks the ones it adds with the
// comment HAComment so it never touches an admin's own.
type HAResource struct {
	SID     string `json:"sid"`
	State   string `json:"state"`
	Comment string `json:"comment"`
}

// HAComment marks the HA resources Iglu manages (spec §15.3, D-252).
const HAComment = "iglu"

// HASID is the HA resource id of a guest.
func HASID(vmid int, vm bool) string {
	if vm {
		return "vm:" + strconv.Itoa(vmid)
	}
	return "ct:" + strconv.Itoa(vmid)
}

// VMID is the guest a resource is for, and zero when its id names none.
func (r HAResource) VMID() int {
	_, id, _ := strings.Cut(r.SID, ":")
	vmid, _ := strconv.Atoi(id)
	return vmid
}

// HAResources implements API.
func (c *Client) HAResources(ctx context.Context) ([]HAResource, error) {
	var out []HAResource
	return out, c.call(ctx, http.MethodGet, "/cluster/ha/resources", nil, &out)
}

// AddHAResource implements API: POST /cluster/ha/resources. Proxmox then
// restarts the guest on another node after fencing a failed one; it tries a
// restart and a relocation once each before it gives up.
func (c *Client) AddHAResource(ctx context.Context, vmid int, state string) error {
	form := url.Values{"sid": {HASID(vmid, c.isVM(vmid))}, "state": {state}, "comment": {HAComment}, "max_restart": {"1"}, "max_relocate": {"1"}}
	return c.call(ctx, http.MethodPost, "/cluster/ha/resources", form, nil)
}

// DeleteHAResource implements API. The guest itself stays as it is.
func (c *Client) DeleteHAResource(ctx context.Context, vmid int) error {
	return c.call(ctx, http.MethodDelete, "/cluster/ha/resources/"+url.PathEscape(HASID(vmid, c.isVM(vmid))), nil, nil)
}
