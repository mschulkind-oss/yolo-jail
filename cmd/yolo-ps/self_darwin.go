//go:build darwin

package main

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func commFromBytes(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return strings.TrimSpace(string(b[:i]))
		}
	}
	return strings.TrimSpace(string(b))
}

// darwinSZOMB is SZOMB from <sys/proc.h>.
const darwinSZOMB = 5

//go:linkname syscall_syscall6 syscall.syscall6
func syscall_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

var libc_proc_pidinfo_trampoline_addr uintptr

//go:cgo_import_dynamic libc_proc_pidinfo proc_pidinfo "/usr/lib/libSystem.B.dylib"

// procPidTaskInfo is PROC_PIDTASKINFO from <sys/proc_info.h>.
const procPidTaskInfo = 4

// procTaskInfo is struct proc_taskinfo from <sys/proc_info.h>: six uint64s, then twelve
// int32s, 96 bytes on both darwin architectures.
type procTaskInfo struct {
	VirtualSize   uint64
	ResidentSize  uint64
	TotalUser     uint64
	TotalSystem   uint64
	ThreadsUser   uint64
	ThreadsSystem uint64
	Policy        int32
	Faults        int32
	Pageins       int32
	CowFaults     int32
	MessagesSent  int32
	MessagesRecv  int32
	SyscallsMach  int32
	SyscallsUnix  int32
	Csw           int32
	Threadnum     int32
	Numrunning    int32
	Priority      int32
}

// residentBytes returns pid's resident size in bytes, or false when the kernel refuses
// (another sandbox's process under Seatbelt's `(deny process-info-pidinfo)` + `(allow
// process-info-pidinfo (target same-sandbox))`, an exited process, or a zombie).
func residentBytes(pid int) (int64, bool) {
	var ti procTaskInfo
	size := unsafe.Sizeof(ti)
	r, _, _ := syscall_syscall6(libc_proc_pidinfo_trampoline_addr,
		uintptr(pid), procPidTaskInfo, 0, uintptr(unsafe.Pointer(&ti)), size, 0)
	if int32(r) != int32(size) {
		return 0, false
	}
	return int64(ti.ResidentSize), true
}

func readSelfProcs() ([]selfProc, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, fmt.Errorf("kern.proc.all: %w", err)
	}
	totalMem, _ := unix.SysctlUint64("hw.memsize")
	out := make([]selfProc, 0, len(procs))
	for i := range procs {
		kp := &procs[i]
		pid := int(kp.Proc.P_pid)
		if pid < 0 || kp.Proc.P_stat == darwinSZOMB {
			continue
		}
		rssBytes, sized := residentBytes(pid)
		if !sized {
			// Seatbelt denies process-info-pidinfo for processes outside this sandbox.
			// Skip them so --self reports only same-sandbox processes.
			continue
		}
		out = append(out, selfProc{
			PID:    pid,
			PPID:   int(kp.Eproc.Ppid),
			RSSKiB: bytesToKiB(rssBytes),
			MemPct: calcMemPct(rssBytes, totalMem),
			Comm:   commFromBytes(kp.Proc.P_comm[:]),
		})
	}
	return out, nil
}
