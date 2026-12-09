package cli

// applyhostfiles.go is the `yolo host apply` call site for the `files` kind: a pack's owned
// tree, written into the real home instead of bind-mounted into a jail.
//
// It shares the ownership record with skill delivery (hostSkillsManifestPath) rather than
// keeping a second one. Both answer the same question about the same home — "did yolo write
// this path?" — and two records could disagree, at which point neither is evidence. The
// record is keyed by absolute destination, so a skills entry and a files entry cannot
// collide in it.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// Package-level seams for manifest I/O so regression tests can pin single-load/single-save
// behavior across the pack render loop through applyHostSurveyed.
var (
	loadHostFilesManifest = hostskills.LoadManifest
	saveHostFilesManifest = func(m *hostskills.Manifest, path string) error { return m.Save(path) }
)

// hostFilesManifest shares one loaded hostskills.Manifest across all packs in a single
// applyHostSurveyed pack render loop so the ownership record is read and written at most once
// per apply instead of once per pack.
type hostFilesManifest struct {
	path    string
	man     *hostskills.Manifest
	loadErr error
	loaded  bool
	warned  bool
	dirty   bool
}

func newHostFilesManifest(path string) *hostFilesManifest {
	return &hostFilesManifest{path: path}
}

func (m *hostFilesManifest) load() (*hostskills.Manifest, error) {
	if !m.loaded {
		m.man, m.loadErr = loadHostFilesManifest(m.path)
		m.loaded = true
	}
	return m.man, m.loadErr
}

func (m *hostFilesManifest) warnLoadError(pr richtext.Printer) {
	if m.loadErr != nil && !m.warned {
		m.warned = true
		pr.Printf("  [yellow]⚠ files: %v — treating every existing path as yours[/yellow]", m.loadErr)
	}
}

func (m *hostFilesManifest) save(pr richtext.Printer) {
	if !m.dirty || !m.loaded || m.man == nil {
		return
	}
	if err := saveHostFilesManifest(m.man, m.path); err != nil {
		pr.Printf("  [yellow]⚠ files: could not save the ownership record: %v[/yellow]", err)
		pr.Printf("  [dim]  (the files were written; the next apply will treat them as " +
			"yours and leave them alone)[/dim]")
	}
}

// applyHostFiles writes one pack's `files` contributions into the real home and prints one
// line per file. write=false is the observe posture.
//
// packs is the whole selection, which a PATCHED EXTENSION's owning agent pack is read from: its arm
// is renderHostTrees (hosttrees.go), since the plain render skips a contribution with no `from`.
func applyHostFiles(pr richtext.Printer, errw io.Writer, p *packload.Pack, packs []*packload.Pack, home, stamp string,
	write bool, survey *hostApplySurvey) int {
	batch := newHostFilesManifest(hostSkillsManifestPath())
	rc := applyHostFilesWithManifest(pr, errw, p, packs, home, stamp, write, survey, batch)
	if write {
		batch.save(pr)
	}
	return rc
}

// applyHostFilesWithManifest is applyHostFiles backed by a caller-owned hostFilesManifest so
// applyHostSurveyed loads and saves the ownership record at most once across its pack loop.
// A corrupt or missing record still fails closed independently of skill delivery: LoadManifest
// returns an empty manifest alongside the error so every existing path is treated as the user's.
func applyHostFilesWithManifest(pr richtext.Printer, errw io.Writer, p *packload.Pack, packs []*packload.Pack,
	home, stamp string, write bool, survey *hostApplySurvey, batch *hostFilesManifest) int {
	if batch == nil {
		batch = newHostFilesManifest(hostSkillsManifestPath())
	}
	man, err := batch.load()
	if !declaresKind(p, packdecl.KindFiles) && (err != nil || !ownsFilesEntry(man, p.Name)) {
		// Nothing to render, and nothing an earlier render of this pack wrote that the retire
		// (entrypoint.RenderHostFiles) could act on: a pack that STOPPED declaring `files`
		// still gets its old output retired, which is why this is not a bare declaresKind
		// check. Quiet on an unreadable record, which a pack that renders files reports.
		return 0
	}
	batch.warnLoadError(pr)

	archiveRoot := hostArchiveRoot(string(packdecl.KindFiles))
	results, rerr := entrypoint.RenderHostFiles(p, home, entrypoint.HostFilesRequest{
		Manifest: man,
		// The kind's OWN bucket (V3). It shared `archive/skills` with every other host kind,
		// so a replaced `files` copy landed under a directory named for skills — the one place
		// a user looking for it will not look. The ownership RECORD is still shared with skill
		// delivery (see the file header); the archive is not, because they answer different
		// questions: one is keyed by path and must not fork, the other is a place a human
		// browses and must say what it holds.
		ArchiveRoot: archiveRoot,
		Stamp:       stamp,
	}, !write)
	if rerr != nil {
		// The pack's failure, stated once by its group above the verdict (hostapplyfailures.go).
		survey.noteRenderFailure(p.Name, "files: "+rerr.Error())
		return 1
	}
	results = append(results, renderHostTrees(p, packs, home, man, !write)...)
	verbose := reportVerbose()
	var updated, removed int
	var archived bool
	for _, r := range results {
		// tierRun: a `files` render only writes paths this kind's ownership record says are
		// yolo's, and archives the previous copy of one before replacing it — so nothing of
		// the user's leaves the home at a destination this loop reports.
		if r.Retire {
			// A path the pack NO LONGER ships. The launch gate shows these lines itself, since
			// its apply's report is buffered (reportGateFilesRetires); and one the retire did
			// NOT change (left in place, refused) is not "in sync", so it skips the count.
			survey.noteFilesRetire(r)
			if r.WouldChange {
				survey.note(tierRun, string(packdecl.KindFiles), r.Surface, r.Path, true)
			}
		} else {
			survey.note(tierRun, string(packdecl.KindFiles), r.Surface, r.Path, r.WouldChange)
		}
		// An UNCHANGED file is detail (report-tiers.md's tier 2): the verdict counts it, and
		// --verbose lists it. A change prints, and so does a refusal, which no count states.
		// A FALLBACK TAKEN prints too (pi-extension-store-builds.md XB-D7: "each fallback taken is
		// said"): the agent installs an extension itself where yolo renders no tree.
		tier := tierRun
		// An orphan the retire LEFT because the user changed it prints too: it is the user's to
		// remove, and the line carries the command. Adopted files print on the apply that records
		// ownership so the user sees what yolo took over.
		if strings.HasPrefix(r.Action, "refused") || strings.HasPrefix(r.Action, hostFallbackAction) ||
			strings.HasPrefix(r.Action, entrypoint.HostFilesLeftAction) ||
			strings.HasPrefix(r.Action, hostSkippedAction) ||
			strings.HasPrefix(r.Action, "adopted") || strings.HasPrefix(r.Action, "would adopt") {
			tier = tierLoss
		}
		if verbose || tier == tierLoss {
			reportDestination(pr, tier, r.WouldChange,
				"  [cyan]%-20s[/cyan] %s  [dim]%s[/dim]", r.Surface, r.Action, r.Path)
			continue
		}
		if !r.WouldChange {
			continue
		}
		if r.Retire || strings.HasPrefix(r.Action, "removed") || strings.HasPrefix(r.Action, "would remove") {
			removed++
		} else {
			updated++
		}
		if write && strings.Contains(r.Action, "archived to ") {
			archived = true
		}
	}
	if !verbose && (updated > 0 || removed > 0) {
		var parts []string
		if updated > 0 {
			if write {
				parts = append(parts, fmt.Sprintf("%d updated", updated))
			} else {
				parts = append(parts, fmt.Sprintf("%d would update", updated))
			}
		}
		if removed > 0 {
			if write {
				parts = append(parts, fmt.Sprintf("%d removed", removed))
			} else {
				parts = append(parts, fmt.Sprintf("%d would remove", removed))
			}
		}
		summary := strings.Join(parts, ", ")
		if archived {
			summary += " (archived to " + filepath.Join(string(archiveRoot), stamp, p.Name) + ")"
		}
		pr.Printf("  [cyan]%-20s[/cyan] %s", p.Name+"/files", summary)
	}
	if write {
		batch.dirty = true
	}
	return 0
}

// ownsFilesEntry reports whether the ownership record names a path of pack's that a `files`
// render wrote and that is still there: a regular file (the shape every render writes), or any
// path with a content digest (only the `files` render keeps one), so a recorded file the user
// replaced with a link or a directory still reaches the retire and its left-in-place line. A
// patched extension's link or a pre-composition skill directory, with no digest, does not.
func ownsFilesEntry(man *hostskills.Manifest, pack string) bool {
	for _, dest := range man.EntriesOwnedBy(pack) {
		fi, err := os.Lstat(dest)
		if err != nil {
			continue
		}
		if _, digest := man.Digest(dest); digest || fi.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// declaresKind reports whether the pack declares at least one contribution of this kind.
func declaresKind(p *packload.Pack, kind packdecl.Kind) bool {
	for _, c := range p.Decl.Contributions() {
		if c.Kind == kind {
			return true
		}
	}
	return false
}
