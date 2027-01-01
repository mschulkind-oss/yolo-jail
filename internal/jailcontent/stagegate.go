package jailcontent

// The staging gate (docs/reference/agent-briefings.md#the-staging-gate), first of its three commits.
//
// It skips RESTAGING only. The reads that decide the output (the pack collision check, the
// workspace layer read, the tool-skills snapshot read and the built-in render) run on every entry,
// before the gate. The gate digests the inputs it can hash now and compares them with a record the
// last complete composition wrote beside the destinations, then checks every staged entry against
// that record's manifest. Any input this commit does not hash yet makes the entry NOT a match, so
// the full rebuild runs, as it does without the gate.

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
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
)

// stagingRecordName is the record's file, directly under the jail's staging dir and beside the
// destination dirs, never inside one.
const stagingRecordName = ".staging-gate.json"

// stagingGateFormat is bumped whenever the digest or the record changes shape; a record of another
// format is not a match.
const stagingGateFormat = 1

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
	Format  int                      `json:"format"`
	Digest  string                   `json:"digest"`
	Report  *WorkspaceSkillsReport   `json:"report"`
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

// stagingDigest digests every input this commit hashes. ok is false when the entry must rebuild
// regardless. An entry with no declared target has no staged tree to gate, so it writes no record
// (a jail with no packs stages nothing at all). Otherwise: an input is not hashed yet (a layer's plugins, registrations or sign-in formats, a
// workspace layer with sources or refusals, a tool-skills layer), or an input cannot be read.
func stagingDigest(plan []hostskills.Destination, targets []SkillTarget, preserveMechanics bool,
	layer *workspaceLayer, toolLayer *toolSkillsLayer, builtinSet *builtinSkillSet) (string, bool) {
	if toolLayer != nil || layer == nil || len(layer.sources) > 0 || len(layer.skills) > 0 ||
		len(layer.refused) > 0 || len(layer.collOrder) > 0 || len(layer.shadowOrd) > 0 ||
		len(layer.heldOrd) > 0 || len(layer.compOrd) > 0 || len(targets) == 0 ||
		len(plan) != len(targets) || builtinSet == nil {
		return "", false
	}
	h := sha256.New()
	d := digestWriter{h}
	d.str("format")
	d.num(stagingGateFormat)

	// The composer: the running executable decides what is staged from the same sources.
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	fi, err := os.Stat(exe)
	if err != nil {
		return "", false
	}
	d.str("composer")
	d.str(exe)
	d.num(fi.Size())
	d.num(fi.ModTime().UnixNano())
	d.num(fileInode(fi))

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
			if len(l.Plugins) > 0 || len(l.Registrations) > 0 || len(l.SignInFormats) > 0 ||
				len(l.RegistrationReserved) > 0 || len(l.Aliases) > 0 || l.Generated ||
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
			// A source's content, links followed, as the copier delivers it. Its path is hashed
			// too: a notice can name it, so a moved source is a rebuild, not a silent match.
			d.strs(l.Sources)
			for _, src := range l.Sources {
				sum, err := hostskills.SourceDigest(src)
				if err != nil {
					return "", false
				}
				d.str(sum)
			}
		}
	}
	d.str("workspace-none")
	d.str("tools-none")
	return fmt.Sprintf("%x", h.Sum(nil)), true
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
func writeStagingRecord(staging, digest string, rep *WorkspaceSkillsReport, targets []SkillTarget) {
	rec := stagingRecord{Format: stagingGateFormat, Digest: digest, Report: rep, Entries: map[string][]stagedEntry{}}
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

// fileInode is the entry's inode, 0 where the platform does not report one.
func fileInode(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Ino)
	}
	return 0
}
