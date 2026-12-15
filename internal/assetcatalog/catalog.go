// Package assetcatalog manages immutable published asset catalog generations,
// atomic `current` symlink activation and rollback, foreground session version
// pinning vs. fresh worker lookups, read-only jail mount planning, and explicit
// workspace-request / host-grant authority separation.
package assetcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const (
	generationsDirName = "generations"
	stagingDirName     = "staging"
	currentLinkName    = "current"
	manifestFileName   = "manifest.json"
	historyFileName    = "history.json"
)

var (
	// ErrGenerationExists is returned when Publish targets an already-published generation ID.
	ErrGenerationExists = errors.New("asset catalog generation already exists")
	// ErrCatalogNotFound is returned when a catalog has no active current generation.
	ErrCatalogNotFound = errors.New("asset catalog not found")
	// ErrGenerationNotFound is returned when a requested generation does not exist.
	ErrGenerationNotFound = errors.New("asset catalog generation not found")
	// ErrNoRollbackTarget is returned when Rollback has no previous generation to restore.
	ErrNoRollbackTarget = errors.New("no previous asset catalog generation available for rollback")
)

var validSegmentRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var tempSeq atomic.Uint64

// Asset describes one immutable file inside a published catalog generation.
type Asset struct {
	RelPath string `json:"rel_path"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// Manifest is the immutable metadata file written at generations/<id>/manifest.json.
type Manifest struct {
	Catalog     string           `json:"catalog"`
	Generation  string           `json:"generation"`
	PublishedAt time.Time        `json:"published_at"`
	Assets      map[string]Asset `json:"assets"`
}

// Generation is a resolved, immutable published catalog generation on disk.
type Generation struct {
	Catalog  string   `json:"catalog"`
	ID       string   `json:"id"`
	Dir      string   `json:"dir"`
	Manifest Manifest `json:"manifest"`
}

type historyRecord struct {
	Trail []string `json:"trail"`
}

// Store owns published asset catalog generations under Root.
type Store struct {
	Root string
	Now  func() time.Time
}

// NewStore returns a Store rooted at root.
func NewStore(root string) *Store {
	return &Store{Root: root, Now: time.Now}
}

func (s *Store) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) catalogDir(catalog string) (string, error) {
	if s == nil || strings.TrimSpace(s.Root) == "" {
		return "", errors.New("asset catalog store root is empty")
	}
	if err := validateSegment("catalog", catalog); err != nil {
		return "", err
	}
	return filepath.Join(s.Root, catalog), nil
}

func validateSegment(kind, val string) error {
	if !validSegmentRe.MatchString(val) {
		return fmt.Errorf("invalid %s name %q: must match %s", kind, val, validSegmentRe.String())
	}
	return nil
}

func validateRelPath(rel string) (string, error) {
	if rel == "" {
		return "", errors.New("asset path must not be empty")
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("asset path %q must be relative", rel)
	}
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", fmt.Errorf("asset path %q escapes generation root", rel)
	}
	if cleaned == manifestFileName {
		return "", fmt.Errorf("asset path %q is reserved", manifestFileName)
	}
	return cleaned, nil
}

// Publish stages assets into a new immutable generation under
// <Root>/<catalog>/generations/<generationID>/ and atomically flips <Root>/<catalog>/current
// to point at it. Publishing an already-existing generationID fails with ErrGenerationExists.
func (s *Store) Publish(catalog, generationID string, assets map[string][]byte) (Generation, error) {
	catDir, err := s.catalogDir(catalog)
	if err != nil {
		return Generation{}, err
	}
	if err := validateSegment("generation", generationID); err != nil {
		return Generation{}, err
	}

	gensDir := filepath.Join(catDir, generationsDirName)
	stagingParent := filepath.Join(catDir, stagingDirName)
	if err := os.MkdirAll(gensDir, 0o755); err != nil {
		return Generation{}, fmt.Errorf("create generations dir: %w", err)
	}
	if err := os.MkdirAll(stagingParent, 0o755); err != nil {
		return Generation{}, fmt.Errorf("create staging dir: %w", err)
	}

	finalDir := filepath.Join(gensDir, generationID)
	if _, err := os.Lstat(finalDir); err == nil {
		return Generation{}, fmt.Errorf("%w: %s/%s", ErrGenerationExists, catalog, generationID)
	} else if !os.IsNotExist(err) {
		return Generation{}, fmt.Errorf("stat generation %s/%s: %w", catalog, generationID, err)
	}

	stageDir := filepath.Join(stagingParent, fmt.Sprintf("%s-%d-%d", generationID, os.Getpid(), tempSeq.Add(1)))
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return Generation{}, fmt.Errorf("create stage dir: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	relPaths := make([]string, 0, len(assets))
	normalized := make(map[string][]byte, len(assets))
	for rawPath, data := range assets {
		rel, err := validateRelPath(rawPath)
		if err != nil {
			return Generation{}, err
		}
		if _, dup := normalized[rel]; dup {
			return Generation{}, fmt.Errorf("duplicate normalized asset path %q", rel)
		}
		normalized[rel] = data
		relPaths = append(relPaths, rel)
	}
	sort.Strings(relPaths)

	manifest := Manifest{
		Catalog:     catalog,
		Generation:  generationID,
		PublishedAt: s.now(),
		Assets:      make(map[string]Asset, len(relPaths)),
	}

	for _, rel := range relPaths {
		data := normalized[rel]
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Generation{}, fmt.Errorf("mkdir for asset %q: %w", rel, err)
		}
		if err := os.WriteFile(dst, data, 0o444); err != nil {
			return Generation{}, fmt.Errorf("write asset %q: %w", rel, err)
		}
		sum := sha256.Sum256(data)
		manifest.Assets[rel] = Asset{
			RelPath: rel,
			SHA256:  hex.EncodeToString(sum[:]),
			Size:    int64(len(data)),
		}
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Generation{}, fmt.Errorf("marshal manifest: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := os.WriteFile(filepath.Join(stageDir, manifestFileName), manifestBytes, 0o444); err != nil {
		return Generation{}, fmt.Errorf("write manifest: %w", err)
	}

	if err := os.Rename(stageDir, finalDir); err != nil {
		if _, statErr := os.Lstat(finalDir); statErr == nil {
			return Generation{}, fmt.Errorf("%w: %s/%s", ErrGenerationExists, catalog, generationID)
		}
		return Generation{}, fmt.Errorf("commit generation %s/%s: %w", catalog, generationID, err)
	}
	cleanup = false

	prevID, _ := currentTargetID(catDir)
	if err := atomicFlipCurrent(catDir, generationID); err != nil {
		return Generation{}, err
	}
	if prevID != "" && prevID != generationID {
		_ = appendHistory(catDir, prevID)
	}

	resolvedDir := resolveDir(finalDir)
	return Generation{
		Catalog:  catalog,
		ID:       generationID,
		Dir:      resolvedDir,
		Manifest: manifest,
	}, nil
}

// Rollback atomically flips <Root>/<catalog>/current back to targetGenerationID, or to the
// most recent previous generation in history when targetGenerationID is empty.
// Existing generations are never deleted so pinned foreground sessions remain valid.
func (s *Store) Rollback(catalog, targetGenerationID string) (Generation, error) {
	catDir, err := s.catalogDir(catalog)
	if err != nil {
		return Generation{}, err
	}

	curID, err := currentTargetID(catDir)
	if err != nil {
		return Generation{}, fmt.Errorf("%w: %s", ErrCatalogNotFound, catalog)
	}

	target := targetGenerationID
	if target == "" {
		hist, err := readHistory(catDir)
		if err != nil {
			return Generation{}, fmt.Errorf("%w: %s", ErrNoRollbackTarget, catalog)
		}
		for i := len(hist.Trail) - 1; i >= 0; i-- {
			cand := hist.Trail[i]
			if cand == "" || cand == curID {
				continue
			}
			if _, err := s.ResolveGeneration(catalog, cand); err == nil {
				target = cand
				break
			}
		}
		if target == "" {
			return Generation{}, fmt.Errorf("%w: %s", ErrNoRollbackTarget, catalog)
		}
	}

	gen, err := s.ResolveGeneration(catalog, target)
	if err != nil {
		return Generation{}, err
	}
	if err := atomicFlipCurrent(catDir, target); err != nil {
		return Generation{}, err
	}
	if curID != "" && curID != target {
		_ = appendHistory(catDir, curID)
	}
	return gen, nil
}

// ResolveCurrent resolves the catalog's active `current` symlink to its immutable generation.
func (s *Store) ResolveCurrent(catalog string) (Generation, error) {
	catDir, err := s.catalogDir(catalog)
	if err != nil {
		return Generation{}, err
	}
	id, err := currentTargetID(catDir)
	if err != nil {
		if os.IsNotExist(err) {
			return Generation{}, fmt.Errorf("%w: %s", ErrCatalogNotFound, catalog)
		}
		return Generation{}, fmt.Errorf("read current symlink for %s: %w", catalog, err)
	}
	return s.ResolveGeneration(catalog, id)
}

// ResolveGeneration resolves a specific generation ID for a catalog without consulting `current`.
func (s *Store) ResolveGeneration(catalog, generationID string) (Generation, error) {
	catDir, err := s.catalogDir(catalog)
	if err != nil {
		return Generation{}, err
	}
	if err := validateSegment("generation", generationID); err != nil {
		return Generation{}, err
	}
	genDir := filepath.Join(catDir, generationsDirName, generationID)
	info, err := os.Stat(genDir)
	if err != nil {
		if os.IsNotExist(err) {
			return Generation{}, fmt.Errorf("%w: %s/%s", ErrGenerationNotFound, catalog, generationID)
		}
		return Generation{}, fmt.Errorf("stat generation %s/%s: %w", catalog, generationID, err)
	}
	if !info.IsDir() {
		return Generation{}, fmt.Errorf("generation %s/%s is not a directory", catalog, generationID)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(genDir, manifestFileName))
	if err != nil {
		return Generation{}, fmt.Errorf("read manifest %s/%s: %w", catalog, generationID, err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return Generation{}, fmt.Errorf("parse manifest %s/%s: %w", catalog, generationID, err)
	}
	if manifest.Catalog != catalog || manifest.Generation != generationID {
		return Generation{}, fmt.Errorf("manifest identity mismatch in %s/%s: got %s/%s", catalog, generationID, manifest.Catalog, manifest.Generation)
	}
	return Generation{
		Catalog:  catalog,
		ID:       generationID,
		Dir:      resolveDir(genDir),
		Manifest: manifest,
	}, nil
}

// VerifyGeneration checks that all assets in generations/<generationID>/ match their manifest digests.
func (s *Store) VerifyGeneration(catalog, generationID string) error {
	gen, err := s.ResolveGeneration(catalog, generationID)
	if err != nil {
		return err
	}
	for rel, asset := range gen.Manifest.Assets {
		cleanRel, err := validateRelPath(rel)
		if err != nil || cleanRel != rel {
			return fmt.Errorf("invalid asset path %q in manifest", rel)
		}
		data, err := os.ReadFile(filepath.Join(gen.Dir, filepath.FromSlash(rel)))
		if err != nil {
			return fmt.Errorf("read asset %q in %s/%s: %w", rel, catalog, generationID, err)
		}
		if int64(len(data)) != asset.Size {
			return fmt.Errorf("asset %q size mismatch: got %d, want %d", rel, len(data), asset.Size)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if got != asset.SHA256 {
			return fmt.Errorf("asset %q sha256 mismatch: got %s, want %s", rel, got, asset.SHA256)
		}
	}
	return nil
}

// ListGenerations lists all generation IDs present on disk for a catalog, sorted by name.
func (s *Store) ListGenerations(catalog string) ([]string, error) {
	catDir, err := s.catalogDir(catalog)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(catDir, generationsDirName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && validSegmentRe.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func currentTargetID(catDir string) (string, error) {
	linkPath := filepath.Join(catDir, currentLinkName)
	target, err := os.Readlink(linkPath)
	if err != nil {
		return "", err
	}
	prefix := generationsDirName + "/"
	if !strings.HasPrefix(filepath.ToSlash(target), prefix) {
		return "", fmt.Errorf("unexpected current symlink target %q", target)
	}
	id := strings.TrimPrefix(filepath.ToSlash(target), prefix)
	if err := validateSegment("generation", id); err != nil {
		return "", err
	}
	return id, nil
}

func atomicFlipCurrent(catDir, generationID string) error {
	linkPath := filepath.Join(catDir, currentLinkName)
	tmpLink := filepath.Join(catDir, fmt.Sprintf(".current.tmp-%d-%d", os.Getpid(), tempSeq.Add(1)))
	relTarget := filepath.Join(generationsDirName, generationID)
	if err := os.Symlink(relTarget, tmpLink); err != nil {
		return fmt.Errorf("stage current symlink: %w", err)
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		_ = os.Remove(tmpLink)
		return fmt.Errorf("flip current symlink: %w", err)
	}
	return nil
}

func readHistory(catDir string) (historyRecord, error) {
	data, err := os.ReadFile(filepath.Join(catDir, historyFileName))
	if err != nil {
		return historyRecord{}, err
	}
	var rec historyRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return historyRecord{}, err
	}
	return rec, nil
}

func appendHistory(catDir, genID string) error {
	rec, _ := readHistory(catDir)
	if len(rec.Trail) == 0 || rec.Trail[len(rec.Trail)-1] != genID {
		rec.Trail = append(rec.Trail, genID)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := filepath.Join(catDir, fmt.Sprintf(".history.tmp-%d-%d", os.Getpid(), tempSeq.Add(1)))
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(catDir, historyFileName)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func resolveDir(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
