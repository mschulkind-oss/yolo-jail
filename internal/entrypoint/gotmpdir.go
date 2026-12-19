package entrypoint

import "golang.org/x/sys/unix"

// goTmpDirTarget is where GOTMPDIR points when the scratch layout allows it: /var/tmp is a
// per-launch scratch mount of its own in a Linux container jail (docs/design/gotmpdir-default.md).
const goTmpDirTarget = "/var/tmp"

// goTmpDirTmpSource is the directory /var/tmp must be a separate mount from.
const goTmpDirTmpSource = "/tmp"

// dirProbe is what the mount check learned about one directory: its device, and whether the
// directory was found at all.
type dirProbe struct {
	dev uint64
	ok  bool
}

// separateMountProbe reports whether varTmpPath is a usable separate writable mount from
// tmpPath. A package variable, so a test drives both branches without root or real mounts.
var separateMountProbe = separateWritableMount

// ExportGoTmpDirEnv exports GOTMPDIR=/var/tmp when /var/tmp is a separate writable mount from
// /tmp. An explicit GOTMPDIR, even an empty one, is the user's or a pack's choice and is kept.
func ExportGoTmpDirEnv(e *Env) {
	if _, set := e.Lookup("GOTMPDIR"); set {
		return
	}
	if !separateMountProbe(goTmpDirTmpSource, goTmpDirTarget) {
		return
	}
	setEnvBoth(e, "GOTMPDIR", goTmpDirTarget)
}

// usableSeparateMount is the pure decision: both directories must be found on different
// devices, and the jail user must be able to search and write varTmpPath (access is
// unix.Access, injected so a test can refuse it).
func usableSeparateMount(tmp, varTmp dirProbe, varTmpPath string, access func(string, uint32) error) bool {
	if !tmp.ok || !varTmp.ok || tmp.dev == varTmp.dev {
		return false
	}
	return access(varTmpPath, unix.X_OK) == nil && access(varTmpPath, unix.W_OK) == nil
}

// exportGoTmpDirStep is the boot step table's body for export_gotmpdir.
func exportGoTmpDirStep(b *bootRun) { ExportGoTmpDirEnv(b.e) }
