// Package nvidia reads what nvidia-smi says about a machine's graphics cards
// (spec §12.17): iglu-hostd on a node and the agent in an igloo both ask it.
package nvidia

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Log is `nvidia-smi -q -x`, as far as Iglu uses it.
type Log struct {
	Driver string `xml:"driver_version"`
	GPUs   []GPU  `xml:"gpu"`
}

// GPU is one card. A value the driver does not give reads "N/A", which Number
// tells apart from 0.
type GPU struct {
	Address string `xml:"id,attr"`
	Name    string `xml:"product_name"`
	Minor   string `xml:"minor_number"`
	Memory  Memory `xml:"fb_memory_usage"`
	Use     string `xml:"utilization>gpu_util"`
	// MIG is N/A on a card that cannot be split; PendingMIG differs from it
	// until the card is reset.
	MIG        string    `xml:"mig_mode>current_mig"`
	PendingMIG string    `xml:"mig_mode>pending_mig"`
	Slices     []Slice   `xml:"mig_devices>mig_device"`
	Processes  []Process `xml:"processes>process_info"`
}

// Memory is an amount of a card's or slice's memory, such as "12 MiB".
type Memory struct {
	Total string `xml:"total"`
	Used  string `xml:"used"`
}

// Slice is a MIG device: a compute instance in a GPU instance.
type Slice struct {
	Instance int    `xml:"gpu_instance_id"`
	Compute  int    `xml:"compute_instance_id"`
	Memory   Memory `xml:"fb_memory_usage"`
}

// Process is one that uses a card.
type Process struct {
	PID      int    `xml:"pid"`
	Instance string `xml:"gpu_instance_id"`
	Memory   string `xml:"used_memory"`
}

// Parse reads what `nvidia-smi -q -x` printed. It names the programs on a card,
// as whoever started them called them. nvidia-smi escapes markup in the names,
// but one control character would make the whole answer unreadable.
func Parse(out []byte) (Log, error) {
	var l Log
	out = bytes.Map(func(r rune) rune {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r > '\uFFFD' && r < '\U00010000' {
			return ' '
		}
		return r // U+FFFD for a byte that is not UTF-8
	}, out)
	if err := xml.Unmarshal(out, &l); err != nil {
		return Log{}, fmt.Errorf("nvidia-smi's answer cannot be read: %w", err)
	}
	return l, nil
}

// PCI is the card's address as Linux writes it: nvidia-smi says
// 00000000:3B:00.0 for 0000:3b:00.0.
func (g GPU) PCI() string {
	domain, rest, _ := strings.Cut(strings.ToLower(g.Address), ":")
	n, err := strconv.ParseUint(domain, 16, 32)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%04x:%s", n, rest)
}

// Model is the card's name without its maker's.
func (g GPU) Model() string { return strings.TrimPrefix(g.Name, "NVIDIA ") }

// Number reads an amount such as "15360 MiB" or "65 %"; N/A is not ok.
func Number(s string) (n int, ok bool) {
	first, _, _ := strings.Cut(strings.TrimSpace(s), " ")
	n, err := strconv.Atoi(first)
	return n, err == nil && n >= 0
}

// Profile is a size a card can be split into, with how many slices of it the
// whole card holds.
type Profile struct {
	Name  string
	Total int
}

var (
	// "|   0  MIG 3g.20gb        9     2/2        19.50 ..." of `mig -lgip`.
	// Sizes with a suffix, such as 1g.5gb+me, are a variant that a card has one
	// of, so they cannot split it.
	profileLine = regexp.MustCompile(`(?m)^\|\s+\d+\s+MIG (\d+g\.\d+gb)\s+\d+\s+\d+/(\d+)\s`)
	// "|   0  MIG 3g.20gb       9        1          4:4     |" of `mig -lgi`.
	instanceLine = regexp.MustCompile(`(?m)^\|\s+\d+\s+MIG (\S+)\s+\d+\s+(\d+)\s+\d+:\d+\s+\|`)
)

// Profiles reads `nvidia-smi mig -lgip` of one card.
func Profiles(out []byte) []Profile {
	var ps []Profile
	for _, m := range profileLine.FindAllSubmatch(out, -1) {
		if n, _ := strconv.Atoi(string(m[2])); n > 0 {
			ps = append(ps, Profile{Name: string(m[1]), Total: n})
		}
	}
	return ps
}

// Instances reads `nvidia-smi mig -lgi` of one card: the size of each of its
// GPU instances, by id.
func Instances(out []byte) map[int]string {
	found := map[int]string{}
	for _, m := range instanceLine.FindAllSubmatch(out, -1) {
		id, _ := strconv.Atoi(string(m[2]))
		found[id] = string(m[1])
	}
	return found
}
