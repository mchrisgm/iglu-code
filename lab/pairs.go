//go:build linux

package main

import (
	"bufio"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"
)

// kind is one way to make a first start: from which disk, and how Windows' own restart in the
// middle of it goes. A cold restart ends the virtual machine's program and starts it again.
type kind struct {
	name string
	of   *vm
	cold bool
}

// pairs takes turns with the kinds on one host, and follows each start past Windows' own restart.
func pairs(until time.Time, kinds ...kind) {
	did, bad, took := map[string]int{}, map[string][]string{}, map[string]time.Duration{}
	for n := 1; time.Now().Before(until); n++ {
		for _, k := range kinds {
			v := copies("pair", "10.0.2.42", 42, k.of, false)
			v.cold = k.cold
			began := time.Now()
			end := v.first(n <= 2)
			did[k.name]++
			took[k.name] += time.Since(began)
			if end != "" {
				v.screen("pair")
				v.kill()
				v.cold = false
				v.boot(pairMAC, pairDrive(v))
				again := v.up(4 * time.Minute)
				bad[k.name] = append(bad[k.name], end)
				log.Printf("PAIR %d %s: %s; the same disk starts again: %t", n, k.name, end, again)
			}
			v.kill()
			_ = os.Remove(v.disk)
			_ = os.RemoveAll(v.tpm)
		}
	}
	for _, k := range kinds {
		log.Printf("PAIRS %s: %d of %d failed, %s each: %s", k.name, len(bad[k.name]), did[k.name], (took[k.name] / time.Duration(max(1, did[k.name]))).Round(time.Second), strings.Join(bad[k.name], "; "))
	}
}

const pairMAC = "52:54:00:00:00:42"

func pairDrive(v *vm) string {
	return drive("iglu-pair-1", v.ip, "11111111-0000-4000-8000-000000000042")
}

// first makes a first start, and says how it failed, or nothing. With longer it counts restarts for a while.
func (v *vm) first(longer bool) string {
	v.boot(pairMAC, pairDrive(v))
	began := time.Now()
	resets := v.resets()
	select {
	case <-resets:
	case <-v.gone:
		if !v.cold {
			return "the machine ended"
		}
	case <-time.After(8 * time.Minute):
		return "no restart in 8 minutes"
	}
	half := time.Since(began)
	if v.cold {
		<-v.gone
		time.Sleep(time.Second) // the TPM ends too
		v.cold = false
		v.boot(pairMAC, pairDrive(v))
		resets = v.resets()
	}
	for more := 0; time.Since(began) < half+5*time.Minute; time.Sleep(2 * time.Second) {
		select {
		case <-resets:
			more++
			continue
		default:
		}
		if is, _ := v.gaveUp(); is {
			return fmt.Sprintf("the boot manager gave up %s after the restart at %s", (time.Since(began) - half).Round(time.Second), half.Round(time.Second))
		}
		if _, err := v.ask("guest-ping", struct{}{}, 2*time.Second); err == nil {
			if longer {
				took := time.Since(began)
				for wait := time.After(100 * time.Second); wait != nil; {
					select {
					case <-resets:
						more++
					case <-wait:
						wait = nil
					}
				}
				log.Printf("PAIR restart at %s, answers at %s, %d more restarts", half.Round(time.Second), took.Round(time.Second), more)
			}
			return ""
		}
	}
	_, like := v.gaveUp()
	return fmt.Sprintf("no answer in 5 minutes after the restart at %s, screen %s", half.Round(time.Second), like)
}

// resets tells each time Windows restarts the machine.
func (v *vm) resets() <-chan struct{} {
	said := make(chan struct{}, 100)
	var c net.Conn
	var err error
	for range 50 {
		if c, err = net.Dial("unix", v.qmp+"-events"); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	must(err)
	_, _ = fmt.Fprintln(c, `{"execute":"qmp_capabilities"}`)
	go func() {
		defer c.Close()
		for r := bufio.NewScanner(c); r.Scan(); {
			if strings.Contains(r.Text(), `"RESET"`) {
				said <- struct{}{}
			}
		}
	}()
	return said
}
