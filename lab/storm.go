//go:build linux

package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// storm starts the same disk many times, each in a fresh layer, only as far as Windows'
// own start screen, and looks closely at a start that Windows' boot manager gives up.
// plan is like "plain:60,notpm:60,nohv:60,mem4:60".
func storm(name string, of *vm, plan string) {
	looked := 0
	for _, part := range strings.Split(plan, ",") {
		kind, n, _ := strings.Cut(part, ":")
		times, _ := strconv.Atoi(n)
		failed, again := 0, ""
		ends := map[string]int{}
		for k := 1; k <= times; k++ {
			v := copies("storm", "10.0.2.41", 41, of, false)
			v.noTPM, v.noHV, v.v2 = kind == "notpm", kind == "nohv", kind == "v2"
			if kind == "mem4" {
				v.mem = "4096"
			}
			start := func() string {
				v.boot("52:54:00:00:00:41", drive("iglu-storm-1", v.ip, "11111111-0000-4000-8000-000000000041"))
				return v.begins(45 * time.Second)
			}
			end := start()
			ends[end]++
			if strings.HasPrefix(end, "FAILED") {
				failed++
				log.Printf("STORM %s %s start %d: %s", name, kind, k, end)
				if looked++; looked <= 2 {
					v.screen("storm")
					v.memory()
				}
			}
			v.kill()
			if strings.HasPrefix(end, "FAILED") {
				if looked <= 2 {
					bootFiles(v.disk)
				}
				for t := 0; t < 3; t++ {
					again += " " + start()
					v.kill()
				}
				again += ";"
			}
			_ = os.Remove(v.disk)
			_ = os.RemoveAll(v.tpm)
		}
		log.Printf("STORM of the %s, %s: %d of %d failed; the same disks again:%s\n%v", name, kind, failed, times, again, ends)
	}
}

func (v *vm) kill() {
	_ = v.cmd.Process.Kill()
	<-v.gone
	time.Sleep(time.Second) // the TPM ends too
}

// begins says how a start goes on: whether the boot manager gives up, or what the screen
// is like at the end.
func (v *vm) begins(limit time.Duration) string {
	began := time.Now()
	for time.Since(began) < limit {
		time.Sleep(2 * time.Second)
		if bad, _ := v.gaveUp(); bad {
			return fmt.Sprintf("FAILED after %s", time.Since(began).Round(time.Second))
		}
	}
	_, like := v.gaveUp()
	return like
}

// gaveUp looks for the two grey bars of the boot manager's page.
func (v *vm) gaveUp() (bool, string) {
	at := filepath.Join(dir, v.name, "look.ppm")
	_ = os.Remove(at)
	v.monitor(fmt.Sprintf(`{"execute":"screendump","arguments":{"filename":"%s"}}`, at))
	raw, err := os.ReadFile(at)
	if err != nil {
		return false, "no screen"
	}
	return bars(raw)
}

func bars(raw []byte) (bool, string) {
	var w, h, top int
	if _, err := fmt.Fscanf(bytes.NewReader(raw), "P6\n%d %d\n%d\n", &w, &h, &top); err != nil || len(raw) < 3*w*h {
		return false, "a strange screen"
	}
	pixels := raw[len(raw)-3*w*h:]
	grey := func(x, y float64) bool {
		p := pixels[3*(int(y*float64(h))*w+int(x*float64(w))):]
		return p[0] > 120 && p[0] < 225 && p[0] == p[1] && p[1] == p[2]
	}
	lit := 0
	for i := 0; i < len(pixels); i += 3 {
		if pixels[i] > 40 || pixels[i+1] > 40 || pixels[i+2] > 40 {
			lit++
		}
	}
	return grey(.2, .05) && grey(.8, .05) && grey(.45, .955) && !grey(.05, .05), fmt.Sprintf("%dx%d %d%%", w, h, (100*lit/(w*h)+2)/5*5)
}

// memory lists the paths and messages that are in the machine's memory while the boot
// manager waits: only it and Windows' loader have run.
func (v *vm) memory() {
	found := map[string]int64{}
	for _, part := range [][2]int64{{0, 2 << 30}, {4 << 30, 6 << 30}} {
		at := dir + "/memory"
		v.monitor(fmt.Sprintf(`{"execute":"pmemsave","arguments":{"val":%d,"size":%d,"filename":"%s"}}`, part[0], part[1], at))
		time.Sleep(20 * time.Second)
		f, err := os.Open(at)
		if err != nil {
			log.Print(err)
			continue
		}
		block, keep, from := make([]byte, 16<<20), 0, part[0]
		for {
			n, err := io.ReadFull(f, block[keep:])
			have := block[:keep+n]
			for i := 0; ; {
				j := bytes.Index(have[i:], []byte{'\\', 0})
				if j < 0 {
					break
				}
				a := i + j
				for a >= 2 && have[a-1] == 0 && have[a-2] >= 32 && have[a-2] < 127 {
					a -= 2
				}
				b := i + j
				for b+1 < len(have) && have[b+1] == 0 && have[b] >= 32 && have[b] < 127 {
					b += 2
				}
				if b-a >= 16 && b-a < 600 {
					s := make([]byte, 0, (b-a)/2)
					for c := a; c < b; c += 2 {
						s = append(s, have[c])
					}
					if _, ok := found[string(s)]; !ok {
						found[string(s)] = from + int64(a)
					}
				}
				i = b + 2
				if i > len(have) {
					break
				}
			}
			from += int64(len(have))
			if err != nil {
				break
			}
			keep = 0
		}
		_ = f.Close()
		_ = os.Remove(at)
	}
	var all []string
	for s, at := range found {
		all = append(all, fmt.Sprintf("%011x %s", at, s))
	}
	sort.Strings(all)
	log.Printf("MEMORY has %d paths", len(all))
	for _, s := range all[:min(len(all), 700)] {
		fmt.Println("MEM", s)
	}
}

// bootFiles shows what the boot manager and the loader noted on the disk.
func bootFiles(disk string) {
	raw := dir + "/look.raw"
	sh("qemu-img", "convert", "-f", "qcow2", "-O", "raw", "-S", "4k", disk, raw)
	out, err := exec.Command("bash", "-c", `L=$(sudo losetup -P -r --show -f `+raw+`); lsblk -o NAME,SIZE,FSTYPE $L
E=/dev/$(lsblk -bnro NAME,FSTYPE $L | awk '$2=="vfat"{print $1; exit}'); C=/dev/$(lsblk -bnro NAME,SIZE,TYPE $L | awk '$3=="part"' | sort -k2 -n | tail -1 | cut -d' ' -f1)
mkdir -p /tmp/esp; sudo mount -o ro $E /tmp/esp && (find /tmp/esp -type f -printf '%TY-%Tm-%Td %TT %s %p\n' | sort | tail -40; find /tmp/esp -iname 'bootstat.dat' | while read -r f; do echo "== $f"; hexdump -C "$f" | head -150; done; sudo umount /tmp/esp)
echo '== C:\Windows\bootstat.dat'; sudo ntfscat -f $C /Windows/bootstat.dat | hexdump -C | head -150
for f in Windows/System32/winload.efi Windows/System32/ntoskrnl.exe Windows/System32/hal.dll Windows/System32/hvix64.exe Windows/System32/config/SYSTEM Windows/System32/config/SYSTEM.LOG1 Windows/System32/config/SYSTEM.LOG2 Windows/apppatch/drvmain.sdb; do
  echo "$f: $(sudo ntfsinfo -f -F "/$f" $C 2>/dev/null | grep -cE 'VCN:|LCN:') $(sudo ntfsinfo -f -v -F "/$f" $C 2>/dev/null | grep -iE 'Data size|Allocated size|Initialized size' | tr -s '\t\n ' ' ')"; done
sudo losetup -d $L`).CombinedOutput()
	log.Printf("BOOTFILES %v\n%s", err, out)
	_ = os.Remove(raw)
}
