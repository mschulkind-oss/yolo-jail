package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
// tool store (docs/reference/shared-tool-store-relocation.md, STR-D1..STR-D3).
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
