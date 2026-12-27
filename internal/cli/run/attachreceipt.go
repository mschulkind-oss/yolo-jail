package run

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// The attach receipt is a fail-closed record kept beside a running jail's pack tree (design §3).
// This file holds its format, the stamp comparison, and the reader and writer. Nothing calls the
// reader or writer yet; a later task wires them into the attach.

// attachReceiptVersion is the only format version a reader accepts.
const attachReceiptVersion = 3

// attachReceiptMaxBytes bounds what a reader will open (design §3, 8 MiB).
const attachReceiptMaxBytes = 8 << 20

// receiptRow is one named input of the stamp. Identity is a hash, never a raw value.
type receiptRow struct{ Name, Identity string }

// attachReceipt is the stored record: the stamp the pack check read, the pack results it found,
// and what each workspace line said. Nothing in it is a loaded pack; a later read of it uses only
// names and paths.
type attachReceipt struct {
	Stamp      []receiptRow
	Packs      []json.RawMessage // the booted packs, as packload.EncodePackReceipt wrote them, in tree order; nil when they could not be stored
	Local      []receiptLocalPack
	Clones     []receiptClone
	Fetched    []receiptFetched
	Configured []packLoopholeNames // each configured pack, for the loophole record
	Added      []string            // the difference, as packSetDiff
	Removed    []string
	Changed    []string
	Workspace  []receiptWorkspacePack // what noteWorkspacePacks prints
	ConfigKey  string                 // the config cache key of the clean config check this receipt stands for
}

// receiptWorkspacePack is one workspace-selected pack line the attach prints.
type receiptWorkspacePack struct {
	Name, File string
	Status     config.WorkspacePackStatus
}

// receiptUse is what one pack check did with the receipt. The zero value is "ineligible".
type receiptUse struct {
	Outcome string // "hit" or "miss"
	Reason  string
	Owed    *attachReceipt // what a full check found and has not written yet
}

// receiptHeader is the first line of the file: the format version and the SHA-256 of the body
// line that follows it.
type receiptHeader struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

// receiptNow is the clock a writer uses for its freshness rule. A test sets it forward; it never
// sleeps.
var receiptNow = time.Now

// attachReceiptPath is the receipt's file name beside tree, never inside it.
func attachReceiptPath(tree string) string { return tree + ".attach-receipt.json" }

// firstStampDifference names the first row where stored and now differ, and returns "" when they
// are equal. A row present on one side only is named too. It reads nothing and changes nothing.
func firstStampDifference(stored, now []receiptRow) string {
	n := len(stored)
	if len(now) > n {
		n = len(now)
	}
	for i := 0; i < n; i++ {
		switch {
		case i >= len(now):
			return stored[i].Name
		case i >= len(stored):
			return now[i].Name
		case stored[i] != now[i]:
			return stored[i].Name
		}
	}
	return ""
}

// errReceiptTooLarge is the writer's refusal of a receipt over attachReceiptMaxBytes.
var errReceiptTooLarge = errors.New("attach receipt is too large to store")

// writeAttachReceipt stores r beside tree: a header line, then the body line, written to a
// temporary file in the same directory and renamed into place, so a reader never sees half of it.
func writeAttachReceipt(tree string, r attachReceipt) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	header, err := json.Marshal(receiptHeader{Version: attachReceiptVersion, SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.Write(header)
	buf.WriteByte('\n')
	buf.Write(body)
	buf.WriteByte('\n')
	if buf.Len() > attachReceiptMaxBytes {
		return errReceiptTooLarge
	}

	path := attachReceiptPath(tree)
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once the rename has moved it
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// readAttachReceipt returns the stored receipt beside tree, or a reason it is not usable: "absent"
// when there is no file, "unreadable" for anything damaged or not a plain file of this user,
// "version" for another format version, and "checksum" when the body does not hash to the header's
// value. A refused read returns no contents.
func readAttachReceipt(tree string) (attachReceipt, string) {
	path := attachReceiptPath(tree)
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return attachReceipt{}, "absent"
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > attachReceiptMaxBytes {
		return attachReceipt{}, "unreadable"
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return attachReceipt{}, "unreadable"
	}
	// O_NOFOLLOW refuses a symlink swapped in after the Lstat above.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return attachReceipt{}, "unreadable"
	}
	raw, err := readAllCapped(f, attachReceiptMaxBytes)
	f.Close()
	if err != nil {
		return attachReceipt{}, "unreadable"
	}
	nl := bytes.IndexByte(raw, '\n')
	if nl < 0 {
		return attachReceipt{}, "unreadable"
	}
	var h receiptHeader
	if err := json.Unmarshal(raw[:nl], &h); err != nil {
		return attachReceipt{}, "unreadable"
	}
	if h.Version != attachReceiptVersion {
		return attachReceipt{}, "version"
	}
	body := bytes.TrimSuffix(raw[nl+1:], []byte("\n"))
	var r attachReceipt
	if err := json.Unmarshal(body, &r); err != nil {
		return attachReceipt{}, "unreadable"
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != h.SHA256 {
		return attachReceipt{}, "checksum"
	}
	return r, ""
}

// readAllCapped reads f to its end, failing if it holds more than limit bytes.
func readAllCapped(f *os.File, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("attach receipt over its size limit")
	}
	return raw, nil
}

// receiptLocalPack is what the local-packs row needs from one file:// entry.
// receiptLocalPack is what the local-packs row needs from one local pack: its name, its directory,
// and, for a pack whose repo-relative sources (RepoPaths) read from its repository (RepoRoot), those
// sources, so an edit to one of them changes the row.
type receiptLocalPack struct {
	Name, Dir string
	RepoRoot  string
	RepoPaths []string
}

// receiptFetched is what the fetched row needs from one fetched git entry: its name and address.
// The row hashes the commit the mirror resolves the address to, so a fetch that moves it changes the stamp.
type receiptFetched struct{ Name, Source string }

// receiptClone is what the clones row needs from one `local` entry: its launch record, the
// clone, the branch and the pack's scope inside the tree. The row hashes the record and the
// committed tree of the branch under the scope, so an edit to a file the pack reads changes it.
type receiptClone struct {
	Name, Clone, Ref, Scope string
	RepoPaths               []string // the repo-relative sources the pack reads, from the clone's manifest
}

// stampInputs is what gatherStamp cannot find by itself.
type stampInputs struct {
	CName, Setup, Tree string
	Files              []config.SourceFile // what the config load read
	Local              []receiptLocalPack
	Clones             []receiptClone
	Fetched            []receiptFetched
	ConfigDump         string // the merged config, dumped once straight after the load
}

// stampablePacks keeps what the stamp needs of each entry, or returns false when one of them
// cannot be stamped by reading files alone.
func stampablePacks(entries []config.PackEntry) ([]receiptLocalPack, []receiptClone, []receiptFetched, bool) {
	var out []receiptLocalPack
	var clones []receiptClone
	var fetched []receiptFetched
	for _, e := range entries {
		if e.Local != "" {
			c, ok := stampableClone(e)
			if !ok {
				return nil, nil, nil, false
			}
			clones = append(clones, c)
			continue
		}
		if e.Embedded() {
			continue // the yolo row covers it
		}
		if !e.IsLocal() {
			// A fetched git pack is read from its mirror and checkout, which the fetched row stamps.
			addr, err := packsrc.Parse(e.Source)
			if err != nil || addr.Kind != packsrc.KindGit || addr.Ref == "" {
				return nil, nil, nil, false
			}
			fetched = append(fetched, receiptFetched{Name: e.Name, Source: e.Source})
			continue
		}
		dir := e.LocalPath
		if dir == "" {
			addr, err := packsrc.Parse(e.Source)
			if err != nil || addr.Path == "" {
				return nil, nil, nil, false
			}
			dir = addr.Path
		}
		dir = filepath.Join(dir, filepath.FromSlash(e.Subdir))
		if !isDir(dir) {
			return nil, nil, nil, false
		}
		repoPaths := packload.PlanRepoSourcesFromRoot(dir)
		if len(repoPaths) > 0 {
			// The sources read from the repository the address names (source = the repo, subdir = the pack).
			addr, err := packsrc.Parse(e.Source)
			if err != nil || !addr.IsLocal() || addr.Path == "" || e.Subdir == "" {
				return nil, nil, nil, false
			}
			out = append(out, receiptLocalPack{Name: e.Name, Dir: dir, RepoRoot: addr.Path, RepoPaths: repoPaths})
			continue
		}
		out = append(out, receiptLocalPack{Name: e.Name, Dir: dir})
	}
	return out, clones, fetched, true
}

// stampableClone reads the launch record of a committed `local` clone entry. A dirty clone, a
// missing record or a record for another clone, ref or copy rule is not stampable: the launch
// reads a copy this stamp does not describe.
func stampableClone(e config.PackEntry) (receiptClone, bool) {
	if e.LocalDirty {
		return receiptClone{}, false
	}
	addr, err := packsrc.Parse(e.Source)
	if err != nil || addr.Kind != packsrc.KindGit {
		return receiptClone{}, false
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	rec, err := store.LoadLocalCopyRecord(e.Name)
	if err != nil || rec == nil {
		return receiptClone{}, false
	}
	ref := strings.TrimPrefix(addr.Ref, "refs/heads/")
	if rec.Copy != packsrc.CopyWorkingTree || rec.Clone != e.Local || rec.Ref != ref || rec.LocalDirty != e.LocalDirty {
		return receiptClone{}, false
	}
	scope := strings.Trim(path.Join(addr.Path, e.Subdir), "/")
	// The repo-relative sources come from the clone's pack directory, as the resolver plans them.
	repo := packload.PlanRepoSourcesFromRoot(filepath.Join(e.Local, filepath.FromSlash(addr.Path), filepath.FromSlash(e.Subdir)))
	return receiptClone{Name: e.Name, Clone: e.Local, Ref: ref, Scope: scope, RepoPaths: repo}, true
}

// clonesRow hashes one clone: its record identity and the blob ids of its committed branch under
// the pack's scope and under each repo-relative source, read with one git ls-tree. A failed read is
// not exact and so not stampable.
func (o *Options) clonesRow(s stampHash, c receiptClone) {
	s.text(c.Name, c.Clone, c.Ref, c.Scope)
	key := c.Clone + "\x00" + c.Ref + "\x00" + c.Scope + "\x00" + strings.Join(c.RepoPaths, "\x00")
	out, seen := o.cloneTreeMemo[key]
	if !seen {
		scope := c.Scope
		if scope == "" {
			scope = "." // the pack sits at the repository root
		}
		args := append([]string{"ls-tree", "-r", "-z", "refs/heads/" + c.Ref, "--", scope}, c.RepoPaths...)
		var ok bool
		out, ok = gitReadOnly(c.Clone, args...)
		if !ok {
			*s.bad = true
			return
		}
		if o.cloneTreeMemo == nil {
			o.cloneTreeMemo = map[string]string{}
		}
		o.cloneTreeMemo[key] = out
	}
	// A repo-relative source the tree no longer holds (removed, or moved out of the branch) leaves
	// nothing for ls-tree to list: that is unstampable, not an empty row.
	listed := map[string]bool{}
	for _, rec := range strings.Split(out, "\x00") {
		if i := strings.IndexByte(rec, '\t'); i >= 0 {
			listed[rec[i+1:]] = true
		}
	}
	for _, rp := range c.RepoPaths {
		found := false
		for p := range listed {
			if p == rp || strings.HasPrefix(p, rp+"/") {
				found = true
				break
			}
		}
		if !found {
			*s.bad = true
			return
		}
	}
	s.text(out)
}

// stampHash collects one row. bad is set by anything it could not read exactly.
type stampHash struct {
	h      hash.Hash
	newest *time.Time
	bad    *bool
}

func (s stampHash) text(parts ...string) {
	for _, p := range parts {
		fmt.Fprintf(s.h, "%d:%s|", len(p), p)
	}
}

// contents adds a file's path and bytes, or says it is absent.
func (s stampHash) contents(path string) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		s.text(path, "absent")
		return
	}
	fi, serr := os.Stat(path)
	if err != nil || serr != nil {
		*s.bad = true
		return
	}
	s.text(path, "present", string(b))
	s.seen(fi)
}

// identity adds a file's name, size, mode, times and inode.
func (s stampHash) identity(name string, fi os.FileInfo) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		*s.bad = true
		return
	}
	s.text(name, fmt.Sprint(fi.Size(), fi.Mode(), fi.ModTime().UnixNano(),
		statChangeTime(st).UnixNano(), st.Ino))
	s.seen(fi)
}

// seen keeps the newest change time, for the writer's rule about fresh files.
func (s stampHash) seen(fi os.FileInfo) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if c := statChangeTime(st); c.After(*s.newest) {
			*s.newest = c
		}
	}
}

// tree adds every file under dir, by fingerprintDir's rules: it follows links, skips .git and
// node_modules, and refuses a link cycle, a dangling link and more than 50,000 entries.
func (s stampHash) tree(dir, rel string, active map[string]bool, n *int) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || active[real] {
		*s.bad = true
		return
	}
	active[real] = true
	defer delete(active, real)
	ents, err := os.ReadDir(dir)
	if err != nil {
		*s.bad = true
		return
	}
	for _, de := range ents {
		*n++
		p, r := filepath.Join(dir, de.Name()), path.Join(rel, de.Name())
		link := de.Type()&fs.ModeSymlink != 0
		fi, err := os.Stat(p)
		switch {
		case de.Name() == "node_modules" && (link || de.IsDir()), de.Name() == ".git" && de.IsDir():
			continue
		case err != nil || *n > 50000:
			*s.bad = true
			return
		}
		if link {
			target, err := os.Readlink(p)
			if err != nil {
				*s.bad = true
				return
			}
			s.text(r, "->", target)
		}
		if fi.IsDir() {
			s.text(r + "/")
			s.tree(p, r, active, n)
			continue
		}
		s.identity(r, fi)
	}
}

// gatherStamp reads every input of the pack check (design §4.1) and returns its rows, always the
// same nine in the same order, with the newest change time among the files it read. ok is false
// when an input could not be stamped exactly. A new input of the config check or the pack check
// must join it.
func (o *Options) gatherStamp(in stampInputs) (rows []receiptRow, newest time.Time, ok bool) {
	bad := config.InJail() && config.IsJailOwnWorkspace(o.Workspace)
	row := func(name string, fill func(s stampHash)) {
		s := stampHash{h: sha256.New(), newest: &newest, bad: &bad}
		fill(s)
		rows = append(rows, receiptRow{Name: name, Identity: hex.EncodeToString(s.h.Sum(nil))})
	}
	walk := func(s stampHash, dir string) {
		n := 0
		s.text(dir)
		s.tree(dir, "", map[string]bool{}, &n)
	}
	row("running-jail", func(s stampHash) {
		s.text(in.CName, in.Setup, filepath.Base(in.Tree), readLiveLaunchID(in.CName), fmt.Sprint(o.inContainer()))
	})
	row("booted-tree", func(s stampHash) {
		s.contents(filepath.Join(in.Tree, packload.PackTreeRecordName))
		s.contents(packTreeDigestsPath(in.Tree))
	})
	row("yolo", func(s stampHash) {
		embedded, ok := packload.EmbeddedHash()
		exe, err := version.ExecutablePath()
		if !ok || err != nil {
			bad = true
			return
		}
		fi, err := os.Stat(exe)
		if err != nil {
			bad = true
			return
		}
		s.text(version.CommitLabel(), version.StampLabel(), embedded)
		s.identity(exe, fi)
	})
	row("skill-payloads", func(s stampHash) {
		entries, err := os.ReadDir(filepath.Join(in.Tree, packload.SkillPayloadTreeDir))
		if errors.Is(err, fs.ErrNotExist) {
			s.text("absent")
			return
		}
		if err != nil {
			*s.bad = true
			return
		}
		for _, e := range entries {
			fi, err := e.Info()
			if err != nil {
				*s.bad = true
				return
			}
			s.text(e.Name())
			s.identity(e.Name(), fi)
		}
	})
	row("config", func(s stampHash) {
		merged := in.ConfigDump
		if merged == "" && o.stagingCfg != nil {
			// The config gate's dump is the one every stamp of this attach shares; a caller that did
			// not take it dumps the same merged config here.
			merged, _ = jsonx.DumpsCompact(o.stagingCfg)
		}
		if merged == "" {
			bad = true
			return
		}
		s.text(merged)
		for _, f := range in.Files {
			// Both what the load read and what is there now, so an edit in between shows.
			s.text(f.SHA256)
			s.contents(f.Path)
		}
		s.contents(config.WorkspaceFilePath(o.Workspace))
		s.contents(config.ImportedFilePath(o.Workspace))
	})
	row("locks", func(s stampHash) {
		s.contents(packsrc.LockPath(paths.UserConfigPath()))
		s.contents(packsrc.SkillsLockPath(paths.UserConfigPath()))
	})
	row("local-pack-dir", func(s stampHash) {
		if _, err := os.Lstat(paths.LocalPackDir()); errors.Is(err, fs.ErrNotExist) {
			s.text("absent")
			return
		}
		walk(s, paths.LocalPackDir())
	})
	row("local-packs", func(s stampHash) {
		for _, p := range in.Local {
			s.text(p.Name)
			walk(s, p.Dir)
			for _, rp := range p.RepoPaths {
				// A missing source, or one the walk cannot read, leaves the stamp unstampable.
				full := filepath.Join(p.RepoRoot, filepath.FromSlash(rp))
				fi, err := os.Stat(full)
				if err != nil {
					*s.bad = true
					return
				}
				if fi.IsDir() {
					s.text(rp + "/")
					n := 0
					s.tree(full, rp, map[string]bool{}, &n)
					continue
				}
				s.text(rp)
				s.identity(rp, fi)
			}
		}
		for _, c := range in.Clones {
			o.clonesRow(s, c)
		}
		var addrs []packsrc.Addr
		for _, f := range in.Fetched {
			a, err := packsrc.Parse(f.Source)
			if err != nil {
				*s.bad = true
				return
			}
			addrs = append(addrs, a)
		}
		commits, err := (&packsrc.Store{Dir: paths.PacksDir()}).ExistingCommits(addrs)
		if err != nil {
			*s.bad = true
			return
		}
		for i, f := range in.Fetched {
			s.text(f.Name, f.Source, commits[i])
		}
	})
	row("command-line", func(s stampHash) {
		profiles, err := json.Marshal(o.ProfileFlags()) // sorts its map's keys
		if err != nil {
			bad = true
			return
		}
		s.text(o.Workspace, string(profiles))
	})
	row("environment", func(s stampHash) {
		env := os.Environ()
		sort.Strings(env)
		for _, kv := range env {
			name, _, _ := strings.Cut(kv, "=")
			if stampedEnv(name) {
				s.text(kv)
			}
		}
	})
	return rows, newest, !bad
}

// stampedEnv reports whether the environment row covers name. The five it leaves out change on
// every launch, and neither check reads them.
func stampedEnv(name string) bool {
	switch name {
	case WrapperStartNSEnv, jailtrace.Env, paths.LaunchInvocationEnv, paths.LaunchIDEnv, entrypoint.SessionIDEnv:
		return false
	case "HOME":
		return true
	}
	return strings.HasPrefix(name, "YOLO_") ||
		strings.HasPrefix(name, "XDG_") && strings.HasSuffix(name, "_HOME")
}

// storeBootedPacks encodes the packs a full check loaded, before any attach maps their payload
// targets. It refuses, with an error, unless every pack decodes to a value equal to the one loaded.
func storeBootedPacks(booted []*packload.Pack) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, 0, len(booted))
	for _, p := range booted {
		enc, err := packload.EncodePackReceipt(p)
		if err != nil {
			return nil, err
		}
		back, err := packload.DecodePackReceipt(enc)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(back, p) {
			return nil, fmt.Errorf("pack %s does not decode to the value it was loaded as", p.Name)
		}
		out = append(out, enc)
	}
	return out, nil
}

// decodeReceiptPacks rebuilds the packs a receipt stored, in tree order.
func decodeReceiptPacks(stored []json.RawMessage) ([]*packload.Pack, error) {
	if len(stored) == 0 {
		return nil, nil
	}
	out := make([]*packload.Pack, 0, len(stored))
	for _, raw := range stored {
		p, err := packload.DecodePackReceipt(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// startReceipt takes the first stamp of a full pack check, before the running jail's tree is
// loaded. It returns the reason no receipt can be made: "ineligible" for a launch that never reads
// or writes one, and "unstampable" when an input cannot be stamped exactly.
func (o *Options) startReceipt(cname, tree string) (*attachReceipt, string) {
	if o.EnvPacks != nil || o.OnlyPacks != nil || o.Sealed {
		return nil, "ineligible"
	}
	sp := o.loadSharedPacks()
	if sp == nil {
		return nil, "ineligible"
	}
	local, clones, fetched, ok := stampablePacks(sp.entries)
	if !ok {
		return nil, "unstampable"
	}
	rows, _, ok := o.gatherStamp(o.stampInputsFor(cname, tree, o.configSources.Files(), local, clones, fetched))
	if !ok {
		return nil, "unstampable"
	}
	return &attachReceipt{Stamp: rows, Local: local, Clones: clones, Fetched: fetched, ConfigKey: o.configReceiptKey}, ""
}

// fill adds the pack results of a full check to r. It returns false, and the receipt is not
// usable, when a pack's content could not be hashed.
func (r *attachReceipt) fill(configured []*packload.Pack, ws config.WorkspacePacksResult, diff packSetDiff) bool {
	if len(diff.Unreadable) > 0 {
		return false
	}
	r.Configured = loopholeNamesOf(configured)
	r.Added, r.Removed, r.Changed = diff.Added, diff.Removed, diff.Changed
	r.Workspace = nil
	for _, outcome := range ws.Outcomes {
		switch outcome.Status {
		case config.WorkspacePackAdmitted, config.WorkspacePackAlsoUser, config.WorkspacePackVetoed:
			r.Workspace = append(r.Workspace, receiptWorkspacePack{Name: outcome.Name, File: outcome.File, Status: outcome.Status})
		}
	}
	return true
}

// writeOwedReceipt stores what a full check found, under the launch lock, once the running tree is
// confirmed. It returns "" when the receipt is written, else the first reason it was not: the
// launch lock is not held, the config cannot be keyed, a second stamp cannot be taken, a row
// changed since the check (its name), the newest file is too recent to trust, the receipt is too
// large, or the write failed. A refusal changes nothing about the attach.
func (o *Options) writeOwedReceipt(cname, tree string, owed *attachReceipt) string {
	if o.launchLock == nil || o.launchLock.isClosed() {
		return "unlocked"
	}
	if owed.Packs == nil {
		return "unstorable"
	}
	if owed.ConfigKey == "" {
		// The fast path builds the receipt before the config check runs, so the key is taken here,
		// and only from a clean full check this launch ran.
		if !o.configFullRan || o.configReceiptKey == "" {
			return "config-cache"
		}
		owed.ConfigKey = o.configReceiptKey
	}
	_, src, err := config.LoadConfigWithSourcesAndTrial(o.Workspace, true, func(string) {}, nil)
	if err != nil {
		return "unstampable"
	}
	rows, newest, ok := o.gatherStamp(o.stampInputsFor(cname, tree, src.Files(), owed.Local, owed.Clones, owed.Fetched))
	if !ok {
		return "unstampable"
	}
	if name := firstStampDifference(owed.Stamp, rows); name != "" {
		return name
	}
	if receiptNow().Sub(newest) < 2*time.Second {
		return "fresh"
	}
	if err := writeAttachReceipt(tree, *owed); err != nil {
		if errors.Is(err, errReceiptTooLarge) {
			return "too-large"
		}
		return "write-failed"
	}
	return ""
}

// lookUpReceipt returns the receipt beside tree when every input it stamped is unchanged. A launch
// that never reads a receipt returns nil and the zero use, which reads as "ineligible".
func (o *Options) lookUpReceipt(cname, tree string) (*attachReceipt, receiptUse) {
	if o.EnvPacks != nil || o.OnlyPacks != nil || o.Sealed {
		return nil, receiptUse{}
	}
	r, reason := readAttachReceipt(tree)
	if reason != "" {
		return nil, receiptUse{Outcome: "miss", Reason: reason}
	}
	now, _, ok := o.gatherStamp(o.stampInputsFor(cname, tree, o.configSources.Files(), r.Local, r.Clones, r.Fetched))
	if !ok {
		return nil, receiptUse{Outcome: "miss", Reason: "unstampable"}
	}
	if row := firstStampDifference(r.Stamp, now); row != "" {
		return nil, receiptUse{Outcome: "miss", Reason: row}
	}
	return &r, receiptUse{Outcome: "hit"}
}

// workspacePacks is the stored workspace lines, in the shape noteWorkspacePacks reads.
func (r *attachReceipt) workspacePacks() config.WorkspacePacksResult {
	var res config.WorkspacePacksResult
	for _, w := range r.Workspace {
		res.Outcomes = append(res.Outcomes, config.WorkspacePackOutcome{Name: w.Name, File: w.File, Status: w.Status})
	}
	return res
}

// diff is the stored pack difference, with what the check that used it reported.
func (r *attachReceipt) diff(use receiptUse) packSetDiff {
	return packSetDiff{Added: r.Added, Removed: r.Removed, Changed: r.Changed, receipt: use}
}

// receiptSpanAttrs is the receipt's span attributes: its outcome (an empty one is "ineligible"),
// and the reason only on a miss.
func receiptSpanAttrs(use receiptUse) []perf.Attr {
	if use.Outcome == "" {
		return []perf.Attr{{Key: "receipt", Value: "ineligible"}}
	}
	attrs := []perf.Attr{{Key: "receipt", Value: use.Outcome}}
	if use.Outcome == "miss" && use.Reason != "" {
		attrs = append(attrs, perf.Attr{Key: "receipt_reason", Value: use.Reason})
	}
	return attrs
}

// receiptEligibleConfig reports whether this launch's config check may use or store a receipt: the
// cache mode must be one the stamp describes. A dry run, a sealed build, a trial layer or a
// narrowed selection each change what the check reads or what its key means; inContainer is carried
// in both the config cache key and the running-jail stamp row.
func (o *Options) receiptEligibleConfig() bool {
	return !o.DryRun && !o.Sealed && o.TrialLayer == nil && o.OnlyPacks == nil
}

// stampInputsFor is the stamp inputs of a pack check: this launch's setup and the config dump the
// config gate took once, straight after the load, so every stamp of one attach reads the same value.
func (o *Options) stampInputsFor(cname, tree string, files []config.SourceFile, local []receiptLocalPack, clones []receiptClone, fetched []receiptFetched) stampInputs {
	return stampInputs{CName: cname, Setup: o.Setup.Name, Tree: tree, Files: files, Local: local, Clones: clones, Fetched: fetched, ConfigDump: o.attachCfgDump}
}

// configReceiptCheck is the config gate's receipt step, run once the config is loaded and before
// its capability check starts. It dumps the merged config once, for every stamp of this attach,
// then looks for the receipt beside the running jail's pack tree. On a match whose stamp still
// holds and whose config cache entry still reads, hit is true and warnings are what that clean
// validation printed: the capability check and full validation are then skipped. A miss, or a
// launch with no setup name or no running tree to read, runs the full check as before. It
// prints nothing and sets no state beyond the attach's own fields.
func (o *Options) configReceiptCheck(cfg *jsonx.OrderedMap, src *config.Sources) (key string, warnings []string, hit bool) {
	o.attachCfgDump, o.configReceiptKey, o.configFullRan, o.configReceiptUse = "", "", false, receiptUse{}
	o.cloneTreeMemo = nil
	if !o.receiptEligibleConfig() {
		return "", nil, false
	}
	dump, err := jsonx.DumpsCompact(cfg)
	if err != nil {
		return "", nil, false
	}
	o.attachCfgDump = dump
	name := o.receiptSetupName()
	if name == "" {
		return "", nil, false
	}
	cname := yoloruntime.JailName(o.Workspace, name)
	tree, unfound := configReceiptTreeLookup(cname, "")
	if tree == "" || unfound != "" {
		return "", nil, false
	}
	r, reason := readAttachReceipt(tree)
	if reason != "" {
		o.configReceiptUse = receiptUse{Outcome: "miss", Reason: reason}
		return "", nil, false
	}
	now, _, ok := o.gatherStamp(stampInputs{CName: cname, Setup: name, Tree: tree, Files: src.Files(), Local: r.Local, Clones: r.Clones, Fetched: r.Fetched, ConfigDump: dump})
	if !ok {
		o.configReceiptUse = receiptUse{Outcome: "miss", Reason: "unstampable"}
		return "", nil, false
	}
	if row := firstStampDifference(r.Stamp, now); row != "" {
		o.configReceiptUse = receiptUse{Outcome: "miss", Reason: row}
		return "", nil, false
	}
	if r.ConfigKey == "" {
		o.configReceiptUse = receiptUse{Outcome: "miss", Reason: "config-cache"}
		return "", nil, false
	}
	w, ok := o.readConfigCache(r.ConfigKey)
	if !ok {
		o.configReceiptUse = receiptUse{Outcome: "miss", Reason: "config-cache"}
		return "", nil, false
	}
	o.configReceiptKey = r.ConfigKey
	o.configReceiptUse = receiptUse{Outcome: "hit"}
	return r.ConfigKey, w, true
}

// configReceiptTreeLookup finds the running jail's pack tree for the config gate's receipt step. A
// package variable so a test can count the lookups a launch makes.
var configReceiptTreeLookup = runningJailPackTree

// receiptSetupName is the setup name the flag or the user config names, "" when neither does. The
// receipt step reads only what a named setup says: a launch that would take a default setup does
// no lookup at all. It never prompts or refuses.
func (o *Options) receiptSetupName() string {
	if o.SetupName != "" {
		return o.SetupName
	}
	if name, _, set := config.SelectedSetupFromConfig(); set {
		return name
	}
	return ""
}

// markFetchedCheckoutsUsed records, on a receipt match, that each fetched checkout the configured
// packs read was used by this launch. It asks the store for the commits in one batch per mirror
// and runs no other git command.
func (o *Options) markFetchedCheckoutsUsed() {
	sp := o.loadSharedPacks()
	if sp == nil {
		return
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	var addrs []packsrc.Addr
	var entries []config.PackEntry
	for _, e := range sp.entries {
		if e.Local != "" || e.Embedded() || e.IsLocal() {
			continue
		}
		a, err := packsrc.Parse(e.Source)
		if err != nil || a.Kind != packsrc.KindGit {
			continue
		}
		addrs = append(addrs, a)
		entries = append(entries, e)
	}
	if len(addrs) == 0 {
		return
	}
	commits, err := store.ExistingCommits(addrs)
	if err != nil {
		return
	}
	for i, a := range addrs {
		store.MarkCheckoutUsed(a, commits[i])
	}
}
