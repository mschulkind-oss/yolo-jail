package jailcontent

// The staging gate (docs/reference/agent-briefings.md#the-staging-gate).
//
// It skips RESTAGING only. The reads that decide the output (the pack collision check, the
// workspace layer read, the tool-skills snapshot read and the built-in render) run on every entry,
// before the gate. The gate digests the inputs it hashes, compares them with a record the last
// complete composition wrote beside the destinations, then checks every staged entry against that
// record's manifest and any recorded notice against the recorded pack source and plugin directories.
// An input that cannot be read, or a field the gate does not hash (a generated layer, aliases, a
// registration reservation on the layer, a problem or an unresolved source), makes the entry NOT a
// match, so the full rebuild runs, as it does without the gate.

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packname"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// stagingRecordName is the record's file, directly under the jail's staging dir and beside the
// destination dirs, never inside one.
const stagingRecordName = ".staging-gate.json"

// stagingGateFormat is bumped whenever the digest or the record changes shape; a record of another
// format is not a match.
const stagingGateFormat = 4

// stagedEntry is one entry of a destination's staged tree, as it is on disk after a composition.
type stagedEntry struct {
	Path string `json:"p"`
	Kind string `json:"k"` // "d" directory, "f" regular file, "l" link
	Mode uint32 `json:"m"`
	Sum  string `json:"s,omitempty"`
	Link string `json:"t,omitempty"`
}

// stagingRecord is what the last COMPLETE composition left: the input digest, the report it
// returned, and every destination's staged entries.
type stagingRecord struct {
	Format int                    `json:"format"`
	Digest string                 `json:"digest"`
	Report *WorkspaceSkillsReport `json:"report"`
	// Dirs are the pack source directories in plan order. They stay out of the digest (the same
	// content can be staged at a new path); stagingMatch compares them only when a notice names one.
	Dirs    []string                 `json:"dirs"`
	Entries map[string][]stagedEntry `json:"entries"`
}

// digestWriter writes length-prefixed fields, so no two different inputs can digest alike.
type digestWriter struct{ h hash.Hash }

func (d digestWriter) str(s string) { fmt.Fprintf(d.h, "%d:%s;", len(s), s) }

func (d digestWriter) strs(ss []string) {
	d.str(strconv.Itoa(len(ss)))
	for _, s := range ss {
		d.str(s)
	}
}

func (d digestWriter) num(n int64) { d.str(strconv.FormatInt(n, 10)) }

func (d digestWriter) flag(b bool) { d.str(strconv.FormatBool(b)) }

// ExecutableIdentity is the running yolo binary's identity: its real path (links followed), size,
// modification time and inode. The staging gate and the briefing gate both digest it, since the
// composer is the running executable. ok is false when the identity cannot be read, which makes the
// caller's entry rebuild.
func ExecutableIdentity() (path string, size, modTime, inode int64, ok bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", 0, 0, 0, false
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	fi, err := os.Stat(exe)
	if err != nil {
		return "", 0, 0, 0, false
	}
	return exe, fi.Size(), fi.ModTime().UnixNano(), fileInode(fi), true
}

// stagingDigest digests every input the gate hashes. ok is false when the entry must rebuild
// regardless: an entry with no declared target has no staged tree to gate, so it writes no record
// (a jail with no packs stages nothing at all); a field the gate does not hash is not a match; and
// so is an input that cannot be read.
func stagingDigest(plan []hostskills.Destination, targets []SkillTarget, preserveMechanics bool,
	layer *workspaceLayer, toolLayer *toolSkillsLayer, builtinSet *builtinSkillSet) (string, bool) {
	if layer == nil || len(targets) == 0 ||
		len(plan) != len(targets) || builtinSet == nil {
		return "", false
	}
	h := sha256.New()
	d := digestWriter{h}
	d.str("format")
	d.num(stagingGateFormat)

	// The composer: the running executable decides what is staged from the same sources.
	exe, size, modTime, inode, ok := ExecutableIdentity()
	if !ok {
		return "", false
	}
	d.str("composer")
	d.str(exe)
	d.num(size)
	d.num(modTime)
	d.num(inode)

	d.str("mode")
	d.flag(preserveMechanics)

	// The LSP plugin: its bytes, or that there is none.
	lsp, hasLSP := RenderLSPPlugin(lspServers)
	d.str("lsp")
	d.flag(hasLSP)
	d.str(string(lsp))

	// The built-in set, as rendered for this entry.
	d.str("builtin")
	names := make([]string, 0, len(builtinSet.files))
	for name := range builtinSet.files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		d.str(name)
		d.str(string(builtinSet.files[name]))
	}
	d.str("builtin-names")
	d.strs(builtinSet.names)
	d.str(builtinSet.prefix)
	d.str(builtinSet.mechanics)

	for i, target := range targets {
		dest := plan[i]
		d.str("dest")
		d.str(target.Staging)
		d.str(target.Dest)
		d.str(target.Agent)
		d.strs(target.ProjectDirs)
		d.strs(target.Reserved)
		writeNotes(d, target.ReservedNotes)
		d.str(dest.Dir)
		d.str(dest.Agent)
		d.strs(dest.Reserved)
		writeNotes(d, dest.ReservedNotes)
		d.num(int64(len(dest.Layers)))
		for _, l := range dest.Layers {
			if len(l.RegistrationReserved) > 0 || len(l.Aliases) > 0 || l.Generated ||
				l.Problem != "" || l.Unresolved {
				return "", false
			}
			d.str("layer")
			d.str(l.Pack)
			d.str(l.Description)
			d.str(fmt.Sprint(l.Tier))
			d.flag(l.InferredTier)
			d.str(l.Namespace)
			d.str(l.BareStep)
			d.str(l.NamespaceStep)
			d.flag(l.Shipped)
			d.flag(l.Local)
			// Each source's content, links followed, as the copier delivers it, in plan order. Its path
			// stays out: the same content can be staged at a new path. stagingMatch checks a notice that
			// names a recorded directory (the record's Dirs) instead.
			d.num(int64(len(l.Sources)))
			for _, src := range l.Sources {
				sum, err := hostskills.SourceDigest(src)
				if err != nil {
					return "", false
				}
				d.str(sum)
			}
			if !digestPlugins(d, l) {
				return "", false
			}
			d.num(int64(len(l.Registrations)))
			for _, row := range l.Registrations {
				if !digestRegistration(d, dest, l, row) {
					return "", false
				}
			}
		}
	}
	d.str("workspace")
	if !digestWorkspace(d, layer, targets) {
		return "", false
	}
	d.str("tools")
	if !digestToolSkills(d, toolLayer) {
		return "", false
	}
	return fmt.Sprintf("%x", h.Sum(nil)), true
}

// digestPlugins hashes each wrapped plugin's tree, links followed, and its own sign-in format. The
// plugin's parsed fields come from that tree; the format is bound to its root (hostskills.writeLayer).
// false means a plugin is nil or its tree cannot be read.
func digestPlugins(d digestWriter, l hostskills.Layer) bool {
	d.num(int64(len(l.Plugins)))
	for _, pl := range l.Plugins {
		if pl == nil {
			return false
		}
		sum, err := hostskills.SourceDigest(pl.Dir)
		if err != nil {
			return false
		}
		d.str(sum)
		format, bound := l.SignInFormats[pl.Dir]
		d.flag(bound)
		d.str(format)
	}
	return true
}

// digestRegistration hashes one sourced-skill row: the delivered name, the withheld reason and the
// outcome state. A row that is withheld, or whose name the destination reserves, stages nothing and
// needs no plan. Any other row must be ready and have a plan, and then its marker and license bytes
// and every staged link go in: the link name and its target text, which is the row's PayloadRoot,
// its plan's Path and the entry, joined as hostskills.RegistrationLinks joins them. The target is
// never opened, because on a Podman launch the host usually cannot read the path the jail reads.
// false means the row is not ready, or has no plan, so the rebuild reports why.
func digestRegistration(d digestWriter, dest hostskills.Destination, l hostskills.Layer, row packload.SourcedSkill) bool {
	name := packname.Delivered(l.Namespace, row.By.SkillBaseName())
	d.str(name)
	d.str(row.Withheld)
	d.str(fmt.Sprint(row.Outcome.State))
	if row.Withheld != "" || dest.IsReserved(name) {
		return true
	}
	if row.Outcome.State != packsrc.SkillReady || row.Plan == nil {
		return false
	}
	p := row.Plan
	d.str(p.Kind)
	d.str(p.MarkerState)
	d.str(string(p.Marker))
	d.str(p.LicenseName)
	d.str(string(p.License))
	d.str(p.Path)
	d.num(int64(len(p.Entries)))
	for _, entry := range p.Entries {
		d.str(filepath.Join(name, entry))
		d.str(filepath.Join(row.PayloadRoot, filepath.FromSlash(p.Path), entry))
	}
	return true
}

// digestToolSkills hashes the tool-skills layer: whether there is one and, if so, its snapshot
// digest, each delivered skill's name, tool and scratch content in order, and each skipped skill
// with its reason. The scratch copy holds no links, so walkStagedTree reads it whole.
func digestToolSkills(d digestWriter, l *toolSkillsLayer) bool {
	d.flag(l != nil)
	if l == nil {
		return true
	}
	d.str(l.report.Digest)
	d.num(int64(len(l.skills)))
	for _, s := range l.skills {
		d.str(s.name)
		d.str(s.tool)
		entries, err := walkStagedTree(s.stored)
		if err != nil {
			return false
		}
		d.num(int64(len(entries)))
		for _, e := range entries {
			d.str(e.Path)
			d.str(e.Kind)
			d.num(int64(e.Mode))
			d.str(e.Sum)
			d.str(e.Link)
		}
	}
	d.num(int64(len(l.report.Skipped)))
	for _, sk := range l.report.Skipped {
		d.str(sk.Name)
		d.str(sk.Tool)
		d.str(sk.Reason)
		d.str(sk.Winner)
	}
	return true
}

// writeNotes writes a map in key order.
func writeNotes(d digestWriter, notes map[string]string) {
	keys := make([]string, 0, len(notes))
	for k := range notes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	d.num(int64(len(keys)))
	for _, k := range keys {
		d.str(k)
		d.str(notes[k])
	}
}

// walkStagedTree lists every entry under root, links unfollowed, in lexical order. An entry that
// is none of a directory, a regular file or a link is an error: the gate cannot prove it.
func walkStagedTree(root string) ([]stagedEntry, error) {
	var out []stagedEntry
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		e := stagedEntry{Path: filepath.ToSlash(rel), Mode: uint32(fi.Mode().Perm())}
		switch {
		case fi.IsDir():
			e.Kind = "d"
		case fi.Mode().IsRegular():
			e.Kind = "f"
			sum, err := fileSum(p)
			if err != nil {
				return err
			}
			e.Sum = sum
		case fi.Mode()&os.ModeSymlink != 0:
			e.Kind = "l"
			if e.Link, err = os.Readlink(p); err != nil {
				return err
			}
		default:
			return fmt.Errorf("staged entry %s is neither a directory, a file nor a link", p)
		}
		out = append(out, e)
		return nil
	})
	return out, err
}

func fileSum(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// readStagingRecord returns the record, or false when it is absent, unreadable or another format.
func readStagingRecord(staging string) (*stagingRecord, bool) {
	data, err := os.ReadFile(filepath.Join(staging, stagingRecordName))
	if err != nil {
		return nil, false
	}
	var rec stagingRecord
	if json.Unmarshal(data, &rec) != nil || rec.Format != stagingGateFormat || rec.Report == nil {
		return nil, false
	}
	return &rec, true
}

// stagedMatches reports whether every destination holds exactly the recorded entries.
func stagedMatches(staging string, targets []SkillTarget, rec *stagingRecord) bool {
	if len(rec.Entries) != len(targets) {
		return false
	}
	for _, t := range targets {
		want, ok := rec.Entries[t.Staging]
		if !ok {
			return false
		}
		got, err := walkStagedTree(filepath.Join(staging, t.Staging))
		if err != nil || !slices.Equal(got, want) {
			return false
		}
	}
	return true
}

// removeStagingRecord drops the record before a rebuild writes a destination, so an interrupted
// rebuild leaves none and the next entry rebuilds.
func removeStagingRecord(staging string) error {
	err := os.Remove(filepath.Join(staging, stagingRecordName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// writeStagingRecord records a complete composition: the digest, the report, and every
// destination's entries as they now stand on disk. Failing to write it does not fail the entry;
// the next entry then simply rebuilds.
func writeStagingRecord(staging, digest string, dirs []string, rep *WorkspaceSkillsReport, targets []SkillTarget) {
	rec := stagingRecord{Format: stagingGateFormat, Digest: digest, Report: rep, Dirs: dirs, Entries: map[string][]stagedEntry{}}
	for _, t := range targets {
		if _, dup := rec.Entries[t.Staging]; dup {
			return
		}
		entries, err := walkStagedTree(filepath.Join(staging, t.Staging))
		if err != nil {
			return
		}
		rec.Entries[t.Staging] = entries
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(staging, stagingRecordName+".tmp-")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return
	}
	if tmp.Close() != nil {
		return
	}
	_ = os.Rename(tmp.Name(), filepath.Join(staging, stagingRecordName))
}

// packSourceDirs is every pack source and wrapped plugin directory in plan order, the list the
// record keeps for check 4.
func packSourceDirs(plan []hostskills.Destination) []string {
	var dirs []string
	for _, dest := range plan {
		for _, l := range dest.Layers {
			dirs = append(dirs, l.Sources...)
			for _, pl := range l.Plugins {
				if pl != nil {
					dirs = append(dirs, pl.Dir)
				}
			}
		}
	}
	return dirs
}

// digestWorkspace hashes the workspace layer's row: exactly what deliver and report read. An
// imported skill's real path stays out, because projectSkillImports makes that directory for one
// entry and removes it afterwards. false means a skill's copy could not be read.
func digestWorkspace(d digestWriter, layer *workspaceLayer, targets []SkillTarget) bool {
	d.num(int64(len(layer.sources)))
	for _, src := range layer.sources {
		d.str(src.rel)
		d.flag(src.imported)
		d.strs(sortedSet(src.names))
		if !src.imported {
			d.str(src.real)
			d.strs(sortedSet(src.entryReals))
		}
	}
	d.num(int64(len(layer.skills)))
	for _, sk := range layer.skills {
		d.str(sk.name)
		d.str(sk.source.rel)
		if !sk.source.imported {
			d.str(sk.real)
		}
		sum, err := hostskills.SourceDigest(sk.stored)
		if err != nil {
			return false
		}
		d.str(sum)
	}
	d.num(int64(len(layer.collOrder)))
	for _, name := range layer.collOrder {
		c := layer.collisions[name]
		if c == nil || c.winner == nil {
			return false
		}
		d.str(name)
		d.str(c.winner.rel)
		d.num(int64(len(c.losers)))
		for _, lo := range c.losers {
			d.str(lo.rel)
		}
	}
	d.num(int64(len(layer.refused)))
	for _, r := range layer.refused {
		d.str(r.Path)
		d.str(r.Reason)
	}
	for _, t := range targets {
		d.num(int64(len(t.ProjectDirs)))
		for _, rel := range t.ProjectDirs {
			d.str(layer.resolveQuiet(rel))
		}
	}
	return true
}

// stagingMatch is the record check for one entry: the record is present and of this format, its
// digest is this entry's, every destination holds exactly its entries (check 3), and, when a
// recorded notice names a recorded pack source directory, this entry's directory list is the same
// (check 4). It returns the recorded report, which the entry replays.
func stagingMatch(staging, digest string, dirs []string, targets []SkillTarget) (*WorkspaceSkillsReport, bool) {
	rec, ok := readStagingRecord(staging)
	if !ok || rec.Digest != digest || !stagedMatches(staging, targets, rec) {
		return nil, false
	}
	if noticeNamesDir(rec.Report, rec.Dirs) && !slices.Equal(rec.Dirs, dirs) {
		return nil, false
	}
	return rec.Report, true
}

// noticeNamesDir reports whether a pack notice of rep names one of dirs.
func noticeNamesDir(rep *WorkspaceSkillsReport, dirs []string) bool {
	for _, n := range rep.PackNotices {
		text := n.Name + "\x00" + n.Detail + "\x00" + strings.Join(n.In, "\x00")
		for _, dir := range dirs {
			if dir != "" && strings.Contains(text, dir) {
				return true
			}
		}
	}
	return false
}

// fileInode is the entry's inode, 0 where the platform does not report one.
func fileInode(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Ino)
	}
	return 0
}
