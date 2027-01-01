package run

// packtree.go is ONE IMMUTABLE PACK TREE PER LAUNCH, the maintainer's OQ-PK2 ruling, option (c)
// (docs/reference/pack-system.md#oq-pk2, 2026-09-26).
//
// A PACK TREE is the staged copy of every pack one launch selected: <tree>/_official/<name> for
// the embedded packs and <tree>/<slug> for configured ones, plus the tree's own record (below).
// Every launch stages a NEW tree under paths.PackTreeRoot(cname) and nothing edits a tree once
// it is staged:
//
//   - a podman jail binds its launch's tree :ro at /ctx/packs, Apple Container copies it into
//     the jail's home at the fresh launch, and the macos-user bootstrap copies it for the
//     sandbox. The launch's host daemons start from the loophole module dirs inside it.
//   - AN ATTACH NEVER RE-STAGES, not even by diff-sync. It stages the config's packs into a
//     tree of its own, which nothing binds, to compare and to run the pre-flights against,
//     and then discards it. Every host-side reader on the attach (the channel, the launch
//     flags, the skills and briefing refresh, the loophole record) reads the RUNNING jail's
//     tree instead (runningJailPackView), and when the two trees differ the attach says so
//     and says a restart picks the change up (noteBootedPackSetDiffers). A jail tree that will
//     not load, or whose packs cannot serve the selection, is not read around: the attach takes
//     the contract gate's disposition (attachPackSkew, settleAttachSkew).
//   - A TREE GOES ONLY ONCE ITS CONTAINER IS KNOWN GONE: the launch that started the container
//     removes it at the three ends where it sees the container go (forgetGoneContainer), on
//     the runtime's answer that no container of that name exists. "Could not ask" removes
//     nothing. A launch killed without a teardown leaves its tree to the reaper that already
//     removes a gone jail's whole AGENTS_DIR/<cname> (prune.PruneOrphanAgentStaging). That is
//     the home skeleton's lifecycle (docs/reference/jail-home.md#oq-bh16, OQ-BH16),
//     and it is the precedent the ruling names.
//
// WHAT IT REPLACED. Every launch, an attach included, used to re-stage one shared tree,
// AGENTS_DIR/<cname>/packs, by sync. So a running jail's /ctx/packs showed whatever the config
// said at the last entry, and an attach by a newer host handed an older jail pack contracts its
// binaries could not read: v0.10.0's boot refuses claude's list-valued api_key_env_name and
// pi's two newer hooks (packs/releasedecode_test.go). A jail launched before this change still
// binds that shared tree (paths.LegacyPackStagingDir), so nothing writes it any more: an attach
// reads it, and the first fresh container launch that finds no container of the workspace's
// name retires it (retireLegacyPackStaging).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// packTreeTimeLayout prefixes each tree's directory name, so a human listing the root can tell
// the launches apart. os.MkdirTemp's random suffix is what makes the name unique.
const packTreeTimeLayout = "20060102T150405Z"

// newPackTree creates a NEW, empty pack tree for this launch under paths.PackTreeRoot(cname).
func newPackTree(cname string) (string, error) {
	root := paths.PackTreeRoot(cname)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("packs: cannot create the pack tree root %s: %w", root, err)
	}
	dir, err := os.MkdirTemp(root, time.Now().UTC().Format(packTreeTimeLayout)+"-")
	if err != nil {
		return "", fmt.Errorf("packs: cannot create a pack tree under %s: %w", root, err)
	}
	// os.MkdirTemp creates 0700. The shared tree this replaces was 0755, and on podman the jail
	// reads it through a bind as whatever uid the entrypoint drops to.
	if err := os.Chmod(dir, 0o755); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("packs: cannot set the mode of the pack tree %s: %w", dir, err)
	}
	return dir, nil
}

// writePackTreeRecord writes root's record from the packs a launch loaded out of it, in the
// precedence order they were loaded in (config.PackSelection.Packs).
func writePackTreeRecord(root string, packs []*packload.Pack, workspace string) error {
	return packload.WritePackTreeRecordForWorkspace(root, packs, workspace)
}

// discardPackTree removes a pack tree no container holds: one this launch staged and then
// started no container on, or attached instead, or one whose container the runtime has answered
// is gone. It removes only a direct child of paths.PackTreeRoot(cname), so a wrong argument
// cannot reach anything else, and a failure leaves the tree to the reaper, so it is not reported.
func discardPackTree(cname, dir string) {
	if dir == "" || filepath.Dir(dir) != paths.PackTreeRoot(cname) {
		return
	}
	_ = packsrc.RemoveSealedSkillTree(paths.PackTreeRoot(cname), dir)
	// And its delivery record, digest sidecar, live-programs dir, and per-launch copies, which
	// live and die with it (forkhanded.go, patchedtrees.go, LPU-D4).
	_ = os.Remove(handedForksPath(dir))
	_ = os.Remove(packTreeDigestsPath(dir))
	_ = os.Remove(attachReceiptPath(dir))
	if launchID := readPackTreeLivePrograms(dir); launchID != "" && filepath.IsLocal(launchID) && filepath.Base(launchID) == launchID {
		_ = os.RemoveAll(paths.LiveProgramsDir(cname, launchID))
	}
	_ = os.Remove(packTreeLiveProgramsPath(dir))
	// And the companion-files anchor the same launch wrote (OQ-LPU1), with its sidecar.
	if launchID := readPackTreeLiveFiles(dir); launchID != "" && filepath.IsLocal(launchID) && filepath.Base(launchID) == launchID {
		_ = os.RemoveAll(paths.LiveFilesDir(cname, launchID))
	}
	_ = os.Remove(packTreeLiveFilesPath(dir))
	removeTreeCopies(dir)
}

func packTreeLiveProgramsPath(tree string) string {
	return tree + ".live-programs"
}

func writePackTreeLivePrograms(tree, launchID string) {
	if tree == "" || launchID == "" {
		return
	}
	_ = os.WriteFile(packTreeLiveProgramsPath(tree), []byte(launchID+"\n"), 0o644)
}

// packTreeLiveFilesPath is the sidecar recording the launch whose live-files anchor belongs to
// tree (OQ-LPU1), beside <tree>.live-programs.
func packTreeLiveFilesPath(tree string) string {
	return tree + ".live-files"
}

func writePackTreeLiveFiles(tree, launchID string) error {
	if tree == "" || launchID == "" {
		return fmt.Errorf("live-files requires a pack tree and launch ID")
	}
	return os.WriteFile(packTreeLiveFilesPath(tree), []byte(launchID+"\n"), 0o644)
}

func readPackTreeLiveFiles(tree string) string {
	if tree == "" {
		return ""
	}
	raw, err := os.ReadFile(packTreeLiveFilesPath(tree))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func readPackTreeLivePrograms(tree string) string {
	if tree == "" {
		return ""
	}
	raw, err := os.ReadFile(packTreeLiveProgramsPath(tree))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// writeLiveLaunchID records launchID as the launch id of cname's running container
// (paths.LiveLaunchIDRecord, JH-D5). Called beside writeLivePackTree by the fresh container
// path, and read by an attach so its launch.attached event names the running launch.
func writeLiveLaunchID(cname, launchID string) {
	if cname == "" || launchID == "" {
		return
	}
	_ = os.WriteFile(paths.LiveLaunchIDRecord(cname), []byte(launchID+"\n"), 0o644)
}

// readLiveLaunchID returns the running container's launch id, or "" if absent.
func readLiveLaunchID(cname string) string {
	if cname == "" {
		return ""
	}
	raw, err := os.ReadFile(paths.LiveLaunchIDRecord(cname))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// forgetLiveLaunchID removes the live-launch record when cname's container is known gone.
func forgetLiveLaunchID(cname string) {
	if cname == "" {
		return
	}
	_ = os.Remove(paths.LiveLaunchIDRecord(cname))
}

// writeLivePackTree records dir as the tree cname's running container booted from
// (paths.LivePackTreeRecord). Called by the fresh container path, holding the launch lock,
// before the container starts, so an attach, which takes the same lock, never finds a running
// container of this launch without the record.
func writeLivePackTree(cname, dir string) error {
	return os.WriteFile(paths.LivePackTreeRecord(cname), []byte(filepath.Base(dir)+"\n"), 0o644)
}

// forgetLivePackTree removes the live-tree record, but only while it still names dir: a later
// launch that restarted the jail has written its own, and a late teardown of the earlier launch
// must not take that away.
func forgetLivePackTree(cname, dir string) {
	if dir == "" {
		return
	}
	raw, err := os.ReadFile(paths.LivePackTreeRecord(cname))
	if err != nil || strings.TrimSpace(string(raw)) != filepath.Base(dir) {
		return
	}
	_ = os.Remove(paths.LivePackTreeRecord(cname))
	forgetLiveLaunchID(cname)
}

// runningJailPackTree finds the pack tree cname's running jail booted from: the tree the
// live-tree record names, when that tree is still there; else the shared staging tree a jail
// launched before per-launch trees binds, when that is there. "" when neither is, with unfound
// saying why, which the caller reports rather than guesses around.
//
// ON APPLE CONTAINER THE SHARED TREE IS NOT THE BOOTED SET. That backend copied it into the
// jail's home at the fresh launch only, and every attach before per-launch trees re-staged the
// shared tree afterwards, so it holds whatever the config said at the last entry, which need not
// be what the jail copied. Only a live-tree record names an Apple Container jail's tree.
func runningJailPackTree(cname, rt string) (dir, unfound string) {
	if raw, err := os.ReadFile(paths.LivePackTreeRecord(cname)); err == nil {
		name := strings.TrimSpace(string(raw))
		if name != "" && filepath.IsLocal(name) && filepath.Base(name) == name {
			tree := filepath.Join(paths.PackTreeRoot(cname), name)
			if isDir(tree) {
				return tree, ""
			}
		}
	}
	legacyDir := paths.LegacyPackStagingDir(cname)
	switch {
	case !isDir(legacyDir):
		return "", "no record of it under " + paths.PackTreeRoot(cname)
	case rt == "container": // parity: Warned — AC copied this tree at launch and older attaches re-staged it; the attach says it cannot find the booted tree
		return "", legacyDir + " is the shared tree Apple Container copied from when this jail " +
			"launched, and attaches before per-launch pack trees re-staged it since, so it need not " +
			"hold the packs the jail has"
	}
	return legacyDir, ""
}

// loadPackTree loads the packs a staged tree holds, in the order and under the names its launch
// gave them. A tree with no record is one a launch before per-launch trees staged; it is read
// the way the jail's own loader reads it (_official's packs, then the configured ones, each
// directory sorted), with a configured pack named by the config entry whose slug its directory
// carries when there is one.
func loadPackTree(root string) ([]*packload.Pack, error) {
	out, err := loadPackTreeEntries(root, true)
	if err != nil {
		return nil, err
	}
	// The fork rewrite the jail's own loader runs over this tree (packload.ApplyForks), so a
	// host-side reader of a running jail's packs sees the programs that jail was given.
	return packload.ApplyForks(out)
}

// loadKeeperPackTree loads the staged pack tree for a keeper's JL-D35 checkPlan: it verifies the
// pack-tree record, refuses unrecorded scoped packs, and loads every pack's manifest from the
// staged tree, while skipping sourced-skill tree walks (HydrateSourcedSkills) and fork rewrites
// (ApplyForks) that the keeper never consumes.
func loadKeeperPackTree(root string) ([]*packload.Pack, error) {
	return loadPackTreeEntries(root, false)
}

func loadPackTreeEntries(root string, hydrateSkills bool) ([]*packload.Pack, error) {
	rec, recorded, err := packload.ReadPackTreeRecord(root)
	if err != nil {
		return nil, err
	}
	if !recorded {
		return loadUnrecordedPackTree(root)
	}
	var out []*packload.Pack
	for _, e := range rec {
		// The launch's own read (packload.LoadDirForUse, as config.ResolvePack loads it), so a
		// contribution the launch skipped is skipped here too rather than failing the attach.
		var p *packload.Pack
		if e.Projection != nil {
			p, err = e.LoadRecordedScopedPack(root)
			if err != nil {
				return nil, err
			}
		} else {
			if err := packload.RefuseUnrecordedScopedPack(filepath.Join(root, filepath.FromSlash(e.Dir))); err != nil {
				return nil, err
			}
			var problems []string
			// A staged tree holds its repo-relative sources in .yolo-repo-sources, which only the staging launch may write.
			p, problems = packload.LoadDirStagedForUse(filepath.Join(root, filepath.FromSlash(e.Dir)), e.Name)
			if len(problems) > 0 {
				return nil, errors.New(problems[0])
			}
			e.ApplyNaming(p)
			if hydrateSkills {
				if err := e.HydrateSourcedSkills(root, p); err != nil {
					return nil, err
				}
			}
		}
		markOfficialFromLayout(p, e.Dir)
		out = append(out, p)
	}
	return out, nil
}

// loadUnrecordedPackTree reads a tree that carries no record: the shared staging a launch before
// per-launch trees wrote.
func loadUnrecordedPackTree(root string) ([]*packload.Pack, error) {
	slugNames := map[string]string{}
	if entries, err := config.LoadPacks(func(string) {}); err == nil {
		for _, e := range entries {
			slugNames[e.Slug()] = e.Name
		}
	}
	var out []*packload.Pack
	for _, dir := range []string{filepath.Join(root, officialStagingDir), root} {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, ent := range entries {
			if !ent.IsDir() || ent.Name() == officialStagingDir || ent.Name() == packload.SkillPayloadTreeDir || ent.Name() == packload.ScopedCarrierDir {
				continue
			}
			name := ent.Name()
			if dir == root && slugNames[name] != "" {
				name = slugNames[name]
			}
			if err := packload.RefuseUnrecordedScopedPack(filepath.Join(dir, ent.Name())); err != nil {
				return nil, err
			}
			p, problems := packload.LoadDirStagedForUse(filepath.Join(dir, ent.Name()), name)
			if len(problems) > 0 {
				return nil, errors.New(problems[0]) // LoadDir's problems already name the pack
			}
			if dir != root {
				p.Official = true
			}
			out = append(out, p)
		}
	}
	return out, nil
}

// markOfficialFromLayout gives a pack read back from a staged tree the origin its launch loaded it
// with: a pack under _official/ is an embedded one (officialStagingDir, a name no configured pack's
// slug can spell), and any other is not. The tree's record does not carry the origin, and an
// attach composes the briefing over these packs, whose two blocks split on it
// (jailcontent.PackBriefing.Shipped, docs/reference/agent-briefings.md#what-a-composed-briefing-contains).
func markOfficialFromLayout(p *packload.Pack, dir string) {
	if p != nil && strings.HasPrefix(dir, officialStagingDir+"/") {
		p.Official = true
	}
}

// packSetDiff is how the configured packs differ from the ones a running jail booted with, by
// pack name.
type packSetDiff struct {
	// Added are configured packs the jail does not have.
	Added []string
	// Removed are packs the jail has that the config no longer selects.
	Removed []string
	// Changed are packs both have, whose content differs: the config's pack changed, or this
	// yolo ships a different version of an embedded one.
	Changed []string
	// Unreadable names a pack whose content could not be hashed, with why; the comparison then
	// says nothing about that pack.
	Unreadable []string
	// receipt is what the pack check did with the attach receipt.
	receipt receiptUse
}

// empty reports whether the two sets are the same.
func (d packSetDiff) empty() bool {
	return len(d.Added)+len(d.Removed)+len(d.Changed)+len(d.Unreadable) == 0
}

// packTreeDigestsSuffix is the sibling sidecar written beside a staged pack tree when a fresh
// launch stages it, recording each staged pack's content digest and immutable source identity so
// an attach can detect configured-vs-live drift without re-hashing every file in the running
// jail's tree or staging a throwaway copy. Stored beside the tree (not inside it) so the staged
// pack tree itself stays untouched.
const packTreeDigestsSuffix = ".digests.json"

func packTreeDigestsPath(root string) string {
	return root + packTreeDigestsSuffix
}

type packStageMeta struct {
	Commit         string
	WorkingTree    bool
	Only           []string
	Exclude        []string
	FollowSymlinks bool
	Source         string
	Local          bool
	Official       bool
	// resolved is how a DECLARATION-mode resolution would stage this pack (packstageplan.go); nil
	// for a pack already staged.
	resolved *packResolution
}

// digestFilter is the selection a staged copy of this pack applied (packload.StagedContentDigest).
func (m packStageMeta) digestFilter() packload.DigestFilter {
	return packload.DigestFilter{Only: m.Only, Exclude: m.Exclude, FollowSymlinks: m.FollowSymlinks}
}

type packTreeDigestEntry struct {
	ContentDigest string `json:"content_digest,omitempty"`
	// SourceDigests is packload.PackTreeDigest of each pack-tree program's source directory, keyed by
	// its path in the pack (packload.PackTreeSourcePaths), for the launch's pins (packtreepins.go).
	SourceDigests  map[string]string `json:"source_digests,omitempty"`
	EmbeddedHash   string            `json:"embedded_hash,omitempty"`
	GitCommit      string            `json:"git_commit,omitempty"`
	Source         string            `json:"source,omitempty"`
	Subdir         string            `json:"subdir,omitempty"`
	Only           []string          `json:"only,omitempty"`
	Exclude        []string          `json:"exclude,omitempty"`
	FollowSymlinks bool              `json:"follow_symlinks,omitempty"`
	Local          bool              `json:"local,omitempty"`
}

var embeddedDigestCache sync.Map // string (pack root) -> string (hex digest)

func memoizedPackContentDigest(root string) (string, error) {
	if v, ok := embeddedDigestCache.Load(root); ok {
		return v.(string), nil
	}
	d, err := packload.ContentDigest(root)
	if err != nil {
		return "", err
	}
	embeddedDigestCache.Store(root, d)
	return d, nil
}

func packDiffKey(p *packload.Pack) string {
	if p.Projection != nil {
		return p.Projection.ImportIdentity
	}
	if p.ImportIdentity != "" {
		return p.ImportIdentity
	}
	return p.Name
}

func writePackTreeDigests(root string, packs []*packload.Pack, meta map[string]packStageMeta) {
	if root == "" {
		return
	}
	embHash, hasEmbHash := packload.EmbeddedHash()
	type digestItem struct {
		key   string
		entry packTreeDigestEntry
	}
	items := make([]digestItem, len(packs))
	buildEntry := func(p *packload.Pack) digestItem {
		key := packDiffKey(p)
		m := meta[key]
		e := packTreeDigestEntry{
			GitCommit:      m.Commit,
			Source:         m.Source,
			Only:           m.Only,
			Exclude:        m.Exclude,
			FollowSymlinks: m.FollowSymlinks,
			Local:          m.Local || m.WorkingTree || p.Local,
		}
		if p.Official && hasEmbHash {
			e.EmbeddedHash = embHash
		}
		if cached, ok := snapshotDigests.Load(p.Root); ok && p.Projection == nil {
			// Populated from a verified snapshot: its recorded digest stands, no re-hash.
			c := cached.(packTreeDigestEntry)
			e.ContentDigest, e.SourceDigests = c.ContentDigest, c.SourceDigests
		} else if p.Projection != nil {
			e.ContentDigest = p.Projection.Digest
		} else if d, sources, err := packload.ContentDigests(p.Root, packload.PackTreeSourcePaths(p)); err == nil {
			e.ContentDigest, e.SourceDigests = d, sources
			if p.Official && len(m.Only) == 0 && len(m.Exclude) == 0 {
				embeddedDigestCache.Store(p.Root, d)
			}
		}
		return digestItem{key: key, entry: e}
	}
	if len(packs) > 1 {
		var wg sync.WaitGroup
		wg.Add(len(packs))
		for i, p := range packs {
			go func(idx int, pack *packload.Pack) {
				defer wg.Done()
				if pack == nil {
					return
				}
				items[idx] = buildEntry(pack)
			}(i, p)
		}
		wg.Wait()
	} else {
		for i, p := range packs {
			if p == nil {
				continue
			}
			items[i] = buildEntry(p)
		}
	}
	entries := make(map[string]packTreeDigestEntry, len(packs))
	for _, it := range items {
		if it.key != "" {
			entries[it.key] = it.entry
		}
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return
	}
	_ = os.WriteFile(packTreeDigestsPath(root), data, 0o644)
}

// identicalRecordedPackTrees reports whether the staged tree and the booted tree both carry a
// digest record and the records are byte-identical. An unreadable or missing record is not
// identical: the caller then diffs pack by pack.
func identicalRecordedPackTrees(stagedRoot, bootedRoot string) bool {
	if stagedRoot == "" || bootedRoot == "" {
		return false
	}
	staged, errS := os.ReadFile(packTreeDigestsPath(stagedRoot))
	booted, errB := os.ReadFile(packTreeDigestsPath(bootedRoot))
	return errS == nil && errB == nil && bytes.Equal(staged, booted)
}

func readPackTreeDigests(root string) map[string]packTreeDigestEntry {
	if root == "" {
		return nil
	}
	raw, err := os.ReadFile(packTreeDigestsPath(root))
	if err != nil {
		return nil
	}
	var out map[string]packTreeDigestEntry
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// diffPackSets compares the configured packs (this launch's own staging) with the ones the
// running jail booted with.
func diffPackSets(configured, booted []*packload.Pack) packSetDiff {
	return diffPackSetsWithMeta(stagedPacks{packs: configured}, "", booted)
}

// diffPackSetsWithMeta compares configured packs (possibly unstaged in declaration mode) against
// the running jail's booted packs, using recorded digests and immutable source identities in
// bootedRoot/.pack-tree-digests.json when available to avoid redundant full-tree hashing.
func diffPackSetsWithMeta(fresh stagedPacks, bootedRoot string, booted []*packload.Pack) packSetDiff {
	// Two trees whose recorded digests are byte-identical hold the same packs at the same content,
	// so there is nothing to diff: one comparison of two small records, not a pass over each pack.
	if identicalRecordedPackTrees(fresh.root, bootedRoot) {
		return packSetDiff{}
	}
	byName := func(ps []*packload.Pack) map[string]*packload.Pack {
		m := map[string]*packload.Pack{}
		for _, p := range ps {
			m[packDiffKey(p)] = p
		}
		return m
	}
	want, have := byName(fresh.packs), byName(booted)
	bootedDigests := readPackTreeDigests(bootedRoot)
	embHash, hasEmbHash := packload.EmbeddedHash()
	var d packSetDiff
	type digestPair struct {
		name            string
		p               *packload.Pack
		q               *packload.Pack
		pMeta           packStageMeta
		be              packTreeDigestEntry
		hasBootedDigest bool
	}
	var pairs []digestPair
	for key, p := range want {
		name := packDiffLabel(p)
		q, ok := have[key]
		if !ok {
			d.Added = append(d.Added, name)
			continue
		}
		if p.Projection != nil || q.Projection != nil {
			if p.Projection == nil || q.Projection == nil || p.Projection.Digest != q.Projection.Digest {
				d.Changed = append(d.Changed, name)
			}
			continue
		}
		if filepath.Clean(p.Root) == filepath.Clean(q.Root) {
			continue
		}
		pMeta := fresh.meta[key]
		be, hasBootedDigest := bootedDigests[key]
		if hasBootedDigest && be.ContentDigest != "" {
			if p.Official && hasEmbHash && be.EmbeddedHash == embHash &&
				len(pMeta.Only) == 0 && len(pMeta.Exclude) == 0 &&
				len(be.Only) == 0 && len(be.Exclude) == 0 {
				continue
			}
			if !pMeta.Local && !pMeta.WorkingTree && pMeta.Commit != "" &&
				!be.Local && be.GitCommit == pMeta.Commit && be.Source == pMeta.Source &&
				slices.Equal(be.Only, pMeta.Only) && slices.Equal(be.Exclude, pMeta.Exclude) &&
				be.FollowSymlinks == pMeta.FollowSymlinks {
				continue
			}
		}
		pairs = append(pairs, digestPair{
			name:            name,
			p:               p,
			q:               q,
			pMeta:           pMeta,
			be:              be,
			hasBootedDigest: hasBootedDigest,
		})
	}
	if len(pairs) > 0 {
		type digestResult struct {
			name string
			a, b string
			errA error
			errB error
		}
		results := make([]digestResult, len(pairs))
		var wg sync.WaitGroup
		wg.Add(len(pairs) * 2)
		for i, pair := range pairs {
			results[i].name = pair.name
			go func(i int, pair digestPair) {
				defer wg.Done()
				if pair.p.WorkingTreeDigest != "" {
					// A `local` clone's snapshot was removed when the pack resolved; its digest was taken then.
					results[i].a = pair.p.WorkingTreeDigest
				} else if pair.p.Official && len(pair.pMeta.Only) == 0 && len(pair.pMeta.Exclude) == 0 {
					results[i].a, results[i].errA = memoizedPackContentDigest(pair.p.Root)
				} else if fresh.root == "" {
					results[i].a, results[i].errA = packload.StagedContentDigest(pair.p.Root, pair.pMeta.digestFilter())
				} else {
					results[i].a, results[i].errA = packload.ContentDigest(pair.p.Root)
				}
			}(i, pair)
			go func(i int, pair digestPair) {
				defer wg.Done()
				if pair.hasBootedDigest && pair.be.ContentDigest != "" {
					results[i].b = pair.be.ContentDigest
				} else {
					results[i].b, results[i].errB = packload.ContentDigest(pair.q.Root)
				}
			}(i, pair)
		}
		wg.Wait()
		for _, r := range results {
			switch {
			case r.errA != nil:
				d.Unreadable = append(d.Unreadable, r.name+" ("+r.errA.Error()+")")
			case r.errB != nil:
				d.Unreadable = append(d.Unreadable, r.name+" ("+r.errB.Error()+")")
			case r.a != r.b:
				d.Changed = append(d.Changed, r.name)
			}
		}
	}
	for key, p := range have {
		if _, ok := want[key]; !ok {
			d.Removed = append(d.Removed, packDiffLabel(p))
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Strings(d.Changed)
	sort.Strings(d.Unreadable)
	return d
}

func packDiffLabel(p *packload.Pack) string {
	if p.Projection == nil {
		return p.Name
	}
	return fmt.Sprintf("%s (subdir=%q dir=%q)", p.Name, p.Projection.Subdir, p.Projection.Selection.Dir)
}

// attachPackView is the pack set an attach reads: the running jail's own, and what this entry
// composes from it.
type attachPackView struct {
	// staged is the running jail's tree and the packs loaded from it; the configured staging
	// when the jail's tree could not be found (unfound); empty when it would not load
	// (unreadable).
	staged stagedPacks
	// channel is this entry's provider/profile channel, composed over staged.packs.
	channel *packChannel
	// targetCmd is the command this entry execs, with staged.packs' launch flags injected.
	targetCmd string
	// diff is how the configured packs differ from staged.packs.
	diff packSetDiff
	// unfound says why the jail's tree could not be found, or "" when it was.
	unfound string
	// unreadable is true when the jail's tree was found and would not load. Nothing is composed
	// over it, and nothing is refreshed from it.
	unreadable bool
}

// attachPackSkew is why an attach cannot compose what it delivers over the running jail's packs:
// the jail's tree is there and would not load, or what this entry selects fails over the packs in
// it. Either is a KNOWN difference between the jail and this entry, so the attach takes the
// contract gate's disposition (settleAttachSkew): never a ride-along on the configured packs.
type attachPackSkew struct {
	// dir is the jail's tree.
	dir string
	// unreadable: the tree would not load, and err says why. Otherwise err is the composition's
	// refusal over the packs it holds.
	unreadable bool
	err        error
	// diff is how the configured packs differ from the jail's, when the tree loaded.
	diff packSetDiff
}

// runningJailPackView builds the pack set an attach to cname's running jail reads: the jail's
// own tree, loaded, and the channel and command composed over it. fresh is this launch's own
// staging of the config, which nothing binds; channel and targetCmd are what Run composed from
// it.
//
// When the two trees hold the same packs with the same content, what Run composed is already the
// jail's (the declarations are byte-identical), so it is reused. When they differ, the channel is
// composed again over the jail's packs, with the environment Run already hydrated (a second
// env_sources pass could prompt twice), and the launch flags are injected again.
//
// A tree that cannot be FOUND retains the configured staging for source-free selections,
// as attaches before per-launch trees did, and unfound says why. A sourced registration needs
// the running tree's recorded payload authority: without it, the view is an unreadable skew,
// never a guess from current host-cache bytes. A tree found that WILL NOT LOAD is also a skew:
// the jail has packs this yolo's loader refuses, which is what every jail v0.10.0 launched with
// claude binds (that release's claude declares a hook this build removed). Composing from the
// configured packs then would deliver into that jail exactly what OQ-PK2 (c) keeps from it, so it
// is returned as a skew, with the refusal of a selection only the configured packs satisfy.
// tryFastWarmAttachPacks fast-paths a warm attach when a running container's pack-trees/.live
// tree is present and readable. It loads the running jail's booted packs directly from that
// live tree and computes diffPackSetsWithMeta against the configured packs read-only, skipping both
// launch.refresh_configured_packs and throwaway launch.stage_packs work that attach immediately
// discards. The reason is empty when the fast path took the attach; otherwise it names why the
// caller must fall back to full refresh and staging, which the attach's perf span records.
func (o *Options) tryFastWarmAttachPacks(cname, rt string) (stagedPacks, packSetDiff, string) {
	if o.Setup.Kind() != setup.KindJail {
		return stagedPacks{}, packSetDiff{}, "the setup is not a jail"
	}
	if o.NeverAttach || o.FreshHome || o.Update || o.DryRun || o.TrialLayer != nil || o.cachedGoodOwner != "" {
		return stagedPacks{}, packSetDiff{}, "this launch does not attach to the running jail's pack tree"
	}
	if o.earlyApproval != nil {
		return stagedPacks{}, packSetDiff{}, "an early config approval is held for this launch"
	}
	// The orphan sweep the early gate ran under this launch's lock is the answer on whether this
	// workspace's jail runs. An unknown listing is no evidence either way, so it does not close the path.
	if s := o.earlyReap; s != nil && s.known {
		if _, live := s.live[cname]; !live || s.reaped[cname] {
			return stagedPacks{}, packSetDiff{}, "the orphan sweep found no running jail for this workspace"
		}
	}
	liveDir, unfound := runningJailPackTree(cname, rt)
	if liveDir == "" || unfound != "" {
		return stagedPacks{}, packSetDiff{}, "no running-jail pack tree: " + unfound
	}
	if liveDir == paths.LegacyPackStagingDir(cname) {
		return stagedPacks{}, packSetDiff{}, "the running jail has only the shared legacy pack tree"
	}
	kept, use := o.lookUpReceipt(cname, liveDir)
	var booted []*packload.Pack
	var err error
	if kept != nil {
		if booted, err = decodeReceiptPacks(kept.Packs); err != nil {
			// A stored pack that does not decode is a miss: the full check loads the tree again.
			kept, use = nil, receiptUse{Outcome: "miss", Reason: "unreadable"}
		}
	}
	var receipt *attachReceipt
	if kept == nil {
		var reason string
		receipt, reason = o.startReceipt(cname, liveDir)
		switch reason {
		case "":
		case "ineligible":
			use = receiptUse{}
		default:
			use = receiptUse{Outcome: "miss", Reason: reason}
		}
		loadSp := o.Perf.Span("attach.fast_pack_path.load_booted")
		booted, err = loadPackTree(liveDir)
		loadSp.End()
		if err != nil {
			return stagedPacks{}, packSetDiff{receipt: use}, "the running jail's pack tree did not load: " + err.Error()
		}
		// Kept whether or not this path takes the attach: the full path reads the same tree.
		o.bootedTree = newBootedPackTree(liveDir, booted)
		if receipt != nil {
			// Before the payload targets are mapped. A pack the receipt cannot keep leaves Packs nil,
			// and writeOwedReceipt refuses the write.
			receipt.Packs, _ = storeBootedPacks(booted)
		}
	}
	if kept != nil {
		// A match skips resolving the configured packs. The stored names and lines stand in for them.
		packload.MapSkillPayloadTargets(booted, skillPayloadReadingRoot(cname, rt, liveDir))
		adoptPackRecords(booted)
		o.noteWorkspacePacks(kept.workspacePacks())
		o.recordAndRetireLoopholeNames(kept.Configured)
		keptDiff := kept.diff(use)
		o.markFetchedCheckoutsUsed()
		if o.configFullRan && o.configReceiptKey != "" {
			// The config check ran in full and the pack check matched: the stored pack results stand,
			// and the receipt is rewritten under the config's new key.
			owed := *kept
			owed.ConfigKey = o.configReceiptKey
			keptDiff.receipt.Owed = &owed
		}
		return stagedPacks{
			root:      liveDir,
			packs:     booted,
			briefings: quietPackBriefings(booted),
		}, keptDiff, ""
	}
	configured, wsRes, reason := o.configuredPacksForAttachDiff()
	if reason != "" {
		return stagedPacks{}, packSetDiff{receipt: use}, reason
	}
	diff := diffPackSetsWithMeta(configured, liveDir, booted)
	packload.MapSkillPayloadTargets(booted, skillPayloadReadingRoot(cname, rt, liveDir))
	adoptPackRecords(booted)
	o.noteWorkspacePacks(wsRes)
	if o.OnlyPacks == nil {
		o.recordAndRetirePackLoopholes(configured.packs)
	}
	diff.receipt = use
	if receipt != nil && receipt.fill(configured.packs, wsRes, diff) {
		diff.receipt.Owed = receipt
	}
	return stagedPacks{
		root:      liveDir,
		packs:     booted,
		briefings: quietPackBriefings(booted),
	}, diff, ""
}

// fallbackFromFastAttach runs the full pack refresh and staging path when the warm-attach
// fast path cannot compose the entry's channel or grant over the running jail's packs.
func (o *Options) fallbackFromFastAttach(cfg *jsonx.OrderedMap, rt, cname string,
	hostImportExclusions map[string][]string) (stagedPacks, *packChannel, bool) {
	o.fastAttached = false
	o.fastAttachDiff = packSetDiff{}
	o.refreshPacks()
	var staged stagedPacks
	stagedOK := o.withPhase("launch.stage_packs", "Staging packs", func() bool {
		var ok bool
		staged, ok = o.stageRunPacks(cname)
		return ok
	})
	if !stagedOK {
		return stagedPacks{}, nil, false
	}
	staged.hostImportExclusions = selectedHostImportExclusions(hostImportExclusions, staged.packs)
	if !o.applyRepoInstructions(cfg, rt, staged.packs) {
		return stagedPacks{}, nil, false
	}
	o.forkPinned = o.noteForkPins(staged.packs, rt)
	if o.refuseNonPackTreeOverrides(staged.packs) {
		return stagedPacks{}, nil, false
	}
	o.patchedTrees = o.notePatchedTrees(staged.packs)
	if !o.selectCachedGood(rt) {
		return stagedPacks{}, nil, false
	}
	channel, err := o.launchChannel(cfg, staged.packs)
	if err != nil {
		o.printProviderRefusal([]string{"Refusing to launch: " + err.Error()})
		return stagedPacks{}, nil, false
	}
	return staged, channel, true
}

// materializeFreshPacksAfterFastAttach runs full pack refresh and staging when a launch that
// took the warm-attach fast path ends up on the fresh-launch path (either the container stopped
// before the launch lock was acquired, or attachExisting's contract gate restarted it).
func (o *Options) materializeFreshPacksAfterFastAttach(cfg *jsonx.OrderedMap, rt, cname string,
	_ map[string][]string) (stagedPacks, *packChannel, []string, []loopholes.JailDaemonSpec, bool) {
	hostImportExclusions, err := config.LoadHostImportExclusions()
	if err != nil {
		o.pr(o.Stderr).printf("[bold red]Refusing host import exclusions: %s[/bold red]", err)
		return stagedPacks{}, nil, nil, nil, false
	}
	staged, channel, ok := o.fallbackFromFastAttach(cfg, rt, cname, hostImportExclusions)
	if !ok {
		return stagedPacks{}, nil, nil, nil, false
	}
	if err := o.resolveJailGrant(channel); err != nil {
		o.printProviderRefusal([]string{"Refusing to launch: " + err.Error()})
		return stagedPacks{}, nil, nil, nil, false
	}
	injectedArgs := o.Args
	if len(injectedArgs) > 0 {
		injectedArgs = o.injectLaunchFlagsDisclosed(staged.packs, injectedArgs)
	}
	jailDaemons := o.jailDaemonsFor(cfg, rt, staged.packs)
	if o.Sealed {
		jailDaemons = nil
	}
	return staged, channel, injectedArgs, jailDaemons, true
}

// bootedPackTree is a running jail's pack tree as this process loaded it. The tree is never edited
// after the launch that staged it (docs/reference/pack-system.md#oq-pk2), so one load stands for
// the whole attach.
type bootedPackTree struct {
	dir   string
	packs []packload.Pack
}

// newBootedPackTree copies packs, so what the caller goes on to do to them stays out of the record.
func newBootedPackTree(dir string, packs []*packload.Pack) *bootedPackTree {
	t := &bootedPackTree{dir: dir}
	for _, p := range packs {
		t.packs = append(t.packs, *p)
	}
	return t
}

// loadBootedPackTree is loadPackTree, answered from the warm-attach fast path's own load when that
// path read dir and then declined the attach.
func (o *Options) loadBootedPackTree(dir string) ([]*packload.Pack, error) {
	if o.bootedTree == nil || o.bootedTree.dir != dir {
		return loadPackTree(dir)
	}
	packs := make([]*packload.Pack, len(o.bootedTree.packs))
	for i := range o.bootedTree.packs {
		p := o.bootedTree.packs[i]
		packs[i] = &p
	}
	return packs, nil
}

func (o *Options) runningJailPackView(cname, rt string, cfg *jsonx.OrderedMap, fresh stagedPacks,
	channel *packChannel, targetCmd string) (attachPackView, *attachPackSkew) {
	locateSp := o.Perf.Span("attach.running_pack_view.locate_tree")
	dir, unfound := runningJailPackTree(cname, rt)
	locateSp.End()
	if o.fastAttached && dir != "" && dir == fresh.root {
		if owed := o.fastAttachDiff.receipt.Owed; owed != nil {
			o.fastAttachDiff.receipt.Owed = nil
			if reason := o.writeOwedReceipt(cname, dir, owed); reason != "" {
				o.Perf.Note("attach.receipt_write", reason)
			}
		}
		return attachPackView{
			staged:    fresh,
			channel:   channel,
			targetCmd: targetCmd,
			diff:      o.fastAttachDiff,
		}, nil
	}
	if o.fastAttached {
		if configured, _, reason := o.configuredPacksForAttachDiff(); reason == "" {
			fresh.packs = configured.packs
		}
	}
	if dir == "" {
		var rows []string
		for _, p := range fresh.packs {
			for _, row := range p.SourcedSkillRows() {
				if row.Withheld == "" {
					rows = append(rows, fmt.Sprintf("pack %s skills[%d]", p.Name, row.Row))
				}
			}
		}
		if len(rows) > 0 {
			return attachPackView{channel: channel, targetCmd: targetCmd, unreadable: true, unfound: unfound}, &attachPackSkew{dir: paths.PackTreeRoot(cname), unreadable: true, err: fmt.Errorf("cannot refresh %s without the running jail's recorded payload tree (%s) — %s, then launch again to restart with a recorded tree", strings.Join(rows, ", "), unfound, stopRemedy(rt, cname))}
		}
		return attachPackView{staged: fresh, channel: channel, targetCmd: targetCmd, unfound: unfound}, nil
	}
	loadSp := o.Perf.Span("attach.running_pack_view.load_tree")
	booted, err := o.loadBootedPackTree(dir)
	if err != nil {
		loadSp.End()
		return attachPackView{channel: channel, targetCmd: targetCmd, unreadable: true},
			&attachPackSkew{dir: dir, unreadable: true, err: err}
	}
	packload.MapSkillPayloadTargets(booted, skillPayloadReadingRoot(cname, rt, dir))
	loadSp.End()
	diffSp := o.Perf.Span("attach.running_pack_view.diff")
	diff := diffPackSetsWithMeta(fresh, dir, booted)
	diffSp.End()
	view := attachPackView{
		staged:    stagedPacks{root: dir, packs: booted, briefings: quietPackBriefings(booted)},
		channel:   channel,
		targetCmd: targetCmd,
		diff:      diff,
	}
	if view.diff.empty() {
		return view, nil
	}
	composeSp := o.Perf.Span("attach.running_pack_view.compose_channel")
	defer composeSp.End()
	var userEnv *config.HydratedEnv
	if channel != nil {
		userEnv = channel.userEnv
	}
	c, err := o.composePackChannel(cfg, booted, userEnv)
	if err != nil {
		return view, &attachPackSkew{dir: dir, err: err, diff: view.diff}
	}
	view.channel = c
	view.targetCmd = o.injectLaunchFlagsForAttach(booted, o.Args, targetCmd)
	return view, nil
}

// packSkew words an attachPackSkew for the disposition: the headline names the packs the jail
// lacks, not the composition's own remedy, which tells the user to declare what their configured
// pack already declares.
func (o *Options) packSkew(baked string, s *attachPackSkew) attachSkew {
	lines := o.versionSkewLines(baked)
	// Each difference once, unrendered for the briefing (SK-D15) and as a bullet for stderr.
	var diffs []string
	differs := func(d string) {
		diffs = append(diffs, d)
		lines = append(lines, "  • "+d)
	}
	if s.unreadable {
		differs(fmt.Sprintf("This yolo could not read the pack tree it booted from, %s: %v.", s.dir, s.err))
		return attachSkew{
			jail:        "booted from packs this yolo cannot read, so nothing this entry delivers can be composed over them",
			lines:       lines,
			keeps:       ", and its skills and briefing are not refreshed from your configured packs",
			differences: diffs,
		}
	}
	d := s.diff
	jail := "cannot take what this entry selects with the packs it was launched with"
	switch {
	case len(d.Added) > 0:
		jail = "was launched without " + strings.Join(d.Added, ", ") + ", and what this entry selects " +
			"cannot be composed over the packs it has"
	case len(d.Changed) > 0:
		jail = "has other copies of " + strings.Join(d.Changed, ", ") + " than your config, and what " +
			"this entry selects cannot be composed over the packs it has"
	}
	if len(d.Added) > 0 {
		differs("Added to your config since it launched: " + strings.Join(d.Added, ", ") + ".")
	}
	if len(d.Changed) > 0 {
		differs("Changed since it launched: " + strings.Join(d.Changed, ", ") + ".")
	}
	if len(d.Removed) > 0 {
		differs("Removed from your config since it launched: " + strings.Join(d.Removed, ", ") + ".")
	}
	differs(fmt.Sprintf("Over the packs it has: %v.", s.err))
	return attachSkew{jail: jail, lines: lines, differences: diffs}
}

// adoptPackRecords points the process-wide pack records at the running jail's packs, for the
// host-side readers an attach still runs: the skills refresh (jailcontent.SetPackSkillDirs) and
// the briefing's loophole list (the converged loophole set). stagePacks set them from the
// configured staging, which the attach then discards.
//
// The problems each reader reports are not printed again: they are the jail's launch's, which
// printed them, and an attach prints nothing on stdout ahead of its "Attaching" line.
func adoptPackRecords(packs []*packload.Pack) {
	var skills []jailcontent.PackSkillSource
	for _, p := range packs {
		sources, _ := p.SkillsSources()
		skills = append(skills, jailSkillSources(p, sources)...)
	}
	jailcontent.SetPackSkillDirs(routeSkillSources(skills, packs))
	adoptKeeperPackRecords(packs)
}

// adoptKeeperPackRecords points the process-wide loophole records at the staged pack tree's packs
// for the keeper (JL-D35), without scanning pack skills directories that the keeper never renders.
func adoptKeeperPackRecords(packs []*packload.Pack) {
	loopholes.SetPackModules(packLoopholeModules(packs))
	loopholes.SetPackSupersessions(packSupersessions(packs))
}

// quietPackBriefings is packBriefingProses for a set whose problems were already reported, at the
// launch that staged it.
func quietPackBriefings(packs []*packload.Pack) []jailcontent.PackBriefing {
	var out []jailcontent.PackBriefing
	for _, p := range packs {
		sources, _ := p.GovernedSources(packdecl.KindBriefing)
		for _, src := range sources {
			out = append(out, jailcontent.PackBriefing{Name: p.Name, Text: src.Text, Agents: effectiveContributionAgents(src.By), Shipped: p.Official})
		}
	}
	return out
}

// noteBootedPackSetDiffers is the attach's NOTICE (OQ-PK2 (c)): the jail keeps the packs it booted
// with, so a configured change reaches it only through a restart, and the attach says which packs
// differ. Stderr, since the attach's stdout opens with its "Attaching" line and then belongs to the
// command. Silent when nothing differs, and for a tree that would not load, whose account the
// disposition already gave.
func (o *Options) noteBootedPackSetDiffers(rt, cname string, view attachPackView) {
	out := o.pr(o.Stderr)
	if view.unfound != "" {
		out.printf("[yellow]Warning: could not find the pack tree this jail booted with (%s), so this "+
			"attach composes from your configured packs and cannot say whether they differ from "+
			"the jail's.[/yellow]", view.unfound)
		return
	}
	d := view.diff
	if view.unreadable || d.empty() {
		return
	}
	var parts []string
	if len(d.Added) > 0 {
		parts = append(parts, "added "+strings.Join(d.Added, ", "))
	}
	if len(d.Removed) > 0 {
		parts = append(parts, "removed "+strings.Join(d.Removed, ", "))
	}
	if len(d.Changed) > 0 {
		parts = append(parts, "changed "+strings.Join(d.Changed, ", "))
	}
	if len(d.Unreadable) > 0 {
		parts = append(parts, "could not compare "+strings.Join(d.Unreadable, ", "))
	}
	out.printf("[yellow]Notice: your configured packs differ from the ones this jail booted with "+
		"(%s). The jail keeps its own until it restarts: %s once its sessions are done, then "+
		"launch again, picks the change up.[/yellow]", strings.Join(parts, "; "), stopRemedy(rt, cname))
}

// retireLegacyPackStaging removes the shared staging tree a launch before per-launch trees wrote
// (paths.LegacyPackStagingDir), once no jail can hold it: the runtime has ANSWERED that no
// container of cname exists, and this launch holds the workspace launch lock, so no other launch of
// the workspace is creating one. Called by the fresh container path after its stale-container
// removal. "Could not ask" removes nothing, and neither does a container that exists, running or
// not: a jail launched before the change binds this tree, and removing a directory under a live
// bind detaches it.
func (o *Options) retireLegacyPackStaging(cname, rt string) {
	legacyDir := paths.LegacyPackStagingDir(cname)
	if !isDir(legacyDir) {
		return
	}
	if id, known := o.probeExistingContainerForRetire(cname, rt); !known || id != "" {
		return
	}
	_ = os.RemoveAll(legacyDir)
}
