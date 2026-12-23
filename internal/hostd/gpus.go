package hostd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/nvidia"
)

// smiTimeout bounds one nvidia-smi: it can hang on a card that has failed.
const smiTimeout = 15 * time.Second

var (
	displayClass = regexp.MustCompile(`^0x03(00|02)`)                   // a VGA or 3D controller (pci.ids, class 03)
	lxcGroup     = regexp.MustCompile(`(?m)^0::/lxc/([0-9]{1,9})(/|$)`) // of a Proxmox container
	deviceMinor  = regexp.MustCompile(`(?m)^DeviceFileMinor:\s*([0-9]+)\s*$`)
)

// readGPUs answers gpus (spec §12.17).
func (s *Server) readGPUs(w http.ResponseWriter, r *http.Request) {
	if !decode(w, r, &struct{}{}) {
		return
	}
	found, _, err := s.gpus(r.Context())
	if err != nil {
		found.Problem = err.Error()
	}
	done(r, "cards", len(found.Cards), "problem", found.Problem)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(found)
}

// gpus reads the node's NVIDIA cards: which there are and what holds each from
// sysfs, and the rest from nvidia-smi. A card that vfio-pci holds has only the
// name of the PCI ID list, as no NVIDIA driver can ask it, and so does every
// card when nvidia-smi fails, which err then says. minors are the numbers of
// the cards' device nodes, by address.
func (s *Server) gpus(ctx context.Context) (found hostapi.GPUs, minors map[string]string, err error) {
	found.Cards = []hostapi.GPU{}
	devices, err := filepath.Glob(s.FS + "/sys/bus/pci/devices/*")
	if err != nil {
		return found, nil, err
	}
	asks := false
	for _, dir := range devices {
		if s.read(dir, "vendor") != "0x10de" || !displayClass.MatchString(s.read(dir, "class")) {
			continue
		}
		c := hostapi.GPU{PCI: filepath.Base(dir)}
		if to, err := os.Readlink(filepath.Join(dir, "driver")); err == nil {
			c.Bound = filepath.Base(to)
		}
		asks = asks || c.Bound == "nvidia"
		found.Cards = append(found.Cards, c)
	}
	said := map[string]nvidia.GPU{}
	if asks {
		var log nvidia.Log
		out, failed := s.smi(ctx, "-q", "-x")
		if failed != nil {
			err = fmt.Errorf("nvidia-smi does not answer: %w", failed)
		} else {
			log, err = nvidia.Parse(out)
		}
		found.Driver = log.Driver
		for _, g := range log.GPUs {
			said[g.PCI()] = g
		}
	}
	minors = map[string]string{}
	for i := range found.Cards {
		c := &found.Cards[i]
		g, ok := said[c.PCI]
		if !ok {
			c.Model = s.listed(ctx, c.PCI)
			continue
		}
		c.Model, minors[c.PCI] = g.Model(), g.Minor
		c.MemoryMB, _ = nvidia.Number(g.Memory.Total)
		c.Users = s.users(g.Processes)
		if failed := s.sliced(ctx, c, g); failed != nil {
			err = failed
		}
	}
	return found, minors, err
}

// sliced reads how a card is split, if it can be.
func (s *Server) sliced(ctx context.Context, c *hostapi.GPU, g nvidia.GPU) error {
	switch {
	case g.MIG != "Enabled" && g.MIG != "Disabled":
		return nil
	case g.MIG != g.PendingMIG:
		c.MIG = "restart"
		return nil
	case g.MIG == "Disabled":
		c.MIG = "off"
		return nil
	}
	c.MIG = "on"
	out, err := s.smi(ctx, "mig", "-i", c.PCI, "-lgip")
	if err != nil {
		return fmt.Errorf("the sizes a card can be split into cannot be read: %w", err)
	}
	for _, p := range nvidia.Profiles(out) {
		c.Profiles = append(c.Profiles, p.Name)
	}
	sizes, err := s.instances(ctx, c.PCI)
	if err != nil {
		return err
	}
	for _, d := range g.Slices { // an instance split again shows one by one; a container gets the first
		if id := strconv.Itoa(d.Instance); d.Compute == 0 {
			mb, _ := nvidia.Number(d.Memory.Total)
			c.Slices = append(c.Slices, hostapi.GPUSlice{ID: id, Profile: sizes[d.Instance], MemoryMB: mb})
		}
	}
	return nil
}

// instances reads the GPU instances of a card; nvidia-smi ends with 6 when it
// has none.
func (s *Server) instances(ctx context.Context, pci string) (map[int]string, error) {
	out, err := s.smi(ctx, "mig", "-i", pci, "-lgi")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 6 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("a card's slices cannot be read: %w", err)
	}
	return nvidia.Instances(out), nil
}

func (s *Server) smi(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, smiTimeout)
	defer cancel()
	return s.Output(ctx, "nvidia-smi", args...)
}

// listed is a card's name in the PCI ID list, as lspci -vmm prints it:
// "Device:	TU104GL [Tesla T4]".
func (s *Server) listed(ctx context.Context, pci string) string {
	out, err := s.Output(ctx, "lspci", "-vmm", "-s", pci)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(out)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "Device:"); ok {
			name = strings.TrimSpace(name)
			if _, marketed, ok := strings.Cut(name, "["); ok {
				return strings.TrimSuffix(marketed, "]")
			}
			return name
		}
	}
	return ""
}

// users adds up what the processes of each container hold of a card. Only the
// node can tell: inside a container nvidia-smi does not say whose they are.
func (s *Server) users(processes []nvidia.Process) []hostapi.GPUUser {
	held := map[int]int{}
	for _, p := range processes {
		m := lxcGroup.FindStringSubmatch(s.read(s.FS+"/proc", strconv.Itoa(p.PID), "cgroup"))
		mb, ok := nvidia.Number(p.Memory)
		if m == nil || !ok {
			continue
		}
		vmid, _ := strconv.Atoi(m[1])
		held[vmid] += mb
	}
	out := []hostapi.GPUUser{}
	for _, vmid := range slices.Sorted(maps.Keys(held)) {
		out = append(out, hostapi.GPUUser{VMID: vmid, MemoryMB: held[vmid]})
	}
	return out
}

// read is a small file of the kernel's, or empty.
func (s *Server) read(path ...string) string {
	raw, err := os.ReadFile(filepath.Join(path...)) //nolint:gosec // paths of sysfs and procfs, from what the kernel lists there
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// setMIG splits a card into as many slices of one size as it holds, or makes it
// whole. NVIDIA refuses while something uses the card, and slices are gone
// after each restart of the node, so Iglu asks again then.
func (s *Server) setMIG(w http.ResponseWriter, r *http.Request) {
	var m hostapi.MIG
	if !decode(w, r, &m) {
		return
	}
	if err := m.Check(); err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.split(r.Context(), m); err != nil {
		refuse(w, r, http.StatusConflict, err.Error())
		return
	}
	done(r, "pci", m.PCI, "on", m.On, "profile", m.Profile)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) split(ctx context.Context, m hostapi.MIG) error {
	card := func() (hostapi.GPU, error) {
		found, _, err := s.gpus(ctx)
		if err != nil {
			return hostapi.GPU{}, err
		}
		for _, c := range found.Cards {
			if c.PCI == m.PCI && c.MIG != "" {
				return c, nil
			}
		}
		return hostapi.GPU{}, errors.New("the node has no card at " + m.PCI + " that can be split")
	}
	c, err := card()
	if err != nil {
		return err
	}
	if c.MIG == "restart" {
		return errors.New("the card's last change of MIG waits for the node to restart")
	}
	if m.On && c.MIG == "off" {
		if _, err := s.smi(ctx, "-i", m.PCI, "-mig", "1"); err != nil {
			return fmt.Errorf("MIG could not be turned on: %w", err)
		}
		if c, err = card(); err != nil || c.MIG != "on" {
			return err // on a card that needs one, a restart of the node ends it
		}
	}
	if c.MIG == "off" {
		return nil
	}
	total := 0
	if m.Profile != "" {
		out, err := s.smi(ctx, "mig", "-i", m.PCI, "-lgip")
		if err != nil {
			return err
		}
		for _, p := range nvidia.Profiles(out) {
			if p.Name == m.Profile {
				total = p.Total
			}
		}
		if total == 0 {
			return errors.New("the card has no size " + m.Profile)
		}
	}
	have, err := s.instances(ctx, m.PCI)
	if err != nil {
		return err
	}
	right := len(c.Slices) == total && len(have) == total
	for _, size := range have {
		right = right && size == m.Profile
	}
	if right && m.On {
		return nil
	}
	if len(have) > 0 {
		if len(c.Slices) > 0 {
			if _, err := s.smi(ctx, "mig", "-i", m.PCI, "-dci"); err != nil {
				return fmt.Errorf("the slices there are could not be removed: %w", err)
			}
		}
		if _, err := s.smi(ctx, "mig", "-i", m.PCI, "-dgi"); err != nil {
			return fmt.Errorf("the slices there are could not be removed: %w", err)
		}
	}
	if !m.On {
		if _, err := s.smi(ctx, "-i", m.PCI, "-mig", "0"); err != nil {
			return fmt.Errorf("MIG could not be turned off: %w", err)
		}
		return nil
	}
	if total == 0 {
		return nil
	}
	sizes := strings.Join(slices.Repeat([]string{m.Profile}, total), ",")
	if _, err := s.smi(ctx, "mig", "-i", m.PCI, "-cgi", sizes, "-C"); err != nil {
		return fmt.Errorf("the slices could not be made: %w", err)
	}
	return nil
}

// setGPUs gives a stopped guest the cards and slices it should have, and takes
// every other card from it (spec §12.17). Only an igloo gets any: a container
// must be unprivileged, and both must carry Iglu's tag.
func (s *Server) setGPUs(w http.ResponseWriter, r *http.Request) {
	var g hostapi.GuestGPUs
	if !decode(w, r, &g) {
		return
	}
	if err := g.Check(); err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock() // as in setDocker
	defer s.mu.Unlock()
	pve := cmp.Or(s.PVE, "/etc/pve")
	tool := "pct"
	if _, err := os.Stat(filepath.Join(pve, "local/qemu-server", strconv.Itoa(g.VMID)+".conf")); err == nil {
		tool = "qm"
	}
	vmid := strconv.Itoa(g.VMID)
	out, err := s.Output(r.Context(), tool, "config", vmid)
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the guest's configuration cannot be read: "+err.Error())
		return
	}
	have := config(out)
	key := "hostpci"
	if tool == "pct" {
		key = "dev"
	}
	igloo := slices.Contains(strings.Split(have["tags"], ";"), "iglu") && (tool == "qm" || have["unprivileged"] == "1")
	if !igloo && (len(g.GPUs) > 0 || len(changes(have, key, nil)) > 0) {
		refuse(w, r, http.StatusConflict, "this is no igloo, so its graphics cards are not Iglu's to change")
		return
	}
	var want []string
	if tool == "pct" {
		want, err = s.nodes(r.Context(), g.GPUs)
	} else {
		want, err = s.mappings(r.Context(), g.GPUs, strings.Contains(have["machine"], "q35"))
	}
	if err != nil {
		refuse(w, r, http.StatusConflict, err.Error())
		return
	}
	args := changes(have, key, want)
	if len(args) > 0 {
		if err := s.Run(r.Context(), tool, append([]string{"set", vmid}, args...)...); err != nil {
			refuse(w, r, http.StatusBadGateway, "the guest's graphics cards could not be set: "+err.Error())
			return
		}
	}
	done(r, "vmid", g.VMID, "gpus", len(g.GPUs), "changed", len(args) > 0)
	w.WriteHeader(http.StatusNoContent)
}

// config reads `pct config` or `qm config`.
func config(out []byte) map[string]string {
	have := map[string]string{}
	for line := range strings.Lines(string(out)) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), ": "); ok {
			have[key] = value
		}
	}
	return have
}

// changes are the arguments that leave a guest with want as its only values of
// the numbered key, devN of the NVIDIA driver or hostpciN. Other devN stay.
func changes(have map[string]string, key string, want []string) (args []string) {
	numbered := regexp.MustCompile(`^` + key + `[0-9]+$`)
	var gone []string
	taken := map[string]bool{}
	for _, k := range slices.Sorted(maps.Keys(have)) {
		switch {
		case !numbered.MatchString(k):
		case slices.Contains(want, have[k]) && !taken[have[k]]:
			taken[have[k]] = true
		case key == "hostpci" || strings.HasPrefix(strings.TrimPrefix(have[k], "path="), "/dev/nvidia"):
			gone = append(gone, k)
		}
	}
	n := 0
	for _, v := range want {
		if taken[v] {
			continue
		}
		k := key + strconv.Itoa(n)
		for have[k] != "" { // also one that is going: Proxmox refuses to set and delete a key at once
			n++
			k = key + strconv.Itoa(n)
		}
		n++
		args = append(args, "--"+k, v)
	}
	if len(gone) > 0 {
		args = append(args, "--delete", strings.Join(gone, ","))
	}
	return args
}

// nodes are the devN values that give a container these cards and slices: the
// card's own device node, the ones every user of the driver needs, and for a
// slice the two capabilities that open it alone (NVIDIA's "Device Nodes and
// Capabilities"). It makes those that are missing.
func (s *Server) nodes(ctx context.Context, refs []hostapi.GPURef) (want []string, err error) {
	if len(refs) == 0 {
		return nil, nil
	}
	found, minors, err := s.gpus(ctx)
	if err != nil {
		return nil, err
	}
	add := func(path, mode string, how ...string) error {
		if _, err := os.Stat(s.FS + path); err != nil {
			if err := s.Run(ctx, "nvidia-modprobe", how...); err != nil {
				return fmt.Errorf("%s could not be made: %w", path, err)
			}
			if _, err := os.Stat(s.FS + path); err != nil {
				return errors.New("the node has no " + path)
			}
		}
		if v := path + ",mode=" + mode; !slices.Contains(want, v) {
			want = append(want, v)
		}
		return nil
	}
	for _, ref := range refs {
		i := slices.IndexFunc(found.Cards, func(c hostapi.GPU) bool { return c.PCI == ref.PCI })
		switch {
		case i < 0:
			return nil, errors.New("the node has no card " + ref.PCI)
		case found.Cards[i].Bound != "nvidia" || minors[ref.PCI] == "":
			return nil, errors.New("the NVIDIA driver does not hold the card " + ref.PCI + ", so no container can use it")
		case (ref.Slice != "") != (found.Cards[i].MIG == "on"):
			return nil, errors.New("the card " + ref.PCI + " is split otherwise than Iglu knew")
		case ref.Slice != "" && !slices.ContainsFunc(found.Cards[i].Slices, func(x hostapi.GPUSlice) bool { return x.ID == ref.Slice }):
			return nil, errors.New("the card " + ref.PCI + " has no slice " + ref.Slice)
		}
		minor := minors[ref.PCI]
		if err := add("/dev/nvidia"+minor, "0666", "-c", minor); err != nil {
			return nil, err
		}
		if ref.Slice == "" {
			continue
		}
		dir := "/proc/driver/nvidia/capabilities/gpu" + minor + "/mig/gi" + ref.Slice
		for _, file := range []string{dir + "/access", dir + "/ci0/access"} {
			m := deviceMinor.FindStringSubmatch(s.read(s.FS + file))
			if m == nil {
				return nil, errors.New("the driver does not say which device opens the slice " + ref.Slice)
			}
			if err := add("/dev/nvidia-caps/nvidia-cap"+m[1], "0444", "-f", file); err != nil {
				return nil, err
			}
		}
	}
	for _, path := range []string{"/dev/nvidiactl", "/dev/nvidia-uvm", "/dev/nvidia-uvm-tools"} {
		if err := add(path, "0666", "-c", "0", "-u"); err != nil {
			return nil, err
		}
	}
	return want, nil
}

// mappings are the hostpciN values that give a virtual machine whole cards,
// with every function of each, such as its sound device. They go through a
// Proxmox resource mapping, which it makes: a VM that names the card's address
// could not be copied or restored from its backup with Iglu's API token, which
// Proxmox allows only root@pam. Proxmox needs the q35 machine for PCI Express.
func (s *Server) mappings(ctx context.Context, refs []hostapi.GPURef, q35 bool) (want []string, err error) {
	if len(refs) == 0 {
		return nil, nil
	}
	found, _, err := s.gpus(ctx)
	if err != nil {
		return nil, err
	}
	local, err := os.Readlink(filepath.Join(cmp.Or(s.PVE, "/etc/pve"), "local"))
	if err != nil {
		return nil, fmt.Errorf("the node's name cannot be read: %w", err)
	}
	node := filepath.Base(local)
	for _, ref := range refs {
		i := slices.IndexFunc(found.Cards, func(c hostapi.GPU) bool { return c.PCI == ref.PCI })
		switch {
		case i < 0:
			return nil, errors.New("the node has no card " + ref.PCI)
		case ref.Slice != "":
			return nil, errors.New("a virtual machine takes a whole card, not a slice")
		case found.Cards[i].Bound != "vfio-pci":
			return nil, errors.New("the card " + ref.PCI + " is not kept for virtual machines: vfio-pci must hold it")
		}
		// What Proxmox compares with the card at each start of the VM.
		dir := s.FS + "/sys/bus/pci/devices/" + ref.PCI
		group, err := os.Readlink(dir + "/iommu_group")
		if err != nil {
			return nil, errors.New("the node's IOMMU is off, so no virtual machine can have a card")
		}
		id := func(vendor, device string) string {
			return strings.TrimPrefix(s.read(dir, vendor), "0x") + ":" + strings.TrimPrefix(s.read(dir, device), "0x")
		}
		slot, _, _ := strings.Cut(ref.PCI, ".")
		name := "iglu-" + node + "-" + strings.ReplaceAll(slot, ":", "-")
		is := fmt.Sprintf("node=%s,path=%s,id=%s,subsystem-id=%s,iommugroup=%s", node, slot,
			id("vendor", "device"), id("subsystem_vendor", "subsystem_device"), filepath.Base(group))
		if s.Run(ctx, "pvesh", "set", "/cluster/mapping/pci/"+name, "--map", is) != nil { // there is none yet
			if err := s.Run(ctx, "pvesh", "create", "/cluster/mapping/pci", "--id", name, "--map", is); err != nil {
				return nil, fmt.Errorf("the mapping for the card %s could not be made: %w", ref.PCI, err)
			}
		}
		if q35 {
			name += ",pcie=1"
		}
		want = append(want, "mapping="+name)
	}
	return want, nil
}
