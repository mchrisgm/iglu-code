package agent

import (
	"net/netip"
	"runtime"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	iphlpapi = windows.NewLazySystemDLL("iphlpapi.dll")

	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
	procGetExtendedTCPTable  = iphlpapi.NewProc("GetExtendedTcpTable")
)

// memoryStatus is MEMORYSTATUSEX.
type memoryStatus struct {
	length, load                                                  uint32
	totalPhys, availPhys, totalPage, availPage, totalV, availV, x uint64
}

// diskPerformance is DISK_PERFORMANCE.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ns-winioctl-disk_performance
type diskPerformance struct {
	bytesRead, bytesWritten, readTime, writeTime, idleTime int64
	readCount, writeCount, queueDepth, splitCount          uint32
	queryTime                                              int64
	storageDeviceNumber                                    uint32
	storageManagerName                                     [8]uint16
}

// ticks100 is a FILETIME that holds a length of time, in units of 100 ns.
func ticks100(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }

// readUsage reads what Windows counts for the whole machine.
func (s *Server) readUsage() usage {
	u := usage{at: s.Now(), cores: float64(runtime.NumCPU())}
	var idle, kernel, user windows.Filetime // kernel includes idle
	if r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); r != 0 {
		u.cpuMicros = (ticks100(kernel) + ticks100(user) - ticks100(idle)) / 10
	}
	m := memoryStatus{length: uint32(unsafe.Sizeof(memoryStatus{}))}
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r != 0 {
		u.memoryMax, u.memory = m.totalPhys, m.totalPhys-min(m.availPhys, m.totalPhys)
	}
	var table *windows.MibIfTable2
	if windows.GetIfTable2Ex(windows.MibIfTableNormal, &table) == nil {
		for i := range unsafe.Slice(&table.Table[0], table.NumEntries) {
			row := &unsafe.Slice(&table.Table[0], table.NumEntries)[i]
			// Only network cards: Windows lists each of its filters on them as well.
			if row.InterfaceAndOperStatusFlags&1 != 0 {
				u.netIn += row.InOctets
				u.netOut += row.OutOctets
			}
		}
		windows.FreeMibTable(unsafe.Pointer(table))
	}
	for i := 0; ; i++ {
		name, _ := windows.UTF16PtrFromString(`\\.\PhysicalDrive` + strconv.Itoa(i))
		h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			return u
		}
		const ioctlDiskPerformance = 0x70020
		var p diskPerformance
		var n uint32
		if windows.DeviceIoControl(h, ioctlDiskPerformance, nil, 0, (*byte)(unsafe.Pointer(&p)), uint32(unsafe.Sizeof(p)), &n, nil) == nil {
			u.diskRead += uint64(p.bytesRead)     //nolint:gosec // counters are never negative
			u.diskWrite += uint64(p.bytesWritten) //nolint:gosec // counters are never negative
		}
		_ = windows.CloseHandle(h)
	}
}

// eachProcess calls fn with every process and the name of its program.
func eachProcess(fn func(pid int, name string)) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		fn(int(e.ProcessID), windows.UTF16ToString(e.ExeFile[:]))
	}
}

func (s *Server) procTimes() map[int]procTime {
	out := map[int]procTime{}
	eachProcess(func(pid int, _ string) {
		if pid == 0 { // what the processors do when they do nothing
			return
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // from Windows' own list
		if err != nil {
			return
		}
		defer func() { _ = windows.CloseHandle(h) }()
		var t procTime
		var made, ended, kernel, user windows.Filetime
		if windows.GetProcessTimes(h, &made, &ended, &kernel, &user) == nil {
			t.cpu = time.Duration((ticks100(kernel) + ticks100(user)) * 100) //nolint:gosec // far below 292 years
		}
		var mem struct {
			size, faults uint32
			peak, now    uintptr
			_            [6]uintptr
		}
		mem.size = uint32(unsafe.Sizeof(mem))
		if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.size)); r != 0 {
			t.memory = uint64(mem.now)
		}
		var token windows.Token
		if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) == nil {
			if who, err := token.GetTokenUser(); err == nil {
				t.uid = who.User.Sid.String()
			}
			_ = token.Close()
		}
		out[pid] = t
	})
	return out
}

// commandOf gives the program's name alone: the arguments are in the other
// process's own memory, which the agent does not read.
func (s *Server) commandOf(pid int) (raw []byte, name string) {
	eachProcess(func(p int, n string) {
		if p == pid {
			raw, name = []byte(n), n
		}
	})
	return raw, name
}

// Source: https://learn.microsoft.com/en-us/windows/win32/api/iphlpapi/nf-iphlpapi-getextendedtcptable
func (s *Server) listening() []agentapi.Listener {
	names := map[uint32]string{}
	eachProcess(func(pid int, name string) { names[uint32(pid)] = name }) //nolint:gosec // from Windows' own list
	var out []agentapi.Listener
	add := func(a netip.Addr, port, pid uint32) {
		out = append(out, agentapi.Listener{
			Port:    int(port&0xff)<<8 | int(port>>8&0xff), // in network order
			Address: a.Unmap().String(), PID: int(pid), Process: names[pid],
		})
	}
	const ownerPIDListener = 3
	table := func(family uint32) []byte {
		size := uint32(64 << 10)
		for range 5 { // it may grow between two calls
			b := make([]byte, size)
			r, _, _ := procGetExtendedTCPTable.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), ownerPIDListener, 0)
			if r == 0 {
				return b
			}
			if windows.Errno(r) != windows.ERROR_INSUFFICIENT_BUFFER {
				break
			}
		}
		return make([]byte, 4)
	}
	// MIB_TCPROW_OWNER_PID and MIB_TCP6ROW_OWNER_PID, after a count.
	type row4 struct {
		_    uint32
		addr [4]byte
		port uint32
		_, _ uint32
		pid  uint32
	}
	type row6 struct {
		addr    [16]byte
		_       uint32
		port    uint32
		_       [16]byte
		_, _, _ uint32
		pid     uint32
	}
	b := table(windows.AF_INET)
	n := *(*uint32)(unsafe.Pointer(&b[0]))
	for i := range uintptr(n) {
		r := (*row4)(unsafe.Pointer(&b[4+i*unsafe.Sizeof(row4{})]))
		add(netip.AddrFrom4(r.addr), r.port, r.pid)
	}
	b = table(windows.AF_INET6)
	n = *(*uint32)(unsafe.Pointer(&b[0]))
	for i := range uintptr(n) {
		r := (*row6)(unsafe.Pointer(&b[4+i*unsafe.Sizeof(row6{})]))
		add(netip.AddrFrom16(r.addr), r.port, r.pid)
	}
	return out
}
