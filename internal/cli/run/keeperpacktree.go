package run

// keeperpacktree.go lets the keeper skip re-reading a pack tree the launch just loaded. The launch
// puts the tree's digest in the plan, with the loophole modules its packs gave; the keeper takes
// the digest of the live tree itself, and answers from the tree only when the digest is equal AND
// the keeper's own reading of each recorded pack's declaration agrees with the plan's modules. A
// pack that retires a loophole, a scoped pack, or a manifest the tree holds that no module accounts
// for is not answered by the digest at all: the full read (loadKeeperPackTree) decides, as it always
// did (jail-keeper.md JL-D20, JL-D35, JL-D68).
//
// The plan is never the word on WHAT RUNS. The keeper derives the modules and the supersessions from
// the tree's declarations itself, and holds the plan's list against them; it never takes the plan's
// list as the modules.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// keeperPackTree is what a launch tells its keeper about the pack tree it staged.
type keeperPackTree struct {
	// Digest is packTreeDigest of the tree when the plan was made.
	Digest string `json:"digest"`
	// Modules are the loophole modules the tree's packs contribute, in order.
	Modules []keeperPackModule `json:"modules,omitempty"`
}

// keeperPackModule is one of them: the contributing pack, and the module's directory relative to
// the tree, slash-separated.
type keeperPackModule struct {
	Pack string `json:"pack"`
	Dir  string `json:"dir"`
}

// loadKeeperPackTreeFull is the full read. Replaceable so a test can see whether it ran.
var loadKeeperPackTreeFull = loadKeeperPackTree

// errPackTreeUnverifiable is a tree the cheap check cannot answer for.
var errPackTreeUnverifiable = errors.New("the tree cannot be checked by its digest")

// packTreeDigest is a digest of everything in root that changes when the tree does: each entry's
// path, type, mode, inode, size, modification and change times, and a symlink's target. It reads no
// file: the change time moves with any write, rename or chmod and cannot be set back, so equal
// digests are the same files unchanged. dirs are the directories holding a loophole manifest,
// relative to root. A symlink that leads anywhere is unverifiable, since its target is not walked.
func packTreeDigest(root string) (digest string, dirs []string, err error) {
	h := sha256.New()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return errPackTreeUnverifiable
		}
		target := ""
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			if target, err = os.Readlink(p); err != nil {
				return err
			}
			if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
				return errPackTreeUnverifiable
			}
		case !info.IsDir() && !info.Mode().IsRegular():
			return errPackTreeUnverifiable
		}
		if !info.IsDir() && loopholedecl.IsManifestName(d.Name()) {
			if dir := path.Dir(rel); !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
		_, err = fmt.Fprintf(h, "%q %v %d %d %d %d %d %q\n", rel, info.Mode(), st.Dev, st.Ino,
			info.Size(), info.ModTime().UnixNano(), statChangeTime(st).UnixNano(), target)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return hex.EncodeToString(h.Sum(nil)), dirs, nil
}

// keeperPackTreeFor is what the plan says of staged, or nil when the keeper must read the tree in
// full: there is none, its check could not pass, or a pack retires one of yolo's own loopholes,
// which the plan does not carry.
func keeperPackTreeFor(staged stagedPacks) *keeperPackTree {
	if staged.root == "" || len(packSupersessions(staged.packs)) > 0 {
		return nil
	}
	digest, _, err := packTreeDigest(staged.root)
	if err != nil {
		return nil
	}
	check := &keeperPackTree{Digest: digest}
	for _, m := range packLoopholeModules(staged.packs) {
		rel, err := filepath.Rel(staged.root, m.Dir)
		if err != nil || !filepath.IsLocal(rel) {
			return nil
		}
		check.Modules = append(check.Modules, keeperPackModule{Pack: m.Pack, Dir: filepath.ToSlash(rel)})
	}
	names := make([]string, 0, len(staged.packs))
	for _, p := range staged.packs {
		names = append(names, p.Name)
	}
	if _, ok := check.verified(staged.root, names); !ok {
		return nil
	}
	return check
}

// verified returns the loophole modules of the tree at root, derived by the keeper from each recorded
// pack's declaration, and whether the live tree is the one the launch read and its declarations
// agree with the plan's modules. It is false for a nil check, a changed tree, a record whose packs are
// not names, a scoped pack, a declaration that does not read clean, a pack that declares a
// supersession, a module the plan does not list exactly (or lists outside its pack), or a loophole
// manifest in the tree no module accounts for.
func (c *keeperPackTree) verified(root string, names []string) ([]loopholes.PackModule, bool) {
	if c == nil || c.Digest == "" {
		return nil, false
	}
	digest, manifests, err := packTreeDigest(root)
	if err != nil || digest != c.Digest {
		return nil, false
	}
	entries, recorded, err := packload.ReadPackTreeRecord(root)
	if err != nil || !recorded {
		return nil, false
	}
	recordedNames := make([]string, 0, len(entries))
	var packs []*packload.Pack
	for _, e := range entries {
		recordedNames = append(recordedNames, e.Name)
		// A scoped pack's contributions are filtered by its recorded projection, which the full
		// read applies; the keeper does not re-derive that, so it does not answer for one.
		if e.Projection != nil || e.SourcedSkillsWithheld != "" || e.Namespace != "" || e.NamespaceOwner != "" {
			return nil, false
		}
		dir := filepath.Join(root, filepath.FromSlash(e.Dir))
		if !filepath.IsLocal(filepath.FromSlash(path.Clean(e.Dir))) {
			return nil, false
		}
		if err := packload.RefuseUnrecordedScopedPack(dir); err != nil {
			return nil, false
		}
		decl, problems := packload.ReadDeclaration(dir, e.Name)
		if len(problems) > 0 || decl == nil {
			return nil, false
		}
		// A supersession retires one of yolo's loopholes, and the plan does not carry it: the full
		// read sets it.
		if len(decl.Supersessions()) > 0 {
			return nil, false
		}
		packs = append(packs, &packload.Pack{Name: e.Name, Root: dir, Decl: decl})
	}
	if !slices.Equal(recordedNames, names) {
		return nil, false
	}
	derived := packLoopholeModules(packs)
	if len(derived) != len(c.Modules) {
		return nil, false
	}
	var out []loopholes.PackModule
	claimed := map[string]bool{}
	for i, m := range derived {
		rel, err := filepath.Rel(root, m.Dir)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, false
		}
		want := c.Modules[i]
		if want.Pack != m.Pack || want.Dir != filepath.ToSlash(rel) {
			return nil, false
		}
		dir := filepath.ToSlash(rel)
		claimed[dir] = true
		out = append(out, m)
	}
	for _, dir := range manifests {
		if !claimed[dir] {
			return nil, false
		}
	}
	return out, true
}

// adoptPlanPackTree points the process-wide loophole records at the plan's pack tree, by its digest
// when that answers and by a full read when it does not. Either way the pack names must be the plan's.
func (k *keeper) adoptPlanPackTree() error {
	p := k.plan
	if modules, ok := p.PackTreeCheck.verified(p.PackTree, p.Packs); ok {
		loopholes.SetPackModules(modules)
		loopholes.SetPackSupersessions([]loopholes.PackSupersession{})
		return nil
	}
	packs, err := loadKeeperPackTreeFull(p.PackTree)
	if err != nil {
		return fmt.Errorf("its pack tree %s does not load: %w", p.PackTree, err)
	}
	names := make([]string, 0, len(packs))
	for _, pk := range packs {
		names = append(names, pk.Name)
	}
	if !slices.Equal(names, p.Packs) {
		return fmt.Errorf("its pack tree holds %s, and the launch disclosed %s",
			strings.Join(names, ", "), strings.Join(p.Packs, ", "))
	}
	adoptKeeperPackRecords(packs)
	return nil
}
