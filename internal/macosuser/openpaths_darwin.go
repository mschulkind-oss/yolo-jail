//go:build darwin

package macosuser

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"unsafe"
)

// openpaths_darwin.go reads which paths a process of yours has in use — its cwd, its executable
// and its open files — through libproc, with no process started (no lsof), reached as
// proctable_darwin.go reaches proc_pidinfo.

var (
	libc_proc_pidfdinfo_trampoline_addr uintptr
	libc_proc_pidpath_trampoline_addr   uintptr
)

//go:cgo_import_dynamic libc_proc_pidfdinfo proc_pidfdinfo "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_proc_pidpath proc_pidpath "/usr/lib/libSystem.B.dylib"

// The flavors and layouts of <sys/proc_info.h>. A struct vnode_info_path is a 152-byte
// vnode_info followed by a MAXPATHLEN path; a proc_vnodepathinfo is two of them (cwd, then root
// directory), and a vnode_fdinfowithpath is a 24-byte proc_fileinfo followed by one.
const (
	procPidListFDs       = 1
	procPidVnodePathInfo = 9
	procPidFDVnodePath   = 2
	proxFDTypeVnode      = 1

	maxPathLen       = 1024
	vnodeInfoSize    = 152
	vnodePathSize    = vnodeInfoSize + maxPathLen
	procFDInfoSize   = 8
	procFileInfoSize = 24
)

// openPaths is every path pid has in use that the kernel will name. One it will not (the process
// exited, or is protected) is simply absent.
func openPaths(pid int) []string {
	var out []string
	add := func(b []byte) {
		if i := bytes.IndexByte(b, 0); i > 0 {
			out = append(out, string(b[:i]))
		}
	}

	exe := make([]byte, 4*maxPathLen)
	r, _, _ := syscall_syscall6(libc_proc_pidpath_trampoline_addr,
		uintptr(pid), uintptr(unsafe.Pointer(&exe[0])), uintptr(len(exe)), 0, 0, 0)
	runtime.KeepAlive(exe)
	if int32(r) > 0 {
		add(exe)
	}

	dirs := make([]byte, 2*vnodePathSize)
	if pidInfo(pid, procPidVnodePathInfo, dirs) == len(dirs) {
		add(dirs[vnodeInfoSize:vnodePathSize])
	}

	// A nil buffer asks for the size; the slack covers descriptors opened in between.
	size := pidInfo(pid, procPidListFDs, nil)
	if size <= 0 {
		return out
	}
	fds := make([]byte, size+32*procFDInfoSize)
	n := pidInfo(pid, procPidListFDs, fds)
	file := make([]byte, procFileInfoSize+vnodePathSize)
	for off := 0; off+procFDInfoSize <= n; off += procFDInfoSize {
		if binary.LittleEndian.Uint32(fds[off+4:]) != proxFDTypeVnode {
			continue
		}
		fd := int32(binary.LittleEndian.Uint32(fds[off:]))
		r, _, _ := syscall_syscall6(libc_proc_pidfdinfo_trampoline_addr,
			uintptr(pid), uintptr(fd), procPidFDVnodePath,
			uintptr(unsafe.Pointer(&file[0])), uintptr(len(file)), 0)
		runtime.KeepAlive(file)
		if int(int32(r)) == len(file) {
			add(file[procFileInfoSize+vnodeInfoSize:])
		}
	}
	return out
}

// pidInfo is proc_pidinfo(pid, flavor, 0, buf): the bytes it wrote, or for a nil buf the bytes
// it would need; 0 or less when the kernel would not say.
func pidInfo(pid, flavor int, buf []byte) int {
	var p unsafe.Pointer
	if len(buf) > 0 {
		p = unsafe.Pointer(&buf[0])
	}
	r, _, _ := syscall_syscall6(libc_proc_pidinfo_trampoline_addr,
		uintptr(pid), uintptr(flavor), 0, uintptr(p), uintptr(len(buf)), 0)
	runtime.KeepAlive(buf)
	return int(int32(r))
}
