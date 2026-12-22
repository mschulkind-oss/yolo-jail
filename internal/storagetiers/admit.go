package storagetiers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// MarkerName is the regular marker file <root>/yolo-tiers/.yolo-tier, opened O_NOFOLLOW, that
// proves the disk is the one recorded at init (BS-D16).
const MarkerName = ".yolo-tier"

// dirName is the tier directory yolo creates under a root, and only init creates it.
const dirName = "yolo-tiers"

// Record is one enrolled tier as tiers-state.json stores it. The file lives under the host's
// data directory and is never mounted into a jail.
type Record struct {
	Name       string       `json:"name"`
	Root       string       `json:"root"`
	MountPoint string       `json:"mount_point"`
	FSType     string       `json:"fs_type"`
	TierID     string       `json:"tier_id"`
	Caps       Capabilities `json:"capabilities"`
	InitAt     string       `json:"init_at"`
}

// State is the whole of tiers-state.json.
type State struct {
	Version int               `json:"version"`
	Tiers   map[string]Record `json:"tiers"`
}

// StatePath is the host-only location of tiers-state.json.
func StatePath() string {
	return filepath.Join(paths.GlobalStorage(), "tiers-state.json")
}

// ReadState loads tiers-state.json. A missing file is an empty state, not an error.
func ReadState(statePath string) (State, error) {
	st := State{Version: 1, Tiers: map[string]Record{}}
	b, err := os.ReadFile(statePath)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("read %s: %w", statePath, err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return State{}, fmt.Errorf("%s is not valid tier state (%w); fix or remove it, then run the tier init step again", statePath, err)
	}
	if st.Tiers == nil {
		st.Tiers = map[string]Record{}
	}
	return st, nil
}

// WriteStateAtomic replaces tiers-state.json through a private temporary file and a rename, so a
// crash leaves either the old state or the new one.
func WriteStateAtomic(statePath string, st State) error {
	st.Version = 1
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(statePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tiers-state-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), statePath)
}

// Init admits a root under name and records it. It canonicalises the root, refuses a root inside
// a credential boundary, probes the mount identity and the filesystem capabilities, creates
// <root>/yolo-tiers with its marker (reusing an existing marker's identity), and writes the
// record. Only Init creates yolo-tiers/.
func Init(name, rootInput, statePath string) (Record, error) {
	// Host-only (BS-D16): refuse before the first write, so a jail never creates the tier root
	// marker or the host state file.
	if insideJail() {
		return Record{}, fmt.Errorf("tier %q: tier init is host-only and refused inside a jail; run `yolo tiers init %s` on the host", name, name)
	}
	if msg := ValidTierName(name); msg != "" {
		return Record{}, fmt.Errorf("tier %q: %s", name, msg)
	}
	root, err := canonicalRoot(rootInput)
	if err != nil {
		return Record{}, err
	}
	if breach := paths.WritableSourceScopeBreach(root); breach != nil {
		return Record{}, fmt.Errorf("tier %q root %s is inside a credential boundary; choose another directory", name, root)
	}
	mount, err := probeMount(root)
	if err != nil {
		return Record{}, fmt.Errorf("tier %q: cannot verify the disk under %s: %w", name, root, err)
	}
	if err := ensureTierDir(root); err != nil {
		return Record{}, fmt.Errorf("tier %q: %w", name, err)
	}
	id, err := markerID(root, true)
	if err != nil {
		return Record{}, fmt.Errorf("tier %q: %w", name, err)
	}
	caps, err := probeCapabilities(root, mount)
	if err != nil {
		return Record{}, fmt.Errorf("tier %q: capability probe: %w", name, err)
	}
	rec := Record{Name: name, Root: root, MountPoint: mount.MountPoint, FSType: mount.FSType,
		TierID: id, Caps: caps, InitAt: time.Now().UTC().Format(time.RFC3339)}
	st, err := ReadState(statePath)
	if err != nil {
		return Record{}, err
	}
	st.Tiers[name] = rec
	if err := WriteStateAtomic(statePath, st); err != nil {
		return Record{}, fmt.Errorf("write %s: %w", statePath, err)
	}
	return rec, nil
}

// Admit re-verifies an enrolled tier before any use: the root still canonicalises to the recorded
// root, its mount identity matches the record, and the marker holds the recorded tier ID. Any
// mismatch refuses and names the tier init step (a missing disk is never an empty new tier).
func Admit(name, statePath string) (Enrolled, error) {
	st, err := ReadState(statePath)
	if err != nil {
		return Enrolled{}, err
	}
	rec, ok := st.Tiers[name]
	if !ok {
		return Enrolled{}, fmt.Errorf("tier %q is not initialized; run the tier init step for it", name)
	}
	fail := func(format string, a ...any) (Enrolled, error) {
		msg := fmt.Sprintf(format, a...)
		return Enrolled{}, fmt.Errorf("tier %q (%s) %s; if the disk was replaced or reformatted on purpose, run the tier init step for it again, or forget its record if the disk is gone", name, rec.Root, msg)
	}
	root, err := canonicalRoot(rec.Root)
	if err != nil || root != rec.Root {
		return fail("no longer resolves to its recorded root")
	}
	mount, err := probeMount(root)
	if err != nil {
		return fail("cannot be verified: %v", err)
	}
	if mount.MountPoint != rec.MountPoint || mount.FSType != rec.FSType {
		return fail("is on %s (%s) but was initialized on %s (%s)", mount.MountPoint, mount.FSType, rec.MountPoint, rec.FSType)
	}
	id, err := markerID(root, false)
	if err != nil {
		return fail("has no valid marker: %v", err)
	}
	if id != rec.TierID {
		return fail("marker identity changed")
	}
	return Enrolled{Name: name, Root: root, ID: id, Caps: rec.Caps}, nil
}

// insideJail reports whether this process runs inside a container. It is a variable so tests can
// simulate a jail.
var insideJail = func() bool {
	return paths.InsideContainer(func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
}

// canonicalRoot expands ~/ and resolves every link once. It returns the resolved, validated path.
func canonicalRoot(input string) (string, error) {
	p := input
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, p[2:])
	}
	if msg := ValidRootPath(p); msg != "" {
		return "", errors.New(msg)
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", fmt.Errorf("the root %s does not exist or is a dangling link: %w", p, err)
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("the root %s is not a directory", resolved)
	}
	return resolved, nil
}

// probeCapabilities tests Unix permission bits and symlink creation in a scratch file under
// yolo-tiers/, then reads noexec from the mount's options. A filesystem that keeps no permission
// bits is refused outright: a jail-only part there could not be told apart from a shared one.
func probeCapabilities(root string, mount MountIdentity) (Capabilities, error) {
	dir := filepath.Join(root, dirName)
	probe := filepath.Join(dir, ".probe-"+randHex(6))
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		return Capabilities{}, err
	}
	defer os.Remove(probe)
	if err := os.Chmod(probe, 0o640); err != nil {
		return Capabilities{}, err
	}
	fi, err := os.Stat(probe)
	if err != nil {
		return Capabilities{}, err
	}
	if fi.Mode().Perm() != 0o640 {
		return Capabilities{}, fmt.Errorf("the filesystem does not keep Unix permission bits")
	}
	link := probe + ".link"
	links := os.Symlink(probe, link) == nil
	os.Remove(link)
	noexec := false
	for _, o := range mount.Options {
		if o == "noexec" {
			noexec = true
		}
	}
	return Capabilities{Links: links, Exec: !noexec}, nil
}

// ensureTierDir creates <root>/yolo-tiers (init only). An existing entry must be a real directory,
// not a link.
func ensureTierDir(root string) error {
	dir := filepath.Join(root, dirName)
	fi, err := os.Lstat(dir)
	if err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("%s is not a real directory; remove it and run the tier init step again", dir)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Mkdir(dir, 0o700)
}

// markerID reads <root>/yolo-tiers/.yolo-tier with O_NOFOLLOW. With create set and no marker, it
// writes a new one exclusively and returns its identity.
func markerID(root string, create bool) (string, error) {
	id, err := readMarkerNoFollow(filepath.Join(root, dirName))
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, os.ErrNotExist) || !create {
		return "", err
	}
	id = randHex(16)
	if err := createMarkerNoFollow(filepath.Join(root, dirName), id); err != nil {
		return "", err
	}
	return id, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
