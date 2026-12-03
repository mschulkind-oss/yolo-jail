package dirmap

// Package dirmap evaluates pack-declared agent directory maps (docs/reference/agent-directory-map.md).
//
// THIS PACKAGE OBSERVES (P2): it lists directories (os.ReadDir), inspects entries (os.Lstat),
// and — only to classify a symlink — walks its chain via entrypoint.LinkChainEnd /
// entrypoint.FindDanglingLink and os.Stat. It never opens, parses, hashes, writes, moves,
// deletes, or chmods any file under a root. Findings are always warnings, never refusals (P4).

import (
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/basehome"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// Notch names the confinement notch where a map is evaluated.
type Notch string

const (
	NotchHost      Notch = "host"
	NotchJail      Notch = "jail"
	NotchMacosUser Notch = "macos-user"
)

// Class is the resolved classification of a visited path.
type Class string

const (
	ClassState       Class = "state"
	ClassCache       Class = "cache"
	ClassYours       Class = "yours"
	ClassComposed    Class = "composed"
	ClassLaid        Class = "laid"
	ClassRetired     Class = "retired"
	ClassUnexplained Class = "unexplained"
)

// FindingKind names one structural or residual finding on a visited entry.
type FindingKind string

const (
	FindingDanglingLink FindingKind = "dangling_link"
	FindingWrongType    FindingKind = "wrong_type"
	FindingShadow       FindingKind = "shadow"
	FindingRelocated    FindingKind = "relocated"
	FindingUnexplained  FindingKind = "unexplained"
	FindingUnreadable   FindingKind = "unreadable"
	FindingRetired      FindingKind = "retired"
)

// EntryDecl is one map entry relative to its root.
type EntryDecl struct {
	Pack        string
	Pattern     string // root-relative; trailing "/" means directory
	IsDir       bool
	Class       Class
	Credential  bool
	Transient   bool
	Executes    bool
	Shadows     string
	RelocatedBy []string
	Note        string
}

// RootDecl is one owned root declaration (with merged adds_to entries).
type RootDecl struct {
	Pack            string
	At              string // normalized home-relative path (no trailing "/")
	IsDir           bool   // true for directory roots (the default), false for single-file roots
	Opaque          bool   // true when root itself declares a class and has no entries
	Class           Class  // non-empty for opaque / single-file roots
	Credential      bool
	Note            string
	JailOnly        bool
	MeasuredAgainst string
	Entries         []EntryDecl
	Conflicts       []EntryConflict // equal-specificity or cross-pack class conflicts (skipped, non-fatal)
}

// ComposedInfo describes a path composed by yolo at this notch.
type ComposedInfo struct {
	Pack     string
	Kind     packdecl.Kind
	Source   string   // surface ID or kind name
	Mode     string   // stateful | computed | rmw | unrendered (for config surfaces)
	IsDir    bool     // true for skills/files directories
	Reserved []string // excluded children (skills.reserved)
}

// LaidInfo describes a path laid by yolo at this notch, recognized by exact target.
type LaidInfo struct {
	Pack        string
	Source      string // e.g. "shared_credentials hook (pi)"
	ExactTarget string // exact symlink target string expected from os.Readlink
	OutsideRoot bool   // true when target points outside the root (flag "never follow")
}

// RetiredInfo describes a path retired by yolo at this notch.
type RetiredInfo struct {
	Pack               string
	Source             string
	ExpectedLinkTarget string // if non-empty, only a symlink with this exact target is retired (unshare_directory)
}

// RootCollision records two packs claiming ownership of the same root.
type RootCollision struct {
	Root  string
	Packs []string
}

// EntryConflict records two packs (or two patterns) giving different classes to one path.
type EntryConflict struct {
	Root  string
	Path  string
	Packs []string
}

// OrphanAddition records an `adds_to` contribution whose target root has no selected owner.
type OrphanAddition struct {
	Pack   string
	AddsTo string
}

// Decls is the plain-data input to Evaluate. Build it directly in tests, or from selected packs
// with FromPacks.
type Decls struct {
	Notch              Notch
	HostManagement     string // "", "none", "assert", "own"
	Roots              []RootDecl
	Composed           map[string]ComposedInfo // home-relative path -> ComposedInfo
	Laid               map[string]LaidInfo     // home-relative path -> LaidInfo
	Retired            map[string]RetiredInfo  // home-relative path -> RetiredInfo
	DerivedCredentials map[string]string       // home-relative exact path -> source
	Merged             map[string]string       // home-relative exact path -> disclosure note
	RootCollisions     []RootCollision
	OrphanAdditions    []OrphanAddition
	Problems           []string
}

// FromPacks builds Decls from the selected packs for the given notch and host_management value,
// reusing basehome.ProjectPacks so the map and basehome share one manifest projection (AM-D14).
func FromPacks(packs []*packload.Pack, notch Notch, hostMgmt string) Decls {
	d := Decls{
		Notch:              notch,
		HostManagement:     hostMgmt,
		Composed:           map[string]ComposedInfo{},
		Laid:               map[string]LaidInfo{},
		Retired:            map[string]RetiredInfo{},
		DerivedCredentials: map[string]string{},
		Merged:             map[string]string{},
	}

	proj := basehome.ProjectPacks(packs)
	d.Problems = append(d.Problems, proj.Problems...)

	var fs render.FieldSet
	switch notch {
	case NotchHost:
		fs = render.HostFields()
	default:
		fs = render.JailFields()
	}

	// 1. Derived composed surfaces (respecting notch FieldSet, notAtHost, and host_management: none).
	hostComposes := notch != NotchHost || hostMgmt != "none"
	if fs.Honors(packdecl.KindConfig) && hostComposes {
		for _, s := range proj.Surfaces {
			if notch == NotchHost && s.NotAtHost != "" {
				continue
			}
			mode := s.Mode
			if mode == "" {
				mode = "stateful"
			}
			if notch == NotchHost && hostMgmt == "assert" && mode == "stateful" {
				mode = "rmw"
			}
			d.Composed[s.Path] = ComposedInfo{
				Pack:   s.Pack,
				Kind:   packdecl.KindConfig,
				Source: s.ID,
				Mode:   mode,
			}
			// Retired sidecars: jail/macos-user only, and ONLY for non-stateful surfaces
			// (AM-D12: stateful surfaces retire only on the migrating boot).
			if notch != NotchHost && s.Mode != "" && s.Mode != "stateful" {
				dir := path.Dir(s.Path)
				for _, name := range s.RetireOnFirstRender {
					p := path.Join(dir, name)
					d.Retired[p] = RetiredInfo{
						Pack:   s.Pack,
						Source: s.ID + " (retireOnFirstRender)",
					}
				}
			}
		}
	}

	// 2. Derived composed content destinations (files, skills, briefing).
	for _, cd := range proj.ContentDests {
		if !fs.Honors(cd.Kind) || !hostComposes {
			continue
		}
		isDir := cd.Kind == packdecl.KindSkills || cd.Kind == packdecl.KindFiles
		if cd.Kind == packdecl.KindFiles && path.Ext(cd.Into) != "" {
			isDir = false
		}
		d.Composed[cd.Into] = ComposedInfo{
			Pack:     cd.Pack,
			Kind:     cd.Kind,
			Source:   string(cd.Kind) + " (" + cd.Pack + ")",
			IsDir:    isDir,
			Reserved: append([]string(nil), cd.Reserved...),
		}
	}

	// 3. Derived laid links, retired unshare_directory links, and exact-path credential marks.
	for _, h := range proj.Hooks {
		if h.Name == "shared_credentials" && h.File != "" {
			d.DerivedCredentials[h.File] = "shared_credentials hook (" + h.Pack + ")"
			if notch != NotchHost && h.SharedDir != "" {
				sharedFile := path.Join(h.SharedDir, path.Base(h.File))
				if rel, err := filepath.Rel(filepath.FromSlash(path.Dir(h.File)), filepath.FromSlash(sharedFile)); err == nil {
					d.Laid[h.File] = LaidInfo{
						Pack:        h.Pack,
						Source:      "shared_credentials hook (" + h.Pack + ")",
						ExactTarget: filepath.ToSlash(rel),
						OutsideRoot: true,
					}
				}
			}
		}
		if h.Name == "shared_directory" && notch != NotchHost && h.File != "" && h.SharedDir != "" {
			if rel, err := filepath.Rel(filepath.FromSlash(path.Dir(h.File)), filepath.FromSlash(h.SharedDir)); err == nil {
				d.Laid[h.File] = LaidInfo{
					Pack:        h.Pack,
					Source:      "shared_directory hook (" + h.Pack + ")",
					ExactTarget: filepath.ToSlash(rel),
					OutsideRoot: true,
				}
			}
		}
		if h.Name == "unshare_directory" && notch != NotchHost && h.File != "" && h.SharedDir != "" {
			if rel, err := filepath.Rel(filepath.FromSlash(path.Dir(h.File)), filepath.FromSlash(h.SharedDir)); err == nil {
				d.Retired[h.File] = RetiredInfo{
					Pack:               h.Pack,
					Source:             "unshare_directory hook (" + h.Pack + ")",
					ExpectedLinkTarget: filepath.ToSlash(rel),
				}
			}
		}
	}

	// 4. Core home-file redirects (jail & macos-user).
	if notch != NotchHost {
		for _, r := range proj.Redirects {
			d.Laid[r.Name] = LaidInfo{
				Pack:        "core",
				Source:      "core home-file redirect",
				ExactTarget: r.Target,
				OutsideRoot: false,
			}
		}
	}

	// 5. Collect owned roots and adds_to contributions from selected packs.
	type rawAdd struct {
		pack    string
		addsTo  string
		entries map[string]packdecl.DirectoryEntry
	}
	rootsByAt := map[string]*RootDecl{}
	ownersByAt := map[string][]string{}
	var rootOrder []string
	var adds []rawAdd

	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.DirectoryContributions() {
			if c.At != "" {
				norm := normHomeRel(c.At)
				ownersByAt[norm] = append(ownersByAt[norm], p.Name)
				if _, exists := rootsByAt[norm]; exists {
					continue
				}
				isDir := strings.HasSuffix(c.At, "/") || c.DirectoryClass == ""
				rd := &RootDecl{
					Pack:            p.Name,
					At:              norm,
					IsDir:           isDir,
					Opaque:          c.DirectoryClass != "",
					Class:           Class(c.DirectoryClass),
					Credential:      c.DirectoryCredential,
					Note:            c.DirectoryNote,
					JailOnly:        c.JailOnly,
					MeasuredAgainst: c.MeasuredAgainst,
				}
				rd.Entries = entriesFromMap(p.Name, c.DirectoryEntries)
				rootsByAt[norm] = rd
				rootOrder = append(rootOrder, norm)
			} else if c.AddsTo != "" {
				adds = append(adds, rawAdd{
					pack:    p.Name,
					addsTo:  normHomeRel(c.AddsTo),
					entries: c.DirectoryEntries,
				})
			}
		}
	}

	// Detect root collisions: two packs claiming the same root -> neither is evaluated, warning names both (§5.4).
	colliding := map[string]bool{}
	for _, at := range rootOrder {
		owners := dedupeStrings(ownersByAt[at])
		if len(owners) > 1 {
			colliding[at] = true
			d.RootCollisions = append(d.RootCollisions, RootCollision{
				Root:  at,
				Packs: owners,
			})
		}
	}

	// Merge adds_to entries into owned roots (skipping colliding roots; recording orphans).
	for _, a := range adds {
		if colliding[a.addsTo] {
			continue
		}
		rd, ok := rootsByAt[a.addsTo]
		if !ok {
			d.OrphanAdditions = append(d.OrphanAdditions, OrphanAddition{
				Pack:   a.pack,
				AddsTo: a.addsTo,
			})
			continue
		}
		mergeEntries(rd, entriesFromMap(a.pack, a.entries))
	}

	for _, at := range rootOrder {
		if colliding[at] {
			continue
		}
		d.Roots = append(d.Roots, *rootsByAt[at])
	}

	return d
}

func entriesFromMap(pack string, m map[string]packdecl.DirectoryEntry) []EntryDecl {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]EntryDecl, 0, len(keys))
	for _, k := range keys {
		e := m[k]
		out = append(out, EntryDecl{
			Pack:        pack,
			Pattern:     k,
			IsDir:       strings.HasSuffix(k, "/"),
			Class:       Class(e.Class),
			Credential:  e.Credential,
			Transient:   e.Transient,
			Executes:    e.Executes,
			Shadows:     e.Shadows,
			RelocatedBy: append([]string(nil), e.RelocatedBy...),
			Note:        e.Note,
		})
	}
	return out
}

func mergeEntries(rd *RootDecl, extra []EntryDecl) {
	byPat := make(map[string]int, len(rd.Entries))
	for i, e := range rd.Entries {
		byPat[e.Pattern] = i
	}
	conflictPats := map[string]bool{}
	for _, e := range extra {
		idx, exists := byPat[e.Pattern]
		if !exists {
			byPat[e.Pattern] = len(rd.Entries)
			rd.Entries = append(rd.Entries, e)
			continue
		}
		cur := rd.Entries[idx]
		if cur.Class != e.Class && cur.Class != "" && e.Class != "" {
			// Different class for one path across packs: skip entry and report conflict (§5.4).
			conflictPats[e.Pattern] = true
			rd.Conflicts = append(rd.Conflicts, EntryConflict{
				Root:  rd.At,
				Path:  e.Pattern,
				Packs: dedupeStrings([]string{cur.Pack, e.Pack}),
			})
			continue
		}
		// Same class (or one adds marks): merge marks additively.
		if cur.Class == "" {
			cur.Class = e.Class
		}
		cur.Credential = cur.Credential || e.Credential
		cur.Transient = cur.Transient || e.Transient
		cur.Executes = cur.Executes || e.Executes
		if cur.Shadows == "" {
			cur.Shadows = e.Shadows
		}
		if len(cur.RelocatedBy) == 0 && len(e.RelocatedBy) > 0 {
			cur.RelocatedBy = append([]string(nil), e.RelocatedBy...)
		}
		if cur.Note == "" {
			cur.Note = e.Note
		}
		rd.Entries[idx] = cur
	}
	if len(conflictPats) > 0 {
		filtered := rd.Entries[:0]
		for _, e := range rd.Entries {
			if !conflictPats[e.Pattern] {
				filtered = append(filtered, e)
			}
		}
		rd.Entries = filtered
	}
}

func normHomeRel(p string) string {
	p = strings.TrimPrefix(p, "~/")
	p = strings.TrimSuffix(p, "/")
	return path.Clean(p)
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
