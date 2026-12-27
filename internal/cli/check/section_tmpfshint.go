package check

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// tmpfsHintCommand is the host-wide setting the hint names.
const tmpfsHintCommand = "yolo config set ephemeral_storage tmpfs --user"

// sectionEphemeralTmpfsHint is a non-blocking advisory: on a Linux Podman host with at least
// 64 GiB of RAM, a `volume` ephemeral_storage whose storage sits on btrfs gets the hint to use
// RAM-backed tmpfs instead (docs/reference/io-priority.md, docs/reference/disk-footprint.md).
// volume-backed /tmp writes through btrfs and amplifies its writes and fsyncs.
//
// It prints nothing unless all of these hold: the backend is Linux Podman, the mode is
// "volume" (an unset or "auto" mode resolves to tmpfs on high-RAM hosts, so it is not
// volume), host RAM is at least run.HighRAMTmpfsThresholdBytes, and the podman graph root or
// the global storage directory is on btrfs. It never changes the exit code: a hint is a dim
// line, not a warning.
func (o *Options) sectionEphemeralTmpfsHint(r *reporter, merged *jsonx.OrderedMap, runtimeSel string) {
	if o.IsMacOS || runtimeSel != "podman" || o.inJail() {
		return
	}
	goos := o.tmpfsHostOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if goos != "linux" {
		return
	}
	mode, _ := merged.Get("ephemeral_storage")
	if s, ok := mode.(string); !ok || s != "volume" {
		return
	}
	ram := o.tmpfsHostRAM
	if ram == nil {
		ram = hostTotalRAMBytesForCheck
	}
	if ram() < run.HighRAMTmpfsThresholdBytes {
		return
	}
	fsType := o.tmpfsFSType
	if fsType == nil {
		fsType = func(path string) string { return ioprio.Resolve(o.ioSysRoot, path).FSType }
	}
	roots := []string{paths.GlobalStorage()}
	if root := o.podmanGraphRoot(); root != "" {
		roots = append(roots, root)
	}
	onBtrfs := ""
	for _, p := range roots {
		if fsType(p) == "btrfs" {
			onBtrfs = p
			break
		}
	}
	if onBtrfs == "" {
		return
	}
	r.sectionHeader("Temporary storage (ephemeral_storage)")
	r.dim(`ephemeral_storage "volume" puts /tmp on btrfs under ` + onBtrfs + `, and this host has the RAM for tmpfs`)
	r.note("Consider RAM-backed /tmp: " + tmpfsHintCommand + "\nThis is advisory; nothing here is wrong.")
	r.blank()
}

// hostTotalRAMBytesForCheck reads MemTotal from /proc/meminfo, or 0 when it cannot be read.
func hostTotalRAMBytesForCheck() uint64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			kb, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0
			}
			return kb * 1024
		}
	}
	return 0
}
