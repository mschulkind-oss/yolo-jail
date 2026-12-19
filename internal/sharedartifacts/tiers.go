package sharedartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// TierName identifies a configured shared artifact storage tier (OQ-SDA1, SDA-D5).
type TierName string

const (
	TierDefault TierName = "default"
	TierFast    TierName = "fast"
	TierCold    TierName = "cold"
)

// TierConfig holds user-scope storage tier roots for shared artifacts.
type TierConfig struct {
	DefaultRoot string `json:"default_root"`
	FastRoot    string `json:"fast_root,omitempty"`
	ColdRoot    string `json:"cold_root,omitempty"`
}

// AllConfiguredTiers returns all non-empty tiers in deterministic order.
func (c TierConfig) AllConfiguredTiers() []struct {
	Name TierName
	Root string
} {
	var out []struct {
		Name TierName
		Root string
	}
	if strings.TrimSpace(c.DefaultRoot) != "" {
		out = append(out, struct {
			Name TierName
			Root string
		}{Name: TierDefault, Root: filepath.Clean(c.DefaultRoot)})
	}
	if strings.TrimSpace(c.FastRoot) != "" {
		out = append(out, struct {
			Name TierName
			Root string
		}{Name: TierFast, Root: filepath.Clean(c.FastRoot)})
	}
	if strings.TrimSpace(c.ColdRoot) != "" {
		out = append(out, struct {
			Name TierName
			Root string
		}{Name: TierCold, Root: filepath.Clean(c.ColdRoot)})
	}
	return out
}

// ResolveTierRoot resolves an advisory workspace tier_hint against user-scope
// TierConfig. Unknown hints or arbitrary paths are rejected (SDA-D5).
func ResolveTierRoot(cfg TierConfig, hint string) (TierName, string, error) {
	if strings.TrimSpace(cfg.DefaultRoot) == "" {
		return "", "", fmt.Errorf("default shared artifacts tier root is required")
	}
	switch strings.TrimSpace(hint) {
	case "", string(TierDefault):
		return TierDefault, filepath.Clean(cfg.DefaultRoot), nil
	case string(TierFast):
		if strings.TrimSpace(cfg.FastRoot) != "" {
			return TierFast, filepath.Clean(cfg.FastRoot), nil
		}
		return TierDefault, filepath.Clean(cfg.DefaultRoot), nil
	case string(TierCold):
		if strings.TrimSpace(cfg.ColdRoot) != "" {
			return TierCold, filepath.Clean(cfg.ColdRoot), nil
		}
		return TierDefault, filepath.Clean(cfg.DefaultRoot), nil
	default:
		return "", "", fmt.Errorf("invalid tier_hint %q: must be \"fast\", \"cold\", or \"default\"", hint)
	}
}

// TierCapability reports truthful ro/cow and filesystem capabilities for a tier (SDA-D4).
type TierCapability struct {
	Name           TierName `json:"name"`
	Root           string   `json:"root"`
	Configured     bool     `json:"configured"`
	ReadOnly       bool     `json:"ro"`
	CopyOnWrite    bool     `json:"cow"`
	CloneMechanism string   `json:"clone_mechanism,omitempty"`
	Filesystem     string   `json:"filesystem"`
	AvailableBytes uint64   `json:"available_bytes"`
	ProbeError     string   `json:"probe_error,omitempty"`
}

// ExposureMode selects read-only vs copy-on-write artifact exposure (SDA-D4).
type ExposureMode string

const (
	ModeRO  ExposureMode = "ro"
	ModeCOW ExposureMode = "cow"
)

var errCloneUnsupported = errors.New("block cloning (reflink/clonefile) is not supported")

// ProbeTierCapabilities probes each configured tier for filesystem type, free
// space, and block-cloning support against targetPath (or within the tier root
// itself when targetPath is empty).
func ProbeTierCapabilities(cfg TierConfig, targetPath string) ([]TierCapability, error) {
	tiers := cfg.AllConfiguredTiers()
	if len(tiers) == 0 {
		return nil, fmt.Errorf("no artifact storage tiers configured")
	}
	var out []TierCapability
	for _, t := range tiers {
		cap := TierCapability{
			Name:       t.Name,
			Root:       t.Root,
			Configured: true,
			ReadOnly:   true,
		}
		if err := os.MkdirAll(t.Root, 0o755); err != nil {
			cap.ReadOnly = false
			cap.Filesystem = "unknown"
			cap.ProbeError = err.Error()
			out = append(out, cap)
			continue
		}
		fsName, avail, err := probeDirFilesystem(t.Root)
		cap.Filesystem = fsName
		cap.AvailableBytes = avail
		if err != nil {
			cap.ProbeError = err.Error()
		}

		dstDir := t.Root
		if strings.TrimSpace(targetPath) != "" {
			dstDir = targetPath
		}
		mech, ok, cloneErr := probeClonePair(t.Root, dstDir)
		cap.CopyOnWrite = ok
		if ok {
			cap.CloneMechanism = mech
		} else if cloneErr != nil && cap.ProbeError == "" {
			cap.ProbeError = cloneErr.Error()
		}
		out = append(out, cap)
	}
	return out, nil
}

func probeClonePair(srcDir, dstDir string) (string, bool, error) {
	if platformCloneMechanism == "" {
		return "", false, errCloneUnsupported
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", false, err
	}
	srcFile, err := os.CreateTemp(srcDir, ".yolo-clone-probe-*")
	if err != nil {
		return "", false, err
	}
	srcPath := srcFile.Name()
	_, _ = srcFile.Write([]byte("probe"))
	_ = srcFile.Close()
	defer func() { _ = os.Remove(srcPath) }()

	dstProbe, err := os.CreateTemp(dstDir, ".yolo-clone-probe-dst-*")
	if err != nil {
		return "", false, err
	}
	dstPath := dstProbe.Name()
	_ = dstProbe.Close()
	_ = os.Remove(dstPath)
	defer func() { _ = os.Remove(dstPath) }()

	if err := cloneFilePath(srcPath, dstPath, 0o644); err != nil {
		return "", false, err
	}
	return platformCloneMechanism, true, nil
}

// CowRefusalError is returned when mode="cow" cannot block-clone and
// AllowFullCopy is false (OQ-SDA3).
type CowRefusalError struct {
	TargetPath          string   `json:"target_path"`
	Filesystem          string   `json:"filesystem"`
	RequiredBytes       int64    `json:"required_bytes"`
	CloningCapableTiers []string `json:"cloning_capable_tiers"`
	Reason              string   `json:"reason"`
}

func (e *CowRefusalError) Error() string {
	tiersText := "none configured"
	if len(e.CloningCapableTiers) > 0 {
		tiersText = strings.Join(e.CloningCapableTiers, ", ")
	}
	return fmt.Sprintf(
		"refusing cow exposure at %s (filesystem %s): %s; full copy would consume %d bytes; cloning-capable tiers: [%s]; pass --allow-full-copy to opt in (attributed to workspace)",
		e.TargetPath, e.Filesystem, e.Reason, e.RequiredBytes, tiersText,
	)
}

// ConsumerUsage tracks full-copy bytes attributed to a workspace/consumer (OQ-SDA3).
type ConsumerUsage struct {
	ConsumerID  string    `json:"consumer_id"`
	BytesCopied int64     `json:"bytes_copied"`
	Copies      int       `json:"copies"`
	LastUpdated time.Time `json:"last_updated"`
}

// ConsumerLedger persists per-consumer full-copy attribution under DefaultRoot.
type ConsumerLedger struct {
	Root string
	Now  func() time.Time
}

func (l *ConsumerLedger) now() time.Time {
	if l != nil && l.Now != nil {
		return l.Now()
	}
	return time.Now().UTC()
}

func (l *ConsumerLedger) ledgerPath() string {
	return filepath.Join(l.Root, "consumers.json")
}

func (l *ConsumerLedger) lockPath() string {
	return filepath.Join(l.Root, "locks", "consumers.lock")
}

// RecordFullCopy records bytesCopied against consumerID.
func (l *ConsumerLedger) RecordFullCopy(consumerID string, bytesCopied int64) error {
	if l == nil || strings.TrimSpace(l.Root) == "" {
		return fmt.Errorf("consumer ledger root is empty")
	}
	if strings.TrimSpace(consumerID) == "" {
		return fmt.Errorf("consumer_id is required for full-copy storage attribution")
	}
	if err := os.MkdirAll(filepath.Dir(l.lockPath()), 0o755); err != nil {
		return err
	}
	lf, err := os.OpenFile(l.lockPath(), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) }()

	records, err := l.readUnlocked()
	if err != nil {
		return err
	}
	cur := records[consumerID]
	cur.ConsumerID = consumerID
	cur.BytesCopied += bytesCopied
	cur.Copies++
	cur.LastUpdated = l.now()
	records[consumerID] = cur

	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.ledgerPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.ledgerPath())
}

// Usage returns the recorded attribution for a single consumer.
func (l *ConsumerLedger) Usage(consumerID string) (ConsumerUsage, error) {
	all, err := l.AllUsage()
	if err != nil {
		return ConsumerUsage{}, err
	}
	return all[consumerID], nil
}

// AllUsage returns all per-consumer attribution records.
func (l *ConsumerLedger) AllUsage() (map[string]ConsumerUsage, error) {
	if l == nil || strings.TrimSpace(l.Root) == "" {
		return map[string]ConsumerUsage{}, nil
	}
	return l.readUnlocked()
}

func (l *ConsumerLedger) readUnlocked() (map[string]ConsumerUsage, error) {
	data, err := os.ReadFile(l.ledgerPath())
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]ConsumerUsage{}, nil
		}
		return nil, err
	}
	var records map[string]ConsumerUsage
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, err
	}
	if records == nil {
		records = map[string]ConsumerUsage{}
	}
	return records, nil
}

// ExposeRequest describes a request to expose a cached artifact in ro or cow mode.
type ExposeRequest struct {
	Digest        string
	SourcePath    string
	TargetPath    string
	Mode          ExposureMode
	ConsumerID    string
	AllowFullCopy bool
	Tiers         TierConfig
	Ledger        *ConsumerLedger
}

// ExposeResult summarizes how an artifact was exposed.
type ExposeResult struct {
	Mode           ExposureMode `json:"mode"`
	Path           string       `json:"path"`
	Cloned         bool         `json:"cloned"`
	FullCopy       bool         `json:"full_copy"`
	CloneMechanism string       `json:"clone_mechanism,omitempty"`
	BytesCopied    int64        `json:"bytes_copied"`
}

var cloneTreeFn = cloneTree

// ExposeArtifact exposes an immutable cached artifact at SourcePath in either ro
// or cow mode. When mode="cow" and block cloning is unsupported, it fails closed
// with *CowRefusalError unless AllowFullCopy is explicitly set (OQ-SDA3).
func ExposeArtifact(ctx context.Context, req ExposeRequest) (ExposeResult, error) {
	mode := req.Mode
	if mode == "" {
		mode = ModeRO
	}
	switch mode {
	case ModeRO:
		return ExposeResult{
			Mode: ModeRO,
			Path: req.SourcePath,
		}, nil
	case ModeCOW:
		if strings.TrimSpace(req.TargetPath) == "" {
			return ExposeResult{}, fmt.Errorf("target_path is required for cow exposure")
		}
		if err := ctx.Err(); err != nil {
			return ExposeResult{}, err
		}
		totalBytes, err := measurePayloadBytes(req.SourcePath)
		if err != nil {
			return ExposeResult{}, fmt.Errorf("measure source payload %s: %w", req.SourcePath, err)
		}

		if err := cloneTreeFn(req.SourcePath, req.TargetPath); err == nil {
			return ExposeResult{
				Mode:           ModeCOW,
				Path:           req.TargetPath,
				Cloned:         true,
				CloneMechanism: platformCloneMechanism,
			}, nil
		} else if !errors.Is(err, errCloneUnsupported) {
			return ExposeResult{}, err
		}

		// Block cloning failed with errCloneUnsupported: clean up any partial target.
		_ = os.RemoveAll(req.TargetPath)

		if !req.AllowFullCopy {
			targetParent := filepath.Dir(req.TargetPath)
			_ = os.MkdirAll(targetParent, 0o755)
			targetFS, _, _ := probeDirFilesystem(targetParent)
			var capable []string
			if len(req.Tiers.AllConfiguredTiers()) > 0 {
				caps, _ := ProbeTierCapabilities(req.Tiers, targetParent)
				for _, c := range caps {
					if c.CopyOnWrite {
						capable = append(capable, string(c.Name))
					}
				}
				sort.Strings(capable)
			}
			return ExposeResult{}, &CowRefusalError{
				TargetPath:          req.TargetPath,
				Filesystem:          targetFS,
				RequiredBytes:       totalBytes,
				CloningCapableTiers: capable,
				Reason:              "block cloning (reflink/clonefile) is unsupported between source tier and target",
			}
		}

		// Explicit full-copy opt-in: resolve the attribution ledger BEFORE copying
		// bytes so we never copy without consumers.json attribution (OQ-SDA3).
		if strings.TrimSpace(req.ConsumerID) == "" {
			return ExposeResult{}, fmt.Errorf("consumer_id is required when allow_full_copy is enabled")
		}
		ledger, err := resolveFullCopyLedger(req)
		if err != nil {
			return ExposeResult{}, err
		}
		copied, err := copyTree(req.SourcePath, req.TargetPath)
		if err != nil {
			_ = os.RemoveAll(req.TargetPath)
			return ExposeResult{}, fmt.Errorf("full copy to %s: %w", req.TargetPath, err)
		}
		if err := ledger.RecordFullCopy(req.ConsumerID, copied); err != nil {
			_ = os.RemoveAll(req.TargetPath)
			return ExposeResult{}, fmt.Errorf("record full-copy consumer attribution: %w", err)
		}
		return ExposeResult{
			Mode:        ModeCOW,
			Path:        req.TargetPath,
			FullCopy:    true,
			BytesCopied: copied,
		}, nil
	default:
		return ExposeResult{}, fmt.Errorf("unsupported exposure mode %q", mode)
	}
}

// resolveFullCopyLedger returns the consumer ledger that will attribute a
// full copy. It fails closed when no ledger root is available (OQ-SDA3).
func resolveFullCopyLedger(req ExposeRequest) (*ConsumerLedger, error) {
	if req.Ledger != nil && strings.TrimSpace(req.Ledger.Root) != "" {
		return req.Ledger, nil
	}
	if strings.TrimSpace(req.Tiers.DefaultRoot) != "" {
		ledger := &ConsumerLedger{Root: req.Tiers.DefaultRoot}
		if req.Ledger != nil {
			ledger.Now = req.Ledger.Now
		}
		return ledger, nil
	}
	return nil, fmt.Errorf("full copy refused: no consumer ledger root is available for consumers.json attribution; run with a real home directory so the shared artifacts store resolves")
}

func measurePayloadBytes(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == completeMarkerName {
			return nil
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func cloneTree(srcRoot, dstRoot string) error {
	return filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == completeMarkerName {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		dst := dstRoot
		if rel != "." {
			dst = filepath.Join(dstRoot, rel)
		}
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			_ = os.Remove(dst)
			return os.Symlink(link, dst)
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			_ = os.Remove(dst)
			return cloneFilePath(p, dst, info.Mode().Perm())
		}
		return nil
	})
}

func copyTree(srcRoot, dstRoot string) (int64, error) {
	var total int64
	err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == completeMarkerName {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		dst := dstRoot
		if rel != "." {
			dst = filepath.Join(dstRoot, rel)
		}
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			_ = os.Remove(dst)
			return os.Symlink(link, dst)
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			sf, err := os.Open(p)
			if err != nil {
				return err
			}
			df, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
			if err != nil {
				_ = sf.Close()
				return err
			}
			n, copyErr := io.Copy(df, sf)
			closeErr := df.Close()
			_ = sf.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			total += n
		}
		return nil
	})
	return total, err
}
