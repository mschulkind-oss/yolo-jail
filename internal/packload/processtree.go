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
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const stagedPackFormat = "yolo-staged-packs/v2"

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
	work, test := testBinaryCacheDir()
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
	resolved, err := ensureEmbeddedBase(base, strict)
	if err == nil {
		sweepDeadCacheEntries(resolved, time.Now())
	}
	return resolved, err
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

var (
	errPayloadFileSetChanged = errors.New("staged payload file set changed")
	errPayloadContentChanged = errors.New("staged payload content changed")
)

// testBeforeProcessPackStage is an optional test hook called before staging into a temp dir.
var testBeforeProcessPackStage func()

// ProcessPackDir stages spec once per (format, source identity/content, filters, slug).
// sourceID identifies the original tree (not a scratch path); empty uses spec.Root.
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
	absRoot, err := filepath.Abs(spec.Root)
	if err != nil {
		return "", nil, err
	}
	root := absRoot
	if sourceID != "" {
		root = sourceID
	}
	base, err := stagedPackBase()
	if err != nil {
		return "", nil, err
	}

	sawSourceChange := false
	for range embeddedAdoptTries {
		result, err := packstage.Check(spec)
		if err != nil {
			return "", nil, err
		}
		content, err := hashSelectedFiles(result.Staged, stagedSourcePath(spec))
		if err != nil {
			return "", nil, err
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
			entries, err := os.ReadDir(final)
			if err != nil {
				return err
			}
			if len(entries) != 2 {
				return fmt.Errorf("staged packs: unexpected entries at %s; run yolo prune", final)
			}
			return verifyProcessPackPayload(dest, result.Staged, content)
		}
		// A held lease memoizes the adoption, not the mutable source fingerprint above.
		if lease, ok := processPackLeases[final]; ok {
			if leaseNamesTree(lease, final) {
				if _, err := os.Stat(dest); err == nil {
					return dest, result, nil
				}
			}
			if lease := processPackLeases[final]; lease != nil {
				_ = lease.Close()
			}
			delete(processPackLeases, final)
		}
		// Match embedded adoption's trust rule before opening a lease: never
		// follow a planted final-directory or lease symlink into another tree.
		if info, err := os.Lstat(final); err == nil {
			if !info.IsDir() || !ownedByEuid(info) {
				return "", nil, fmt.Errorf("staged packs: unsafe tree %s; run yolo prune", final)
			}
			if info, err := os.Lstat(filepath.Join(final, EmbeddedLeaseName)); err == nil && !info.Mode().IsRegular() {
				return "", nil, fmt.Errorf("staged packs: unsafe lease at %s; run yolo prune", final)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", nil, err
		}
		lease, err := holdLease(filepath.Join(final, EmbeddedLeaseName))
		if err == nil {
			if !leaseNamesTree(lease, final) {
				if lease != nil {
					_ = lease.Close()
				}
				continue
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
		if testBeforeProcessPackStage != nil {
			testBeforeProcessPackStage()
		}
		_, err = packstage.Stage(copySpec)
		if err == nil {
			err = verifyProcessPackPayload(copySpec.Dest, result.Staged, content)
			if errors.Is(err, errPayloadFileSetChanged) || errors.Is(err, errPayloadContentChanged) {
				abandon()
				sawSourceChange = true
				continue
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
	if sawSourceChange {
		return "", nil, fmt.Errorf("staged packs: source %s changed while staging; retry once edits finish", root)
	}
	return "", nil, errors.New("staged packs changed repeatedly; rerun yolo host")
}

// leaseNamesTree detects a prune rename that completed before a shared lock was
// granted. A descriptor on a removed inode must not count as a lease on its replacement.
func leaseNamesTree(lease *os.File, final string) bool {
	if lease == nil {
		return true
	} // flock unsupported: reapers keep LeaseUnknown
	held, herr := lease.Stat()
	cur, cerr := os.Stat(filepath.Join(final, EmbeddedLeaseName))
	return herr == nil && cerr == nil && os.SameFile(held, cur)
}

func verifyProcessPackPayload(root string, expected []string, content string) error {
	fi, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("staged packs: %s is not a real directory; run yolo prune", root)
	}
	var files []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("staged packs: non-regular file %s; run yolo prune", p)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return err
	}
	slices.Sort(files)
	if !slices.Equal(files, expected) {
		return fmt.Errorf("%w: changed file set at %s; run yolo prune", errPayloadFileSetChanged, root)
	}
	got, err := selectedContentHash(root, files)
	if err != nil {
		return err
	}
	if got != content {
		return fmt.Errorf("%w: content changed at %s; rerun yolo host after edits finish, or run yolo prune to remove an unused damaged snapshot", errPayloadContentChanged, root)
	}
	return nil
}

// stagedSourcePath is where each staged path's bytes are read from: a repo-relative source
// (.yolo-repo-sources/<p>) that packstage will read from spec.RepoRoot, and any other path from
// spec.Root. A pre-staged source is already in Root, so it is read from there like the pack.
func stagedSourcePath(spec packstage.Spec) func(rel string) string {
	return func(rel string) string {
		if spec.RepoRoot != "" && !spec.AllowPreStagedRepoSources && strings.HasPrefix(rel, repoSourcesStagedPrefix) {
			return filepath.Join(spec.RepoRoot, filepath.FromSlash(strings.TrimPrefix(rel, repoSourcesStagedPrefix)))
		}
		return filepath.Join(spec.Root, filepath.FromSlash(rel))
	}
}

// repoSourcesStagedPrefix prefixes each repo-relative source's staged path.
const repoSourcesStagedPrefix = packdecl.StagedRepoSourcesDir + "/"

// selectedContentHash follows only paths already accepted by packstage.Check, including
// local symlink targets. Exec bits affect delivery; other source permission bits do not.
func selectedContentHash(root string, files []string) (string, error) {
	return hashSelectedFiles(files, func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) })
}

// hashSelectedFiles is selectedContentHash with each file's bytes read from pathOf(rel).
func hashSelectedFiles(files []string, pathOf func(rel string) string) (string, error) {
	h := sha256.New()
	for _, rel := range files {
		f, err := os.Open(pathOf(rel))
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
