package tapprograms

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Record is the last-good record for one (formula, platform, bin, relPath) tuple in the tap store
// (docs/design/private-tap-programs.md PT-D6).
type Record struct {
	Formula         string    `json:"formula"`
	Platform        string    `json:"platform"`
	Bin             string    `json:"bin"`
	RelPath         string    `json:"rel_path,omitempty"`
	Digest          string    `json:"digest"`
	PreviousDigest  string    `json:"previous_digest,omitempty"`
	Version         string    `json:"version,omitempty"`
	ArchiveChecksum string    `json:"archive_checksum,omitempty"`
	FetchedAt       time.Time `json:"fetched_at"`
}

type updateStamp struct {
	UpdatedAt time.Time `json:"updated_at"`
}

func blobsDir(storeDir string) string   { return filepath.Join(storeDir, "blobs") }
func recordsDir(storeDir string) string { return filepath.Join(storeDir, "records") }
func locksDir(storeDir string) string   { return filepath.Join(storeDir, "locks") }

// BlobPath returns the content-addressed path `<storeDir>/blobs/<sha256>/<bin>`.
func BlobPath(storeDir, digest, bin string) string {
	return filepath.Join(blobsDir(storeDir), digest, bin)
}

func recordKey(formula, platform, bin, relPath string) string {
	h := sha256.Sum256([]byte(formula + "\x00" + platform + "\x00" + bin + "\x00" + relPath))
	return hex.EncodeToString(h[:16])
}

func pairLockKey(formula, platform string) string {
	h := sha256.Sum256([]byte(formula + "\x00" + platform))
	return hex.EncodeToString(h[:16])
}

func recordPath(storeDir, formula, platform, bin, relPath string) string {
	return filepath.Join(recordsDir(storeDir), recordKey(formula, platform, bin, relPath)+".json")
}

// Admit writes data into `<storeDir>/blobs/<sha256>/<bin>` with mode 0555 via atomic rename
// (PT-D3). If that digest/bin is already present and intact, it is reused idempotently.
func Admit(storeDir, bin string, data []byte) (digest, path string, err error) {
	sum := sha256.Sum256(data)
	digest = hex.EncodeToString(sum[:])
	dstDir := filepath.Join(blobsDir(storeDir), digest)
	dst := filepath.Join(dstDir, bin)

	if st, err := os.Stat(dst); err == nil && st.Mode().IsRegular() {
		if existing, rerr := os.ReadFile(dst); rerr == nil {
			esum := sha256.Sum256(existing)
			if esum == sum {
				return digest, dst, nil
			}
		}
	}

	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", "", fmt.Errorf("creating tap store blob dir: %w", err)
	}
	tmp, err := os.CreateTemp(dstDir, ".admit-*")
	if err != nil {
		return "", "", fmt.Errorf("creating tap store temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("writing tap store temp file: %w", err)
	}
	if err := tmp.Chmod(0o555); err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("chmod tap store binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", fmt.Errorf("closing tap store temp file: %w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return "", "", fmt.Errorf("admitting tap store binary: %w", err)
	}
	cleanup = false
	return digest, dst, nil
}

// ReadRecord reads the last-good Record for (formula, platform, bin, relPath), or (nil, nil) if none.
func ReadRecord(storeDir, formula, platform, bin, relPath string) (*Record, error) {
	p := recordPath(storeDir, formula, platform, bin, relPath)
	raw, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// WriteRecord atomically persists rec to the tap store.
func WriteRecord(storeDir string, rec Record) error {
	dir := recordsDir(storeDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating tap store records dir: %w", err)
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dst := recordPath(storeDir, rec.Formula, rec.Platform, rec.Bin, rec.RelPath)
	tmp, err := os.CreateTemp(dir, ".rec-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// blobIntact checks that the recorded blob exists on disk and matches its sha256 digest.
func blobIntact(storeDir string, rec *Record) (string, bool) {
	if rec == nil || rec.Digest == "" || rec.Bin == "" {
		return "", false
	}
	p := BlobPath(storeDir, rec.Digest, rec.Bin)
	data, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != rec.Digest {
		return "", false
	}
	return p, true
}

func readUpdateStamp(storeDir string) time.Time {
	raw, err := os.ReadFile(filepath.Join(storeDir, "update-stamp.json"))
	if err != nil {
		return time.Time{}
	}
	var s updateStamp
	if err := json.Unmarshal(raw, &s); err != nil {
		return time.Time{}
	}
	return s.UpdatedAt
}

func writeUpdateStamp(storeDir string, t time.Time) error {
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(updateStamp{UpdatedAt: t.UTC()})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(storeDir, ".stamp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, filepath.Join(storeDir, "update-stamp.json"))
}

// acquireLock takes an exclusive flock on `<storeDir>/locks/<name>.lock` and returns an unlock func.
func acquireLock(storeDir, name string) (func(), error) {
	dir := locksDir(storeDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating tap store locks dir: %w", err)
	}
	lockPath := filepath.Join(dir, name+".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening lock %s: %w", name, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("locking %s: %w", name, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// sanitizeVersion keeps only a safe, validated version string (no control chars or newlines)
// for last-good notices (PT-D2 / §4.2).
func sanitizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 64 {
		return ""
	}
	for _, r := range v {
		if r < 0x21 || r > 0x7e {
			return ""
		}
	}
	return v
}
