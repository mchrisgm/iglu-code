//go:build linux

// A throwaway rehearsal: Windows Server from Microsoft's own image, the template's build,
// an igloo, a team template of it, and an igloo of that.
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

const host = "10.0.2.2"

type iglu struct {
	mu       sync.Mutex
	deaf     bool
	ca       string
	key      string
	again    bool
	enrolled int
	last     agentapi.EnrolRequest
	creds    agentapi.Credentials
	jobs     []agentapi.JobEvent
}

func must(err error) {
	if err != nil {
		log.Panic(err)
	}
}

func (i *iglu) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	mine := r.Header.Get("Authorization") == "Bearer "+i.creds.Token
	switch path := r.URL.Path; {
	case i.deaf:
		w.WriteHeader(http.StatusServiceUnavailable)
	case path == "/internal/enrol":
		var ask agentapi.EnrolRequest
		_ = json.NewDecoder(r.Body).Decode(&ask)
		if ask.Again && !i.again || !ask.Again && ask.EnrolKey != i.key {
			if !ask.Again {
				log.Printf("enrolment refused: %+v", ask)
			}
			w.WriteHeader(http.StatusForbidden)
			return
		}
		i.enrolled++
		i.last = ask
		i.creds = agentapi.Credentials{Token: fmt.Sprintf("token-%d", i.enrolled), Control: fmt.Sprintf("control-token-of-igloo-%d", i.enrolled)}
		log.Printf("enrolled: %+v", ask)
		_ = json.NewEncoder(w).Encode(i.creds)
	case path == "/internal/servers":
		_ = json.NewEncoder(w).Encode(map[string]any{"addresses": []string{host}})
	case path == "/internal/job-events" && mine:
		var e agentapi.JobEvent
		_ = json.NewDecoder(r.Body).Decode(&e)
		i.jobs = append(i.jobs, e)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func serve() *iglu {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Iglu internal CA (lab)"}, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(240 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	must(err)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "iglu"}, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(240 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP(host)}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	must(err)
	i := &iglu{key: "build-key", ca: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))}
	l, err := tls.Listen("tcp", ":8788", &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: key}}})
	must(err)
	go func() { _ = http.Serve(l, i) }()
	return i
}

// wait waits for the agent to enrol for the nth time, and gives a client of it.
func (i *iglu) wait(v *vm, n int, limit time.Duration) *agentapi.Client {
	began, again := time.Now(), false
	for time.Since(began) < limit {
		if !again && time.Since(began) > limit*3/4 { // as Retry in Iglu does
			again = true
			if _, err := v.ask("guest-ping", struct{}{}, 5*time.Second); err != nil {
				v.screen("tried again")
				log.Printf("TRIED AGAIN: %s does not answer after %s: %v", v.name, time.Since(began).Round(time.Second), err)
				v.monitor(`{"execute":"system_reset"}`)
				began = time.Now()
			}
		}
		i.mu.Lock()
		got, last, creds := i.enrolled, i.last, i.creds
		i.mu.Unlock()
		if got >= n {
			log.Printf("%s enrolled after %s", v.name, time.Since(began).Round(time.Second))
			c := agentapi.NewClient(netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(v.agent)), last.CertSHA256, creds.Control)
			for time.Since(began) < limit {
				if err := c.Heartbeat(context.Background()); err == nil {
					return c
				} else if time.Since(began) > limit-10*time.Second {
					log.Print(err)
				}
				time.Sleep(3 * time.Second)
			}
		}
		time.Sleep(3 * time.Second)
	}
	return nil
}

// job runs PowerShell as the user, and gives what it says.
func (i *iglu) job(c *agentapi.Client, script string) string {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	h := fmt.Sprintf("%x", id)
	u := h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-9" + h[17:20] + "-" + h[20:]
	j := agentapi.JobStart{ID: u, Argv: []string{"powershell", "-NoProfile", "-NonInteractive", "-Command", script}, Workdir: agentapi.JobWork, Env: map[string]string{}, Outputs: []string{}, TimeoutSeconds: 600, MemoryBytes: 2 << 30, KeepLogDays: 30}
	if err := c.StartJob(context.Background(), j); err != nil {
		return "the job did not start: " + err.Error()
	}
	for n := 0; n < 200; n++ {
		time.Sleep(3 * time.Second)
		i.mu.Lock()
		for _, e := range i.jobs {
			if e.Run == u && e.Event == agentapi.JobEnded {
				i.mu.Unlock()
				raw, err := c.JobLog(context.Background(), u)
				log.Printf("the user> %s\n%s\n(%s, %v)", script, raw, e.Result, err)
				return string(raw)
			}
		}
		i.mu.Unlock()
	}
	return "the job does not end"
}

// secure is a password that guests take.
const secure = "Correct-Horse-7-Battery"

// drive makes the cloud-init drive of an igloo, as Proxmox writes it for Windows.
func drive(name, ip, id string) string {
	from := filepath.Join(dir, "ci-"+name)
	must(os.MkdirAll(from+"/openstack/latest", 0o755))
	must(os.MkdirAll(from+"/openstack/content", 0o755))
	write := func(at, text string) { must(os.WriteFile(filepath.Join(from, "openstack", at), []byte(text), 0o644)) }
	write("latest/meta_data.json", `{"uuid":"`+id+`","network_config":{"content_path":"/content/0000"}}`)
	write("content/0000", "auto eth0\niface eth0 inet static\n        address "+ip+"\n        netmask 255.255.255.0\n        gateway 10.0.2.2\n        dns-nameservers 10.0.2.3\n")
	write("latest/user_data", "#cloud-config\nhostname: "+name+"\nmanage_etc_hosts: true\nchpasswd:\n  expire: False\nusers:\n  - default\npackage_upgrade: true\n")
	iso := filepath.Join(dir, name+"-ci.iso")
	sh("genisoimage", "-quiet", "-J", "-r", "-V", "config-2", "-o", iso, from)
	return iso
}

// copies makes a machine from another's disks.
func copies(name, ip string, port int, of *vm, full bool) *vm {
	v := &vm{name: name, ip: ip, agent: 18000 + port, rdp: 13000 + port, disk: filepath.Join(dir, name+".qcow2"), vars: filepath.Join(dir, name+".vars"), tpm: filepath.Join(dir, name+"-tpm")}
	began := time.Now()
	if full {
		sh("qemu-img", "convert", "-O", "qcow2", of.disk, v.disk)
	} else {
		sh("qemu-img", "create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", of.disk, v.disk)
	}
	sh("cp", of.vars, v.vars)
	sh("cp", "-r", of.tpm, v.tpm)
	info, _ := os.Stat(v.disk)
	log.Printf("%s was made in %s, %d MB\n%s", name, time.Since(began).Round(time.Second), info.Size()>>20, sh("df", "-h", dir))
	return v
}

// watch writes down each change in the first ten minutes of a start.
const watch = `$ErrorActionPreference = 'SilentlyContinue'
Add-Type -Namespace L -Name K -MemberDefinition '[DllImport("kernel32.dll")] public static extern bool OOBEComplete(out bool done);'
Add-Content C:\lab-watch.log "$(Get-Date -f HH:mm:ss) ---- a start"
for ($n = 0; $n -lt 600; $n++) {
  $d = $false; $known = [L.K]::OOBEComplete([ref]$d)
  $s = Get-ItemProperty HKLM:\SYSTEM\Setup; $t = Get-ItemProperty HKLM:\SYSTEM\CurrentControlSet\Services\Tcpip\Parameters
  $who = (quser.exe 2>&1 | Select-Object -Skip 1 | ForEach-Object { ("$_" -split ' +')[0..4] -join ' ' }) -join ' | '
  $svc = (Get-Service iglu-agent, cloudbase-init, TermService | ForEach-Object { "$($_.Status)" }) -join ' '
  $line = "oobe over $known $d, setup $($s.OOBEInProgress) $($s.SystemSetupInProgress) $($s.SetupPhase), $env:COMPUTERNAME/$($t.Hostname) next $($t.'NV Hostname'), agent cloudbase rdp $svc, sessions: $who"
  if ($line -ne $last) { Add-Content C:\lab-watch.log "$(Get-Date -f HH:mm:ss) $line"; $last = $line }
  Start-Sleep 1
}`

const watched = `Get-Content C:\lab-watch.log -Tail 60; Get-WinEvent -FilterHashtable @{LogName='System'; Id=12,13,41,109,1074,1076,6005,6006,6008,6011} -MaxEvents 30 | ForEach-Object { "EVENT $($_.TimeCreated.ToString('HH:mm:ss')) $($_.Id) $($_.ProviderName): $(($_.Message -replace '\s+', ' '))" }; ` +
	`Get-Item C:\Windows\Panther\UnattendGC\setupact.log, C:\Windows\Panther\setupact.log -ErrorAction SilentlyContinue | Select-String -Pattern 'computer ?name|reboot|restart' | Select-Object -Last 40 | ForEach-Object { "SETUP $($_.Filename) $($_.Line)" }`

// left searches a whole disk for what should be gone.
func left(disk string, words ...string) (runs [][2]int64) {
	began := time.Now()
	cmd := exec.Command("nbdcopy", "--", "[", "qemu-nbd", "--read-only", "--persistent", "-f", "qcow2", disk, "]", "-")
	cmd.Stderr = os.Stderr
	from, err := cmd.StdoutPipe()
	must(err)
	must(cmd.Start())
	found, first := map[string]int{}, map[string]string{}
	var size int64
	block, keep := make([]byte, 8<<20), 0
	for {
		n, err := io.ReadFull(from, block[keep:])
		have := block[:keep+n]
		for _, w := range words {
			wide := make([]byte, 0, 2*len(w))
			for _, r := range []byte(w) {
				wide = append(wide, r, 0)
			}
			for kind, p := range map[string][]byte{"plain": []byte(w), "wide": wide} {
				for at := 0; ; {
					n := bytes.Index(have[at:], p)
					if n < 0 {
						break
					}
					at += n + len(p)
					found[kind+" "+w]++
					if at := size - int64(keep) + int64(at-len(p)); !strings.HasPrefix(w, secure) { // where it goes on
						if n := len(runs) - 1; n >= 0 && max(at-runs[n][1], runs[n][1]-at) < 200 {
							runs[n][1] = at
						} else {
							runs = append(runs, [2]int64{at, at})
						}
					}
					if len(first[kind+" "+w]) < 600 {
						around := have[max(0, at-len(p)-120):min(len(have), at+60)]
						first[kind+" "+w] += fmt.Sprintf("\n   at %d: %q", size-int64(keep)+int64(at-len(p)), bytes.ReplaceAll(around, []byte{0}, nil))
					}
				}
			}
		}
		size += int64(n)
		if err != nil {
			break
		}
		keep = copy(block, have[len(have)-200:])
	}
	log.Printf("LEFT in %s, %d GB read in %s, %v: %d kinds", filepath.Base(disk), size>>30, time.Since(began).Round(time.Second), cmd.Wait(), len(found))
	for k, n := range found {
		log.Printf("LEFT in %s: %d of %q%s", filepath.Base(disk), n, k, first[k])
	}
	for _, r := range runs[:min(len(runs), 60)] {
		log.Printf("PIECE in %s at %d: %d bytes", filepath.Base(disk), r[0], r[1]-r[0]+30)
	}
	return runs
}

// draft is in the documents that go.
const draft = "the-big-one-costs-4711 the-big"

const logs = `foreach ($f in 'C:\ProgramData\Iglu\state\agent.log','C:\Windows\Panther\setuperr.log','C:\Windows\Panther\UnattendGC\setuperr.log','C:\Windows\System32\Sysprep\Panther\setuperr.log','C:\Program Files\Cloudbase Solutions\Cloudbase-Init\log\cloudbase-init-unattend.log','C:\Program Files\Cloudbase Solutions\Cloudbase-Init\log\cloudbase-init.log') { "== $f"; Get-Content $f -Tail 40 -ErrorAction SilentlyContinue }`

const state = `$cv = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion'; "host $env:COMPUTERNAME, next $((Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Services\Tcpip\Parameters').'NV Hostname'), build $($cv.CurrentBuild).$($cv.UBR)"; (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State').ImageState; ` +
	`Get-LocalUser | ForEach-Object { "$($_.Name) $($_.SID) $($_.Enabled)" }; Get-Service iglu-agent, cloudbase-init, TermService, WSearch | ForEach-Object { "$($_.Name) $($_.Status) $($_.StartType)" }; "resets left $((Get-CimInstance SoftwareLicensingService).RemainingWindowsReArmCount)"; Get-CimInstance SoftwareLicensingProduct -Filter 'PartialProductKey IS NOT NULL' | ForEach-Object { "$($_.Name): app $($_.RemainingAppReArmCount), sku $($_.RemainingSkuReArmCount), status $($_.LicenseStatus), minutes $($_.GracePeriodRemaining)" }; (Get-NetIPAddress -AddressFamily IPv4).IPAddress -join ' '; Get-Volume -DriveLetter C | Format-List Size, SizeRemaining; dir C:\Users | ForEach-Object Name`

func main() {
	log.SetFlags(log.Ltime)
	// The log can only be read once the run has ended.
	time.AfterFunc(330*time.Minute, func() { log.Fatal("out of time") })
	until := time.Now().Add(250 * time.Minute)
	i := serve()
	base := build(i)
	if base == nil {
		os.Exit(1)
	}
	if os.Getenv("STORMBASE") == "pairs" {
		pairs(until, kind{"template warm", base, false}, kind{"template cold", base, true})
		return
	}
	if plan := os.Getenv("STORMBASE"); plan != "" {
		storm("template", base, plan)
		return
	}
	if !igloos(i, base, until) {
		os.Exit(1)
	}
}

func build(i *iglu) *vm {
	cd := filepath.Join(dir, "iglu-cd")
	must(os.MkdirAll(cd, 0o755))
	const scripts = "deploy/packer/windows/"
	for _, from := range []string{scripts + "bootstrap.ps1", scripts + "setup.ps1", scripts + "scan.ps1", scripts + "seal.ps1", scripts + "start-here.html", scripts + "pins.ps1", scripts + "inventory.ps1", scripts + "sysprep.ps1",
		"internal/agent/windows/updates.ps1", "deploy/template/iglu-hooks/pre-commit", "clients/iglu_data/iglu_data.py", "bin/iglu-agent.exe", "bin/iglu-data.exe", "bin/wipe.exe", "bin/clients/iglu.vsix"} {
		sh("cp", from, cd)
	}
	must(os.WriteFile(filepath.Join(cd, "iglu-internal-ca.pem"), []byte(i.ca), 0o644))
	fill := func(name, to string) {
		raw, err := os.ReadFile(scripts + name)
		must(err)
		text := string(raw)
		if a, rest, ok := strings.Cut(text, "%{ for i, letter in [\"D\", \"E\", \"F\", \"G\"] ~}\n"); ok {
			item, tail, _ := strings.Cut(rest, "%{ endfor ~}\n")
			for n, l := range []string{"D", "E", "F", "G"} {
				a += strings.NewReplacer("${i + 1}", fmt.Sprint(n+1), "${letter}", l).Replace(item)
			}
			text = a + tail
		}
		text = strings.NewReplacer("${language}", "en-US", "${password}", secure, "${image}", os.Getenv("IMAGE"), "${drivers}", os.Getenv("DRIVERS")).Replace(text)
		must(os.WriteFile(filepath.Join(cd, to), []byte(text), 0o644))
	}
	fill("autounattend.xml", "Autounattend.xml")
	fill("unattend.xml", "unattend.xml")
	raw, _ := json.Marshal(map[string]any{"iglu_url": "https://" + host + ":8788", "build_id": "windows-lab-1", "languages": []string{"python"}, "programs": ""})
	must(os.WriteFile(filepath.Join(cd, "build.json"), raw, 0o644))
	sh("genisoimage", "-quiet", "-J", "-joliet-long", "-r", "-V", "IGLU", "-o", dir+"/iglu.iso", cd)

	v := &vm{name: "build", ip: "10.0.2.15", agent: 18001, rdp: 13001, disk: dir + "/build.qcow2", vars: dir + "/build.vars", tpm: dir + "/build-tpm"}
	sh("qemu-img", "create", "-q", "-f", "qcow2", v.disk, "64G")
	sh("cp", "/usr/share/OVMF/OVMF_VARS_4M.ms.fd", v.vars)
	must(os.MkdirAll(v.tpm, 0o755))
	// The keys of windows.pkr.hcl, in the time that Packer presses them in.
	keys := func(key string, times int, apart time.Duration) bool {
		v.tpm = dir + "/build-tpm-" + key
		must(os.MkdirAll(v.tpm, 0o755))
		sh("qemu-img", "create", "-q", "-f", "qcow2", v.disk, "64G")
		sh("cp", "/usr/share/OVMF/OVMF_VARS_4M.ms.fd", v.vars)
		v.boot("52:54:00:00:00:01", dir+"/windows.iso", dir+"/virtio.iso", dir+"/iglu.iso")
		time.Sleep(2 * time.Second)
		for n := 0; n < times; n++ {
			v.monitor(`{"execute":"send-key","arguments":{"keys":[{"type":"qcode","data":"` + key + `"}]}}`)
			time.Sleep(apart)
		}
		time.Sleep(20 * time.Second)
		first := v.screen(key)
		time.Sleep(3 * time.Minute)
		moves := v.screen(key+"-later") != first
		log.Printf("KEYS %s: the installer goes on: %t", key, moves)
		return moves
	}
	if kinds := os.Getenv("VARIANTS"); kinds != "" {
		for _, kind := range strings.Split(kinds, " ") {
			v.flags = kind
			if kind == "lab" {
				v.flags = "v2"
			}
			did := "no key"
			if keys("ret", 25, time.Second) {
				did = "the installer does not end"
				if v.up(30 * time.Minute) {
					did = "installed"
					for n := 1; n <= 4; n++ {
						_, _ = v.ask("guest-shutdown", map[string]any{"mode": "reboot"}, 5*time.Second)
						time.Sleep(30 * time.Second)
						if v.up(9 * time.Minute) {
							did += fmt.Sprintf(", restart %d", n)
							time.Sleep(20 * time.Second)
						} else {
							did += fmt.Sprintf(", STUCK at restart %d", n)
							break
						}
					}
				}
			}
			log.Printf("VARIANT %s: %s", kind, did)
			v.kill()
		}
		os.Exit(0)
	}
	// Every second, the space bar led to the boot menu, which waits for ever.
	if !keys("ret", 25, time.Second) {
		v.monitor(`{"execute":"quit"}`)
		<-v.gone
		if !keys("ret", 15, 2*time.Second) {
			return nil
		}
	}
	if !v.up(90 * time.Minute) {
		return nil
	}
	if os.Getenv("ONLY") == "wipe" {
		wipes(v)
		os.Exit(0)
	}
	v.step(time.Minute, state)
	if os.Getenv("PACKER") != "" {
		if !packer(cd) {
			v.screen("packer")
			v.step(time.Minute, logs)
			return nil
		}
		v.step(time.Minute, state)
		v.off()
		return v
	}
	const at = `& ((Get-Volume -FileSystemLabel IGLU).DriveLetter + ':\%s')`
	if !v.step(60*time.Minute, fmt.Sprintf(at, "setup.ps1")) {
		v.step(time.Minute, logs)
		return nil
	}
	if !v.restart() {
		return nil
	}
	if os.Getenv("UPDATES") != "" {
		for range 2 { // as windows.pkr.hcl does
			if !v.step(120*time.Minute, fmt.Sprintf(at, "updates.ps1")) || !v.restart() {
				return nil
			}
		}
	}
	v.step(30*time.Minute, fmt.Sprintf(at, "scan.ps1")+`; (Get-Item C:\iglu-build\*.json) | ForEach-Object { "$($_.Name) $($_.Length)" }`)
	v.step(time.Minute, `Set-Content C:\iglu-build\enrol.key build-key`)
	v.step(time.Minute, `Set-Content C:\lab-watch.ps1 @'
`+watch+`
'@
Register-ScheduledTask lab-watch -Force -User SYSTEM -RunLevel Highest -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings (New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries) -Action (New-ScheduledTaskAction -Execute powershell.exe -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\lab-watch.ps1') | Out-Null`)
	if !v.step(60*time.Minute, fmt.Sprintf(at, "seal.ps1")) {
		v.step(time.Minute, logs)
		return nil
	}
	v.step(time.Minute, state)
	v.off()
	return v
}

// owners asks a reader of NTFS on Linux which file each piece is in, and how many pieces the list of files is in.
func owners(disk string, pieces [][2]int64) {
	raw := dir + "/look.raw"
	sh("qemu-img", "convert", "-f", "qcow2", "-O", "raw", "-S", "4k", disk, raw)
	script := `L=$(sudo losetup -P -r --show -f ` + raw + `)
C=/dev/$(lsblk -bnro NAME,SIZE,TYPE $L | awk '$3=="part"' | sort -k2 -n | tail -1 | cut -d' ' -f1)
FROM=$(( $(cat /sys/class/block/$(basename $C)/start) * 512 ))
echo "$C from $FROM"
sudo ntfsinfo -f -m $C | grep -i -E 'cluster|MFT|version|state|flags'
echo "the list of files is in $(sudo ntfscluster -f -I 0 $C 2>/dev/null | grep -cE '^ +[0-9]+ +[0-9]+ +[0-9]+') pieces"; sudo ntfscluster -f -I 0 $C 2>&1 | head -12; sudo ntfscluster -f -I 0 $C 2>&1 | tail -4
`
	for _, r := range pieces[:min(len(pieces), 12)] {
		script += fmt.Sprintf("echo \"OWNER of %d:\"; sudo ntfscluster -f -c $(( (%d - FROM) / 4096 )) $C 2>&1 | grep -v 'is an extent' | tail -3\n", r[0], r[0])
	}
	script += `for d in /Windows/System32/drivers /Windows/System32/config /Windows/System32 /Windows/Boot/EFI /Windows/System32/Boot /Windows/INF /Windows/apppatch /Windows/Fonts; do
  echo "LAST in $d: $(sudo ntfsls -f -i -p $d $C 2>/dev/null | sort -n | tail -6 | tr -s ' \n' ' ')"
done
`
	script += "sudo losetup -d $L\n"
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	log.Printf("LOOKED %v\n%s", err, out)
	_ = os.Remove(raw)
}

// wipes overwrites the free space a few times, and looks what is left and whether Windows still starts.
func wipes(v *vm) {
	const at = `& ((Get-Volume -FileSystemLabel IGLU).DriveLetter + ':\wipe.exe') %s 2>&1; "wiped $LASTEXITCODE"; `
	const show = `fsutil.exe storagereserve query C:; fsutil.exe volume diskfree C:; fsutil.exe fsinfo ntfsinfo C: | Select-String 'Mft|Reserved'; $e = @(fsutil.exe file queryextents 'C:\$MFT'); "the list of files is in $($e.Count) pieces"; $e[0..5]; $e[-3..-1]; @(defrag.exe C: /A /V) -match 'MFT|fragments'; `
	const files = `mkdir C:\docs | Out-Null; 1..300 | ForEach-Object { [IO.File]::WriteAllText("C:\docs\$_.txt", 'the-big-one-costs-4711 ' * 200000) }; Write-VolumeCache C; Remove-Item -Recurse -Force C:\docs; `
	v.step(10*time.Minute, `mkdir C:\ProgramData\Iglu\state -Force | Out-Null; `+show)
	v.step(5*time.Minute, `Get-WindowsReservedStorageState | Format-List *; "asked $?"`)
	if os.Getenv("RESERVE") == "off" {
		v.step(5*time.Minute, `Set-WindowsReservedStorageState -State Disabled; "disabled $?"; Get-WindowsReservedStorageState | Format-List *`)
	}
	for n := 1; n <= 2; n++ {
		v.step(10*time.Minute, files)
		v.step(30*time.Minute, fmt.Sprintf(at, os.Getenv("WIPE"))+show)
		v.off()
		pieces := left(v.disk, draft)
		owners(v.disk, pieces)
		v.boot("52:54:00:00:00:01", dir+"/windows.iso", dir+"/virtio.iso", dir+"/iglu.iso")
		starts := v.up(8 * time.Minute)
		log.Printf("EXPERIMENT %d: %d pieces left, Windows starts: %t", n, len(pieces), starts)
		if !starts {
			return
		}

	}
	v.off()
}

// starts counts how often Windows starts from the same disk, each time as a new igloo.
func (i *iglu) starts(name string, of *vm) {
	times, _ := strconv.Atoi(os.Getenv("STARTS"))
	deaf := func(is bool) { i.mu.Lock(); i.deaf = is; i.mu.Unlock() }
	deaf(true)
	defer deaf(false)
	good := 0
	for n := 1; n <= times; n++ {
		v := copies("start", "10.0.2.40", 40, of, false)
		boot := func() bool {
			v.boot("52:54:00:00:00:40", drive("iglu-start-1", v.ip, "11111111-0000-4000-8000-000000000040"))
			if !v.up(6 * time.Minute) {
				return false
			}
			time.Sleep(100 * time.Second) // it restarts by itself
			return v.up(3 * time.Minute)
		}
		if boot() {
			good++
		} else {
			_ = v.cmd.Process.Kill()
			<-v.gone
			log.Printf("START %d of the %s failed; the same disk starts again: %t", n, name, boot())
		}
		_ = v.cmd.Process.Kill()
		<-v.gone
		_ = os.Remove(v.disk)
		_ = os.RemoveAll(v.tpm)
	}
	log.Printf("STARTS of the %s: %d of %d", name, good, times)
}

func igloos(i *iglu, base *vm, until time.Time) bool {
	ctx := context.Background()

	// An igloo from the template.
	one := copies("one", "10.0.2.21", 21, base, false)
	one.boot("52:54:00:00:00:21", drive("iglu-emil-1", one.ip, "11111111-0000-4000-8000-000000000001"))
	c := i.wait(one, 1, 20*time.Minute)
	if c == nil {
		one.screen("not enrolled")
		one.step(2*time.Minute, watched)
		one.step(time.Minute, state)
		one.step(time.Minute, logs)
		return false
	}
	one.screen("enrolled")
	_, err := c.SetDesktop(ctx, agentapi.Desktop{Password: secure + "1"})
	log.Printf("desktop: %v", err)
	if err != nil {
		one.step(time.Minute, logs)
		return false
	}
	first := signIn(one, secure+"1", 3*time.Minute)
	one.step(time.Minute, `Resolve-DnsName example.com -Type A | Select-Object -First 1 | ForEach-Object IPAddress; (Test-NetConnection example.com -Port 443 -WarningAction SilentlyContinue).TcpTestSucceeded; (Get-NetConnectionProfile).IPv4Connectivity`)
	one.screen("signed in")
	one.step(time.Minute, state)
	one.step(2*time.Minute, watched)
	if !first {
		time.Sleep(time.Minute)
		log.Printf("the second try: %t", signIn(one, secure+"1", 2*time.Minute))
		one.step(2*time.Minute, watched)
	}
	_, err = c.SetDesktop(ctx, agentapi.Desktop{Password: secure + "1"}) // had it started again
	log.Printf("desktop again: %v", err)
	internet(true)                                                                                                                                            // an igloo gets packages from Iglu's proxy, which isn't here
	one.step(time.Minute, `wevtutil.exe cl 'Windows PowerShell'; Get-Item 'C:\Windows\System32\winevt\Logs\Windows PowerShell.evtx' | ForEach-Object Length`) // what follows is in its first 64 KB
	i.job(c, `whoami /user; python -m pip install --user cowsay 2>&1 | Select-Object -Last 2; $t = "$env:LOCALAPPDATA\Programs\quote"; mkdir $t | Out-Null; Set-Content $t\quote.cmd '@echo quoted'; setx PATH "$t"; setx QUOTES_KEY hush-4711`)
	internet(false)
	i.job(c, `Set-Content kept.txt kept; Set-Content $HOME\Documents\small.txt 'the-small-one-costs-42'; Set-Content $HOME\Documents\drafts.txt ('the-big-one-costs-4711 ' * 200000); 1..60 | ForEach-Object { [IO.File]::WriteAllText("$HOME\Documents\more-$_.txt", 'the-big-one-costs-4711 ' * 200000) }; mkdir $env:APPDATA\Quotes | Out-Null; Set-Content $env:APPDATA\Quotes\token.txt 'hush-token-1234'; `+
		`git init -q app; cd app; git config user.name A; git config user.email a@firm.example; Set-Content a.txt a; git add .; git commit -q -m first; git remote add origin https://git.firm.example/x.git; git log --oneline; Add-AppxPackage -Register -DisableDevelopmentMode (Get-ChildItem 'C:\Windows\SystemApps\*\AppxManifest.xml' | Select-Object -First 1); (Get-AppxPackage | Measure-Object).Count`)
	one.step(2*time.Minute, `Get-AppxPackage -AllUsers | Where-Object { -not $_.NonRemovable -and -not $_.IsFramework } | ForEach-Object Name; Write-VolumeCache C`)
	_ = c.Sync(ctx)
	one.off()
	left(one.disk, "the-small-one-costs-42", draft, "hush-token-1234", "hush-4711", secure, secure+"1")

	// Its copy is cleaned.
	two := copies("two", "10.0.2.22", 22, one, true)
	i.mu.Lock()
	i.again = true
	i.mu.Unlock()
	two.boot("52:54:00:00:00:22", drive("iglu-quotes", two.ip, "11111111-0000-4000-8000-000000000002"))
	if c = i.wait(two, 2, 20*time.Minute); c == nil {
		two.screen("not enrolled")
		two.step(time.Minute, state)
		two.step(time.Minute, logs)
		return false
	}
	i.mu.Lock()
	i.again = false
	mac := i.last.MAC
	i.mu.Unlock()
	two.step(time.Minute, state)
	two.step(time.Minute, `Optimize-Volume -DriveLetter C -ReTrim -Verbose; "trimmed $?"; fsutil.exe behavior query DisableDeleteNotify; Get-PhysicalDisk | Format-List *`)
	// Only an evaluation copy needs this: its activation can be reset a few times, others' 1001 times.
	two.step(time.Minute, `reg.exe add "HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\SoftwareProtectionPlatform" /v SkipRearm /t REG_DWORD /d 1 /f; $f = 'C:\Program Files\Iglu\publish\unattend.xml'; $x = Get-Content -Raw $f; Set-ItemProperty $f IsReadOnly $false; `+
		`Set-Content -Encoding UTF8 $f ($x -replace '<settings pass="generalize">', '<settings pass="generalize"><component name="Microsoft-Windows-Security-SPP" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS"><SkipRearm>1</SkipRearm></component>'); (Get-Content -Raw $f).Length - $x.Length`)
	const key = "team-key-team-key-team-key-team-key-team-key"
	began := time.Now()
	watching, stop := context.WithCancel(ctx)
	told := make(chan struct{})
	go func() { two.cleaning(watching, stop); close(told) }()
	report, err := c.Sanitise(watching, agentapi.SanitiseRequest{MAC: mac, KeepWork: true, BuildID: "team-quotes-1", EnrolKey: key, CA: i.ca})
	log.Printf("CLEANED in %s: %v\n%+v", time.Since(began).Round(time.Second), err, report.Items)
	if err != nil {
		select {
		case <-told:
		case <-time.After(15 * time.Minute):
		}
	}
	stop()
	<-told
	if report.Contents != nil {
		log.Printf("%d programs, %d Python packages, %d bytes of parts", len(report.Contents.Programs), len(report.Contents.Pip), len(report.Contents.SBOM))
	}
	two.step(time.Minute, state)
	two.step(time.Minute, logs)
	if err != nil {
		two.screen("not cleaned")
		if !errors.Is(err, io.EOF) {
			return false
		}
	}
	two.off()

	// The template, and a colleague's igloo from it.
	three := copies("three", "10.0.2.23", 23, two, true)
	pieces := left(three.disk, "the-small-one-costs-42", draft, "hush-token-1234", "hush-4711", secure, secure+"1")
	owners(three.disk, pieces)
	if os.Getenv("STORM") == "pairs" {
		pairs(until, kind{"template warm", base, false}, kind{"team template warm", three, false}, kind{"template cold", base, true}, kind{"team template cold", three, true})
		return true
	}
	if plan := os.Getenv("STORM"); plan != "" {
		storm("team template", three, plan)
		return true
	}
	i.starts("team template", three)
	i.mu.Lock()
	i.key = key
	i.mu.Unlock()
	three.boot("52:54:00:00:00:23", drive("iglu-bob-1", three.ip, "11111111-0000-4000-8000-000000000003"))
	if c = i.wait(three, 3, 20*time.Minute); c == nil {
		select {
		case <-three.gone: // it has turned itself off
			three.boot("52:54:00:00:00:23", drive("iglu-bob-1", three.ip, "11111111-0000-4000-8000-000000000003"))
			three.up(10 * time.Minute)
			three.step(2*time.Minute, watched)
		default:
			three.screen("not enrolled")
			_ = three.cmd.Process.Kill()
			<-three.gone
			three.boot("52:54:00:00:00:23", drive("iglu-bob-1", three.ip, "11111111-0000-4000-8000-000000000003"))
			log.Printf("the same disk starts again: %t", three.up(10*time.Minute))
		}
		three.step(time.Minute, state)
		three.step(time.Minute, logs)
		return false
	}
	three.step(time.Minute, state)
	asked := `$from = (Get-Partition -DriveLetter C).Offset; "C: starts at $from"`
	for _, r := range pieces[:min(len(pieces), 40)] {
		asked += fmt.Sprintf(`; "OWNER of %d: $(fsutil volume querycluster C: ([math]::Floor((%d - $from) / 4096)))"`, r[0], r[0])
	}
	three.step(3*time.Minute, asked)
	_, err = c.SetDesktop(ctx, agentapi.Desktop{Password: secure + "2"})
	log.Printf("desktop: %v", err)
	signIn(three, secure+"2", 2*time.Minute)
	three.screen("signed in")
	three.step(2*time.Minute, watched)
	got := i.job(c, `whoami /user; quote; python -c "import cowsay; print('cowsay is there')"; Get-Content kept.txt; Set-Content kept.txt mine; Get-Content kept.txt; "key $($env:QUOTES_KEY)."; git -C app log --format=%s; "remotes $(git -C app remote)."; (Get-Acl app).Owner; Get-ChildItem $HOME\Documents -Recurse -File; Test-Path $env:APPDATA\Quotes`)
	three.step(time.Minute, logs)
	ok := true
	for _, want := range []string{"quoted", "cowsay is there", "kept", "mine", "key .", "first", "remotes .", "False"} {
		if !strings.Contains(got, want) {
			ok = false
			log.Printf("MISSING %q", want)
		}
	}
	three.off()

	// A duplicate, which nobody cleans.
	four := copies("four", "10.0.2.24", 24, one, false)
	i.mu.Lock()
	i.key = "build-key"
	i.mu.Unlock()
	four.boot("52:54:00:00:00:24", drive("iglu-emil-2", four.ip, "11111111-0000-4000-8000-000000000004"))
	if c = i.wait(four, 4, 20*time.Minute); c == nil {
		four.step(time.Minute, state)
		four.step(time.Minute, logs)
		return false
	}
	_, err = c.SetDesktop(ctx, agentapi.Desktop{Password: secure + "4"})
	log.Printf("desktop: %v", err)
	log.Printf("the job in the duplicate: %s", i.job(c, `whoami; quote; Get-Content kept.txt`))
	four.step(time.Minute, state)
	four.restart()
	four.step(time.Minute, state)
	four.step(time.Minute, logs)
	log.Printf("THE WHOLE WAY: %t", ok)
	return ok
}

// signIn opens the desktop with a real remote desktop client for a while.
func signIn(v *vm, password string, long time.Duration) bool {
	var out bytes.Buffer
	// "timeout" ends the client itself: ending only its wrapper left the client running with our pipe open.
	c := exec.Command("timeout", "-k", "5", strconv.Itoa(int(long.Seconds())), os.Getenv("RDP"), fmt.Sprintf("/v:127.0.0.1:%d", v.rdp), "/u:iglu", "/p:"+password, "/cert:ignore", "/w:1024", "/h:768")
	c.Env = append(os.Environ(), "DISPLAY=:99")
	c.Stdout, c.Stderr, c.WaitDelay = &out, &out, 10*time.Second
	must(c.Start())
	time.Sleep(long - 30*time.Second)
	at := filepath.Join(dir, v.name, "desktop.png")
	if said, err := exec.Command("import", "-display", ":99", "-window", "root", "-resize", "640x", "-colors", "64", at).CombinedOutput(); err != nil {
		log.Printf("no desktop: %v %s", err, said)
	} else {
		raw, _ := os.ReadFile(at)
		fmt.Printf("SCREEN %s desktop %s\n", v.name, base64.StdEncoding.EncodeToString(raw))
	}
	v.step(time.Minute, `query user; dir C:\Users\iglu | ForEach-Object Name`)
	err := c.Wait()
	s := out.String()
	log.Printf("the desktop client: %v\n%s", err, s[max(0, len(s)-1500):])
	return c.ProcessState.ExitCode() == 124 // it stayed until "timeout" ended it
}
