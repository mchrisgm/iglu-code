package nvidia

import (
	"bytes"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	out, err := os.ReadFile("testdata/node.xml")
	if err != nil {
		t.Fatal(err)
	}
	l, err := Parse(out)
	if err != nil || l.Driver != "550.163.01" || len(l.GPUs) != 2 {
		t.Fatalf("log = %+v, %v", l, err)
	}
	// A program can call itself anything.
	name := []byte("<process_name>")
	if odd, err := Parse(bytes.Replace(out, name, append(name, "\x01\xff\uFFFE&lt;pid&gt;"...), 1)); err != nil || !reflect.DeepEqual(odd, l) {
		t.Errorf("with a program of an odd name = %+v, %v", odd, err)
	}
	t4, a100 := l.GPUs[0], l.GPUs[1]
	if t4.PCI() != "0000:3b:00.0" || t4.Model() != "Tesla T4" || t4.Minor != "0" || t4.MIG != "N/A" || len(t4.Slices) != 0 ||
		len(t4.Processes) != 1 || t4.Processes[0] != (Process{PID: 5762, Instance: "N/A", Memory: "1005 MiB"}) {
		t.Errorf("T4 = %+v", t4)
	}
	if use, ok := Number(t4.Use); !ok || use != 65 {
		t.Errorf("T4 use = %d %v", use, ok)
	}
	if a100.PCI() != "0000:af:00.0" || a100.Model() != "A100-PCIE-40GB" || a100.MIG != "Enabled" || len(a100.Slices) != 2 ||
		a100.Slices[1] != (Slice{Instance: 2, Memory: Memory{Total: "19968 MiB", Used: "268 MiB"}}) {
		t.Errorf("A100 = %+v", a100)
	}
	if _, ok := Number(a100.Use); ok {
		t.Error("a split card has no utilisation")
	}
	if _, err := Parse([]byte("NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver.")); err == nil {
		t.Error("a failure read as a log")
	}
}

func TestDomainsPastFourDigits(t *testing.T) {
	if got := (GPU{Address: "00010000:E1:00.0"}).PCI(); got != "10000:e1:00.0" {
		t.Errorf("address = %s", got)
	}
}

// The tables are those of NVIDIA's MIG user guide.
func TestMIGTables(t *testing.T) {
	profiles := Profiles([]byte(`+-----------------------------------------------------------------------------+
| GPU instance profiles:                                                      |
| GPU   Name             ID    Instances   Memory     P2P    SM    DEC   ENC  |
|                              Free/Total   GiB              CE    JPEG  OFA  |
|=============================================================================|
|   0  MIG 1g.5gb        19     7/7        4.75       No     14     0     0   |
|                                                             1     0     0   |
+-----------------------------------------------------------------------------+
|   0  MIG 1g.5gb+me     20     1/1        4.75       No     14     1     0   |
|                                                             1     1     1   |
+-----------------------------------------------------------------------------+
|   0  MIG 3g.20gb        9     0/2        19.50      No     42     2     0   |
|                                                             3     0     0   |
+-----------------------------------------------------------------------------+
`))
	if want := []Profile{{"1g.5gb", 7}, {"3g.20gb", 2}}; !slices.Equal(profiles, want) {
		t.Errorf("profiles = %+v", profiles)
	}
	got := Instances([]byte(`+----------------------------------------------------+
| GPU instances:                                     |
| GPU   Name          Profile  Instance   Placement  |
|                       ID       ID       Start:Size |
|====================================================|
|   0  MIG 3g.20gb       9        1          4:4     |
+----------------------------------------------------+
|   0  MIG 1g.5gb+me    20       13          0:1     |
+----------------------------------------------------+
`))
	if want := map[int]string{1: "3g.20gb", 13: "1g.5gb+me"}; !maps.Equal(got, want) {
		t.Errorf("instances = %v", got)
	}
	if n := Instances([]byte("No GPU instances found: Not Found\n")); len(n) != 0 {
		t.Errorf("none = %v", n)
	}
}
