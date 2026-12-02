package dirmap

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// Options configures one Evaluate run.
type Options struct {
	Home        string            // absolute path to the home directory being evaluated
	Env         map[string]string // environment the agent sees (for relocated_by)
	YoloSetEnv  map[string]bool   // env vars set by yolo's own launch (derived roots, never relocated findings)
	Deadline    time.Time         // optional time budget (e.g. 250ms for host preflight)
	FilterPacks map[string]bool   // if non-empty, evaluate only roots owned by these packs
	Now         func() time.Time  // optional clock injection for deterministic tests
}

// EntryReport is one present entry visited under a root.
type EntryReport struct {
	RelPath       string // relative to the root (trailing "/" for directories)
	HomeRel       string // relative to home
	AbsPath       string
	IsDir         bool
	IsSymlink     bool
	LinkTarget    string // raw Readlink target when IsSymlink
	Size          int64
	Class         Class  // resolved class (composed, laid, retired, state, cache, yours, unexplained)
	DeclaredClass Class  // underlying declared class (when composed/laid/retired over a declared entry)
	DerivedSource string // owning surface/kind/hook when composed/laid/retired
	SurfaceMode   string // config surface mode when composed
	LaidOutside   bool   // laid link pointing outside the root ("never follow")
	Credential    bool   // declared or derived from shared_credentials
	Transient     bool
	Executes      bool
	Shadows       string
	Note          string
	MergedNote    string
}

// Finding is one warning produced by Evaluate. Never a refusal (P4).
type Finding struct {
	Root     string      `json:"root"`
	Pack     string      `json:"pack"`
	RelPath  string      `json:"rel_path"`
	HomeRel  string      `json:"home_rel"`
	Kind     FindingKind `json:"kind"`
	Message  string      `json:"message"`
	Target   string      `json:"target,omitempty"`   // dangling link target
	Shadows  string      `json:"shadows,omitempty"`  // shadowed path
	Variable string      `json:"variable,omitempty"` // relocating env var
	Executes bool        `json:"executes,omitempty"` // unexplained entry in an executes dir
}

// RootReport is the evaluated result for one root (declared or derived).
type RootReport struct {
	Pack            string
	At              string // display root (home-relative, or abs path for a derived root)
	AbsPath         string
	DerivedRoot     bool // true when evaluated via a yolo-set relocation variable (AM-D13)
	MeasuredAgainst string
	Absent          bool
	Entries         []EntryReport
	Findings        []Finding
	Counts          map[Class]int
	Conflicts       []EntryConflict
	Wipe            WipeSummary
}

// Report is the full result of Evaluate.
type Report struct {
	Notch           Notch
	HostManagement  string
	Home            string
	Roots           []RootReport
	RootCollisions  []RootCollision
	OrphanAdditions []OrphanAddition
	Problems        []string
	TimedOut        bool
}

// TotalFindings returns the total number of findings across all evaluated roots.
func (r Report) TotalFindings() int {
	n := 0
	for _, rr := range r.Roots {
		n += len(rr.Findings)
	}
	return n
}

// ShadowedSurfaces returns a map of home-relative shadowed paths to the shadowing home-relative path.
func (r Report) ShadowedSurfaces() map[string]string {
	out := map[string]string{}
	for _, rr := range r.Roots {
		for _, f := range rr.Findings {
			if f.Kind == FindingShadow && f.Shadows != "" {
				target := path.Join(rr.At, strings.TrimSuffix(f.Shadows, "/"))
				out[target] = f.HomeRel
			}
		}
	}
	return out
}

// Evaluate walks every selected root in d under opts.Home, read-only (P2).
func Evaluate(d Decls, opts Options) Report {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	rep := Report{
		Notch:           d.Notch,
		HostManagement:  d.HostManagement,
		Home:            opts.Home,
		RootCollisions:  append([]RootCollision(nil), d.RootCollisions...),
		OrphanAdditions: append([]OrphanAddition(nil), d.OrphanAdditions...),
		Problems:        append([]string(nil), d.Problems...),
	}

	for _, rd := range d.Roots {
		if len(opts.FilterPacks) > 0 && !opts.FilterPacks[rd.Pack] {
			continue
		}
		if rd.JailOnly && d.Notch == NotchHost {
			continue
		}
		if !opts.Deadline.IsZero() && now().After(opts.Deadline) {
			rep.TimedOut = true
			break
		}
		rr, derived, timedOut := evaluateRoot(d, rd, opts, now)
		rep.Roots = append(rep.Roots, rr)
		rep.Roots = append(rep.Roots, derived...)
		if timedOut {
			rep.TimedOut = true
			break
		}
	}
	return rep
}

func evaluateRoot(d Decls, rd RootDecl, opts Options, now func() time.Time) (RootReport, []RootReport, bool) {
	absRoot := filepath.Join(opts.Home, filepath.FromSlash(rd.At))
	rr := RootReport{
		Pack:            rd.Pack,
		At:              rd.At,
		AbsPath:         absRoot,
		MeasuredAgainst: rd.MeasuredAgainst,
		Counts:          map[Class]int{},
		Conflicts:       append([]EntryConflict(nil), rd.Conflicts...),
	}

	fi, err := os.Lstat(absRoot)
	if os.IsNotExist(err) {
		rr.Absent = true
		rr.Wipe = computeWipe(d, rr)
		return rr, nil, false
	}
	if err != nil {
		rr.Findings = append(rr.Findings, Finding{
			Root:    rd.At,
			Pack:    rd.Pack,
			RelPath: ".",
			HomeRel: rd.At,
			Kind:    FindingUnreadable,
			Message: fmt.Sprintf("could not read ~/%s: %v", rd.At, err),
		})
		rr.Wipe = computeWipe(d, rr)
		return rr, nil, false
	}

	walkTarget := absRoot
	if fi.Mode()&os.ModeSymlink != 0 {
		// A root that is a link is resolved and walked at its target (§5.3).
		// If it is a dangling link, report one dangling-link finding and nothing under it (§8).
		if _, target, dangling := entrypoint.FindDanglingLink(absRoot); dangling {
			rr.Findings = append(rr.Findings, Finding{
				Root:    rd.At,
				Pack:    rd.Pack,
				RelPath: ".",
				HomeRel: rd.At,
				Kind:    FindingDanglingLink,
				Target:  target,
				Message: fmt.Sprintf("~/%s is a dangling symlink to %s", rd.At, target),
			})
			rr.Wipe = computeWipe(d, rr)
			return rr, nil, false
		}
		statFI, serr := os.Stat(absRoot)
		if serr != nil {
			rr.Findings = append(rr.Findings, Finding{
				Root:    rd.At,
				Pack:    rd.Pack,
				RelPath: ".",
				HomeRel: rd.At,
				Kind:    FindingUnreadable,
				Message: fmt.Sprintf("could not stat ~/%s: %v", rd.At, serr),
			})
			rr.Wipe = computeWipe(d, rr)
			return rr, nil, false
		}
		fi = statFI
		if resolved, rerr := filepath.EvalSymlinks(absRoot); rerr == nil {
			walkTarget = resolved
		}
	}

	// Wrong type at root itself (§8).
	if rd.IsDir && !fi.IsDir() {
		rr.Findings = append(rr.Findings, Finding{
			Root:    rd.At,
			Pack:    rd.Pack,
			RelPath: ".",
			HomeRel: rd.At,
			Kind:    FindingWrongType,
			Message: fmt.Sprintf("~/%s is a file, expected a directory", rd.At),
		})
		rr.Wipe = computeWipe(d, rr)
		return rr, nil, false
	}
	if !rd.IsDir && fi.IsDir() {
		rr.Findings = append(rr.Findings, Finding{
			Root:    rd.At,
			Pack:    rd.Pack,
			RelPath: ".",
			HomeRel: rd.At,
			Kind:    FindingWrongType,
			Message: fmt.Sprintf("~/%s is a directory, expected a file", rd.At),
		})
		rr.Wipe = computeWipe(d, rr)
		return rr, nil, false
	}

	// Opaque or single-file root: do not descend; record the root itself.
	if rd.Opaque {
		er := EntryReport{
			RelPath:       ".",
			HomeRel:       rd.At,
			AbsPath:       absRoot,
			IsDir:         fi.IsDir(),
			Size:          fi.Size(),
			Class:         rd.Class,
			DeclaredClass: rd.Class,
			Credential:    rd.Credential,
			Note:          rd.Note,
		}
		if ci, ok := d.Composed[rd.At]; ok {
			er.Class = ClassComposed
			er.DerivedSource = ci.Source
			er.SurfaceMode = ci.Mode
		}
		rr.Entries = append(rr.Entries, er)
		rr.Counts[er.Class]++
		rr.Wipe = computeWipe(d, rr)
		return rr, nil, false
	}

	w := &walker{
		decls:        d,
		root:         rd,
		opts:         opts,
		now:          now,
		report:       &rr,
		relocatedVar: map[string]bool{},
		childDirs:    computeWalkedDirs(rd.Entries),
	}
	w.walkDir(walkTarget, "", "", false)
	rr.Wipe = computeWipe(d, rr)
	return rr, w.derivedRoots, w.timedOut
}

type walker struct {
	decls        Decls
	root         RootDecl
	opts         Options
	now          func() time.Time
	report       *RootReport
	derivedRoots []RootReport
	relocatedVar map[string]bool
	childDirs    map[string]bool // root-relative dir paths (no trailing "/") that have child entries
	timedOut     bool
}

// computeWalkedDirs returns the set of directory prefixes that have at least one child entry in
// the root's entry list. A directory entry with child entries is walked; one with a class and no
// child entries is opaque (§5.3).
func computeWalkedDirs(entries []EntryDecl) map[string]bool {
	dirs := map[string]bool{}
	for _, e := range entries {
		trimmed := strings.TrimSuffix(e.Pattern, "/")
		for {
			parent := path.Dir(trimmed)
			if parent == "." || parent == "/" || parent == "" {
				break
			}
			dirs[parent] = true
			trimmed = parent
		}
	}
	return dirs
}

func (w *walker) walkDir(absDir, relDir string, defaultClass Class, parentExecutes bool) {
	if !w.opts.Deadline.IsZero() && w.now().After(w.opts.Deadline) {
		w.timedOut = true
		return
	}
	dirEntries, err := os.ReadDir(absDir)
	if err != nil {
		disp := "~/" + w.root.At
		if relDir != "" {
			disp += "/" + relDir
		}
		w.report.Findings = append(w.report.Findings, Finding{
			Root:    w.root.At,
			Pack:    w.root.Pack,
			RelPath: relDir,
			HomeRel: path.Join(w.root.At, relDir),
			Kind:    FindingUnreadable,
			Message: fmt.Sprintf("could not read %s: %v", disp, err),
		})
		return
	}

	sort.Slice(dirEntries, func(i, j int) bool { return dirEntries[i].Name() < dirEntries[j].Name() })

	for _, de := range dirEntries {
		if !w.opts.Deadline.IsZero() && w.now().After(w.opts.Deadline) {
			w.timedOut = true
			return
		}
		name := de.Name()
		absPath := filepath.Join(absDir, name)
		fi, err := os.Lstat(absPath)
		if err != nil {
			// Entry vanished between ReadDir and Lstat: skip silently (§8).
			if os.IsNotExist(err) {
				continue
			}
			continue
		}

		relNoSlash := name
		if relDir != "" {
			relNoSlash = relDir + "/" + name
		}
		homeRel := path.Join(w.root.At, relNoSlash)

		isSymlink := fi.Mode()&os.ModeSymlink != 0
		var rawTarget string
		if isSymlink {
			rawTarget, _ = os.Readlink(absPath)
		}

		// Determine resolved type for non-dangling entries.
		resolvedIsDir := fi.IsDir()
		dangling := false
		var danglingTarget string
		if isSymlink {
			if _, target, isDang := entrypoint.FindDanglingLink(absPath); isDang {
				dangling = true
				danglingTarget = target
			} else if sfi, serr := os.Stat(absPath); serr == nil {
				resolvedIsDir = sfi.IsDir()
			}
		}

		relDisplay := relNoSlash
		if resolvedIsDir {
			relDisplay += "/"
		}

		er := EntryReport{
			RelPath:    relDisplay,
			HomeRel:    homeRel,
			AbsPath:    absPath,
			IsDir:      resolvedIsDir,
			IsSymlink:  isSymlink,
			LinkTarget: rawTarget,
			Size:       fi.Size(),
		}

		// Match declared entry (most specific wins; equal-specificity different-class conflict skipped).
		matched, hasMatch, specConflict := w.matchEntry(relNoSlash, resolvedIsDir)
		if specConflict {
			w.report.Conflicts = append(w.report.Conflicts, EntryConflict{
				Root:  w.root.At,
				Path:  relNoSlash,
				Packs: []string{w.root.Pack},
			})
		}

		if hasMatch {
			er.DeclaredClass = matched.Class
			er.Credential = matched.Credential
			er.Transient = matched.Transient
			er.Executes = matched.Executes
			er.Shadows = matched.Shadows
			er.Note = matched.Note
		}
		if _, isCred := w.decls.DerivedCredentials[homeRel]; isCred {
			er.Credential = true
		}
		if mNote, ok := w.decls.Merged[homeRel]; ok {
			er.MergedNote = mNote
		}

		// Precedence (§3.4):
		// 1. composed
		// 2. laid
		// 3. retired
		// 4. matched declared class
		// 5. walked ancestor default class
		// 6. unexplained
		var composedInfo ComposedInfo
		isComposed := false
		if ci, ok := w.decls.Composed[homeRel]; ok {
			isComposed = true
			composedInfo = ci
			er.Class = ClassComposed
			er.DerivedSource = ci.Source
			er.SurfaceMode = ci.Mode
		}

		isLaid := false
		if !isComposed {
			if strings.HasPrefix(name, packdecl.StoreBookkeepingPrefix) {
				isLaid = true
				er.Class = ClassLaid
				er.DerivedSource = "yolo bookkeeping (" + packdecl.StoreBookkeepingPrefix + ")"
			} else if w.decls.Notch == NotchMacosUser && (strings.HasSuffix(name, ".yolo-overlay-new") || strings.HasSuffix(name, ".yolo-overlay-old")) {
				isLaid = true
				er.Class = ClassLaid
				er.DerivedSource = "macos-user overlay sibling"
			} else if li, ok := w.decls.Laid[homeRel]; ok && isSymlink && rawTarget == li.ExactTarget {
				isLaid = true
				er.Class = ClassLaid
				er.DerivedSource = li.Source
				er.LaidOutside = li.OutsideRoot
			}
		}

		isRetired := false
		if !isComposed && !isLaid {
			if ri, ok := w.decls.Retired[homeRel]; ok {
				if ri.ExpectedLinkTarget == "" || (isSymlink && rawTarget == ri.ExpectedLinkTarget) {
					isRetired = true
					er.Class = ClassRetired
					er.DerivedSource = ri.Source
				}
			}
		}

		if !isComposed && !isLaid && !isRetired {
			switch {
			case hasMatch && matched.Class != "":
				er.Class = matched.Class
			case hasMatch && matched.IsDir && matched.Class == "":
				// Walked-strict declared directory (like agent/ or agent/extensions/):
				// itself is a container for its children, not unexplained.
				er.Class = ""
			case defaultClass != "":
				er.Class = defaultClass
			default:
				er.Class = ClassUnexplained
			}
		}

		// Transient entries are never reported as findings (§3.5).
		if er.Transient {
			w.report.Entries = append(w.report.Entries, er)
			continue
		}

		// Relocation check on matched entry (§3.5, AM-D6, AM-D13).
		if hasMatch && len(matched.RelocatedBy) > 0 {
			relocatedByUser := false
			for _, envVar := range matched.RelocatedBy {
				val := w.opts.Env[envVar]
				if val == "" {
					continue
				}
				if w.opts.YoloSetEnv[envVar] {
					// Set by yolo's own launch: NOT a relocated finding; evaluate as derived root
					// if it points to a different directory (AM-D6, AM-D13).
					if filepath.Clean(val) != filepath.Clean(absPath) {
						w.evalDerivedSubtree(val, relNoSlash, matched)
					}
					continue
				}
				relocatedByUser = true
				if !w.relocatedVar[envVar] {
					w.relocatedVar[envVar] = true
					w.report.Findings = append(w.report.Findings, Finding{
						Root:     w.root.At,
						Pack:     w.root.Pack,
						RelPath:  relDisplay,
						HomeRel:  homeRel,
						Kind:     FindingRelocated,
						Variable: envVar,
						Message: fmt.Sprintf("%s is set (%s), so %s reads there while yolo still writes ~/%s",
							envVar, val, w.root.Pack, homeRel),
					})
				}
			}
			if relocatedByUser {
				w.report.Entries = append(w.report.Entries, er)
				continue
			}
		}

		// Structural finding: dangling link (AM-D5).
		// Exempt ONLY:
		//   1. laid links (§3.6)
		//   2. a composed FILE at the host notch whose chain end's parent directory exists (HC-D4).
		// Never exempt for a directory entry!
		if dangling && !isLaid {
			exempt := false
			if isComposed && w.decls.Notch == NotchHost && !composedInfo.IsDir && (!hasMatch || !matched.IsDir) {
				if end, ok := entrypoint.LinkChainEnd(absPath); ok {
					if dfi, derr := os.Stat(filepath.Dir(end)); derr == nil && dfi.IsDir() {
						exempt = true
					}
				}
			}
			if !exempt {
				w.report.Findings = append(w.report.Findings, Finding{
					Root:    w.root.At,
					Pack:    w.root.Pack,
					RelPath: relDisplay,
					HomeRel: homeRel,
					Kind:    FindingDanglingLink,
					Target:  danglingTarget,
					Message: fmt.Sprintf("~/%s is a dangling symlink to %s", homeRel, danglingTarget),
				})
			}
		}

		// Structural finding: wrong type (only when not dangling, §3.3).
		if !dangling && hasMatch {
			if matched.IsDir && !resolvedIsDir {
				w.report.Findings = append(w.report.Findings, Finding{
					Root:    w.root.At,
					Pack:    w.root.Pack,
					RelPath: relDisplay,
					HomeRel: homeRel,
					Kind:    FindingWrongType,
					Message: fmt.Sprintf("~/%s is a file, expected a directory", homeRel),
				})
			} else if !matched.IsDir && resolvedIsDir {
				w.report.Findings = append(w.report.Findings, Finding{
					Root:    w.root.At,
					Pack:    w.root.Pack,
					RelPath: relDisplay,
					HomeRel: homeRel,
					Kind:    FindingWrongType,
					Message: fmt.Sprintf("~/%s is a directory, expected a file", homeRel),
				})
			}
		}

		// Structural finding: shadow (§3.3).
		if hasMatch && matched.Shadows != "" {
			w.report.Findings = append(w.report.Findings, Finding{
				Root:    w.root.At,
				Pack:    w.root.Pack,
				RelPath: relDisplay,
				HomeRel: homeRel,
				Kind:    FindingShadow,
				Shadows: matched.Shadows,
				Message: fmt.Sprintf("~/%s shadows ~/%s/%s", homeRel, w.root.At, matched.Shadows),
			})
		}

		// Retired disclosure line (§4.3).
		if isRetired {
			w.report.Findings = append(w.report.Findings, Finding{
				Root:    w.root.At,
				Pack:    w.root.Pack,
				RelPath: relDisplay,
				HomeRel: homeRel,
				Kind:    FindingRetired,
				Message: fmt.Sprintf("~/%s is retired (%s — yolo deletes this at every boot)", homeRel, er.DerivedSource),
			})
		}

		// Unexplained finding (§3.3, AM-D22).
		if er.Class == ClassUnexplained {
			executes := parentExecutes || er.Executes
			msg := fmt.Sprintf("~/%s is unexplained", homeRel)
			if executes {
				msg = fmt.Sprintf("~/%s is unexplained — runs at every %s start", homeRel, w.root.Pack)
			}
			w.report.Findings = append(w.report.Findings, Finding{
				Root:     w.root.At,
				Pack:     w.root.Pack,
				RelPath:  relDisplay,
				HomeRel:  homeRel,
				Kind:     FindingUnexplained,
				Executes: executes,
				Message:  msg,
			})
		}

		if er.Class != "" {
			w.report.Entries = append(w.report.Entries, er)
			w.report.Counts[er.Class]++
		}

		// Descent decision:
		// - NEVER descend through a symlink below a root (P2, §8).
		// - NEVER descend into a composed directory (§3.2).
		// - NEVER descend into a laid or retired entry.
		// - Descend into a real directory ONLY if it is walked:
		//     * has child entries in the map, OR
		//     * matched a directory entry with no class (walked strictly, e.g. agent/ or extensions/).
		if isSymlink || !fi.IsDir() || isComposed || isLaid || isRetired {
			continue
		}
		hasChildEntries := w.childDirs[relNoSlash]
		walkedStrict := hasMatch && matched.IsDir && matched.Class == ""
		if hasChildEntries || walkedStrict {
			childDefault := defaultClass
			if hasMatch && matched.IsDir {
				childDefault = matched.Class // "" for walked-strict, or its default class
			}
			childExec := parentExecutes || (hasMatch && matched.Executes)
			w.walkDir(absPath, relNoSlash, childDefault, childExec)
		}
	}
}

func (w *walker) evalDerivedSubtree(targetAbs, prefixRel string, parent EntryDecl) {
	fi, err := os.Stat(targetAbs)
	if err != nil || !fi.IsDir() {
		return
	}
	sub := RootDecl{
		Pack:            w.root.Pack,
		At:              targetAbs,
		IsDir:           true,
		MeasuredAgainst: w.root.MeasuredAgainst,
	}
	prefix := prefixRel + "/"
	for _, e := range w.root.Entries {
		if strings.HasPrefix(e.Pattern, prefix) {
			ce := e
			ce.Pattern = strings.TrimPrefix(e.Pattern, prefix)
			sub.Entries = append(sub.Entries, ce)
		}
	}
	drr := RootReport{
		Pack:            w.root.Pack,
		At:              targetAbs,
		AbsPath:         targetAbs,
		DerivedRoot:     true,
		MeasuredAgainst: w.root.MeasuredAgainst,
		Counts:          map[Class]int{},
	}
	sw := &walker{
		decls:        w.decls,
		root:         sub,
		opts:         w.opts,
		now:          w.now,
		report:       &drr,
		relocatedVar: map[string]bool{},
		childDirs:    computeWalkedDirs(sub.Entries),
	}
	sw.walkDir(targetAbs, "", parent.Class, parent.Executes)
	drr.Wipe = computeWipe(w.decls, drr)
	w.derivedRoots = append(w.derivedRoots, drr)
}

// matchEntry finds the most specific EntryDecl matching relNoSlash.
// Precedence (§5.3): literal beats glob; longer path beats shorter path.
// If two entries tie on specificity with different classes, conflict is true and neither wins.
func (w *walker) matchEntry(relNoSlash string, resolvedIsDir bool) (EntryDecl, bool, bool) {
	var best EntryDecl
	bestScore := -1
	found := false
	conflict := false

	segs := strings.Split(relNoSlash, "/")
	for _, e := range w.root.Entries {
		patNoSlash := strings.TrimSuffix(e.Pattern, "/")
		patSegs := strings.Split(patNoSlash, "/")
		if len(patSegs) != len(segs) {
			continue
		}
		matched := true
		literalSegs := 0
		for i := range segs {
			if patSegs[i] == segs[i] {
				literalSegs++
				continue
			}
			if !strings.ContainsAny(patSegs[i], "*?[") {
				matched = false
				break
			}
			ok, err := path.Match(patSegs[i], segs[i])
			if err != nil || !ok {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		// Score: literal match > glob; more segments > fewer; exact type match slight tie-breaker.
		score := len(patSegs)*1000 + literalSegs*100
		if e.IsDir == resolvedIsDir {
			score += 1
		}
		if !found || score > bestScore {
			best = e
			bestScore = score
			found = true
			conflict = false
		} else if score == bestScore && best.Class != e.Class && best.Class != "" && e.Class != "" {
			conflict = true
		}
	}
	if conflict {
		return EntryDecl{}, false, true
	}
	return best, found, false
}
