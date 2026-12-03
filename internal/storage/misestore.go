package storage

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

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// MiseStoreMarkerName is the regular-file identity marker stored at the root of
// an enrolled external mise_store (<store>/.yolo-mise-store).
const MiseStoreMarkerName = ".yolo-mise-store"

// MiseStoreMountIdentity is the Linux /proc/self/mountinfo identity of a
// directory: the mount point covering it and its filesystem type.
type MiseStoreMountIdentity struct {
	MountPoint string `json:"mount_point"`
	FSType     string `json:"fs_type"`
}

// MiseStoreIdentityPin is persisted atomically at paths.MiseStoreIdentityPath()
// on first host launch against an unpinned external mise_store (STR-D2).
type MiseStoreIdentityPin struct {
	CanonicalPath string `json:"canonical_path"`
	MountPoint    string `json:"mount_point"`
	FSType        string `json:"fs_type"`
	StoreID       string `json:"store_id"`
}

// MiseStorePinStatus describes the verification state of an external mise_store.
type MiseStorePinStatus int

const (
	// MiseStorePinDefault means mise_store is unset (default GlobalMise or nested /mise).
	MiseStorePinDefault MiseStorePinStatus = iota
	// MiseStorePinPinned means the external store matched the existing host identity pin.
	MiseStorePinPinned
	// MiseStorePinEnrolled means the external store was enrolled and pinned during this launch.
	MiseStorePinEnrolled
	// MiseStorePinUnpinned means the external store exists and is valid, but has not been pinned yet (read-only mode).
	MiseStorePinUnpinned
)

// String returns a human-readable label for the pin status.
func (s MiseStorePinStatus) String() string {
	switch s {
	case MiseStorePinDefault:
		return "default"
	case MiseStorePinPinned:
		return "pinned"
	case MiseStorePinEnrolled:
		return "enrolled"
	case MiseStorePinUnpinned:
		return "unpinned"
	default:
		return "unknown"
	}
}

// MiseStoreResolution is the single host-side store resolution result shared by
// launch, yolo check, yolo stores, and yolo prune.
type MiseStoreResolution struct {
	Path      string
	External  bool
	PinStatus MiseStorePinStatus
	Pin       *MiseStoreIdentityPin
}

// MiseStoreResolveOptions controls ResolveMiseStore behavior.
type MiseStoreResolveOptions struct {
	// InJail short-circuits to "/mise" with External=false without reading host user config.
	InJail bool
	// Workspace, when non-empty, enforces workspace-overlap checks on an explicit mise_store.
	Workspace string
	// Enroll, when true (host launch only), creates or adopts <store>/.yolo-mise-store and
	// atomically writes paths.MiseStoreIdentityPath() when no pin matches CanonicalPath.
	// Read-only consumers (check, stores, prune) must leave this false.
	Enroll bool
	// EnsureDefault, when true and mise_store is unset (and !InJail), creates paths.GlobalMise().
	EnsureDefault bool
	// Warn receives non-fatal config warnings while loading user config.
	Warn config.Warn
	// ProbeMount overrides the platform statx + /proc/self/mountinfo probe (for tests).
	ProbeMount func(canonicalPath string) (MiseStoreMountIdentity, error)
}

// ResolveMiseStore is the single host-side resolver for the jail's shared mise
// tool store (docs/design/shared-tool-store-relocation.md §3, STR-D1..STR-D3).
func ResolveMiseStore(opts MiseStoreResolveOptions) (MiseStoreResolution, error) {
	if opts.InJail {
		return MiseStoreResolution{
			Path:      "/mise",
			External:  false,
			PinStatus: MiseStorePinDefault,
		}, nil
	}

	setting, err := config.LoadMiseStore(opts.Warn)
	if err != nil {
		return MiseStoreResolution{}, err
	}
	if !setting.Set {
		if opts.EnsureDefault {
			if err := EnsureDefaultMiseStore(); err != nil {
				return MiseStoreResolution{}, err
			}
		}
		return MiseStoreResolution{
			Path:      paths.GlobalMise(),
			External:  false,
			PinStatus: MiseStorePinDefault,
		}, nil
	}

	canonical := setting.Canonical
	if opts.Workspace != "" {
		if msg := config.CheckMiseStoreWorkspaceOverlap(canonical, opts.Workspace); msg != "" {
			return MiseStoreResolution{}, fmt.Errorf("config.%s: %s", config.MiseStoreKey, msg)
		}
	}

	probe := opts.ProbeMount
	if probe == nil {
		probe = probeMiseStoreMount
	}
	observed, err := probe(canonical)
	if err != nil {
		return MiseStoreResolution{}, fmt.Errorf("mise_store %s: cannot verify mounted filesystem identity: %w — "+
			"ensure the target volume is mounted and /proc/self/mountinfo is readable, or run "+
			"`yolo config unset --user mise_store`", canonical, err)
	}

	pinPath := paths.MiseStoreIdentityPath()
	pin, err := ReadMiseStoreIdentityPin(pinPath)
	if err != nil {
		return MiseStoreResolution{}, fmt.Errorf("mise_store %s: cannot read host identity pin %s: %w — "+
			"remove %s to re-enroll the mounted store, or run `yolo config unset --user mise_store`",
			canonical, pinPath, err, pinPath)
	}

	if pin != nil && pin.CanonicalPath == canonical {
		if observed.MountPoint != pin.MountPoint || observed.FSType != pin.FSType {
			return MiseStoreResolution{}, fmt.Errorf("mise_store %s: mount identity mismatch — "+
				"expected (%s, %s), observed (%s, %s); mount the expected volume, or if the drive was "+
				"intentionally replaced/reformatted remove %s (or update mise_store) and re-verify with `yolo check`",
				canonical, pin.MountPoint, pin.FSType, observed.MountPoint, observed.FSType, pinPath)
		}
		markerID, markerErr := readMiseStoreMarkerNoFollow(canonical)
		if markerErr != nil {
			return MiseStoreResolution{}, fmt.Errorf("mise_store %s: store identity marker %s is unavailable (%v) — "+
				"mount the expected volume, or if the store was intentionally replaced remove %s and re-verify with `yolo check`",
				canonical, MiseStoreMarkerName, markerErr, pinPath)
		}
		if markerID != pin.StoreID {
			return MiseStoreResolution{}, fmt.Errorf("mise_store %s: store identity marker %s mismatch — "+
				"mount the expected volume, or if the store was intentionally replaced remove %s and re-verify with `yolo check`",
				canonical, MiseStoreMarkerName, pinPath)
		}
		return MiseStoreResolution{
			Path:      canonical,
			External:  true,
			PinStatus: MiseStorePinPinned,
			Pin:       pin,
		}, nil
	}

	// No pin yet, or switching to a new canonical path.
	if !opts.Enroll {
		// Read-only mode: still fail closed if an existing marker is a symlink or non-regular file.
		if _, err := readMiseStoreMarkerNoFollow(canonical); err != nil && !errors.Is(err, os.ErrNotExist) {
			return MiseStoreResolution{}, fmt.Errorf("mise_store %s: invalid store identity marker %s (%v) — "+
				"remove or fix %s, or run `yolo config unset --user mise_store`",
				canonical, MiseStoreMarkerName, err, filepath.Join(canonical, MiseStoreMarkerName))
		}
		return MiseStoreResolution{
			Path:      canonical,
			External:  true,
			PinStatus: MiseStorePinUnpinned,
			Pin: &MiseStoreIdentityPin{
				CanonicalPath: canonical,
				MountPoint:    observed.MountPoint,
				FSType:        observed.FSType,
			},
		}, nil
	}

	storeID, err := ensureMiseStoreMarkerNoFollow(canonical)
	if err != nil {
		return MiseStoreResolution{}, fmt.Errorf("mise_store %s: enrolling store identity marker %s: %w — "+
			"ensure %s is writable on the mounted volume, or run `yolo config unset --user mise_store`",
			canonical, MiseStoreMarkerName, err, canonical)
	}
	newPin := MiseStoreIdentityPin{
		CanonicalPath: canonical,
		MountPoint:    observed.MountPoint,
		FSType:        observed.FSType,
		StoreID:       storeID,
	}
	if err := writeMiseStoreIdentityPinAtomic(pinPath, newPin); err != nil {
		return MiseStoreResolution{}, fmt.Errorf("mise_store %s: writing host identity pin %s: %w",
			canonical, pinPath, err)
	}
	return MiseStoreResolution{
		Path:      canonical,
		External:  true,
		PinStatus: MiseStorePinEnrolled,
		Pin:       &newPin,
	}, nil
}

// ReadMiseStoreIdentityPin reads and parses pinPath. Returns (nil, nil) if pinPath
// does not exist.
func ReadMiseStoreIdentityPin(pinPath string) (*MiseStoreIdentityPin, error) {
	b, err := os.ReadFile(pinPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var pin MiseStoreIdentityPin
	if err := json.Unmarshal(b, &pin); err != nil {
		return nil, err
	}
	if pin.CanonicalPath == "" || pin.MountPoint == "" || pin.FSType == "" || pin.StoreID == "" {
		return nil, fmt.Errorf("incomplete identity pin fields")
	}
	return &pin, nil
}

// HasMiseStoreIdentityPin reports whether paths.MiseStoreIdentityPath() exists on disk.
func HasMiseStoreIdentityPin() bool {
	_, err := os.Stat(paths.MiseStoreIdentityPath())
	return err == nil
}

func writeMiseStoreIdentityPinAtomic(pinPath string, pin MiseStoreIdentityPin) error {
	dir := filepath.Dir(pinPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(pin, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".mise-store-identity-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, pinPath); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func generateStoreID() (string, error) {
	var buf [16]byte
	if _, err := io.ReadFull(rand.Reader, buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// parseMountinfoForID finds the mountinfo entry matching mountID (primary) or,
// when mountID == 0, the longest mount point covering targetPath.
func parseMountinfoForID(data []byte, mountID uint64, targetPath string) (MiseStoreMountIdentity, bool) {
	var best MiseStoreMountIdentity
	bestLen := -1
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		sep := strings.Index(line, " - ")
		if sep < 0 {
			continue
		}
		pre := strings.Fields(line[:sep])
		post := strings.Fields(line[sep+3:])
		if len(pre) < 5 || len(post) < 1 {
			continue
		}
		mp := unescapeMountinfoPath(pre[4])
		fsType := post[0]
		if mountID != 0 {
			id, ok := parseUint64Decimal(pre[0])
			if ok && id == mountID {
				return MiseStoreMountIdentity{MountPoint: mp, FSType: fsType}, true
			}
			continue
		}
		if mountCoversPath(mp, targetPath) && len(mp) > bestLen {
			best = MiseStoreMountIdentity{MountPoint: mp, FSType: fsType}
			bestLen = len(mp)
		}
	}
	return best, bestLen >= 0
}

func parseUint64Decimal(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
	}
	return v, true
}

func mountCoversPath(mp, path string) bool {
	if mp == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == mp || strings.HasPrefix(path, mp+"/")
}

func unescapeMountinfoPath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, ok := parseOctal3(s[i+1 : i+4]); ok {
				b.WriteByte(v)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseOctal3(s string) (byte, bool) {
	v := 0
	for _, c := range s {
		if c < '0' || c > '7' {
			return 0, false
		}
		v = v*8 + int(c-'0')
	}
	return byte(v), v < 256
}
