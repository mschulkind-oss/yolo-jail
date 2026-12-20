package macosuser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	jailruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// PodmanWorkloadsMachine is the dedicated Podman machine the Seatbelt backend's podman-workloads
// loophole runs on (docs/design/seatbelt-podman-workloads.md). It is created with no host volumes,
// and every launch proves that before anything talks to it (PMW-D1).
const PodmanWorkloadsMachine = "yolo-workloads"

// podmanWorkloadsLockFile serializes the first-launch create/start lifecycle (PMW-D5). It lives in
// paths.LocksDir() beside the other global host locks.
const podmanWorkloadsLockFile = "podman-workloads.lock"

// podmanWorkloadsRecovery is the one command that removes a machine whose mounts cannot be refused
// away any other way. Every refusal that names a host mount offers it.
const podmanWorkloadsRecovery = "podman machine rm -f " + PodmanWorkloadsMachine

// Designer defaults (docs/design/seatbelt-podman-workloads-plan.md): meets the >= 4096 MiB floor.
const (
	podmanWorkloadsCPUs   = 4
	podmanWorkloadsMemMiB = 4096
	podmanWorkloadsDiskGB = 60
)

// podmanExitError is a podman command that ran and exited non-zero. Any other run error means the
// command could not be executed at all, which is never a positive-absence question.
type podmanExitError struct{ err error }

func (e podmanExitError) Error() string { return e.err.Error() }

func (e podmanExitError) Unwrap() error { return e.err }

func isPodmanExitFailure(err error) bool {
	var e podmanExitError
	return errors.As(err, &e)
}

// podmanHost is every seam the lifecycle touches. The default one (defaultPodmanHost) is the real
// host; the tests substitute each seam so every arm runs without a podman binary.
type podmanHost struct {
	lookPath     func(string) (string, error)
	run          func(bin string, args ...string) ([]byte, error)
	runBounded   func(time.Duration, string, ...string) ([]byte, error)
	readFile     func(string) ([]byte, error)
	evalSymlinks func(string) (string, error)
	isSocket     func(string) bool
	stat         func(string) (os.FileInfo, error)
	goos         string
	goarch       string
	lockPath     string
	onWait       func(pid int)
	alive        func(int) bool
}

// PodmanWorkloadsReady is a machine that passed the zero-mount proof and is running.
type PodmanWorkloadsReady struct {
	// Socket is the symlink-resolved path of the machine's podman API socket.
	Socket string
	// PodmanBin is the resolved host client binary, not a PATH directory containing other tools.
	PodmanBin string
	// Release drops this session’s lease after its jail and keeper have finished.
	Release func() error
}

// PodmanWorkloadsState is the read-only view yolo check and yolo stores render (PMW-D5). It never
// mutates the machine: an inspect failure that cannot be proven absent is Err, never Missing.
type PodmanWorkloadsState struct {
	Conflict *PodmanWorkloadsConflict
	Missing  bool  // positively absent: list exited 0 with a valid array that lacks the machine
	Err      error // the machine could not be inspected, or its socket is unusable
	// Present is true when inspect exited 0 and named this machine: the VM exists, whatever its
	// State. Presence is what `yolo stores` lists; State only grades it.
	Present   bool
	MountErr  error // the zero-mount proof failed; names the recovery command
	State     string
	CPUs      int
	MemoryMiB int
	DiskGiB   int
	Socket    string
	// ImagePath is the machine's disk image as inspect (or its machine config) names it, "" when
	// none is named.
	ImagePath string
	// ImageBytes is the image's ALLOCATED size (the host blocks it occupies), not its apparent
	// size: a machine image is sparse, so apparent size is its ceiling. 0 when unreadable.
	ImageBytes int64
}

// defaultPodmanHost is the real host: exec'd podman, the real filesystem and the real rosetta probe.
func defaultPodmanHost() podmanHost {
	return podmanHost{
		lookPath: exec.LookPath,
		run: func(bin string, args ...string) ([]byte, error) {
			return runPodmanBounded(2*time.Minute, bin, args...)
		},
		runBounded:   runPodmanBounded,
		readFile:     os.ReadFile,
		evalSymlinks: filepath.EvalSymlinks,
		isSocket:     isUnixSocket,
		stat:         os.Stat,
		goos:         runtime.GOOS,
		goarch:       runtime.GOARCH,
		lockPath:     filepath.Join(paths.LocksDir(), podmanWorkloadsLockFile),
	}
}

// hostSupportsRosetta: Rosetta is requested only on Apple Silicon, and only when the host podman's
// `machine init` advertises the flag at all.
func hostSupportsRosetta(h podmanHost, bin string) bool {
	if h.goos != "darwin" || h.goarch != "arm64" {
		return false
	}
	out, err := h.run(bin, "machine", "init", "--help")
	return err == nil && strings.Contains(string(out), "--rosetta")
}

// EnsurePodmanWorkloads makes the yolo-workloads machine ready for a launch: created on first use,
// started when stopped, zero-mount proven on every call (PMW-D1, PMW-D5).
func EnsurePodmanWorkloads() (PodmanWorkloadsReady, error) {
	return ensurePodmanWorkloads(defaultPodmanHost())
}

// PodmanWorkloadsStatus is the read-only probe for yolo check and yolo stores. It runs no lifecycle
// verb and takes no lock: it only reads.
func PodmanWorkloadsStatus() PodmanWorkloadsState { return podmanWorkloadsStatus(defaultPodmanHost()) }

var errPodmanMissing = errors.New("podman is not installed on this host; install it with: brew install podman")

func resolveWorkloadsPodman(h podmanHost) (string, error) {
	found, err := h.lookPath("podman")
	if err != nil || found == "" {
		return "", errPodmanMissing
	}
	bin, err := h.evalSymlinks(found)
	if err != nil || !filepath.IsAbs(bin) {
		return "", fmt.Errorf("cannot resolve host podman %q to an absolute path (%v); reinstall with: brew install podman", found, err)
	}
	return bin, nil
}

func ensurePodmanWorkloads(h podmanHost) (ready PodmanWorkloadsReady, err error) {
	bin, err := resolveWorkloadsPodman(h)
	if err != nil {
		return PodmanWorkloadsReady{}, err
	}
	lock, err := pidlock.Acquire(h.lockPath, pidlock.Wait, h.onWait)
	if err != nil {
		return PodmanWorkloadsReady{}, fmt.Errorf("could not take the podman-workloads lock: %w", err)
	}
	defer lock.Release()
	if _, err := pruneWorkloadsLeases(h); err != nil {
		return PodmanWorkloadsReady{}, fmt.Errorf("cannot check podman-workloads leases: %w", err)
	}
	started := false
	defer func() {
		if err != nil && started {
			if stopErr := stopIdleWorkloads(h, bin); stopErr != nil {
				err = fmt.Errorf("%w; %v", err, stopErr)
			}
		}
	}()

	insp, err := inspectWorkloads(h, bin)
	if err != nil {
		// Only a non-zero inspect exit can mean "absent", and only a positive absence check creates
		// the machine (PMW-D5). Anything else refuses, and neither init nor start runs.
		if !isPodmanExitFailure(err) {
			return PodmanWorkloadsReady{}, err
		}
		absent, lerr := positivelyAbsent(h, bin)
		if lerr != nil {
			return PodmanWorkloadsReady{}, fmt.Errorf("%w; and %v, so the machine cannot be proven absent", err, lerr)
		}
		if !absent {
			return PodmanWorkloadsReady{}, fmt.Errorf("could not inspect %s and it is not positively absent (it is listed, or the list is unusable): %w", PodmanWorkloadsMachine, err)
		}
		if err := createWorkloads(h, bin); err != nil {
			return PodmanWorkloadsReady{}, err
		}
		if insp, err = inspectWorkloads(h, bin); err != nil {
			return PodmanWorkloadsReady{}, fmt.Errorf("the new %s could not be inspected, so it was not started: %w", PodmanWorkloadsMachine, err)
		}
	}
	if _, err := proveZeroMounts(h, insp); err != nil {
		return PodmanWorkloadsReady{}, err
	}
	if insp.declaredSocket == "" {
		return PodmanWorkloadsReady{}, fmt.Errorf("%s reports no podman socket path; refusing to start it", PodmanWorkloadsMachine)
	}
	switch insp.State {
	case "running":
	case "stopped":
		if _, err := h.run(bin, "machine", "start", PodmanWorkloadsMachine); err != nil {
			if conflict := workloadsConflict(h, bin); conflict != nil {
				return PodmanWorkloadsReady{}, fmt.Errorf("podman machine start %s failed: %w\n%s", PodmanWorkloadsMachine, err, conflict.Recovery())
			}
			return PodmanWorkloadsReady{}, fmt.Errorf("podman machine start %s failed: %w; inspect it with: podman machine inspect %s, then retry the launch", PodmanWorkloadsMachine, err, PodmanWorkloadsMachine)
		}
		started = true
	default:
		return PodmanWorkloadsReady{}, fmt.Errorf("%s reports state %q, which is not a recognized state (running or stopped); refusing to start it", PodmanWorkloadsMachine, insp.State)
	}
	sock, err := resolveSocket(h, insp.declaredSocket)
	if err != nil {
		return PodmanWorkloadsReady{}, err
	}
	release, err := acquireWorkloadsLease(h, bin)
	if err != nil {
		return PodmanWorkloadsReady{}, err
	}
	return PodmanWorkloadsReady{Socket: sock, PodmanBin: bin, Release: release}, nil
}

func podmanWorkloadsStatus(h podmanHost) PodmanWorkloadsState {
	bin, err := resolveWorkloadsPodman(h)
	if err != nil {
		return PodmanWorkloadsState{Err: err}
	}
	insp, err := inspectWorkloads(h, bin)
	if err != nil {
		if !isPodmanExitFailure(err) {
			return PodmanWorkloadsState{Err: err}
		}
		absent, lerr := positivelyAbsent(h, bin)
		if lerr != nil {
			return PodmanWorkloadsState{Err: fmt.Errorf("%w; and %v", err, lerr)}
		}
		if absent {
			return PodmanWorkloadsState{Missing: true, Conflict: workloadsConflict(h, bin)}
		}
		return PodmanWorkloadsState{Err: err}
	}
	st := PodmanWorkloadsState{
		Present:   true,
		State:     insp.State,
		CPUs:      insp.CPUs,
		MemoryMiB: insp.MemoryMiB,
		DiskGiB:   insp.DiskGiB,
	}
	if insp.State != "running" && insp.State != "stopped" {
		// The VM is present, so its disk is still reported: an unrecognized state is no reason to
		// stop counting the bytes it occupies.
		st.Err = fmt.Errorf("%s reports unrecognized state %q; run: podman machine inspect %s", PodmanWorkloadsMachine, insp.State, PodmanWorkloadsMachine)
		sizeWorkloadsImage(h, &st, bestEffortImagePath(h, insp))
		return st
	}
	if insp.State == "stopped" {
		st.Conflict = workloadsConflict(h, bin)
	}
	imagePath, merr := proveZeroMounts(h, insp)
	st.MountErr = merr
	if imagePath == "" {
		imagePath = insp.imagePath
	}
	sizeWorkloadsImage(h, &st, imagePath)
	switch {
	case insp.declaredSocket == "":
		st.Err = fmt.Errorf("%s reports no podman socket path", PodmanWorkloadsMachine)
	default:
		sock, err := resolveSocket(h, insp.declaredSocket)
		if err != nil {
			st.Err = err
		} else {
			st.Socket = sock
		}
	}
	return st
}

// sizeWorkloadsImage fills ImagePath and the allocated ImageBytes of the machine's disk image. An
// unreadable image is best-effort: its size stays 0 and the rest of the status stands.
func sizeWorkloadsImage(h podmanHost, st *PodmanWorkloadsState, imagePath string) {
	st.ImagePath = imagePath
	if imagePath == "" {
		return
	}
	if fi, err := h.stat(imagePath); err == nil {
		st.ImageBytes = allocatedBytes(fi)
	}
}

// bestEffortImagePath names the machine's disk image without the zero-mount proof, for a VM whose
// state yolo does not recognize: the inspect's ImagePath, else the first readable machine config's.
// It reads no mount and refuses nothing, so a config it cannot read only leaves the figure out.
func bestEffortImagePath(h podmanHost, m machineInspect) string {
	if m.imagePath != "" {
		return m.imagePath
	}
	for _, p := range m.configPaths {
		b, err := h.readFile(p)
		if err != nil {
			continue
		}
		obj, err := jsonObject(b)
		if err != nil {
			continue
		}
		var cfg struct {
			ImagePath json.RawMessage `json:"ImagePath"`
		}
		if json.Unmarshal(obj, &cfg) == nil && pathOf(cfg.ImagePath) != "" {
			return pathOf(cfg.ImagePath)
		}
	}
	return ""
}

// allocatedBytes is the host blocks a file occupies: st_blocks is counted in 512-byte units
// whatever the filesystem's block size. Apparent size (fi.Size) is only the fallback for a
// platform that reports no block count.
func allocatedBytes(fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}
	return fi.Size()
}

// machineInspect is the validated view of `podman machine inspect yolo-workloads`: exit 0, exactly
// one object, named for this machine. Mounts stays raw so an absent, null or wrong-shape value is
// told apart from an empty array.
type machineInspect struct {
	State          string
	declaredSocket string
	mounts         json.RawMessage
	configPaths    []string
	imagePath      string
	CPUs           int
	MemoryMiB      int
	DiskGiB        int
}

// inspectWire is the strict wire shape the inspect output is decoded into.
type inspectWire struct {
	Name           string          `json:"Name"`
	State          string          `json:"State"`
	Mounts         json.RawMessage `json:"Mounts"`
	ConfigDir      *pathField      `json:"ConfigDir"`
	ConfigPath     *pathField      `json:"ConfigPath"`
	ConnectionInfo struct {
		PodmanSocket *pathField `json:"PodmanSocket"`
	} `json:"ConnectionInfo"`
	Resources struct {
		CPUs     int `json:"CPUs"`
		Memory   int `json:"Memory"`
		DiskSize int `json:"DiskSize"`
	} `json:"Resources"`
	ImagePath json.RawMessage `json:"ImagePath"`
}

type pathField struct {
	Path string `json:"Path"`
}

// inspectWorkloads runs `podman machine inspect` and validates its one object. A non-zero exit is
// returned as podmanExitError (the only inspect failure that can be an absence question); exit-0
// output that is not exactly one object for this machine is malformed.
func inspectWorkloads(h podmanHost, bin string) (machineInspect, error) {
	out, err := h.run(bin, "machine", "inspect", PodmanWorkloadsMachine)
	if err != nil {
		if isPodmanExitFailure(err) {
			return machineInspect{}, fmt.Errorf("podman machine inspect %s exited non-zero: %w", PodmanWorkloadsMachine, err)
		}
		return machineInspect{}, fmt.Errorf("could not run podman machine inspect %s: %w", PodmanWorkloadsMachine, err)
	}
	arr, err := jsonArray(out)
	if err != nil || len(arr) != 1 {
		return machineInspect{}, fmt.Errorf("podman machine inspect %s printed malformed output (want one JSON object in an array); refusing", PodmanWorkloadsMachine)
	}
	var w inspectWire
	if err := json.Unmarshal(arr[0], &w); err != nil || w.Name != PodmanWorkloadsMachine {
		return machineInspect{}, fmt.Errorf("podman machine inspect %s printed a malformed or unexpected object; refusing", PodmanWorkloadsMachine)
	}
	m := machineInspect{
		State:     w.State,
		mounts:    w.Mounts,
		imagePath: pathOf(w.ImagePath),
		CPUs:      w.Resources.CPUs,
		MemoryMiB: w.Resources.Memory,
		DiskGiB:   w.Resources.DiskSize,
	}
	if (w.ConfigDir != nil && w.ConfigDir.Path == "") || (w.ConfigPath != nil && w.ConfigPath.Path == "") {
		return machineInspect{}, errors.New("podman machine inspect has an empty machine config path; refusing")
	}
	if w.ConnectionInfo.PodmanSocket != nil {
		m.declaredSocket = w.ConnectionInfo.PodmanSocket.Path
	}
	// Reuse the Podman 4/5/6 config locator, but inspect BOTH references when supplied:
	// a clean primary file must not hide a mounted secondary file.
	if p, ok := jailruntime.ParseMachineInspectConfigFile(string(out)); ok {
		m.configPaths = append(m.configPaths, p)
	}
	if w.ConfigPath != nil && w.ConfigPath.Path != "" && w.ConfigDir != nil && w.ConfigDir.Path != "" {
		m.configPaths = append(m.configPaths, w.ConfigPath.Path)
	}
	return m, nil
}

// positivelyAbsent is PMW-D5's structured absence check: `podman machine list --format json` must
// exit 0 and print a JSON array of named objects, none of which is the machine. Anything else is
// "not proven absent".
func positivelyAbsent(h podmanHost, bin string) (bool, error) {
	out, err := h.run(bin, "machine", "list", "--format", "json")
	if err != nil {
		return false, fmt.Errorf("podman machine list --format json failed: %w", err)
	}
	arr, err := jsonArray(out)
	if err != nil {
		return false, fmt.Errorf("podman machine list --format json printed malformed output: %v", err)
	}
	for _, raw := range arr {
		var e struct {
			Name *string `json:"Name"`
		}
		if err := json.Unmarshal(raw, &e); err != nil || e.Name == nil || *e.Name == "" {
			return false, errors.New("podman machine list --format json printed an unnamed or malformed entry")
		}
		if strings.TrimSuffix(*e.Name, "*") == PodmanWorkloadsMachine {
			return false, nil
		}
	}
	return true, nil
}

// proveZeroMounts is the PMW-D1 proof. Every mount source the machine references must be an empty
// JSON array: the inline Mounts, and each machine config file it points at. A proof needs at least
// one source. It returns the image path the config file records, when readable.
func proveZeroMounts(h podmanHost, m machineInspect) (string, error) {
	proven := false
	if len(m.mounts) > 0 {
		if err := checkMounts(m.mounts, "inspect Mounts"); err != nil {
			return "", err
		}
		proven = true
	}
	image := ""
	for _, p := range m.configPaths {
		b, err := h.readFile(p)
		if err != nil {
			return "", fmt.Errorf("machine config %s is unreadable, so %s has no zero-mount proof: %v", p, PodmanWorkloadsMachine, err)
		}
		obj, err := jsonObject(b)
		if err != nil {
			return "", fmt.Errorf("machine config %s is malformed (not a JSON object); refusing", p)
		}
		var cfg struct {
			Mounts    json.RawMessage `json:"Mounts"`
			ImagePath json.RawMessage `json:"ImagePath"`
		}
		if err := json.Unmarshal(obj, &cfg); err != nil {
			return "", fmt.Errorf("machine config %s is malformed; refusing", p)
		}
		if err := checkMounts(cfg.Mounts, "machine config "+p+" Mounts"); err != nil {
			return "", err
		}
		if image == "" {
			image = pathOf(cfg.ImagePath)
		}
		proven = true
	}
	if !proven {
		return "", fmt.Errorf("%s has no positive zero-mount proof (no Mounts array and no readable machine config); refusing", PodmanWorkloadsMachine)
	}
	return image, nil
}

// checkMounts admits only an empty JSON array. An absent, null or non-array value is malformed; any
// element is a host or virtiofs mount, named with the recovery command.
func checkMounts(raw json.RawMessage, where string) error {
	arr, err := jsonArray(raw)
	if err != nil {
		return fmt.Errorf("%s is missing or malformed (not an array); refusing", where)
	}
	if len(arr) == 0 {
		return nil
	}
	return fmt.Errorf("%s has a host mount %s; %s must have zero mounts. Recovery: %s",
		where, describeMount(arr[0]), PodmanWorkloadsMachine, podmanWorkloadsRecovery)
}

// describeMount names a mount for the refusal: its Source, else its Target, else its raw JSON.
func describeMount(raw json.RawMessage) string {
	var m struct{ Source, Target string }
	if json.Unmarshal(raw, &m) == nil {
		switch {
		case m.Source != "":
			return m.Source
		case m.Target != "":
			return m.Target
		}
	}
	return string(raw)
}

// resolveSocket follows symlinks (podman's API socket is commonly a link under /var) and demands a
// unix socket at the end.
func resolveSocket(h podmanHost, declared string) (string, error) {
	if !filepath.IsAbs(declared) {
		return "", fmt.Errorf("podman socket %q is not absolute; refusing", declared)
	}
	real, err := h.evalSymlinks(declared)
	if err != nil {
		return "", fmt.Errorf("podman socket %s does not resolve: %v", declared, err)
	}
	if !filepath.IsAbs(real) || !h.isSocket(real) {
		return "", fmt.Errorf("podman socket %s is not a unix socket; refusing", real)
	}
	return real, nil
}

// createWorkloads is the first-launch init (PMW-D5): zero volumes, the designer defaults, Rosetta
// only where the host supports it. --now is never passed: a machine is started only after its
// mounts are proven.
func createWorkloads(h podmanHost, bin string) error {
	args := []string{"machine", "init", "--volume", "", "--cpus", fmt.Sprint(podmanWorkloadsCPUs),
		"--memory", fmt.Sprint(podmanWorkloadsMemMiB), "--disk-size", fmt.Sprint(podmanWorkloadsDiskGB)}
	if hostSupportsRosetta(h, bin) {
		args = append(args, "--rosetta")
	}
	args = append(args, PodmanWorkloadsMachine)
	if _, err := h.run(bin, args...); err != nil {
		return fmt.Errorf("podman machine init %s failed: %w", PodmanWorkloadsMachine, err)
	}
	return nil
}

// jsonArray decodes raw as a JSON array. A null, an object, or any other value is an error, so a
// missing array is never read as an empty one.
func jsonArray(raw []byte) ([]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, errors.New("not a JSON array")
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(t, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

// jsonObject checks raw is a JSON object (not null, not an array) and returns it.
func jsonObject(raw []byte) ([]byte, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	return t, nil
}

// pathOf reads an image path that is either a bare string or a {"Path": ...} object. Any other
// shape yields "": the image size is best-effort, and the zero-mount proof does not depend on it.
func pathOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var p pathField
	if json.Unmarshal(raw, &p) == nil {
		return p.Path
	}
	return ""
}
