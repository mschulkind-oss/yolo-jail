package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var sessionDirRe = regexp.MustCompile(`^tt([0-9a-z]{5})[0-9a-z]{4}$`)

const howToFixLeak = `Each name above is either a test's name (a t.TempDir whose cleanup never ran) or the prefix an
os.MkdirTemp/os.CreateTemp call passed. Find the maker with:
    rg -n '<name without its random suffix>' cmd internal integration tools packs
and fix it at the source:
  - a test that makes a temp dir: use t.TempDir(), or register t.Cleanup(os.RemoveAll) at once;
  - production code: remove the directory on every exit path, with a test that fails if the
    removal is deleted;
  - a child process of the test binary (a helper re-exec, a self-exec'd daemon, a killed
    child): call testtmp.Isolate() in the package's TestMain (internal/testtmp), so children
    inherit a private TMPDIR the parent removes.
Rerun the one package under the gate to confirm:
    go run ./tools/devgate leak-gate go test -short -count=1 ./<package>`

func removeTreeWritable(root string) error {
	if err := os.RemoveAll(root); err == nil {
		return nil
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(root)
}

// maxPrivateTmpBaseLen keeps the private TMPDIR short enough that Unix socket paths
// beneath it stay well under sun_path's limit (104 bytes on macOS, 108 on Linux).
const maxPrivateTmpBaseLen = 32

// privateTmpBase picks the directory the private TMPDIR is minted under. An explicit,
// short, existing absolute TMPDIR wins so the gate honors the caller's scratch space;
// anything else (unset, relative, long, or missing) falls back to /tmp or /var/tmp.
func privateTmpBase(tmpdir string) string {
	return privateTmpBaseWith(tmpdir, statPrivateTmpDir)
}

// privateTmpBaseWith is privateTmpBase with the directory probe injected. statDir reports
// a directory's device and available bytes. The fallback prefers /tmp unless /var/tmp is a
// different filesystem with strictly more free space, so concurrent gates spread across
// separate tmpfs mounts instead of filling one.
func privateTmpBaseWith(tmpdir string, statDir func(dir string) (dev uint64, avail uint64, ok bool)) string {
	if tmpdir != "" {
		td := filepath.Clean(tmpdir)
		if filepath.IsAbs(td) && len(td) <= maxPrivateTmpBaseLen {
			if info, err := os.Stat(td); err == nil && info.IsDir() {
				return td
			}
		}
	}
	tmpDev, tmpAvail, tmpOK := statDir("/tmp")
	varDev, varAvail, varOK := statDir("/var/tmp")
	switch {
	case !tmpOK && varOK:
		return "/var/tmp"
	case !tmpOK:
		return ""
	case varOK && varDev != tmpDev && varAvail > tmpAvail:
		return "/var/tmp"
	}
	return "/tmp"
}

// statPrivateTmpDir reports the device and available bytes of dir, or ok=false when dir is
// not an existing directory.
func statPrivateTmpDir(dir string) (dev uint64, avail uint64, ok bool) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return 0, 0, false
	}
	var sfs syscall.Statfs_t
	if err := syscall.Statfs(dir, &sfs); err != nil {
		return 0, 0, false
	}
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(sfs.Bavail) * uint64(sfs.Bsize), true
}

// privateTmpLockPath is the claim file beside a private TMPDIR. It sits outside the dir
// so the leftover check on the dir itself never sees it.
func privateTmpLockPath(dir string) string {
	return filepath.Join(filepath.Dir(dir), "."+filepath.Base(dir)+".lock")
}

// claimPrivateTmpDir mints a private TMPDIR under base and holds an exclusive flock on its
// claim file until the returned file is closed. The kernel drops the flock when the gate
// dies for any reason, SIGKILL included, so a claim that can still be locked marks an orphan.
// The claim is published with a rename after locking, so a sweeper never sees an unlocked claim
// for a live gate.
func claimPrivateTmpDir(base string) (string, *os.File, error) {
	dir, err := os.MkdirTemp(base, "yt.")
	if err != nil {
		return "", nil, err
	}
	pending, err := os.CreateTemp(base, "."+filepath.Base(dir)+".lock.pending-*")
	if err != nil {
		_ = os.Remove(dir)
		return "", nil, err
	}
	if err := syscall.Flock(int(pending.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		pending.Close()
		_ = os.Remove(pending.Name())
		_ = os.Remove(dir)
		return "", nil, err
	}
	if err := os.Rename(pending.Name(), privateTmpLockPath(dir)); err != nil {
		pending.Close()
		_ = os.Remove(pending.Name())
		_ = os.Remove(dir)
		return "", nil, err
	}
	return dir, pending, nil
}

// sweepOrphanPrivateTmpDirs removes yt.* private TMPDIRs under each base whose gate died
// without running its cleanup. A dir is an orphan only when its claim file can be locked,
// which means its owner no longer holds the flock. Dirs without a claim file are left alone.
func sweepOrphanPrivateTmpDirs(bases ...string) {
	for _, base := range bases {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), "yt.") {
				continue
			}
			dir := filepath.Join(base, e.Name())
			lockPath := privateTmpLockPath(dir)
			claim, err := os.OpenFile(lockPath, os.O_RDWR, 0)
			if err != nil {
				continue
			}
			if err := syscall.Flock(int(claim.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				claim.Close()
				continue
			}
			if err := removeTreeWritable(dir); err == nil {
				_ = os.Remove(lockPath)
			}
			claim.Close()
		}
	}
}

// privateTmpSweepBases lists the directories that can hold orphaned private TMPDIRs: /tmp,
// /var/tmp, the caller's TMPDIR, and the base a new private TMPDIR would be minted under.
func privateTmpSweepBases() []string {
	td := os.Getenv("TMPDIR")
	var bases []string
	seen := map[string]bool{}
	for _, b := range []string{"/tmp", "/var/tmp", td, privateTmpBase(td)} {
		if b == "" || !filepath.IsAbs(b) {
			continue
		}
		b = filepath.Clean(b)
		if !seen[b] {
			seen[b] = true
			bases = append(bases, b)
		}
	}
	return bases
}

func describeEntry(dir, name string) string {
	p := filepath.Join(dir, name)
	info, err := os.Lstat(p)
	if err == nil && info.IsDir() {
		entries, rErr := os.ReadDir(p)
		if rErr == nil {
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			sort.Strings(names)
			if len(names) == 0 {
				return fmt.Sprintf("  %s/  (0 entries)", name)
			}
			shown := names
			suffix := ""
			if len(shown) > 4 {
				shown = shown[:4]
				suffix = ", ..."
			}
			return fmt.Sprintf("  %s/  (%d entries: %s%s)", name, len(names), strings.Join(shown, ", "), suffix)
		}
	}
	return "  " + name
}

func findSessionLeftovers(sid int, since time.Time) []string {
	dirs := map[string]bool{"/tmp": true}
	if td := os.Getenv("TMPDIR"); td != "" {
		dirs[td] = true
	}
	var baseList []string
	for d := range dirs {
		baseList = append(baseList, d)
	}
	sort.Strings(baseList)
	var found []string
	for _, base := range baseList {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			m := sessionDirRe.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			parsed, err := strconv.ParseInt(m[1], 36, 64)
			if err != nil || int(parsed) != sid {
				continue
			}
			p := filepath.Join(base, e.Name())
			info, err := os.Lstat(p)
			if err != nil || !info.IsDir() {
				continue
			}
			if !info.ModTime().Before(since.Add(-1 * time.Second)) {
				found = append(found, p)
			}
		}
	}
	return found
}

type survivorProc struct {
	pid  int
	line string
}

func reapLinuxSurvivors(private string, session int) []survivorProc {
	if runtime.GOOS != "linux" {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	selfPID := os.Getpid()
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == selfPID {
			continue
		}
		statRaw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		idx := bytes.LastIndexByte(statRaw, ')')
		if idx < 0 {
			continue
		}
		fields := strings.Fields(string(statRaw[idx+1:]))
		if len(fields) < 4 || fields[0] == "Z" || fields[0] == "X" {
			continue
		}
		procSess, _ := strconv.Atoi(fields[3])
		belongs := procSess == session
		if !belongs {
			if envRaw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "environ")); err == nil {
				if bytes.Contains(envRaw, []byte("TMPDIR="+private+"\x00")) {
					belongs = true
				}
			}
		}
		if !belongs {
			if cwd, err := os.Readlink(filepath.Join("/proc", e.Name(), "cwd")); err == nil {
				if cwd == private || strings.HasPrefix(cwd, private+string(filepath.Separator)) {
					belongs = true
				}
			}
		}
		if belongs {
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids)
	var killed []survivorProc
	for _, pid := range pids {
		cmdRaw, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
		var parts []string
		for _, a := range bytes.Split(cmdRaw, []byte{0}) {
			if len(a) > 0 {
				parts = append(parts, string(a))
			}
		}
		cmdStr := strings.Join(parts, " ")
		if cmdStr == "" {
			cmdStr = "(no command line)"
		}
		cwd, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd"))
		if err != nil {
			cwd = "unreadable"
		}
		killed = append(killed, survivorProc{pid: pid, line: fmt.Sprintf("%s (cwd %s)", cmdStr, cwd)})
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	return killed
}

// sharedTestCacheBasePrefix is packload.TestSharedCachePrefix: the TMPDIR base a go test
// binary that cmd/go did not build (the sharded runner's `go test -c` binary) uses for its
// embedded packs. It is a per-build cache by design, and the gate's private TMPDIR is removed
// whole when the run ends, so its presence there is not a leak.
const sharedTestCacheBasePrefix = "yolo-test-embedded-packs-"

func sharedTestCacheLeftover(name string) bool {
	return strings.HasPrefix(name, sharedTestCacheBasePrefix)
}

func runLeakGateCmd(args []string, outw, errw io.Writer) int {
	return runLeakGateInDir("", args, outw, errw)
}

func runLeakGateInDir(dir string, args []string, outw io.Writer, errw io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "usage: devgate leak-gate <command> [args...]")
		return 2
	}
	sweepOrphanPrivateTmpDirs(privateTmpSweepBases()...)
	private, claim, err := claimPrivateTmpDir(privateTmpBase(os.Getenv("TMPDIR")))
	if err != nil {
		fmt.Fprintf(errw, "TMPDIR LEAK: cannot create private TMPDIR: %v\n", err)
		return 1
	}
	defer func() {
		if rErr := removeTreeWritable(private); rErr != nil {
			fmt.Fprintf(errw, "TMPDIR LEAK: the gate could not remove its private TMPDIR %s: %v\n", private, rErr)
			claim.Close()
			return
		}
		_ = os.Remove(privateTmpLockPath(private))
		claim.Close()
	}()

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = outw
	cmd.Stderr = errw
	// Go 1.26's t.TempDir follows GOTMPDIR ahead of TMPDIR. Drop the inherited
	// value so testtmp.Isolate can keep redirecting it within the private root.
	for _, env := range os.Environ() {
		if !strings.HasPrefix(env, "GOTMPDIR=") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+private, "TMP_LEAK_GATE_DIR="+private)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(errw, "leak-gate: %v\n", err)
		return 1
	}

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	doneCh := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-sigCh:
				if s, ok := sig.(syscall.Signal); ok {
					_ = syscall.Kill(-cmd.Process.Pid, s)
				}
			case <-doneCh:
				return
			}
		}
	}()

	waitErr := cmd.Wait()
	close(doneCh)
	signal.Stop(sigCh)

	rc := 0
	if waitErr != nil {
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			rc = exitErr.ExitCode()
			if rc < 0 {
				rc = 1
			}
		} else {
			rc = 1
		}
	}

	leaked := false
	if survivors := reapLinuxSurvivors(private, cmd.Process.Pid); len(survivors) > 0 {
		fmt.Fprintf(errw, "\nTMPDIR LEAK: the command exited but left %d process(es) of its own running, killed now:\n", len(survivors))
		for _, s := range survivors {
			fmt.Fprintf(errw, "  %d: %s\n", s.pid, s.line)
		}
		leaked = true
	}
	if sessionLeft := findSessionLeftovers(cmd.Process.Pid, start); len(sessionLeft) > 0 {
		fmt.Fprintf(errw, "\nTMPDIR LEAK: the run left %d director(ies) outside its TMPDIR, removed now:\n", len(sessionLeft))
		for _, p := range sessionLeft {
			fmt.Fprintf(errw, "  %s/%s\n", filepath.Dir(p), strings.TrimSpace(describeEntry(filepath.Dir(p), filepath.Base(p))))
			_ = removeTreeWritable(p)
		}
		leaked = true
	}
	entries, _ := os.ReadDir(private)
	var names []string
	for _, e := range entries {
		if sharedTestCacheLeftover(e.Name()) {
			continue
		}
		names = append(names, e.Name())
	}
	if len(names) > 0 {
		sort.Strings(names)
		fmt.Fprintf(errw, "\nTMPDIR LEAK: the run left %d entries in its private TMPDIR (%s):\n", len(names), private)
		for _, name := range names {
			fmt.Fprintln(errw, describeEntry(private, name))
		}
		fmt.Fprintln(errw, howToFixLeak)
		leaked = true
	}
	if leaked && rc == 0 {
		return 1
	}
	return rc
}
