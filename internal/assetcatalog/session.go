package assetcatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultContainerRoot is the default container mount parent for published asset catalogs.
const DefaultContainerRoot = "/run/yolo/asset-catalogs"

// Delivery describes a single read-only asset catalog mount delivered into a jail.
// HostDir is always the resolved immutable `generations/<id>` directory (never the
// mutable `current` symlink) so a running container's bind mount stays pinned to one
// immutable generation across subsequent publishes or rollbacks.
type Delivery struct {
	Catalog       string `json:"catalog"`
	GenerationID  string `json:"generation_id"`
	HostDir       string `json:"host_dir"`
	ContainerDest string `json:"container_dest"`
	Pinned        bool   `json:"pinned"`
}

// SessionPins persists foreground session catalog generation pins under StateDir.
type SessionPins struct {
	StateDir string
}

type sessionPinFile struct {
	SessionID string            `json:"session_id"`
	Catalogs  map[string]string `json:"catalogs"` // catalog -> generationID
}

// NewSessionPins returns a SessionPins manager rooted at stateDir.
func NewSessionPins(stateDir string) *SessionPins {
	return &SessionPins{StateDir: stateDir}
}

func defaultDest(catalog, containerDest string) (string, error) {
	if err := validateSegment("catalog", catalog); err != nil {
		return "", err
	}
	if containerDest == "" {
		return path.Join(DefaultContainerRoot, catalog), nil
	}
	cleaned := path.Clean(containerDest)
	if !path.IsAbs(cleaned) || cleaned == "/" {
		return "", fmt.Errorf("container destination %q must be a non-root absolute path", containerDest)
	}
	return cleaned, nil
}

func (p *SessionPins) pinFilePath(sessionID string) (string, error) {
	if p == nil || strings.TrimSpace(p.StateDir) == "" {
		return "", errors.New("session pins state dir is empty")
	}
	if err := validateSegment("session", sessionID); err != nil {
		return "", err
	}
	return filepath.Join(p.StateDir, sessionID+".json"), nil
}

func (p *SessionPins) readPinFile(sessionID string) (sessionPinFile, error) {
	fp, err := p.pinFilePath(sessionID)
	if err != nil {
		return sessionPinFile{}, err
	}
	data, err := os.ReadFile(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return sessionPinFile{SessionID: sessionID, Catalogs: map[string]string{}}, nil
		}
		return sessionPinFile{}, err
	}
	var rec sessionPinFile
	if err := json.Unmarshal(data, &rec); err != nil {
		return sessionPinFile{}, fmt.Errorf("parse session pin file %s: %w", fp, err)
	}
	if rec.Catalogs == nil {
		rec.Catalogs = map[string]string{}
	}
	return rec, nil
}

func (p *SessionPins) writePinFile(rec sessionPinFile) error {
	fp, err := p.pinFilePath(rec.SessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := filepath.Join(filepath.Dir(fp), fmt.Sprintf(".%s.tmp-%d-%d", rec.SessionID, os.Getpid(), tempSeq.Add(1)))
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, fp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// PinForeground resolves `catalog` for a foreground `sessionID`. If the session already
// has a pinned generation for `catalog`, it resolves and returns that pinned generation
// regardless of any newer `current` publish or rollback. Otherwise it resolves `current`
// once and records the pin for the lifetime of `sessionID`.
func (p *SessionPins) PinForeground(store *Store, catalog, sessionID, containerDest string) (Delivery, error) {
	if store == nil {
		return Delivery{}, errors.New("asset catalog store is nil")
	}
	dest, err := defaultDest(catalog, containerDest)
	if err != nil {
		return Delivery{}, err
	}
	rec, err := p.readPinFile(sessionID)
	if err != nil {
		return Delivery{}, err
	}
	if pinnedID, ok := rec.Catalogs[catalog]; ok && pinnedID != "" {
		gen, err := store.ResolveGeneration(catalog, pinnedID)
		if err != nil {
			return Delivery{}, err
		}
		return Delivery{
			Catalog:       catalog,
			GenerationID:  gen.ID,
			HostDir:       gen.Dir,
			ContainerDest: dest,
			Pinned:        true,
		}, nil
	}

	gen, err := store.ResolveCurrent(catalog)
	if err != nil {
		return Delivery{}, err
	}
	rec.Catalogs[catalog] = gen.ID
	if err := p.writePinFile(rec); err != nil {
		return Delivery{}, err
	}
	return Delivery{
		Catalog:       catalog,
		GenerationID:  gen.ID,
		HostDir:       gen.Dir,
		ContainerDest: dest,
		Pinned:        true,
	}, nil
}

// LookupWorker resolves `catalog`'s latest `current` generation for a fresh worker or
// subagent launch without reading or mutating any foreground session pin.
func LookupWorker(store *Store, catalog, containerDest string) (Delivery, error) {
	if store == nil {
		return Delivery{}, errors.New("asset catalog store is nil")
	}
	dest, err := defaultDest(catalog, containerDest)
	if err != nil {
		return Delivery{}, err
	}
	gen, err := store.ResolveCurrent(catalog)
	if err != nil {
		return Delivery{}, err
	}
	return Delivery{
		Catalog:       catalog,
		GenerationID:  gen.ID,
		HostDir:       gen.Dir,
		ContainerDest: dest,
		Pinned:        false,
	}, nil
}

// ReleaseSession removes the foreground session's pin record when the session exits.
func (p *SessionPins) ReleaseSession(sessionID string) error {
	fp, err := p.pinFilePath(sessionID)
	if err != nil {
		return err
	}
	if err := os.Remove(fp); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ProtectedGenerations returns the set of generation IDs for `catalog` that must survive
// cleanup: `current` (if present) plus every generation pinned by an active foreground session.
func (p *SessionPins) ProtectedGenerations(store *Store, catalog string) (map[string]bool, error) {
	if err := validateSegment("catalog", catalog); err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	if store != nil {
		if cur, err := store.ResolveCurrent(catalog); err == nil {
			keep[cur.ID] = true
		}
	}
	if p == nil || strings.TrimSpace(p.StateDir) == "" {
		return keep, nil
	}
	entries, err := os.ReadDir(p.StateDir)
	if err != nil {
		if os.IsNotExist(err) {
			return keep, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.StateDir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("read pin file %s: %w", e.Name(), err)
		}
		var rec sessionPinFile
		if err := json.Unmarshal(data, &rec); err != nil {
			return nil, fmt.Errorf("parse pin file %s: %w", e.Name(), err)
		}
		if genID := rec.Catalogs[catalog]; genID != "" {
			keep[genID] = true
		}
	}
	return keep, nil
}

// MountArgs returns the read-only container `-v` bind mount arguments for deliveries.
// Every source must be an immutable directory path (never a symlink) and every mount is `:ro`.
func MountArgs(deliveries []Delivery) ([]string, error) {
	if len(deliveries) == 0 {
		return nil, nil
	}
	sorted := append([]Delivery(nil), deliveries...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Catalog < sorted[j].Catalog
	})
	args := make([]string, 0, len(sorted)*2)
	for _, d := range sorted {
		if d.Catalog == "" || d.HostDir == "" || d.ContainerDest == "" {
			return nil, fmt.Errorf("incomplete asset catalog delivery: %+v", d)
		}
		if !filepath.IsAbs(d.HostDir) {
			return nil, fmt.Errorf("asset catalog host dir %q must be absolute", d.HostDir)
		}
		info, err := os.Lstat(d.HostDir)
		if err != nil {
			return nil, fmt.Errorf("stat asset catalog host dir %q: %w", d.HostDir, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, fmt.Errorf("asset catalog host dir %q must be an immutable directory, not a symlink", d.HostDir)
		}
		dest := path.Clean(d.ContainerDest)
		if !path.IsAbs(dest) || dest == "/" {
			return nil, fmt.Errorf("asset catalog container dest %q must be a non-root absolute path", d.ContainerDest)
		}
		args = append(args, "-v", d.HostDir+":"+dest+":ro")
	}
	return args, nil
}

// EnvValue formats deliveries as `<catalog>=<generation>@<containerDest>` sorted by catalog name.
func EnvValue(deliveries []Delivery) string {
	if len(deliveries) == 0 {
		return ""
	}
	sorted := append([]Delivery(nil), deliveries...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Catalog < sorted[j].Catalog
	})
	parts := make([]string, 0, len(sorted))
	for _, d := range sorted {
		if d.Catalog == "" || d.GenerationID == "" || d.ContainerDest == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%s@%s", d.Catalog, d.GenerationID, path.Clean(d.ContainerDest)))
	}
	return strings.Join(parts, ",")
}
