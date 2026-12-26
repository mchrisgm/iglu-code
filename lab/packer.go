//go:build linux

package main

import (
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// packer runs the build steps of windows.pkr.hcl with Packer itself, against the machine
// that is there already in place of one that Proxmox makes.
func packer(cd string) bool {
	raw, err := os.ReadFile("deploy/packer/windows/windows.pkr.hcl")
	must(err)
	text := regexp.MustCompile(`(?ms)^  required_plugins \{.*?^  \}\n`).ReplaceAllString(string(raw), "")
	text = regexp.MustCompile(`(?ms)^source "proxmox-iso" "windows" \{.*?^\}\n`).ReplaceAllString(text, `source "null" "windows" {
  communicator   = "winrm"
  winrm_host     = "127.0.0.1"
  winrm_port     = 15986
  winrm_username = "Administrator"
  winrm_password = var.password
  winrm_use_ssl  = true
  winrm_insecure = true
  winrm_use_ntlm = true
  winrm_timeout  = "3h"
}
`)
	if os.Getenv("PACKER") == "old" { // as it was before check_registry
		text = regexp.MustCompile(`(?m)^ *check_registry .*\n`).ReplaceAllString(text, "")
	}
	text = strings.Replace(text, "source.proxmox-iso.windows", "source.null.windows", 1)
	at, out := filepath.Join(dir, "packer"), filepath.Join(dir, "packer-out")
	must(os.MkdirAll(at, 0o755))
	must(os.MkdirAll(out, 0o755))
	must(os.WriteFile(filepath.Join(at, "windows.pkr.hcl"), []byte(text), 0o644))
	must(os.WriteFile(filepath.Join(at, "enrol.key"), []byte("build-key"), 0o644))
	vars, _ := json.Marshal(map[string]any{
		"proxmox_url": "", "node": "", "pool": "", "storage": "", "bridge": "", "iso_storage": "", "name": "lab", "description": "", "windows_iso": "",
		"windows": map[string]string{"w11": "11", "2k25": "2025", "2k22": "2022"}[os.Getenv("DRIVERS")], "windows_image": os.Getenv("IMAGE"), "windows_language": "en-US",
		"password": secure, "iglu_url": "https://" + host + ":8788", "build_id": "windows-lab-1", "languages": []string{"python"}, "programs": "", "cd_files": []string{cd},
		"enrol_key_file": filepath.Join(at, "enrol.key"), "out": out,
	})
	must(os.WriteFile(filepath.Join(at, "vars.pkrvars.json"), vars, 0o644))
	began := time.Now()
	cmd := exec.Command("packer", "build", "-color=false", "-timestamp-ui", "-var-file="+filepath.Join(at, "vars.pkrvars.json"), at)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "PACKER_LOG=1", "PACKER_LOG_PATH="+filepath.Join(at, "log"), "CHECKPOINT_DISABLE=1")
	err = cmd.Run()
	log.Printf("PACKER in %s: %v\n%s", time.Since(began).Round(time.Second), err, sh("ls", "-l", out))
	said, _ := exec.Command("bash", "-c", `grep -nE 'eboot|estart|RegistryKey|Registry keys|Connected to machine' `+filepath.Join(at, "log")+` | uniq -c -f 4 | tail -200`).CombinedOutput()
	log.Printf("PACKER LOG\n%s", said)
	return err == nil
}
