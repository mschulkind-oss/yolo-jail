package entrypoint

// executableinventory.go is CBT-D9 (docs/design/container-boot-and-teardown-perf.md §2.9): one
// in-memory executable inventory, keyed by directory, shared by generate_shims,
// generate_agent_launchers and assert_required_bins within one boot pass.
//
// Each caller keeps its own search path: the inventory answers "is bin executable in dir" and the
// caller walks its own PATH in order, exactly as lookPathIn does. A held directory is listed once;
// a name absent from the listing needs no system call, and a name present is checked once with
// isExecutableFile and the verdict kept. A directory the boot itself writes is never held, since an
// earlier step in the same chain can change it, and a nil inventory (yolo check, a test) is live.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// heldDir is one directory's listing as os.ReadDir returned it (sorted by name).
type heldDir struct {
	ents  []os.DirEntry
	index map[string]int
}

// execInventory is the per-boot-pass inventory held on Env (Env.execInv).
type execInventory struct {
	// written are the directories the boot writes (cleaned): always checked live.
	written map[string]bool
	// dirs is the held listings by cleaned directory. A nil value is a directory that exists but
	// cannot be listed, which is doubt and means a live check.
	dirs     map[string]*heldDir
	verdicts map[string]bool // candidate path -> isExecutableFile verdict
	// readsByDir counts the directory reads made, so a test can pin "at most once per pass".
	readsByDir map[string]int
}

// newExecInventory opens the inventory for one boot pass. It is created when the launch_dir family
// opens, before its digest, and dropped after assert_required_bins (dropExecInventory).
func newExecInventory(e *Env) *execInventory {
	inv := &execInventory{
		written:    map[string]bool{},
		dirs:       map[string]*heldDir{},
		verdicts:   map[string]bool{},
		readsByDir: map[string]int{},
	}
	for _, d := range []string{e.BlockDir(), e.LiveDir(), e.LaunchDir(), e.FloorPendingDir(), e.PrivateClientDir()} {
		inv.written[filepath.Clean(d)] = true
	}
	return inv
}

// dropExecInventory ends the inventory's window; later lookups on this Env are live.
func (e *Env) dropExecInventory() { e.execInv = nil }

// listing returns dir's held listing, reading the directory on first use only.
func (inv *execInventory) listing(dir string) *heldDir {
	if h, ok := inv.dirs[dir]; ok {
		return h
	}
	inv.readsByDir[dir]++
	ents, err := os.ReadDir(dir)
	var h *heldDir
	if err == nil || os.IsNotExist(err) {
		h = &heldDir{ents: ents, index: make(map[string]int, len(ents))}
		for i, en := range ents {
			h.index[en.Name()] = i
		}
	}
	inv.dirs[dir] = h
	return h
}

// executable reports whether bin is an executable file in dir, answered from the held listing.
func (inv *execInventory) executable(dir, bin string) bool {
	cand := filepath.Join(dir, bin)
	clean := filepath.Clean(dir)
	if inv.written[clean] {
		return isExecutableFile(cand)
	}
	h := inv.listing(clean)
	if h == nil {
		return isExecutableFile(cand) // unlistable: doubt means a live check
	}
	if _, present := h.index[bin]; !present {
		if runtime.GOOS == "darwin" {
			return isExecutableFile(cand) // a case-insensitive filesystem may hold it under another case
		}
		return false
	}
	if v, done := inv.verdicts[cand]; done {
		return v
	}
	v := isExecutableFile(cand)
	inv.verdicts[cand] = v
	return v
}

// lookPath is lookPathIn answered through the inventory. A nil inventory is lookPathIn itself, so
// a caller outside the boot table needs no branch of its own.
func (inv *execInventory) lookPath(path, bin string) string {
	if inv == nil || bin == "" || strings.Contains(bin, "/") {
		return lookPathIn(path, bin)
	}
	for _, dir := range strings.Split(path, ":") {
		if dir == "" {
			continue
		}
		if inv.executable(dir, bin) {
			return filepath.Join(dir, bin)
		}
	}
	return ""
}

// digestListing writes dir's listing into the launch-dir digest, as digester.listing does, taking
// the listing from the inventory when one is open and the directory is held (CBT-D9 point 6), so
// the digest and the generators read each held directory once between them.
func digestListing(e *Env, d digester, dir string) {
	inv := e.execInv
	if inv == nil || inv.written[filepath.Clean(dir)] {
		d.listing(dir)
		return
	}
	h := inv.listing(filepath.Clean(dir))
	if h == nil {
		d.str("dir", dir, "unreadable")
		return
	}
	d.str("dir", dir)
	for _, en := range h.ents {
		d.str(en.Name(), en.Type().String())
	}
}
