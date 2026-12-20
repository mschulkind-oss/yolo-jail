package packload

// Configured pack snapshots live beside embedded-packs, never in the jail-writable
// cache or tmpfs. Readers share immutable hash directories and hold one lease per hash
// until ReleaseEmbedded. A local source is fingerprinted again on each resolution.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const stagedPackFormat = "yolo-staged-packs/v1"

var processPackLeases = map[string]*os.File{}

// StagedPacksDir is the disk-backed shared store. Tests under cmd/go use $WORK;
// standalone test binaries use the existing private test base, never real HOME.
func StagedPacksDir() string {
	if dir, test := testBinaryCacheDir(); test {
		if dir != "" {
			return filepath.Join(filepath.Dir(dir), "staged-packs")
		}
		return filepath.Join(testSharedCacheBase(), "staged-packs")
	}
	return paths.StagedPacksDir()
}

func stagedPackBase() (string, error) {
	base := StagedPacksDir()
	if base == "" {
		return "", errors.New("staged packs: no home directory; set HOME before running yolo host")
	}
	_, test := testBinaryCacheDir()
	work, _ := testBinaryCacheDir()
	strict := test && work != ""
	if test && !strict {
		shared := testSharedCacheBase()
		if err := os.MkdirAll(shared, 0700); err != nil {
			return "", err
		}
		if !privateToEuid(shared) {
			return "", fmt.Errorf("staged packs: unsafe test store %s", shared)
		}
	}
	return ensureEmbeddedBase(base, strict)
}

// ProcessPackTemp allocates short-lived disk-backed scratch for a local-clone snapshot
// or projected carrier whose content is not known until generated. The caller must
// defer cleanup; only the completed content is published by ProcessPackDir.
func ProcessPackTemp() (string, func(), error) {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	if embeddedExiting {
		return "", nil, ErrEmbeddedExiting
	}
	base, err := stagedPackBase()
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(base, ".tmp-snapshot-")
	if err != nil {
		return "", nil, err
	}
	lease, err := createLease(filepath.Join(dir, EmbeddedLeaseName))
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	return filepath.Join(dir, "snapshot"), func() {
		_ = os.RemoveAll(dir)
		if lease != nil {
			_ = lease.Close()
		}
	}, nil
}

// ProcessPackDir stages spec once per (format, source identity/content, filters, slug).
// immutableID is a resolved commit/tree identity, empty for mutable local sources.
// The returned directory is read-only and must never be used as a Stage destination.
func ProcessPackDir(spec packstage.Spec, slug, sourceID, immutableID string) (string, *packstage.Result, error) {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	if embeddedExiting {
		return "", nil, ErrEmbeddedExiting
	}
	if slug == "" || slug == "." || slug == ".." || strings.ContainsAny(slug, `/\`) {
		return "", nil, fmt.Errorf("invalid staged pack slug %q", slug)
	}
	result, err := packstage.Check(spec)
	if err != nil {
		return "", nil, err
	}
	content, err := selectedContentHash(spec.Root, result.Staged)
	if err != nil {
		return "", nil, err
	}
	root, err := filepath.Abs(spec.Root)
	if err != nil {
		return "", nil, err
	}
	if sourceID != "" {
		root = sourceID
	}
	fingerprint := immutableID
	if fingerprint == "" {
		fingerprint = content
	}
	keyInput, _ := json.Marshal(struct {
		Format, Root, Identity, Slug string
		Only, Exclude                []string
		Follow                       bool
	}{stagedPackFormat, root, fingerprint, slug, spec.Only, spec.Exclude, spec.FollowSymlinks})
	h := sha256.Sum256(keyInput)
	sum := hex.EncodeToString(h[:16])
	base, err := stagedPackBase()
	if err != nil {
		return "", nil, err
	}
	final := filepath.Join(base, sum)
	dest := filepath.Join(final, slug)
	verify := func() error {
		fi, err := os.Lstat(final)
		if err != nil {
			return err
		}
		if !fi.IsDir() || !ownedByEuid(fi) {
			return fmt.Errorf("staged packs: unsafe tree %s; run yolo prune", final)
		}
		checked, err := packstage.Check(packstage.Spec{Root: dest})
		if err != nil {
			return err
		}
		if !slices.Equal(checked.Staged, result.Staged) {
			return fmt.Errorf("staged packs: changed file set at %s; run yolo prune", final)
		}
		got, err := selectedContentHash(dest, checked.Staged)
		if err != nil {
			return err
		}
		if got != content {
			return fmt.Errorf("staged packs: content changed at %s; run yolo prune", final)
		}
		return nil
	}
	// A held lease memoizes the adoption, not the mutable source fingerprint above.
	if _, ok := processPackLeases[final]; ok {
		if _, err := os.Stat(dest); err == nil {
			return dest, result, nil
		}
		if lease := processPackLeases[final]; lease != nil {
			_ = lease.Close()
		}
		delete(processPackLeases, final)
	}
	for range embeddedAdoptTries {
		lease, err := holdLease(filepath.Join(final, EmbeddedLeaseName))
		if err == nil {
			if lease != nil {
				held, herr := lease.Stat()
				cur, cerr := os.Stat(filepath.Join(final, EmbeddedLeaseName))
				if herr != nil || cerr != nil || !os.SameFile(held, cur) {
					_ = lease.Close()
					continue
				}
			}
			if err := verify(); err != nil {
				if lease != nil {
					_ = lease.Close()
				}
				return "", nil, err
			}
			processPackLeases[final] = lease
			return dest, result, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", nil, err
		}
		tmp, err := os.MkdirTemp(base, ".tmp-"+sum+"-")
		if err != nil {
			return "", nil, err
		}
		lease, err = createLease(filepath.Join(tmp, EmbeddedLeaseName))
		abandon := func() {
			_ = os.RemoveAll(tmp)
			if lease != nil {
				_ = lease.Close()
			}
		}
		if err != nil {
			abandon()
			return "", nil, err
		}
		copySpec := spec
		copySpec.Dest = filepath.Join(tmp, slug)
		_, err = packstage.Stage(copySpec)
		if err == nil {
			var got string
			got, err = selectedContentHash(copySpec.Dest, result.Staged)
			if err == nil && got != content {
				err = errors.New("pack source changed during staging; rerun yolo host after edits finish")
			}
		}
		if err == nil {
			err = sealEmbeddedTree(tmp)
		}
		if err != nil {
			abandon()
			return "", nil, err
		}
		if err = os.Rename(tmp, final); err != nil {
			lost := renameLost(err, final)
			abandon()
			if lost {
				continue
			}
			return "", nil, err
		}
		processPackLeases[final] = lease
		return dest, result, nil
	}
	return "", nil, errors.New("staged packs changed repeatedly; rerun yolo host")
}

// selectedContentHash follows only paths already accepted by packstage.Check, including
// local symlink targets. Exec bits affect delivery; other source permission bits do not.
func selectedContentHash(root string, files []string) (string, error) {
	h := sha256.New()
	for _, rel := range files {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return "", err
		}
		if !info.Mode().IsRegular() {
			_ = f.Close()
			return "", fmt.Errorf("pack file %s is not regular", rel)
		}
		writeFrame(h, []byte(rel))
		writeFrame(h, []byte(fmt.Sprintf("%d/%t", info.Size(), info.Mode().Perm()&0111 != 0)))
		_, err = io.Copy(h, f)
		_ = f.Close()
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ProcessTreeLocation reports the store while this process holds staged-pack leases.
func ProcessTreeLocation() string {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	for final := range processPackLeases {
		return filepath.Dir(final)
	}
	return ""
}

func releaseProcessTreeLocked() {
	for final, lease := range processPackLeases {
		if lease != nil {
			_ = lease.Close()
		}
		delete(processPackLeases, final)
	}
}
