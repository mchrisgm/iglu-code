//go:build linux

package main

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"
)

// cleaning prints every half minute how a machine is while it is cleaned, and why it
// started again if it did.
func (v *vm) cleaning(ctx context.Context, stop func()) {
	const how = `$os = Get-CimInstance Win32_OperatingSystem; "$([int]($os.LocalDateTime - $os.LastBootUpTime).TotalSeconds)|up since $($os.LastBootUpTime.ToString('HH:mm:ss')), memory free $([int]($os.FreePhysicalMemory/1KB)), to promise $([int]($os.FreeVirtualMemory/1KB)) of $([int]($os.TotalVirtualMemorySize/1KB)) MB, disk free $([int]((Get-Volume -DriveLetter C).SizeRemaining/1MB)) MB, page files $((Get-CimInstance Win32_PageFileUsage).AllocatedBaseSize) MB, $((Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State').ImageState), ` +
		`pending $(Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\PackagesPending') $(Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending'), $((Get-Process sysprep, dism, dismhost, TiWorker, TrustedInstaller, MoUsoCoreWorker, setuphost, windeploy -ErrorAction SilentlyContinue).Name -join ' ')"`
	before := 0
	for ctx.Err() == nil {
		out, err := v.ps(2*time.Minute, how)
		if ctx.Err() != nil {
			return
		}
		log.Printf("CLEANING %s: %s %v", v.name, out, err)
		secs, _, ok := strings.Cut(out, "|")
		now, _ := strconv.Atoi(secs)
		switch {
		case !ok:
			v.screen("silent while cleaned")
		case now >= before:
			before = now
		default:
			log.Printf("RESTARTED %s while it was cleaned", v.name)
			v.screen("restarted")
			v.step(3*time.Minute, `Get-WinEvent -FilterHashtable @{LogName='System'; StartTime=(Get-Date).AddHours(-1)} -MaxEvents 400 | Where-Object { $_.Id -in 12,13,41,109,1001,1074,1076,6005,6006,6008,6011,2004,26,161,162 -or $_.Level -le 2 } | ForEach-Object { "EVENT $($_.TimeCreated.ToString('HH:mm:ss')) $($_.Id) $($_.ProviderName): $(($_.Message -replace '\s+', ' '))" }`)
			v.step(3*time.Minute, `Get-WinEvent -FilterHashtable @{LogName='Application'; StartTime=(Get-Date).AddHours(-1)} -MaxEvents 400 | Where-Object { $_.Level -le 2 } | ForEach-Object { "APP $($_.TimeCreated.ToString('HH:mm:ss')) $($_.Id) $($_.ProviderName): $(($_.Message -replace '\s+', ' '))" }; dir C:\Windows\Minidump, C:\Windows\MEMORY.DMP, C:\Windows\LiveKernelReports -Recurse -ErrorAction SilentlyContinue | ForEach-Object { "DUMP $($_.FullName) $($_.Length)" }; Get-Content C:\Windows\System32\Sysprep\Panther\setupact.log -Tail 60`)
			v.step(time.Minute, state)
			v.step(time.Minute, logs)
			stop()
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
		}
	}
}
