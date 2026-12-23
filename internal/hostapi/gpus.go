package hostapi

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// GPUs is the answer to gpus: the graphics cards of a node (spec §12.17).
type GPUs struct {
	// Driver is the version of the node's NVIDIA driver; empty when no card
	// uses it.
	Driver string `json:"driver"`
	Cards  []GPU  `json:"cards"`
	// Problem is why the cards could not be asked, such as an nvidia-smi that
	// does not answer; they are listed all the same.
	Problem string `json:"problem,omitempty"`
}

// GPU is one NVIDIA card.
type GPU struct {
	// PCI is its address as Linux writes it, such as 0000:3b:00.0.
	PCI   string `json:"pci"`
	Model string `json:"model"`
	// MemoryMB is 0 when no driver on the node can say it.
	MemoryMB int `json:"memory_mb"`
	// Bound is the kernel driver that holds the card: nvidia for containers,
	// vfio-pci for virtual machines, or empty.
	Bound string `json:"bound"`
	// MIG is off, on, or restart when the change waits for the node to restart;
	// empty on a card that cannot be split.
	MIG string `json:"mig"`
	// Profiles are the sizes it can be split into, known once MIG is on.
	Profiles []string   `json:"profiles"`
	Slices   []GPUSlice `json:"slices"`
	Users    []GPUUser  `json:"users"`
}

// GPUSlice is a MIG instance that containers can use.
type GPUSlice struct {
	ID       string `json:"id"` // of the GPU instance
	Profile  string `json:"profile"`
	MemoryMB int    `json:"memory_mb"`
}

// GPUUser is what the processes of one container hold of a card's memory.
type GPUUser struct {
	VMID     int `json:"vmid"`
	MemoryMB int `json:"memory_mb"`
}

// MIG is set_mig: a card split into as many slices of one size as it holds, or
// whole again. An empty profile with On turns MIG on without slices, after
// which the card says what sizes it has.
type MIG struct {
	PCI     string `json:"pci"`
	On      bool   `json:"on"`
	Profile string `json:"profile"`
}

// GuestGPUs is set_gpus: the cards and slices a stopped container or VM should
// have. iglu-hostd adds the missing ones and removes the others, because
// Proxmox lets only root@pam pass a device of the node on.
type GuestGPUs struct {
	VMID int      `json:"vmid"`
	GPUs []GPURef `json:"gpus"`
}

// GPURef is a card, or with a slice a part of one.
type GPURef struct {
	PCI   string `json:"pci"`
	Slice string `json:"slice,omitempty"`
}

var (
	pciAddress = regexp.MustCompile(`^[0-9a-f]{4,8}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	migProfile = regexp.MustCompile(`^[1-9]g\.[1-9][0-9]{0,3}gb$`)
	migSlice   = regexp.MustCompile(`^[0-9]{1,2}$`)
)

// ValidMIGProfile reports whether s has the form of a slice size, 3g.20gb.
func ValidMIGProfile(s string) bool { return migProfile.MatchString(s) }

// Check says what cannot be used in m, if anything.
func (m MIG) Check() error {
	switch {
	case !pciAddress.MatchString(m.PCI):
		return errors.New("the card must be a PCI address such as 0000:3b:00.0")
	case m.Profile != "" && (!m.On || !ValidMIGProfile(m.Profile)):
		return errors.New("the size must be a MIG profile such as 3g.20gb, with MIG on")
	}
	return nil
}

// Check says what cannot be used in g, if anything.
func (g GuestGPUs) Check() error {
	if g.VMID < 100 || g.VMID > 999999999 {
		return errors.New("the vmid must be a Proxmox guest id")
	}
	if len(g.GPUs) > 16 {
		return errors.New("a guest can have at most 16 graphics cards")
	}
	for i, r := range g.GPUs {
		if !pciAddress.MatchString(r.PCI) || r.Slice != "" && !migSlice.MatchString(r.Slice) {
			return errors.New("each card must be a PCI address such as 0000:3b:00.0, and a slice the number of a MIG instance")
		}
		if slices.Contains(g.GPUs[:i], r) {
			return errors.New("a card or slice is named twice")
		}
	}
	return nil
}

// GPUs lists the node's graphics cards; none on a node without any.
func (c *Client) GPUs(ctx context.Context) (GPUs, error) {
	var out GPUs
	err := c.call(ctx, "gpus", struct{}{}, &out)
	return out, err
}

// SetMIG splits a card or makes it whole; one that is as asked is fine.
func (c *Client) SetMIG(ctx context.Context, m MIG) error { return c.call(ctx, "set_mig", m, nil) }

// SetGPUs gives a stopped guest its graphics cards; none takes them away.
func (c *Client) SetGPUs(ctx context.Context, g GuestGPUs) error {
	return c.call(ctx, "set_gpus", g, nil)
}

func (n fakeOn) GPUs(context.Context) (GPUs, error) { return n.gpus(n.node), nil }

// GPUs on the Fake itself, outside Hosts, answers for FakeNode.
func (f *Fake) GPUs(context.Context) (GPUs, error) { return f.gpus(FakeNode), nil }

func (f *Fake) gpus(node string) GPUs {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.Cards[node]
	g.Cards = slices.Clone(g.Cards)
	return g
}

func (n fakeOn) SetMIG(_ context.Context, m MIG) error { return n.setMIG(n.node, m) }

// SetMIG on the Fake itself, outside Hosts, acts on FakeNode.
func (f *Fake) SetMIG(_ context.Context, m MIG) error { return f.setMIG(FakeNode, m) }

// fakeProfiles are the sizes of the Fake's cards that can be split.
var fakeProfiles = map[string]int{"1g.10gb": 7, "2g.20gb": 3, "3g.40gb": 2}

func (f *Fake) setMIG(node string, m MIG) error {
	if err := m.Check(); err != nil {
		return &Error{Status: 400, Message: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cards := f.Cards[node].Cards
	i := slices.IndexFunc(cards, func(c GPU) bool { return c.PCI == m.PCI })
	if i < 0 || cards[i].MIG == "" {
		return &Error{Status: 409, Message: "this card cannot be split"}
	}
	c := &cards[i]
	c.MIG, c.Profiles, c.Slices = "off", nil, nil
	if m.On {
		c.MIG, c.Profiles = "on", []string{"1g.10gb", "2g.20gb", "3g.40gb"}
		if m.Profile != "" && fakeProfiles[m.Profile] == 0 {
			return &Error{Status: 409, Message: "the card has no size " + m.Profile}
		}
		for id := range fakeProfiles[m.Profile] {
			_, gb, _ := strings.Cut(m.Profile, ".")
			mb := map[string]int{"10gb": 9728, "20gb": 19968, "40gb": 40192}[gb]
			c.Slices = append(c.Slices, GPUSlice{ID: string(rune('1' + id)), Profile: m.Profile, MemoryMB: mb})
		}
	}
	return nil
}

func (n fakeOn) SetGPUs(_ context.Context, g GuestGPUs) error { return n.setGPUs(n.node, g) }

// SetGPUs on the Fake itself, outside Hosts, acts on FakeNode.
func (f *Fake) SetGPUs(_ context.Context, g GuestGPUs) error { return f.setGPUs(FakeNode, g) }

func (f *Fake) setGPUs(node string, g GuestGPUs) error {
	if err := g.Check(); err != nil {
		return &Error{Status: 400, Message: err.Error()}
	}
	f.mu.Lock()
	for _, r := range g.GPUs {
		if !slices.ContainsFunc(f.Cards[node].Cards, func(c GPU) bool { return c.PCI == r.PCI }) {
			f.mu.Unlock()
			return &Error{Status: 409, Message: "the node has no card " + r.PCI}
		}
	}
	if f.guestGPUs == nil {
		f.guestGPUs = map[int][]GPURef{}
	}
	f.guestGPUs[g.VMID] = slices.Clone(g.GPUs)
	on := f.OnGPUs
	f.mu.Unlock()
	if on != nil {
		return on(node, g)
	}
	return nil
}

// GuestGPUs lists the cards SetGPUs last gave a guest.
func (f *Fake) GuestGPUs(vmid int) []GPURef {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.guestGPUs[vmid])
}
