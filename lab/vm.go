//go:build linux

package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const dir = "/mnt/lab"

type vm struct {
	name, ip        string
	agent, rdp      int
	cmd             *exec.Cmd
	gone            chan struct{}
	qga, qmp        string
	disk, vars, tpm string
	mem             string
	noTPM, noHV, v2 bool
	cold            bool   // the machine ends when Windows restarts it
	flags           string // pve, pvehost, v2 or nothing for the lab's own; CPU says it for all
}

func sh(name string, args ...string) string {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		log.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

// boot starts a virtual machine with Proxmox's devices.
func (v *vm) boot(mac string, cds ...string) {
	run := filepath.Join(dir, v.name)
	must(os.MkdirAll(run, 0o755))
	v.qga, v.qmp = filepath.Join(run, "qga"), filepath.Join(run, "qmp")
	_ = os.Remove(v.qga)
	_ = os.Remove(v.qmp)
	tpmSock := filepath.Join(run, "tpm.sock")
	_ = os.Remove(tpmSock)
	tpm := exec.Command("swtpm", "socket", "--tpmstate", "dir="+v.tpm, "--ctrl", "type=unixio,path="+tpmSock, "--tpm2", "--terminate")
	must(tpm.Start())
	go func() { _ = tpm.Wait() }()
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(tpmSock); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	fwd := fmt.Sprintf("user,id=n0,hostfwd=tcp:127.0.0.1:%d-%s:8081,hostfwd=tcp:127.0.0.1:%d-%s:3389", v.agent, v.ip, v.rdp, v.ip)
	if v.name == "build" { // for Packer
		fwd += fmt.Sprintf(",hostfwd=tcp:127.0.0.1:15986-%s:5986", v.ip)
	}
	args := []string{
		"-name", v.name, "-machine", "q35,accel=kvm,smm=on", "-smp", "4", "-m", "8192",
		"-cpu", "host,hv_relaxed,hv_vapic,hv_spinlocks=0x1fff,hv_vpindex,hv_runtime,hv_synic,hv_stimer,hv_time,hv_reset,hv_frequencies",
		"-global", "driver=cfi.pflash01,property=secure,value=on",
		"-drive", "if=pflash,unit=0,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.ms.fd",
		"-drive", "if=pflash,unit=1,format=raw,file=" + v.vars,
		"-chardev", "socket,id=chrtpm,path=" + tpmSock, "-tpmdev", "emulator,id=tpm0,chardev=chrtpm", "-device", "tpm-tis,tpmdev=tpm0",
		"-device", "virtio-scsi-pci,id=scsihw0", "-drive", "file=" + v.disk + ",if=none,id=d0,format=qcow2,discard=unmap,detect-zeroes=unmap,cache=unsafe",
		"-device", "scsi-hd,bus=scsihw0.0,drive=d0,bootindex=1,rotation_rate=1",
		"-netdev", fwd, "-device", "virtio-net-pci,netdev=n0,mac=" + mac,
		"-device", "virtio-serial", "-chardev", "socket,path=" + v.qga + ",server=on,wait=off,id=qga0", "-device", "virtserialport,chardev=qga0,name=org.qemu.guest_agent.0",
		"-qmp", "unix:" + v.qmp + ",server=on,wait=off", "-display", "none", "-vga", "std", "-device", "qemu-xhci", "-device", "usb-tablet",
		"-rtc", "base=localtime,driftfix=slew",
	}
	if v.mem != "" {
		args[7] = v.mem
	}
	if v.noHV {
		args[9] = strings.Replace(args[9], "host,", "host,-vmx,-svm,", 1)
	}
	if v.v2 || v.kind() == "v2" { // what igloos have: Proxmox's x86-64-v2-AES
		args[9] = strings.Replace(args[9], "host,", "qemu64,+aes,+popcnt,+pni,+sse4.1,+sse4.2,+ssse3,", 1)
	}
	_ = os.Remove(v.qmp + "-events")
	args = append(args, "-qmp", "unix:"+v.qmp+"-events,server=on,wait=off")
	if v.cold {
		args = append(args, "-action", "reboot=shutdown")
	}
	if kind := v.kind(); strings.HasPrefix(kind, "pve") {
		// What PVE::QemuServer writes for "ostype: win11", in CPUConfig.pm and Machine.pm.
		// Ubuntu's QEMU gives qemu64 nested virtualisation (svm), Proxmox's does not.
		model := "qemu64,-svm,+aes,+pni,+popcnt,+sse4.1,+sse4.2,+ssse3"
		if kind == "pvehost" {
			model = "host"
		}
		args[9] = model + ",hv_ipi,hv_relaxed,hv_reset,hv_runtime,hv_spinlocks=0x1fff,hv_stimer,hv_synic,hv_time,hv_vapic,hv_vpindex,+kvm_pv_eoi,+kvm_pv_unhalt"
		args[3] += ",hpet=off"
		args = append(args, "-global", "kvm-pit.lost_tick_policy=discard")
	}
	if v.noTPM {
		for i, a := range args {
			if a == "-chardev" && strings.Contains(args[i+1], "chrtpm") {
				args = append(args[:i:i], args[i+6:]...)
				break
			}
		}
	}
	for i, cd := range cds {
		args = append(args, "-drive", fmt.Sprintf("file=%s,if=none,id=cd%d,media=cdrom,readonly=on", cd, i), "-device", fmt.Sprintf("ide-cd,drive=cd%d,bus=ide.%d,bootindex=%d", i, i, i+2))
	}
	qemu := "qemu-system-x86_64"
	if v.name != "build" {
		qemu = "qemu-igloo" // the same program in a group whose traffic is dropped, as an igloo's firewall does
	}
	v.cmd = exec.Command(qemu, args...)
	v.cmd.Stdout, v.cmd.Stderr = os.Stdout, os.Stderr
	must(v.cmd.Start())
	v.gone = make(chan struct{})
	go func(c *exec.Cmd, gone chan struct{}) { log.Printf("%s ended: %v", v.name, c.Wait()); close(gone) }(v.cmd, v.gone)
}

func (v *vm) kind() string {
	if v.flags != "" {
		return v.flags
	}
	return os.Getenv("CPU")
}

// internet lets the igloos out, or shuts them in again.
func internet(open bool) {
	how := "-I"
	if open {
		how = "-D"
	}
	sh("sudo", "iptables", how, "OUTPUT", "!", "-o", "lo", "-m", "owner", "--gid-owner", "igloos", "-j", "DROP")
}

func (v *vm) monitor(cmds ...string) {
	c, err := net.Dial("unix", v.qmp)
	if err != nil {
		log.Print(err)
		return
	}
	defer c.Close()
	r := bufio.NewReader(c)
	_, _ = r.ReadString('\n')
	for _, x := range append([]string{`{"execute":"qmp_capabilities"}`}, cmds...) {
		_, _ = fmt.Fprintln(c, x)
		_ = c.SetReadDeadline(time.Now().Add(20 * time.Second))
		for {
			line, err := r.ReadString('\n')
			if err != nil || strings.Contains(line, `"return"`) || strings.Contains(line, `"error"`) {
				if strings.Contains(line, `"error"`) || strings.Contains(x, "query-status") {
					log.Print(line)
				}
				break
			}
		}
	}
}

// screen prints what the machine shows, small, for "base64 -d".
func (v *vm) screen(why string) string {
	at := filepath.Join(dir, v.name, "screen")
	v.monitor(fmt.Sprintf(`{"execute":"screendump","arguments":{"filename":"%s.ppm"}}`, at))
	time.Sleep(time.Second)
	if out, err := exec.Command("convert", at+".ppm", "-resize", "640x", "-colors", "32", at+".png").CombinedOutput(); err != nil {
		log.Printf("no screen: %v %s", err, out)
		return ""
	}
	raw, _ := os.ReadFile(at + ".png")
	fmt.Printf("SCREEN %s %s %s\n", v.name, why, base64.StdEncoding.EncodeToString(raw))
	same, _ := exec.Command("identify", "-format", "%#", at+".png").Output()
	return string(same)
}

// ask speaks to the guest agent.
func (v *vm) ask(name string, args any, wait time.Duration) (json.RawMessage, error) {
	c, err := net.DialTimeout("unix", v.qga, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(wait))
	id := time.Now().UnixNano() % 1e9
	if _, err := fmt.Fprintf(c, "\xff{\"execute\":\"guest-sync-delimited\",\"arguments\":{\"id\":%d}}\n", id); err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	for {
		if _, err := r.ReadBytes(0xff); err != nil {
			return nil, err
		}
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if strings.Contains(line, strconv.FormatInt(id, 10)) {
			break
		}
	}
	raw, _ := json.Marshal(map[string]any{"execute": name, "arguments": args})
	if _, err := c.Write(append(raw, '\n')); err != nil {
		return nil, err
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var got struct {
		Return json.RawMessage
		Error  *struct{ Desc string }
	}
	if err := json.Unmarshal(line, &got); err != nil {
		return nil, err
	}
	if got.Error != nil {
		return nil, errors.New(got.Error.Desc)
	}
	return got.Return, nil
}

// up waits for the guest agent.
func (v *vm) up(limit time.Duration) bool {
	began := time.Now()
	last, same := "", 0
	for n := 0; time.Since(began) < limit; n++ {
		select {
		case <-v.gone:
			log.Printf("%s is gone", v.name)
			return false
		default:
		}
		if _, err := v.ask("guest-ping", struct{}{}, 5*time.Second); err == nil {
			log.Printf("%s answers after %s", v.name, time.Since(began).Round(time.Second))
			return true
		}
		if n%60 == 59 {
			v.monitor(`{"execute":"send-key","arguments":{"keys":[{"type":"qcode","data":"shift"}]}}`) // the screen may be asleep
			time.Sleep(3 * time.Second)
			if now := v.screen("waiting"); now == last {
				same++
			} else {
				last, same = now, 0
			}
			if same == 2 { // half an hour
				log.Printf("FROZEN: %s shows the same picture for half an hour, so it is reset", v.name)
				v.monitor(`{"execute":"system_reset"}`)
				last, same = "", 0
			}
		}
		time.Sleep(5 * time.Second)
	}
	v.screen("does not answer")
	return false
}

// ps runs PowerShell as LocalSystem in the machine.
func (v *vm) ps(limit time.Duration, script string) (string, error) {
	var b bytes.Buffer
	for _, u := range utf16.Encode([]rune("$ProgressPreference='SilentlyContinue'; " + script)) {
		_ = binary.Write(&b, binary.LittleEndian, u)
	}
	raw, err := v.ask("guest-exec", map[string]any{"path": "powershell.exe", "arg": []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", base64.StdEncoding.EncodeToString(b.Bytes())}, "capture-output": true}, 2*time.Minute)
	if err != nil {
		return "", err
	}
	var started struct{ PID int }
	must(json.Unmarshal(raw, &started))
	heard := time.Now()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(3 * time.Second) {
		raw, err := v.ask("guest-exec-status", map[string]any{"pid": started.PID}, 30*time.Second)
		if err != nil {
			log.Printf("asking after a program: %v", err)
			if time.Since(heard) > 10*time.Minute {
				v.screen("silent")
				v.monitor(`{"execute":"query-status"}`)
				return "", errors.New("SILENT for ten minutes")
			}
			continue
		}
		heard = time.Now()
		var got struct {
			Exited   bool
			ExitCode int
			Out      []byte `json:"out-data"`
			Err      []byte `json:"err-data"`
		}
		must(json.Unmarshal(raw, &got))
		if got.Exited {
			out := strings.TrimSpace(string(got.Out) + said(string(got.Err)))
			if got.ExitCode != 0 {
				return out, fmt.Errorf("it ended with %d", got.ExitCode)
			}
			return out, nil
		}
	}
	return "", errors.New("it takes too long")
}

var errorLine = regexp.MustCompile(`<S S="(?:Error|Warning)">([^<]*)</S>`)

// said takes the errors out of what PowerShell writes as XML.
func said(s string) string {
	if !strings.Contains(s, "#< CLIXML") {
		return s
	}
	out := ""
	for _, m := range errorLine.FindAllStringSubmatch(s, -1) {
		out += strings.ReplaceAll(html.UnescapeString(m[1]), "_x000D__x000A_", "\n")
	}
	return "\nERRORS: " + out
}

// step runs a script and prints what it says.
func (v *vm) step(limit time.Duration, script string) bool {
	began := time.Now()
	out, err := v.ps(limit, script)
	log.Printf("%s> %s\n%s\n(%s, %v)", v.name, script, out, time.Since(began).Round(time.Second), err)
	return err == nil
}

func (v *vm) off() {
	_, _ = v.ask("guest-shutdown", map[string]any{"mode": "powerdown"}, 5*time.Second)
	select {
	case <-v.gone:
	case <-time.After(10 * time.Minute):
		v.screen("does not stop")
		_ = v.cmd.Process.Kill()
		<-v.gone
	}
}

func (v *vm) restart() bool {
	_, _ = v.ask("guest-shutdown", map[string]any{"mode": "reboot"}, 5*time.Second)
	began := time.Now()
	for time.Since(began) < time.Hour { // until it has gone down, which updates make long
		if _, err := v.ask("guest-ping", struct{}{}, 3*time.Second); err != nil {
			break
		}
		time.Sleep(time.Second)
	}
	log.Printf("%s went down after %s", v.name, time.Since(began).Round(time.Second))
	if !v.up(2 * time.Hour) {
		return false
	}
	v.step(5*time.Minute, booted)
	time.Sleep(3 * time.Minute) // does it restart once more by itself?
	return v.up(2*time.Hour) && v.step(5*time.Minute, booted)
}

// booted says when Windows started, and what Packer's check_registry looks at.
const booted = `"started $((Get-CimInstance Win32_OperatingSystem).LastBootUpTime)"
'RebootPending','PackagesPending','RebootInProgress' | ForEach-Object { "$_ $(Test-Path "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\$_")" }`
