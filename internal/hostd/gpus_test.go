package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// gpuNode is a node with a T4 for containers, an A100 split in two, an A10 kept
// for virtual machines, and a network card. container 101 and vm 102 are
// igloos.
type gpuNode struct {
	s         *Server
	ran       []string
	container string // the configurations
	vm        string
	instances string // what nvidia-smi mig -lgi prints; empty ends with 6
	log       string // what nvidia-smi -q -x prints
	unmapped  bool   // the cluster has no mapping for the A10 yet
}

const (
	twoInstances = "|   0  MIG 3g.20gb       9        1          4:4     |\n|   0  MIG 3g.20gb       9        2          0:4     |\n"
	migProfiles  = "|   0  MIG 1g.5gb        19     0/7        4.75       No     14     0     0   |\n|   0  MIG 3g.20gb        9     0/2        19.50      No     42     2     0   |\n"
)

func newGPUNode(t *testing.T) *gpuNode {
	t.Helper()
	fs, pve := t.TempDir(), t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []struct{ pci, vendor, class, driver string }{
		{"0000:18:00.0", "0x15b3", "0x020000", "mlx5_core"},
		{"0000:3b:00.0", "0x10de", "0x030200", "nvidia"},
		{"0000:af:00.0", "0x10de", "0x030200", "nvidia"},
		{"0000:d8:00.0", "0x10de", "0x030000", "vfio-pci"},
		{"0000:d8:00.1", "0x10de", "0x040300", "vfio-pci"},
	} {
		dir := filepath.Join(fs, "sys/bus/pci/devices", d.pci)
		write(dir+"/vendor", d.vendor+"\n")
		write(dir+"/class", d.class+"\n")
		if err := os.Symlink("../../../../bus/pci/drivers/"+d.driver, dir+"/driver"); err != nil {
			t.Fatal(err)
		}
	}
	card := filepath.Join(fs, "sys/bus/pci/devices/0000:d8:00.0")
	write(card+"/device", "0x2236\n")
	write(card+"/subsystem_vendor", "0x10de\n")
	write(card+"/subsystem_device", "0x1482\n")
	for link, to := range map[string]string{card + "/iommu_group": "../../../../kernel/iommu_groups/42", pve + "/local": "nodes/pve2"} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, dev := range []string{"nvidia0", "nvidia1", "nvidiactl", "nvidia-uvm", "nvidia-uvm-tools", "nvidia-caps/nvidia-cap21"} {
		write(filepath.Join(fs, "dev", dev), "")
	}
	write(fs+"/proc/5762/cgroup", "0::/lxc/101/ns/user.slice\n")
	write(fs+"/proc/driver/nvidia/capabilities/gpu1/mig/gi2/access", "DeviceFileMinor: 21\nDeviceFileMode: 292\nDeviceFileModify: 1\n")
	write(fs+"/proc/driver/nvidia/capabilities/gpu1/mig/gi2/ci0/access", "DeviceFileMinor: 22\nDeviceFileMode: 292\n")
	write(pve+"/nodes/pve2/qemu-server/102.conf", "")
	log, err := os.ReadFile("../nvidia/testdata/node.xml")
	if err != nil {
		t.Fatal(err)
	}
	n := &gpuNode{log: string(log), instances: twoInstances,
		container: "tags: iglu;iglu-abc\nunprivileged: 1\ndev0: /dev/ttyS0\n", vm: "tags: iglu;iglu-def\nmachine: q35\n"}
	n.s = &Server{FS: fs, PVE: pve,
		Output: func(_ context.Context, name string, args ...string) ([]byte, error) {
			line := name + " " + strings.Join(args, " ")
			switch {
			case line == "nvidia-smi -q -x":
				return []byte(n.log), nil
			case strings.HasSuffix(line, " -lgip"):
				return []byte(migProfiles), nil
			case strings.HasSuffix(line, " -lgi"):
				if n.instances == "" {
					return nil, exec.Command("sh", "-c", "exit 6").Run()
				}
				return []byte(n.instances), nil
			case strings.HasPrefix(line, "lspci "):
				return []byte("Slot:\td8:00.0\nClass:\tVGA compatible controller\nVendor:\tNVIDIA Corporation\nDevice:\tGA102GL [A10]\n"), nil
			case line == "pct config 101":
				return []byte(n.container), nil
			case line == "qm config 102":
				return []byte(n.vm), nil
			}
			n.ran = append(n.ran, line)
			if strings.HasSuffix(line, " -mig 1") {
				n.log = strings.ReplaceAll(n.log, "Disabled", "Enabled")
			}
			return nil, nil
		},
		Run: func(_ context.Context, name string, args ...string) error {
			n.ran = append(n.ran, name+" "+strings.Join(args, " "))
			if name == "nvidia-modprobe" {
				write(filepath.Join(fs, "dev/nvidia-caps/nvidia-cap22"), "")
			}
			if n.unmapped && name == "pvesh" && args[0] == "set" {
				return errors.New("exit status 255: pci ID does not exist")
			}
			return nil
		}}
	return n
}

func TestGPUsAreReadFromTheNode(t *testing.T) {
	n := newGPUNode(t)
	rec := post(t, n.s.Handler(), "gpus", struct{}{})
	var got hostapi.GPUs
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	want := hostapi.GPUs{Driver: "550.163.01", Cards: []hostapi.GPU{
		{PCI: "0000:3b:00.0", Model: "Tesla T4", MemoryMB: 15360, Bound: "nvidia", Users: []hostapi.GPUUser{{VMID: 101, MemoryMB: 1005}}},
		{PCI: "0000:af:00.0", Model: "A100-PCIE-40GB", MemoryMB: 40960, Bound: "nvidia", MIG: "on", Profiles: []string{"1g.5gb", "3g.20gb"},
			Slices: []hostapi.GPUSlice{{ID: "1", Profile: "3g.20gb", MemoryMB: 19968}, {ID: "2", Profile: "3g.20gb", MemoryMB: 19968}}, Users: []hostapi.GPUUser{}},
		{PCI: "0000:d8:00.0", Model: "A10", Bound: "vfio-pci"},
	}}
	if g, w := fmt.Sprintf("%+v", got), fmt.Sprintf("%+v", want); g != w {
		t.Errorf("gpus\n%s, want\n%s", g, w)
	}

	// A driver that does not answer hides no card.
	broken := newGPUNode(t)
	broken.log = "Failed to initialize NVML: Driver/library version mismatch"
	got = hostapi.GPUs{}
	if err := json.Unmarshal(post(t, broken.s.Handler(), "gpus", struct{}{}).Body.Bytes(), &got); err != nil || len(got.Cards) != 3 || got.Problem == "" || got.Cards[0].Model != "A10" {
		t.Errorf("broken driver: %v %+v", err, got)
	}

	// A node with no NVIDIA card runs nothing.
	bare := &Server{FS: t.TempDir()}
	if rec := post(t, bare.Handler(), "gpus", struct{}{}); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"driver":"","cards":[]}` {
		t.Errorf("bare node: %d %s", rec.Code, rec.Body)
	}
}

func TestSetMIGSplitsACardIntoEqualSlices(t *testing.T) {
	off := func(n *gpuNode) {
		i := strings.Index(n.log, "A100")
		n.log = n.log[:i] + strings.ReplaceAll(n.log[i:], "Enabled", "Disabled")
		from, to := strings.LastIndex(n.log, "<mig_devices>"), strings.LastIndex(n.log, "</mig_devices>")
		n.log, n.instances = n.log[:from]+"<mig_devices>None"+n.log[to:], ""
	}
	const a100 = "0000:af:00.0"
	for name, c := range map[string]struct {
		set    func(*gpuNode)
		ask    hostapi.MIG
		status int
		ran    []string
	}{
		"as it is": {nil, hostapi.MIG{PCI: a100, On: true, Profile: "3g.20gb"}, http.StatusNoContent, nil},
		"another size": {nil, hostapi.MIG{PCI: a100, On: true, Profile: "1g.5gb"}, http.StatusNoContent, []string{
			"nvidia-smi mig -i " + a100 + " -dci", "nvidia-smi mig -i " + a100 + " -dgi",
			"nvidia-smi mig -i " + a100 + " -cgi 1g.5gb,1g.5gb,1g.5gb,1g.5gb,1g.5gb,1g.5gb,1g.5gb -C"}},
		"from whole": {off, hostapi.MIG{PCI: a100, On: true, Profile: "3g.20gb"}, http.StatusNoContent, []string{
			"nvidia-smi -i " + a100 + " -mig 1", "nvidia-smi mig -i " + a100 + " -cgi 3g.20gb,3g.20gb -C"}},
		"on without a size": {off, hostapi.MIG{PCI: a100, On: true}, http.StatusNoContent, []string{"nvidia-smi -i " + a100 + " -mig 1"}},
		"whole again": {nil, hostapi.MIG{PCI: a100}, http.StatusNoContent, []string{
			"nvidia-smi mig -i " + a100 + " -dci", "nvidia-smi mig -i " + a100 + " -dgi", "nvidia-smi -i " + a100 + " -mig 0"}},
		"whole already":        {off, hostapi.MIG{PCI: a100}, http.StatusNoContent, nil},
		"a size it has not":    {nil, hostapi.MIG{PCI: a100, On: true, Profile: "2g.10gb"}, http.StatusConflict, nil},
		"a card without MIG":   {nil, hostapi.MIG{PCI: "0000:3b:00.0", On: true}, http.StatusConflict, nil},
		"not an address":       {nil, hostapi.MIG{PCI: "0", On: true}, http.StatusBadRequest, nil},
		"not a size":           {nil, hostapi.MIG{PCI: a100, On: true, Profile: "3g.20gb -dgi"}, http.StatusBadRequest, nil},
		"a restart is waiting": {func(n *gpuNode) { n.log = strings.Replace(n.log, "<pending_mig>Enabled", "<pending_mig>Disabled", 1) }, hostapi.MIG{PCI: a100, On: true}, http.StatusConflict, nil},
	} {
		n := newGPUNode(t)
		if c.set != nil {
			c.set(n)
		}
		if rec := post(t, n.s.Handler(), "set_mig", c.ask); rec.Code != c.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if !slices.Equal(n.ran, c.ran) {
			t.Errorf("%s: ran %q, want %q", name, n.ran, c.ran)
		}
	}
}

func TestSetGPUsGivesAGuestExactlyItsCards(t *testing.T) {
	const (
		mapped = "--map node=pve2,path=0000:d8:00,id=10de:2236,subsystem-id=10de:1482,iommugroup=42"
		update = "pvesh set /cluster/mapping/pci/iglu-pve2-0000-d8-00 " + mapped
	)
	const common = "/dev/nvidiactl,mode=0666 --dev3 /dev/nvidia-uvm,mode=0666 --dev4 /dev/nvidia-uvm-tools,mode=0666"
	t4, slice, a10 := hostapi.GPURef{PCI: "0000:3b:00.0"}, hostapi.GPURef{PCI: "0000:af:00.0", Slice: "2"}, hostapi.GPURef{PCI: "0000:d8:00.0"}
	for name, c := range map[string]struct {
		set    func(*gpuNode)
		vmid   int
		gpus   []hostapi.GPURef
		status int
		ran    []string
	}{
		"a shared card": {nil, 101, []hostapi.GPURef{t4}, http.StatusNoContent, []string{"pct set 101 --dev1 /dev/nvidia0,mode=0666 --dev2 " + common}},
		"a slice, whose capability the node makes first": {nil, 101, []hostapi.GPURef{slice}, http.StatusNoContent, []string{
			"nvidia-modprobe -f /proc/driver/nvidia/capabilities/gpu1/mig/gi2/ci0/access",
			"pct set 101 --dev1 /dev/nvidia1,mode=0666 --dev2 /dev/nvidia-caps/nvidia-cap21,mode=0444 --dev3 /dev/nvidia-caps/nvidia-cap22,mode=0444 --dev4 /dev/nvidiactl,mode=0666 --dev5 /dev/nvidia-uvm,mode=0666 --dev6 /dev/nvidia-uvm-tools,mode=0666"}},
		"another card than before": {func(n *gpuNode) {
			n.container += "dev1: /dev/nvidia1,mode=0666\ndev2: /dev/nvidiactl,mode=0666\ndev3: /dev/nvidia-uvm,mode=0666\ndev4: /dev/nvidia-uvm-tools,mode=0666\ndev5: /dev/nvidia-caps/nvidia-cap30,mode=0444\n"
		}, 101, []hostapi.GPURef{t4}, http.StatusNoContent, []string{"pct set 101 --dev6 /dev/nvidia0,mode=0666 --delete dev1,dev5"}},
		"none":                  {func(n *gpuNode) { n.container += "dev1: /dev/nvidia0,mode=0666\n" }, 101, nil, http.StatusNoContent, []string{"pct set 101 --delete dev1"}},
		"none, and it has none": {nil, 101, nil, http.StatusNoContent, nil},
		"a whole card for a VM": {nil, 102, []hostapi.GPURef{a10}, http.StatusNoContent, []string{update, "qm set 102 --hostpci0 mapping=iglu-pve2-0000-d8-00,pcie=1"}},
		"a card given for the first time": {func(n *gpuNode) { n.unmapped = true }, 102, []hostapi.GPURef{a10}, http.StatusNoContent, []string{update,
			"pvesh create /cluster/mapping/pci --id iglu-pve2-0000-d8-00 " + mapped, "qm set 102 --hostpci0 mapping=iglu-pve2-0000-d8-00,pcie=1"}},
		"a VM that has its card":   {func(n *gpuNode) { n.vm += "hostpci0: mapping=iglu-pve2-0000-d8-00,pcie=1\n" }, 102, []hostapi.GPURef{a10}, http.StatusNoContent, []string{update}},
		"a VM loses its card":      {func(n *gpuNode) { n.vm += "hostpci0: 0000:d8:00,pcie=1\n" }, 102, nil, http.StatusNoContent, []string{"qm set 102 --delete hostpci0"}},
		"a VM without PCI Express": {func(n *gpuNode) { n.vm = "tags: iglu\n" }, 102, []hostapi.GPURef{a10}, http.StatusNoContent, []string{update, "qm set 102 --hostpci0 mapping=iglu-pve2-0000-d8-00"}},

		"another guest":                       {func(n *gpuNode) { n.container = "tags: igluish\nunprivileged: 1\n" }, 101, []hostapi.GPURef{t4}, http.StatusConflict, nil},
		"taking another guest's card":         {func(n *gpuNode) { n.vm = "hostpci0: 0000:d8:00\n" }, 102, nil, http.StatusConflict, nil},
		"a privileged container":              {func(n *gpuNode) { n.container = "tags: iglu\n" }, 101, []hostapi.GPURef{t4}, http.StatusConflict, nil},
		"a card kept for VMs":                 {nil, 101, []hostapi.GPURef{a10}, http.StatusConflict, nil},
		"a card of the containers for a VM":   {nil, 102, []hostapi.GPURef{t4}, http.StatusConflict, nil},
		"all of a card that is split":         {nil, 101, []hostapi.GPURef{{PCI: slice.PCI}}, http.StatusConflict, nil},
		"a slice that is gone":                {nil, 101, []hostapi.GPURef{{PCI: slice.PCI, Slice: "7"}}, http.StatusConflict, nil},
		"a slice of a card that is not split": {nil, 101, []hostapi.GPURef{{PCI: t4.PCI, Slice: "1"}}, http.StatusConflict, nil},
		"the network card":                    {nil, 102, []hostapi.GPURef{{PCI: "0000:18:00.0"}}, http.StatusConflict, nil},
		"not an address":                      {nil, 102, []hostapi.GPURef{{PCI: "0000:18:00.0,romfile=x"}}, http.StatusBadRequest, nil},
		"one card twice":                      {nil, 101, []hostapi.GPURef{t4, t4}, http.StatusBadRequest, nil},
	} {
		n := newGPUNode(t)
		if c.set != nil {
			c.set(n)
		}
		if rec := post(t, n.s.Handler(), "set_gpus", hostapi.GuestGPUs{VMID: c.vmid, GPUs: c.gpus}); rec.Code != c.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if !slices.Equal(n.ran, c.ran) {
			t.Errorf("%s: ran\n%q, want\n%q", name, n.ran, c.ran)
		}
	}
}
