package run

// runmount provides the mount-argv builders for `yolo run` — the
// read-only-rootfs scratch mounts and the nested-jail bind-mountpoint
// dereference.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

// HighRAMTmpfsThresholdBytes is the host RAM floor (64 GiB) at or above which
// unset or "auto" `ephemeral_storage` defaults to RAM-backed tmpfs on Linux.
// Below this threshold, on non-Linux hosts, or when host RAM cannot be read,
// "auto" falls back to "volume".
const HighRAMTmpfsThresholdBytes uint64 = 64 << 30

const (
	minTmpfsScratchBytes       int64 = 2 << 30   // 2 GiB
	maxTmpfsScratchBytes       int64 = 16 << 30  // 16 GiB
	minCappedTmpfsScratchBytes int64 = 512 << 20 // 512 MiB
)

// ResolveEphemeralStorage resolves a configured `ephemeral_storage` mode
// ("volume", "tmpfs", "auto", or "") to the concrete backing ("volume" or "tmpfs").
// When mode is "" or "auto", Linux hosts with >= HighRAMTmpfsThresholdBytes RAM
// default to "tmpfs"; low-RAM hosts, non-Linux hosts (isMacOS=true), and hosts
// whose RAM is unknown (totalRAMBytes=0) fall back gracefully to "volume".
func ResolveEphemeralStorage(mode string, isMacOS bool, totalRAMBytes uint64) string {
	switch mode {
	case "volume":
		return "volume"
	case "tmpfs":
		return "tmpfs"
	default:
		if !isMacOS && totalRAMBytes >= HighRAMTmpfsThresholdBytes {
			return "tmpfs"
		}
		return "volume"
	}
}

// hostTotalRAMBytes returns the Linux host's MemTotal in bytes from /proc/meminfo,
// or 0 on non-Linux hosts or if /proc/meminfo cannot be read or parsed.
func hostTotalRAMBytes() uint64 {
	if goruntime.GOOS != "linux" {
		return 0
	}
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	return parseMeminfoTotalBytes(data)
}

func parseMeminfoTotalBytes(data []byte) uint64 {
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

// DefaultTmpfsScratchSizeBytes computes a bounded per-mount tmpfs size cap from host
// RAM and an optional container memory limit (resources.memory, 0 if unset).
// Returns 0 when totalRAMBytes is 0 (unknown), omitting any explicit size= option.
// Otherwise targets 1/16 of host RAM clamped to [2 GiB, 16 GiB], and if
// containerMemoryBytes > 0 caps at max(containerMemoryBytes/2, 512 MiB).
func DefaultTmpfsScratchSizeBytes(totalRAMBytes uint64, containerMemoryBytes int64) int64 {
	if totalRAMBytes == 0 {
		return 0
	}
	sz := int64(totalRAMBytes / 16)
	if sz < minTmpfsScratchBytes {
		sz = minTmpfsScratchBytes
	}
	if sz > maxTmpfsScratchBytes {
		sz = maxTmpfsScratchBytes
	}
	if containerMemoryBytes > 0 {
		capBytes := containerMemoryBytes / 2
		if capBytes < minCappedTmpfsScratchBytes {
			capBytes = minCappedTmpfsScratchBytes
		}
		if sz > capBytes {
			sz = capBytes
		}
	}
	return sz
}

// parseByteSizeForTmpfs parses a config memory/size string (e.g. "8g", "512m", "1024k", "1048576b")
// into bytes. Returns 0 if empty or invalid.
func parseByteSizeForTmpfs(raw string) int64 {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0
	}
	var mult int64 = 1
	last := s[len(s)-1]
	if last < '0' || last > '9' {
		s = s[:len(s)-1]
		switch last {
		case 'b':
			mult = 1
		case 'k':
			mult = 1 << 10
		case 'm':
			mult = 1 << 20
		case 'g':
			mult = 1 << 30
		default:
			return 0
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n * mult
}

func formatTmpfsSize(sizeBytes int64) string {
	const (
		gib = int64(1) << 30
		mib = int64(1) << 20
		kib = int64(1) << 10
	)
	switch {
	case sizeBytes >= gib && sizeBytes%gib == 0:
		return fmt.Sprintf("%dg", sizeBytes/gib)
	case sizeBytes >= mib:
		return fmt.Sprintf("%dm", sizeBytes/mib)
	case sizeBytes >= kib:
		return fmt.Sprintf("%dk", sizeBytes/kib)
	default:
		return fmt.Sprintf("%d", sizeBytes)
	}
}

func (o *Options) hostRAMBytes() uint64 {
	if o != nil && o.HostRAMBytes != nil {
		return o.HostRAMBytes()
	}
	if o != nil && o.IsMacOS {
		return 0
	}
	return hostTotalRAMBytes()
}

func (o *Options) effectiveEphemeralStorage(cfg *jsonx.OrderedMap) string {
	return ResolveEphemeralStorage(cfgStr(cfg, "ephemeral_storage"), o != nil && o.IsMacOS, o.hostRAMBytes())
}

func (o *Options) effectiveTmpfsScratchSizeBytes(cfg *jsonx.OrderedMap) int64 {
	if o.effectiveEphemeralStorage(cfg) != "tmpfs" {
		return 0
	}
	if explicit := parseByteSizeForTmpfs(cfgStr(cfg, "ephemeral_storage_size")); explicit > 0 {
		return explicit
	}
	var containerMem int64
	if res, ok := cfg.Get("resources"); ok {
		if resMap, ok := res.(*jsonx.OrderedMap); ok {
			if memV, ok := resMap.Get("memory"); ok {
				if memStr, ok := memV.(string); ok {
					containerMem = parseByteSizeForTmpfs(memStr)
				}
			}
		}
	}
	return DefaultTmpfsScratchSizeBytes(o.hostRAMBytes(), containerMem)
}

// ScratchMountArgs builds the mount args for the read-only-rootfs scratch dirs
func ScratchMountArgs(mode, cname, launchID string) []string {
	return ScratchMountArgsSized(mode, cname, launchID, 0)
}

// ScratchMountArgsSized builds the mount args for the read-only-rootfs scratch dirs.
// --read-only on the rootfs means /tmp, /var/tmp, /var/lib/containers,
// /var/cache/containers, /run, /dev/shm all need explicit writable mounts.
// mode selects the backing for the first four: "volume" (disk-backed podman
// volumes) or "tmpfs" (RAM-backed). When tmpfsSizeBytes > 0 in tmpfs mode, each
// scratch tmpfs mount carries `,size=<N>` so a container cannot exhaust host RAM.
// /run and /dev/shm are always tmpfs. Any non-"volume"/"tmpfs" value (including
// a non-string, modeled here as "") falls back to "volume". Frozen contract
// (argv order must not drift).
//
// THE VOLUMES ARE NAMED, PER LAUNCH (ScratchVolumeNames), and must never go back to
// anonymous `-v /tmp`. Under `podman run --rm` the attached client deletes a container's
// ANONYMOUS volumes itself before it exits, one unlinkat per file the jail ever wrote,
// with the user's terminal held for the whole of it: 32 s on the maintainer's host after
// a 59 h session, the "Window A" linger (docs/reference/perf-logging.md#the-linger-was-the-scratch-volumes).
// --rm leaves a named volume alone, and the launcher deletes it after the terminal is
// back (startScratchRemoval).
func ScratchMountArgsSized(mode, cname, launchID string, tmpfsSizeBytes int64) []string {
	if mode != "volume" && mode != "tmpfs" {
		mode = "volume"
	}
	if mode == "volume" {
		var args []string
		for _, s := range prune.ScratchSlots {
			args = append(args, "-v", prune.ScratchVolumeName(cname, launchID, s.Name)+":"+s.Dest)
		}
		return append(args,
			"--tmpfs", "/run",
			"--tmpfs", "/dev/shm:size=2g",
		)
	}
	sizeOpt := ""
	if tmpfsSizeBytes > 0 {
		sizeOpt = ",size=" + formatTmpfsSize(tmpfsSizeBytes)
	}
	containersSpec := "/var/lib/containers"
	containersCacheSpec := "/var/cache/containers"
	if tmpfsSizeBytes > 0 {
		sz := formatTmpfsSize(tmpfsSizeBytes)
		containersSpec += ":size=" + sz
		containersCacheSpec += ":size=" + sz
	}
	return []string{
		"--tmpfs", "/tmp:exec,mode=1777" + sizeOpt,
		"--tmpfs", "/var/tmp:exec,mode=1777" + sizeOpt,
		"--tmpfs", containersSpec,
		"--tmpfs", containersCacheSpec,
		"--tmpfs", "/run",
		"--tmpfs", "/dev/shm:size=2g",
	}
}

// ScratchVolumeNames is the set of volumes ScratchMountArgs mounts for the same inputs:
// the four names in volume mode, none in tmpfs mode. The launcher hands it to the
// remover, so the argv and the removal read one definition.
func ScratchVolumeNames(mode, cname, launchID string) []string {
	if mode == "tmpfs" {
		return nil
	}
	names := make([]string, 0, len(prune.ScratchSlots))
	for _, s := range prune.ScratchSlots {
		names = append(names, prune.ScratchVolumeName(cname, launchID, s.Name))
	}
	return names
}

// newScratchLaunchID is the per-launch half of a scratch volume's name: 16 hex digits,
// fresh on every launch. Never derived from the workspace — a relaunch while the last
// session's volumes are still being deleted would otherwise be handed them, since podman
// silently reuses a named volume that exists.
func newScratchLaunchID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on a supported platform; the clock is the fallback so
		// a launch never refuses over a name.
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// BindMountTargets returns the set of paths that are themselves bind mountpoints
// in the current mount namespace, read from /proc/self/mountinfo (field 5, the
// mount point). Used to detect the nested-jail case where a host source *file*
// we want to bind-mount :ro is itself a bind mountpoint (rootless nested
// podman/crun can't use such a file as a bind source). Empty set on any read
// error (non-Linux, restricted proc).
//
// The field is DECODED: the kernel writes a space in it as \040 (and a tab, a newline
// and a backslash as \011, \012, \134), so a mount point with a space in it would
// otherwise never match the path it is.
func BindMountTargets() map[string]struct{} {
	return bindMountTargetsFrom("/proc/self/mountinfo")
}

func bindMountTargetsFrom(mountinfoPath string) map[string]struct{} {
	targets := map[string]struct{}{}
	data, err := os.ReadFile(mountinfoPath)
	if err != nil {
		return targets
	}
	for _, line := range splitLines(string(data)) {
		parts := fields(line)
		if len(parts) >= 5 {
			targets[ioprio.UnescapeMountinfo(parts[4])] = struct{}{}
		}
	}
	return targets
}

// IsBindMountpoint reports whether path (or its realpath) is itself a bind
// mountpoint. A plain directory-mountpoint check misses single-file binds, so
// we match against the /proc/self/mountinfo targets.
func IsBindMountpoint(path string, mountTargets map[string]struct{}) bool {
	rp, err := filepath.EvalSymlinks(path)
	if err != nil {
		rp = path
	}
	if _, ok := mountTargets[path]; ok {
		return true
	}
	_, ok := mountTargets[rp]
	return ok
}

// ROFileMountArg returns the `-v host_file:container_path:ro` args, dereferencing
// a nested bind. When hostFile is itself a bind mountpoint (nested jail),
// rootless podman can't use it as a bind source, so it's copied to a plain file
// at wsState/rel and that stable inode is mounted instead; a copy failure falls
// back to the direct mount. On a real host the file is plain → direct mount, no
// copy. copyFile is the test seam (nil for the real copy, copyFileBeneath).
//
// THE COPY IS BENEATH wsState (copyFileBeneath): wsState is writable from the jail, so a
// link left at rel, or at a directory above it, would carry the copy onto a host file, and
// podman would then bind the link's target. A link at rel is replaced; one above it refuses
// the copy, which falls back to the direct mount.
func ROFileMountArg(hostFile, containerPath, wsState, rel string, mountTargets map[string]struct{}, copyFile func(src, root, rel string) error) []string {
	src := hostFile
	if IsBindMountpoint(hostFile, mountTargets) {
		cp := copyFile
		if cp == nil {
			cp = copyFileBeneath
		}
		if err := cp(hostFile, wsState, rel); err == nil {
			src = filepath.Join(wsState, rel)
		}
		// copy failure → keep src = hostFile (best-effort direct mount).
	}
	return []string{"-v", src + ":" + containerPath + ":ro"}
}

// splitLines splits on '\n' (mountinfo/proc lines are LF-delimited).
func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// fields splits on runs of ASCII whitespace (mountinfo parsing uses this —
// field 5 is the mount point).
func fields(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && !isSpace(s[i]) {
			i++
		}
		out = append(out, s[start:i])
	}
	return out
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}
