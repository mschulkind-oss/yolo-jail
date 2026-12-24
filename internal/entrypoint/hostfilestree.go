package entrypoint

// hostfilestree.go renders a pack's `files` contribution into a REAL home — the host half
// of the kind whose jail half is a :ro bind mount.
//
// The refusal this replaces read "files binds a pack tree into a jail — nothing to bind into
// off-container", which is true of the MECHANISM and false of the INTENT. A pack that owns
// ~/.claude/file-suggestion.sh, pi's models.json, or a theme set is expressing "these files
// are mine to maintain", and off-container the way to honor that is to write the tree. The
// bind mount was never the point; it is how a jail gets an immutable copy.
//
// What does NOT carry over from the jail is the ownership posture. `files` is
// CombineExclusive, so in a jail the pack owns the path outright and the mount replaces
// whatever was there. In a real home that same claim cannot mean "overwrite what the user
// has": exclusivity is a rule about which PACK may claim a path, not a licence over the
// user's own files. So the render:
//
//   - writes a file that is absent, or that yolo wrote before (proved by the manifest);
//   - REFUSES a path the user owns, reporting it by name, and touches nothing;
//   - archives its own previous copy before replacing it, so an in-place edit is recoverable.
//
// This is the same discipline internal/hostskills applies to tier-B skills, for the same
// reason: a real $HOME is not a jail home, and being wrong about ownership must cost a `mv`
// back rather than the user's work.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// Package-level seams for per-file source/dest disk reads so tests can pin that
// renderOneHostFile reads each file at most once across provenance, unchanged, and write steps.
var (
	readHostFileSource = readSourceFile
	readHostFileDest   = readRegularFileNoFollow
)

func readSourceFile(path string) ([]byte, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}
	return data, fi, nil
}

// HostFilesRequest carries what a host `files` render needs beyond the pack itself: the
// ownership record and the archive, both of which belong to the caller (the CLI owns path
// layout; this package must stay pointed at whatever dirs it is given so tests can use
// temps).
type HostFilesRequest struct {
	// Manifest records which destinations yolo wrote, so a later apply can update its own
	// output without ever touching the user's. Required: without it every existing path
	// reads as the user's, which is safe but means yolo can never update its own file.
	Manifest *hostskills.Manifest
	// ArchiveRoot is where a replaced or retired copy is moved.
	ArchiveRoot hostskills.ArchiveRoot
	// Stamp names the archive generation, so one apply groups its moves together.
	Stamp string
}

// RenderHostFiles writes every `files` contribution of one pack into homeDir, returning one
// result per file considered. observe computes without writing.
//
// Per-FILE rather than per-tree, deliberately: ownership is a question about each path, and
// a tree where the user has edited one file must still deliver the other nine. A whole-tree
// verdict would either refuse everything over one file or overwrite the one the user cared
// about.
func RenderHostFiles(p *packload.Pack, homeDir string, req HostFilesRequest, observe bool) ([]HostRenderResult, error) {
	var out []HostRenderResult
	type job struct {
		src, dest, root string
		prov            *hostFileProvenance
	}
	var jobs []job
	// ship is what this pack delivers now: every destination path, plus every destination ROOT
	// whose contribution is declared but whose tree this run could not read. The retire below
	// consults it before anything else, so a path the pack still declares is never retired — a
	// missing source is a pack-authoring slip the render reports, not the pack ceasing to ship.
	ship := hostFilesShip{paths: map[string]bool{}}
	for _, c := range p.Decl.Contributions() {
		if c.Kind != packdecl.KindFiles || c.Into == "" {
			continue
		}
		destRoot := filepath.Join(homeDir, filepath.FromSlash(c.Into))
		if c.From == "" {
			// A slot or a patched extension: not this function's to render (hosttrees.go), and
			// not its to retire either.
			ship.roots = append(ship.roots, destRoot)
			continue
		}
		var fp *packload.FileProvenance
		if c.Provenance != "" {
			loaded, perr := packload.LoadFileProvenance(filepath.Join(p.Root, filepath.FromSlash(c.Provenance)))
			if perr != nil {
				ship.roots = append(ship.roots, destRoot)
				out = append(out, HostRenderResult{
					Surface: p.Name + "/files", Path: destRoot,
					Action: "refused: could not load provenance (" + perr.Error() + ")",
				})
				continue
			}
			fp = loaded
		}
		src := filepath.Join(p.Root, filepath.FromSlash(packdecl.StagedSourcePath(c.From)))
		srcInfo, err := os.Stat(src)
		if err != nil {
			// A missing source is a pack-authoring problem (an `only`/`exclude` filter that
			// removed the tree, a typo'd `from`), not grounds to fail the whole apply. Warn
			// by name — the jail path treats this the same way.
			ship.roots = append(ship.roots, destRoot)
			out = append(out, HostRenderResult{
				Surface: p.Name + "/files", Path: src,
				Action: "refused: source is missing from the pack (check `from` and any only/exclude filters)",
			})
			continue
		}
		files, err := relFilesUnder(src, srcInfo)
		if err != nil {
			return out, err
		}
		for _, rel := range files {
			// rel is "" for a single-FILE source, in which case `into` names the file
			// itself — matching the jail path, where packFilesMountArgs binds src onto
			// /home/agent/<into> directly. Diverging would make one pack.json deliver to
			// different paths at each notch.
			dest := filepath.Join(destRoot, rel)
			ship.paths[dest] = true
			root := ""
			if rel != "" {
				root = destRoot // a DIRECTORY contribution: its root bounds a later sweep
			}
			var prov *hostFileProvenance
			if fp != nil {
				key := filepath.ToSlash(c.From)
				if rel != "" {
					key = filepath.ToSlash(filepath.Join(c.From, rel))
				}
				if pf, ok := fp.Files[key]; ok {
					prov = &hostFileProvenance{
						Upstream:  fp.Upstream,
						MarkerKey: fp.MarkerKey,
						File:      pf,
					}
				}
			}
			jobs = append(jobs, job{filepath.Join(src, rel), dest, root, prov})
		}
	}
	for _, s := range p.Decl.Slots() {
		if s.Into == "" {
			continue
		}
		switch s.EffectiveAccepts() {
		case packdecl.AcceptsTree, packdecl.AcceptsSkills:
			ship.roots = append(ship.roots, filepath.Join(homeDir, filepath.FromSlash(s.Into)))
		}
	}
	for _, c := range p.Decl.Contributions() {
		if c.Kind == packdecl.KindSkills && c.Into != "" {
			// Per-entry skill delivery shared this record before composition, so an entry of
			// this pack's under its skills destination may be a skill, which is not ours.
			ship.roots = append(ship.roots, filepath.Join(homeDir, filepath.FromSlash(c.Into)))
		}
	}
	// RETIRE FIRST, so a destination that changed shape (a file that became a directory of the
	// same name) is cleared before the render below needs the path.
	out = append(out, retireHostFiles(p.Name, homeDir, req, ship, observe)...)
	for _, j := range jobs {
		out = append(out, renderOneHostFile(p.Name, j.src, j.dest, j.root, j.prov, req, observe))
	}
	return out, nil
}

// renderOneHostFile is the per-path ownership decision plus the write.
func renderOneHostFile(pack, srcPath, dest, root string, prov *hostFileProvenance, req HostFilesRequest, observe bool) HostRenderResult {
	id := pack + "/files"
	res := HostRenderResult{Surface: id, Path: dest}

	fi, statErr := os.Lstat(dest)
	occupied := statErr == nil
	owned := req.Manifest != nil && req.Manifest.OwnedBy(dest, pack)

	// Never follow a symlink at the destination (no-symlink-guessing-principle.md).
	if occupied && fi.Mode()&os.ModeSymlink != 0 {
		res.Action = "refused: exists as a symlink and yolo never follows symlinks; to let yolo manage it: mv it aside, then run yolo host apply"
		return res
	}

	// Cache source and destination reads across provenance, unchanged, and write steps so each
	// file is read from disk at most once per renderOneHostFile call.
	var (
		srcLoaded  bool
		srcData    []byte
		srcInfo    os.FileInfo
		srcErr     error
		destLoaded bool
		destData   []byte
		destErr    error
	)
	readSrc := func() ([]byte, os.FileInfo, error) {
		if !srcLoaded {
			srcData, srcInfo, srcErr = readHostFileSource(srcPath)
			srcLoaded = true
		}
		return srcData, srcInfo, srcErr
	}
	readDest := func() ([]byte, error) {
		if !destLoaded {
			destData, destErr = readHostFileDest(dest)
			destLoaded = true
		}
		return destData, destErr
	}

	replacePristineOlder := false
	if occupied && !owned {
		if req.Manifest != nil {
			if owner, recorded := req.Manifest.Owner(dest); recorded {
				res.Action = fmt.Sprintf("refused: belongs to pack %q — left untouched", owner)
				return res
			}
		}
		if !fi.Mode().IsRegular() {
			res.Action = "refused: exists and is not a regular file; to let yolo manage it: mv it aside, then run yolo host apply"
			return res
		}
		srcBytes, _, sErr := readSrc()
		existingBytes, eErr := readDest()
		if sErr != nil || eErr != nil {
			res.Action = "refused: exists and yolo has no record of writing it — left untouched; to let yolo manage it: mv it aside, then run yolo host apply"
			return res
		}
		var provFile *packload.ProvenanceFile
		var markerKey string
		if prov != nil {
			provFile = &prov.File
			markerKey = prov.MarkerKey
		}
		disp, newerMarker := ClassifyExistingHostFile(srcBytes, existingBytes, provFile, markerKey)
		switch disp {
		case HostFileIdentical:
			if observe {
				if prov != nil && prov.File.Marker > 0 {
					res.Action = fmt.Sprintf("would adopt: already %s's v%d file; left as is", prov.Upstream, prov.File.Marker)
				} else {
					res.Action = "would adopt: byte-identical to pack; left as is"
				}
				return res
			}
			if req.Manifest != nil {
				req.Manifest.Record(dest, pack)
				req.Manifest.RecordDigest(dest, bytesDigest(existingBytes))
				if root != "" {
					req.Manifest.RecordRoot(dest, root)
				} else {
					delete(req.Manifest.Roots, dest)
				}
			}
			if prov != nil && prov.File.Marker > 0 {
				res.Action = fmt.Sprintf("adopted: already %s's v%d file; left as is", prov.Upstream, prov.File.Marker)
			} else {
				res.Action = "adopted: byte-identical to pack; left as is"
			}
			return res
		case HostFileNewerMarker:
			res.Action = fmt.Sprintf("%s%s's v%d is newer than yolo's v%d pin; run yolo update",
				HostFilesLeftAction, prov.Upstream, newerMarker, prov.File.Marker)
			return res
		case HostFilePristineOlder:
			replacePristineOlder = true
		default:
			if prov != nil {
				res.Action = fmt.Sprintf("refused: differs from every %s release; to let yolo manage it: mv it aside, then run yolo host apply", prov.Upstream)
			} else {
				res.Action = "refused: exists and yolo has no record of writing it — left untouched; to let yolo manage it: mv it aside, then run yolo host apply"
			}
			return res
		}
	}

	// HAI-D3: even if yolo previously owned the path, never downgrade a file the upstream
	// installer upgraded to a newer marker.
	if occupied && owned && prov != nil && fi.Mode().IsRegular() {
		if srcBytes, _, sErr := readSrc(); sErr == nil {
			if existingBytes, eErr := readDest(); eErr == nil {
				if disp, newerMarker := ClassifyExistingHostFile(srcBytes, existingBytes, &prov.File, prov.MarkerKey); disp == HostFileNewerMarker {
					if !observe && req.Manifest != nil {
						req.Manifest.Forget(dest)
					}
					res.Action = fmt.Sprintf("%s%s's v%d is newer than yolo's v%d pin; run yolo update",
						HostFilesLeftAction, prov.Upstream, newerMarker, prov.File.Marker)
					return res
				}
			}
		}
	}

	// ALREADY WHAT THE PACK SHIPS: say so and touch nothing. Without this the kind archived
	// its destination on EVERY apply — one timestamped copy per file per run, forever, of a
	// file byte-identical to its source (field finding F7: 10 spurious lines and 6.4M of
	// archive from an ordinary repeated apply).
	//
	// The cost was not disk. `archived to <path>` is the load-bearing safety signal at this
	// notch — it is what makes overwriting something in a real $HOME recoverable — so firing
	// it when nothing changed trains the reader to skip the one line that should stop them,
	// and buries a REAL archive among the noise. Compared BEFORE the observe branch so a
	// dry-run predicts the same no-op rather than promising a render it would not do.
	//
	// Reuse the cached source and destination bytes rather than calling hostskills.Changed,
	// preserving its exact regular-file + exec-bit + byte-equality semantics (and treating any
	// read error or non-regular destination as changed).
	if occupied && owned && fi.Mode().IsRegular() {
		srcBytes, sInfo, sErr := readSrc()
		existingBytes, eErr := readDest()
		if sErr == nil && eErr == nil && sInfo.Mode().IsRegular() &&
			(sInfo.Mode().Perm()&0o111 != 0) == (fi.Mode().Perm()&0o111 != 0) &&
			bytes.Equal(srcBytes, existingBytes) {
			res.Action = "unchanged"
			if _, has := req.Manifest.Digest(dest); !has && !observe {
				// A path an older yolo recorded without a digest: it matches the pack's source now,
				// so its bytes are yolo's, and recording them is what lets a later retire prove it.
				req.Manifest.RecordDigest(dest, bytesDigest(existingBytes))
			}
			if _, has := req.Manifest.Root(dest); !has && root != "" && !observe {
				req.Manifest.RecordRoot(dest, root) // the same backfill, for the sweep's bound
			}
			return res
		}
	}

	// Past the two no-op branches above, the write is real: an absent path gets created, and an
	// owned-but-differing (or pristine-older) one gets replaced. So the change predicate is
	// simply "we got here" (HostRenderResult.WouldChange) — the content comparison that decides
	// it is above, matching hostskills.Changed's regular-file + exec-bit + byte-equality rule.
	res.WouldChange = true

	if observe {
		if replacePristineOlder {
			res.Action = fmt.Sprintf("would replace (pristine older %s release; would archive first)", prov.Upstream)
		} else if !occupied && owned && prov != nil {
			res.Action = fmt.Sprintf("would restore; to stop managing %s's files run yolo pack remove %s", prov.Upstream, pack)
		} else {
			res.Action = "would render"
		}
		return res
	}

	if occupied {
		// Ours from a previous apply AND genuinely different, OR a provably pristine older
		// upstream file (HAI-D12): archive before replacing, so the previous copy survives as
		// a recoverable copy rather than being lost to a silent overwrite.
		if at, err := hostskills.Archive(req.ArchiveRoot, req.Stamp, pack, dest); err == nil {
			if replacePristineOlder {
				res.Action = "replaced (archived to " + at + ")"
			} else {
				res.Action = "rendered (previous copy archived to " + at + ")"
			}
		} else if replacePristineOlder {
			// HAI-D12: archive-first is mandatory before replacing a file yolo did not write.
			res.Action, res.WouldChange = "refused: could not archive existing file before replacing ("+err.Error()+")", false
			return res
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		// A refusal is not a pending change, whatever the predicate concluded before the
		// write was attempted — see HostRenderResult.WouldChange's last paragraph.
		res.Action, res.WouldChange = "refused: "+err.Error(), false
		return res
	}
	data, sInfo, err := readSrc()
	if err != nil {
		// A refusal is not a pending change, whatever the predicate concluded before the
		// write was attempted — see HostRenderResult.WouldChange's last paragraph.
		res.Action, res.WouldChange = "refused: "+err.Error(), false
		return res
	}
	mode := hostFileTreeMode(sInfo)
	// A prior render left the file read-only (see hostFileTreeMode), and a non-root user
	// cannot reopen a 0o444 file for writing — restore a writable mode first, exactly as the
	// host_files readonly path does.
	//
	// Its error is dropped because the WriteFile below reports the same fact better: a
	// failed unlock that matters comes back as that write's EACCES, which this function
	// turns into a "refused: …" Action the caller surfaces. A failed unlock that does
	// not matter would be a warning about a write that then succeeded.
	if occupied {
		_ = os.Chmod(dest, 0o644)
	}
	if err := os.WriteFile(dest, data, mode); err != nil {
		// A refusal is not a pending change, whatever the predicate concluded before the
		// write was attempted — see HostRenderResult.WouldChange's last paragraph.
		res.Action, res.WouldChange = "refused: "+err.Error(), false
		return res
	}
	if err := os.Chmod(dest, mode); err != nil {
		// A refusal is not a pending change, whatever the predicate concluded before the
		// write was attempted — see HostRenderResult.WouldChange's last paragraph.
		res.Action, res.WouldChange = "refused: "+err.Error(), false
		return res
	}
	if req.Manifest != nil {
		req.Manifest.Record(dest, pack)
		// What makes a later retire safe: the bytes yolo wrote, so "still exactly that" can be
		// told from "the user changed it" once the pack stops shipping the path.
		req.Manifest.RecordDigest(dest, bytesDigest(data))
		if root != "" {
			req.Manifest.RecordRoot(dest, root)
		} else {
			delete(req.Manifest.Roots, dest) // now a single-file contribution: no sweep bound
		}
	}
	if res.Action == "" {
		if !occupied && owned && prov != nil {
			res.Action = fmt.Sprintf("restored; to stop managing %s's files run yolo pack remove %s", prov.Upstream, pack)
		} else {
			res.Action = "rendered"
		}
	}
	return res
}

// hostFileTreeMode returns the mode a delivered file gets: read-only, and executable when
// the pack's copy is.
//
// READ-ONLY (0o444/0o555) mirrors the jail's `:ro` mount, which is the closest a plain
// filesystem gets to the same statement — "this file is yolo's; edit the pack, not this".
// It is weaker than a mount (a `chmod` defeats it), so it is a signal rather than an
// enforcement, and the archive-before-replace above is what makes ignoring the signal
// non-destructive.
//
// The exec bit comes from the pack's staged copy and is honored as found. It used to be
// justified by a staging-time gate (a consumer's `allow_exec` opt-in) that no longer
// exists; the behavior is unchanged and the reason is now simpler — a pack that ships a
// script ships it runnable, which is the fzf-script case and every skill that tells an
// agent to run its own tool. What a pack may not do is put that file on PATH, which is
// refused at the manifest (packdecl.appendJailPathProblems) rather than by mode bits.
func hostFileTreeMode(fi os.FileInfo) os.FileMode {
	if fi.Mode().Perm()&0o111 != 0 {
		return 0o555
	}
	return 0o444
}

// relFilesUnder lists the regular files under root, as slash-separated relative paths,
// sorted for deterministic output.
//
// A single-FILE source yields ONE EMPTY relative path, so the caller joins nothing and the
// contribution's `into` names the file itself — the same meaning the jail gives it.
func relFilesUnder(root string, fi os.FileInfo) ([]string, error) {
	if !fi.IsDir() {
		return []string{""}, nil
	}
	var out []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		if info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}
