package config

// hostfiles.go is the config-side half of the host-file mechanism in
// docs/reference/composed-file-permissions.md: the
// `host_files` key, which lets a user declare ANY host file (or a source-less
// file yolo brings into being) as a composed surface, rendered by the same engine
// that renders the builtin agent surfaces.
//
// It replaces the retired per-agent host_claude_files/host_pi_files keys. Those
// were a fixed, yolo-owned allow-list precisely because they crossed host files
// into the jail; this key reopens that with a PER-ENTRY scope rule instead (see
// SourceBearing and validateHostFiles), so a user config can widen the set while
// a workspace config — which travels with the repo and is agent-editable —
// cannot.

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/codec"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	_ "github.com/mschulkind-oss/yolo-jail/internal/packreg" // registers the embedded packs with packload
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/slug"
)

// hostFilesKey is the one config key this feature reads. Kept as a constant so
// the loader, the validator and the unknown-key set can't drift.
const hostFilesKey = "host_files"

// Host-file modes (the `mode` field). Each names a distinct answer to "what
// happens to this file across boots, and what happens when the agent edits it":
//
//   - HostFileModeReadonly renders 0o444 every boot. A host edit propagates on
//     the next launch; an in-jail edit fails loudly at the moment of the edit
//     rather than being silently reverted or silently made permanent. Honest
//     limit: this is DAC, not kernel enforcement — a root agent (Claude YOLO runs
//     UID 0) bypasses the mode bits, and anyone can chmod +w. It is a strong
//     signal and a speed bump, not a sandbox.
//   - HostFileModeOnce seeds the file when absent and then never touches it. In-jail
//     edits persist as ordinary file writes — no sidecar, no precedence puzzle —
//     and later host-side edits do NOT propagate. To re-seed, delete the file:
//     `yolo config reset` acts only on capture sidecars, and a once surface has none.
//   - HostFileModeCopy overwrites the file every boot, 0o644. In-jail edits are
//     silently lost. This is the mode a directory entry implies.
//   - HostFileModeCapture is THE OVERLAY EXCEPTION: re-rendered every boot AND
//     in-jail edits captured into a sidecar that outranks the host layer. It is
//     never a default (see hostFileDefaultMode) because a captured edit wins over
//     the host file FOREVER — the sidecar never ages out — so implicit capture
//     would silently and permanently fork a host-mirrored file the first time a
//     tool rewrote its own config (`npm config set`, `git config --global`, any
//     CLI's first-run write).
const (
	HostFileModeReadonly = "readonly"
	HostFileModeOnce     = "once"
	HostFileModeCopy     = "copy"
	HostFileModeCapture  = "capture"
)

// hostFileModes is the closed set of accepted `mode` values, in the order the
// error message lists them (least to most machinery).
var hostFileModes = []string{
	HostFileModeReadonly, HostFileModeOnce, HostFileModeCopy, HostFileModeCapture,
}

// knownHostFileKeys is the accepted key set of the object form. Mirrors the
// object-form key list in `yolo config-ref` (internal/cli/config_ref.txt).
var knownHostFileKeys = set(
	"path", "source", "content", "codec", "managed", "defaults", "mode",
)

// HostFileEntry is one validated `host_files` entry, lowered from either the
// string (sugar) or object form. It is the config-side value; Phase 2 de-sugars
// it into a manifest.Surface with owner "user".
//
// The json tags define the YOLO_HOST_FILES wire form (see MarshalHostFiles): the
// host CLI is the single source of truth for the resolved entries and hands them
// to the entrypoint through that env var, so the entrypoint never re-reads config.
type HostFileEntry struct {
	// Path is the jail destination, home-relative and slash-separated with the
	// leading "~/" stripped (e.g. ".config/mytool/config.json"). Always set.
	Path string `json:"path"`

	// Source is the absolute host path to seed the `host` layer from, "~" already
	// expanded. Empty means source-less. Its presence is what makes an entry
	// user-scope only — see SourceBearing.
	Source string `json:"source,omitempty"`

	// Content is the inline literal seed for the `host` layer. Mutually exclusive
	// with Source. A source-less entry with neither Content nor Defaults/Managed
	// would compose to an empty file, which checkHostFiles rejects.
	Content string `json:"content,omitempty"`
	// HasContent distinguishes an absent `content` from an explicitly empty one
	// (`"content": ""` is a legitimate way to declare an empty file).
	HasContent bool `json:"hasContent,omitempty"`

	// Codec is the resolved codec name ("json" | "toml" | "yaml" | "lines" | "raw") — the
	// explicit `codec` when given, else auto-detected from Path's extension. Empty
	// for a directory entry (a directory is not a codec).
	Codec string `json:"codec,omitempty"`

	// Managed is the `managed` layer: keys yolo re-asserts after the fold, so
	// they revert on edit. Lowered to the engine's plain value model.
	Managed any `json:"managed,omitempty"`
	// Defaults is the `defaults` layer: a user-overridable base. Also plain.
	Defaults any `json:"defaults,omitempty"`

	// Mode is the resolved mode: the explicit `mode` when given, else the per-kind
	// default (source-bearing → readonly, source-less → once, directory → copy).
	// Never resolves to capture implicitly.
	Mode string `json:"mode,omitempty"`

	// IsDir marks a directory entry, which routes to the recursive-copy path
	// rather than the compose engine (codec is strictly per-file).
	IsDir bool `json:"isDir,omitempty"`

	// Scope records where this entry was read from, for error messages and for
	// the Phase 3 `yolo config ls` listing. One of "user" or "workspace".
	Scope string `json:"scope,omitempty"`
}

// SourceBearing reports whether this entry crosses a HOST FILE into the jail —
// the credential boundary of the whole feature.
//
// An entry that names a source can forward ~/.ssh/id_ed25519 or
// ~/.aws/credentials, so it is legal only in the USER config. A source-less entry
// (inline content, or only managed/defaults) copies nothing from the host — it
// just brings a yolo-managed file into being — so it is safe at any scope,
// including a repo's own yolo-jail.jsonc.
//
// User scope means "the human is trusted": nothing blocks a user from listing
// ~/.ssh/… in their OWN config — their machine, their call, and a blocklist is
// unenforceable anyway (symlinks). The boundary is that the REPO cannot make that
// choice on their behalf.
func (e HostFileEntry) SourceBearing() bool { return e.Source != "" }

// Slug is the surface Name this entry lowers to, derived from the destination
// Path. It must be INJECTIVE — the sidecar file names (`last_render`, `overlay`)
// and the `/ctx/host-user/<slug>` mount point derive from it, so two surfaces
// sharing a slug would share sidecars and one file's captured in-jail edit would
// be replayed onto the other.
//
// So this is an ESCAPING scheme, not a prettifier. A lossy flatten (mapping each
// of '/', '.', '_' to '-') reads nicer but collides: `.config/mytool/config.json`
// and `.config/mytool.config.json` both become `config-mytool-config-json`, and a
// path of only separators flattens to the EMPTY string, which manifest.New
// rejects. The scheme here is a percent-style escape with '_' as the SOLE
// sentinel:
//
//   - [A-Za-z0-9.-] pass through unchanged, so a dotfile path like
//     `.config/…/config.json` stays legible (dots and the extension survive);
//   - every other byte — '/', '_' itself, spaces, unicode — becomes "_hh" (its
//     value in two lowercase hex digits).
//
// Because a literal '_' is escaped to "_5f", a '_' in the output ALWAYS begins a
// two-hex-digit escape and can never be confused with a passed-through character.
// That single-role sentinel is what makes the map reversible and therefore
// injective — the trap the previous attempt fell into was letting '_' be both a
// substituted character AND an escape prefix, so `.x20` and a literal space both
// produced "_x20". The result is non-empty for any non-empty Path (every input
// byte emits at least one output byte, and checkHostFileDest already rejects the
// empty and "." destinations).
//
// Derived from Path rather than Source because Path is what the entry uniquely
// owns: checkHostFiles rejects two entries writing the same destination, so
// distinct entries have distinct Paths, and injectivity here carries that through
// to distinct slugs.
func (e HostFileEntry) Slug() string { return slug.Escape(e.Path) }

// HostFilePathFromSlug inverts Slug: the home-relative destination a slug was escaped from,
// and false for a string Slug cannot have produced. It exists because the escape is
// reversible by construction (the single-role '_' sentinel above), and a host apply finds a
// DROPPED entry's destination by its provenance record alone, whose file name carries the
// slug and nothing else (OQ-NC8).
func HostFilePathFromSlug(s string) (string, bool) { return slug.Unescape(s) }

// HostFileCodecFor is the codec an entry naming dest gets when it declares none — the
// auto-detect, for a reader that has only the destination (a dropped entry's record, OQ-NC8).
func HostFileCodecFor(dest string) string { return hostFileCodecFor(dest) }

// HostFilesIn is every host_files entry of one config map, resolved as the loader resolves
// them, with no filesystem probe and no scope split: the host notch reads the USER config
// alone, where both halves are legal, and decides per entry itself (OQ-NC8). Entries the
// shape check refuses are left out, as the loader leaves them out.
func HostFilesIn(cfg *jsonx.OrderedMap) []HostFileEntry {
	if cfg == nil {
		return nil
	}
	v, present := cfg.Get(hostFilesKey)
	if !present || v == nil {
		return nil
	}
	entries, _ := checkHostFiles(v, "user", false)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries
}

// hostFileCodecByExt is the extension→codec auto-detect map. Everything not
// listed — including no extension at all, .sh, .yaml, .yml, and .jsonc — is raw.
//
// .yaml/.yml remain raw until their author explicitly selects the yaml codec,
// preserving byte-for-byte treatment for files whose formatting matters.
// .jsonc is raw on purpose: the json codec is strict JSON, so a commented file
// fails to decode, and host_files staging is fail-closed — the boot aborts. `yolo
// check` cannot catch that, because it never reads a source's bytes. (toml and
// yaml are the codecs that decode a comment away rather than refuse it.)
var hostFileCodecByExt = map[string]string{
	".json": "json",
	".toml": "toml",
}

// hostFileCodecFor returns the auto-detected codec for a destination path.
func hostFileCodecFor(dest string) string {
	if c, ok := hostFileCodecByExt[strings.ToLower(path.Ext(dest))]; ok {
		return c
	}
	return "raw"
}

// hostFileDefaultMode is the mode an entry gets when it does not say. It turns on
// ONE question — does a host source of truth exist? — and it never answers
// "capture":
//
//   - a directory is a wholesale copy (there is no per-file composition to do);
//   - source-bearing → readonly: the host file is the source of truth, host edits
//     keep propagating, and an in-jail edit fails at the moment of the edit;
//   - source-less → once: the jail's copy is the only copy, so seed it and leave
//     it alone; edits persist as ordinary writes with no sidecar at all.
//
// Capture is the exception and must be written out, because overlay outranks host
// permanently (see the HostFileModeCapture doc).
func hostFileDefaultMode(sourceBearing, isDir bool) string {
	switch {
	case isDir:
		return HostFileModeCopy
	case sourceBearing:
		return HostFileModeReadonly
	default:
		return HostFileModeOnce
	}
}

// LoadHostFiles reads host_files with the per-entry scope rule enforced BY
// CONSTRUCTION:
//
//   - SOURCE-BEARING entries come only from paths.UserConfigPath() (plus its
//     include_if_found files, which are host-side too);
//   - SOURCE-LESS entries come from the merged config, so a repo may ship them.
//
// That split is the security boundary, not a convenience. Of the places a config
// key can come from, two are jail-writable: the workspace yolo-jail{,.local}.jsonc
// (/workspace is bind-mounted rw) and <workspace>/.yolo/config-assembled.json (same
// mount, read verbatim in-jail by LoadConfig). Only the host user config is not.
// So a source-bearing entry is read from the user config DIRECTLY, making
// workspace scope inexpressible; validateHostFiles' workspace-scope error is
// defense-in-depth against a silent no-op, not the boundary itself.
//
// Entries are returned sorted by Path so the emitted mount argv and the render
// order are deterministic. A malformed entry is SKIPPED with a message through
// warn (nil warn discards) rather than failing the run: ValidateConfig makes the
// same problems loud and preflight blocks the run before assembly. The error
// return is reserved for a user config that cannot be read or parsed at all.
//
// probeSource controls whether a source-bearing entry's host path is stat'ed.
// Callers running in-jail must pass false: host paths are deliberately not in the
// jail's mount namespace, so probing them in here would turn a perfectly valid
// host config into a fatal error on every nested run — the bug cache_relocations
// already hit. A missing source is kept either way; the mount side skips a bind
// whose source does not exist (podman dies on a missing bind source) and the
// surface then falls back to its defaults layer.
func LoadHostFiles(merged *jsonx.OrderedMap, warn Warn, probeSource bool) ([]HostFileEntry, error) {
	if warn == nil {
		warn = func(string) {}
	}

	var entries []HostFileEntry

	// Source-bearing half: the USER config only, read directly.
	userPath := paths.UserConfigPath()
	// strict=true: a malformed user config is an error, never a silently empty
	// list. Silently dropping a host_files entry looks exactly like the feature
	// not working, which is the failure this whole key's plumbing exists to avoid.
	userCfg, err := loadUserScopeConfig(userPath, userPath, true, warn)
	if err != nil {
		return nil, err
	}
	if v, present := userCfg.Get(hostFilesKey); present && v != nil {
		userEntries, problems := checkHostFiles(v, "user", probeSource)
		// Located in the user scope's own record (sources.go), whose list these indices count.
		for _, p := range locateInUserScope(problems) {
			warn(p + " — entry skipped")
		}
		for _, e := range userEntries {
			if e.SourceBearing() {
				entries = append(entries, e)
			}
		}
	}

	// Source-less half: the merged config, so a workspace may contribute. The
	// user config's source-less entries are in here too (the merge includes it),
	// which is why the loop above takes only the source-bearing ones — otherwise
	// a user's source-less entry would be added twice.
	if merged != nil {
		if v, present := merged.Get(hostFilesKey); present && v != nil {
			mergedEntries, problems := checkHostFiles(v, "workspace", probeSource)
			for _, p := range problems {
				warn(p + " — entry skipped")
			}
			for _, e := range mergedEntries {
				if !e.SourceBearing() {
					entries = append(entries, e)
				}
			}
		}
	}

	// A source-bearing user entry and a source-less merged entry could name the
	// same destination; the source-bearing one wins (it is the more specific
	// declaration, and it is the one the user wrote in their own config).
	entries = dedupeHostFilesByPath(entries, warn)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// dedupeHostFilesByPath keeps the first entry per destination Path and warns
// about the rest. checkHostFiles already rejects duplicates WITHIN one config
// value; this catches the cross-scope case, where a user's source-bearing entry
// and a workspace source-less entry name the same file.
func dedupeHostFilesByPath(entries []HostFileEntry, warn Warn) []HostFileEntry {
	seen := make(map[string]HostFileEntry, len(entries))
	out := make([]HostFileEntry, 0, len(entries))
	for _, e := range entries {
		if prev, dup := seen[e.Path]; dup {
			warn(fmt.Sprintf("config.%s: %s is declared at both %s and %s scope — "+
				"keeping the %s one", hostFilesKey, quoteValue("~/"+e.Path),
				prev.Scope, e.Scope, prev.Scope))
			continue
		}
		seen[e.Path] = e
		out = append(out, e)
	}
	return out
}

// checkHostFiles shape-validates a whole host_files value. It returns the
// accepted entries (fully resolved: codec auto-detected, mode defaulted, "~"
// expanded) and one message per rejected entry, already prefixed with its config
// path index.
//
// The loader and ValidateConfig both go through this, so what `yolo check`
// reports as an error is exactly what the loader drops, in exactly the same
// words.
//
// scope labels the entries for error messages and the ls listing. probeSource is
// the filesystem-probe gate — see LoadHostFiles.
func checkHostFiles(v any, scope string, probeSource bool, selected ...[]*packload.Pack) (entries []HostFileEntry, problems []string) {
	entries, _, problems = checkHostFilesIndexed(v, scope, probeSource, selected...)
	return entries, problems
}

// checkHostFilesIndexed is checkHostFiles plus, for each entry it returns, that entry's index
// in the list it was handed: an entry refused above it is not returned, so the two counts
// part there.
func checkHostFilesIndexed(v any, scope string, probeSource bool, selected ...[]*packload.Pack) (entries []HostFileEntry, indices []int, problems []string) {
	prefix := "config." + hostFilesKey
	list, ok := asList(v)
	if !ok {
		return nil, nil, []string{prefix + ": expected a list of host-file entries " +
			"(a path string, or an object with a 'path')"}
	}
	// The selection, resolved as validateWritableHomeDirs resolves it: a partly unresolvable
	// selection still reserves what it could read (resolveSelectedPacks says why).
	var selectedPacks []*packload.Pack
	if len(selected) != 0 {
		selectedPacks = selected[0]
	} else {
		selectedPacks, _ = resolveSelectedPacks()
	}
	reserved := hostFileReservedDests(selectedPacks)
	byPath := make(map[string]int, len(list)) // dest -> first index claiming it
	for idx, raw := range list {
		itemPath := fmt.Sprintf("%s[%d]", prefix, idx)
		entry, problem := checkHostFileEntry(raw, itemPath, scope, reserved, probeSource)
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		if prev, dup := byPath[entry.Path]; dup {
			problems = append(problems, fmt.Sprintf(
				"%s: destination %s is already declared by entry [%d]",
				itemPath, quoteValue("~/"+entry.Path), prev))
			continue
		}
		byPath[entry.Path] = idx
		entries = append(entries, entry)
		indices = append(indices, idx)
	}
	return entries, indices, problems
}

// checkHostFileEntry validates and lowers ONE entry, string or object form. It
// returns either a resolved entry or a single problem message (already prefixed
// with itemPath) — never both.
func checkHostFileEntry(raw any, itemPath, scope string, reserved map[string]string, probeSource bool) (HostFileEntry, string) {
	if s, ok := asStr(raw); ok {
		return checkHostFileString(s, itemPath, scope, reserved)
	}
	m, ok := asMap(raw)
	if !ok {
		return HostFileEntry{}, itemPath + ": expected a path string or an object with a 'path'"
	}
	return checkHostFileObject(m, itemPath, scope, reserved, probeSource)
}

// checkHostFileString lowers the SUGAR form: a bare string means source == that
// host path, destination == the same home-relative path, codec auto-detected, and
// mode readonly (the source-bearing default — the host file stays the source of
// truth). It is therefore always source-bearing, hence user-scope only.
//
// A string ending in "/" is a directory entry, which routes to the recursive-copy
// path instead of the compose engine.
func checkHostFileString(s, itemPath, scope string, reserved map[string]string) (HostFileEntry, string) {
	isDir := strings.HasSuffix(s, "/")
	dest, msg := checkHostFileDest(s, reserved)
	if msg != "" {
		return HostFileEntry{}, fmt.Sprintf("%s: %s: %s", itemPath, quoteValue(s), msg)
	}
	// The sugar form's source IS the same path on the host. Expanded here so the
	// mount side never re-expands (and so a "~" in a user config resolves against
	// the HOST home, which is what the user meant).
	source := filepath.Clean(expandUser(s))
	if msg := checkHostFileSource(source); msg != "" {
		return HostFileEntry{}, fmt.Sprintf("%s: %s: %s", itemPath, quoteValue(s), msg)
	}
	entry := HostFileEntry{
		Path:   dest,
		Source: source,
		IsDir:  isDir,
		Mode:   hostFileDefaultMode(true, isDir),
		Scope:  scope,
	}
	if !isDir {
		entry.Codec = hostFileCodecFor(dest)
	}
	return entry, ""
}

// checkHostFileObject lowers the OBJECT form and enforces its field rules.
func checkHostFileObject(m *jsonx.OrderedMap, itemPath, scope string, reserved map[string]string, probeSource bool) (HostFileEntry, string) {
	for _, k := range m.Keys() {
		if _, known := knownHostFileKeys[k]; !known {
			return HostFileEntry{}, fmt.Sprintf("%s.%s: unknown key", itemPath, k)
		}
	}

	// path is optional WHEN a `source` is given: the overwhelmingly common case is
	// mirroring a host file at the same home-relative place (that is exactly what
	// the string-sugar form means), so requiring the caller to repeat the path
	// verbatim is noise that also invites the two halves drifting apart. An entry
	// with neither is unplaceable, so that stays an error.
	//
	// Only a "~/"-relative source can be defaulted. An absolute host path outside
	// $HOME (/etc/foo.conf) has no meaningful home-relative destination, so it must
	// say where it goes.
	rawPath, present := m.Get("path")
	if !present {
		inferred, msg := inferHostFileDest(m)
		if msg != "" {
			return HostFileEntry{}, itemPath + msg
		}
		rawPath = inferred
	}
	destRaw, ok := asStr(rawPath)
	if !ok {
		return HostFileEntry{}, itemPath + ".path: expected a home-relative path string"
	}
	isDir := strings.HasSuffix(destRaw, "/")
	dest, msg := checkHostFileDest(destRaw, reserved)
	if msg != "" {
		return HostFileEntry{}, fmt.Sprintf("%s.path: %s: %s", itemPath, quoteValue(destRaw), msg)
	}

	entry := HostFileEntry{Path: dest, IsDir: isDir, Scope: scope}

	// source ⊕ content. Both name the `host` layer's origin, so having both is
	// ambiguous rather than additive — and which one won would be invisible.
	rawSource, hasSource := m.Get("source")
	rawContent, hasContent := m.Get("content")
	if hasSource && hasContent {
		return HostFileEntry{}, itemPath + ": 'source' and 'content' are mutually exclusive " +
			"(both seed the host layer — use 'source' to copy a host file, 'content' for an inline literal)"
	}
	if hasSource {
		s, ok := asStr(rawSource)
		if !ok {
			return HostFileEntry{}, itemPath + ".source: expected a host path string"
		}
		src := filepath.Clean(expandUser(s))
		if msg := checkHostFileSource(src); msg != "" {
			return HostFileEntry{}, fmt.Sprintf("%s.source: %s: %s", itemPath, quoteValue(s), msg)
		}
		entry.Source = src
		// A source ending in "/" is a directory copy even when the destination
		// does not say so, since it is the source's shape that decides whether
		// there is a single file to run a codec over.
		if strings.HasSuffix(s, "/") {
			entry.IsDir = true
		}
	}
	if hasContent {
		s, ok := asStr(rawContent)
		if !ok {
			return HostFileEntry{}, itemPath + ".content: expected a string (the file's literal content)"
		}
		if entry.IsDir {
			return HostFileEntry{}, itemPath + ": 'content' cannot be used with a directory destination"
		}
		entry.Content, entry.HasContent = s, true
	}

	// codec: explicit wins over auto-detect. Rejected for a directory, where
	// there is no single file to decode.
	if rawCodec, has := m.Get("codec"); has {
		c, ok := asStr(rawCodec)
		if !ok {
			return HostFileEntry{}, fmt.Sprintf("%s.codec: expected one of %s",
				itemPath, strings.Join(codec.Names(), ", "))
		}
		if entry.IsDir {
			return HostFileEntry{}, itemPath + ": 'codec' cannot be used with a directory " +
				"(a directory is copied recursively, not decoded)"
		}
		// codec.Names() is the registry itself, so an accepted name is one
		// something can actually decode — the check cannot drift into validating a
		// name that dies at render.
		if _, known := codec.LookupCodec(c); !known {
			return HostFileEntry{}, fmt.Sprintf("%s.codec: %s: unknown codec (want one of %s)",
				itemPath, quoteValue(c), strings.Join(codec.Names(), ", "))
		}
		entry.Codec = c
	} else if !entry.IsDir {
		entry.Codec = hostFileCodecFor(dest)
	}

	// managed / defaults: the structured layers. Lowered to the engine's plain
	// value model here so the render side never sees a jsonx type (the engine
	// type-switches on map[string]any and would treat an *OrderedMap as an opaque
	// scalar).
	if rawManaged, has := m.Get("managed"); has {
		v, msg := checkHostFileLayer(rawManaged, entry, itemPath, "managed")
		if msg != "" {
			return HostFileEntry{}, msg
		}
		entry.Managed = v
	}
	if rawDefaults, has := m.Get("defaults"); has {
		v, msg := checkHostFileLayer(rawDefaults, entry, itemPath, "defaults")
		if msg != "" {
			return HostFileEntry{}, msg
		}
		entry.Defaults = v
	}

	// mode: explicit wins; otherwise the per-kind default, which is never capture.
	if rawMode, has := m.Get("mode"); has {
		s, ok := asStr(rawMode)
		if !ok || !inStrList(hostFileModes, s) {
			return HostFileEntry{}, fmt.Sprintf("%s.mode: expected one of %s",
				itemPath, strings.Join(hostFileModes, ", "))
		}
		if entry.IsDir && s != HostFileModeCopy {
			return HostFileEntry{}, fmt.Sprintf(
				"%s.mode: a directory entry only supports %s (got %s) — "+
					"the other modes are per-file composition, and a directory is copied recursively",
				itemPath, quoteValue(HostFileModeCopy), quoteValue(s))
		}
		entry.Mode = s
	} else {
		entry.Mode = hostFileDefaultMode(entry.SourceBearing(), entry.IsDir)
	}

	// An entry with no layer at all composes to an empty file, which is almost
	// certainly a mistake (a typo'd key, or a half-written entry) — and it would
	// be a destructive one for a source-less `once` entry, since it seeds an empty
	// file and then never touches it again. Declare `"content": ""` to mean it.
	//
	// A DIRECTORY entry is the stricter case: it has no layers at all (every
	// composition key is rejected for a dir above), so a `source` is the only thing
	// it can possibly copy from. Without one there is nothing to stage, and Phase
	// 2's recursive-copy step would be handed an empty source path.
	switch {
	case entry.IsDir && entry.Source == "":
		return HostFileEntry{}, itemPath + ": a directory entry needs a 'source' to copy from " +
			"(a directory has no composition layers — use a file entry with 'content'/'defaults' " +
			"to bring a new file into being)"
	case !entry.IsDir && entry.Source == "" && !entry.HasContent &&
		entry.Managed == nil && entry.Defaults == nil:
		return HostFileEntry{}, itemPath + ": nothing to compose — an entry needs at least one of " +
			"'source', 'content', 'defaults', or 'managed' (an empty 'content' declares an empty file)"
	}

	if probeSource && entry.Source != "" {
		if msg := probeHostFileSource(entry); msg != "" {
			return HostFileEntry{}, fmt.Sprintf("%s.source: %s", itemPath, msg)
		}
	}
	return entry, ""
}

// inferHostFileDest derives a missing `path` from the entry's `source`, so
// mirroring a host file at the same place does not require writing it twice.
// Returns the destination string, or a message (suffixed onto the item path)
// explaining why it cannot be inferred.
//
// The inference is deliberately narrow: only a source written "~/…" yields a
// destination, because only then is the home-relative path unambiguous. An
// absolute host path outside $HOME has no home-relative counterpart to guess —
// "/etc/foo.conf" could reasonably mean ~/.config/foo.conf, ~/foo.conf, or
// nothing — and silently picking one would be worse than asking.
//
// The trailing "/" is preserved so a directory source stays a directory entry.
func inferHostFileDest(m *jsonx.OrderedMap) (string, string) {
	rawSource, hasSource := m.Get("source")
	if !hasSource {
		return "", ".path: required (the jail destination, e.g. " +
			"'~/.config/mytool/config.json') — it can only be omitted when 'source' " +
			"is a '~/…' path to mirror"
	}
	src, ok := asStr(rawSource)
	if !ok {
		// The source itself is malformed; let the source check report it.
		return "", ".source: expected a host path string"
	}
	if !strings.HasPrefix(src, "~/") {
		return "", fmt.Sprintf(".path: required, because 'source' %s is not under $HOME, "+
			"so yolo cannot infer a destination. Name one explicitly.",
			quoteValue(src))
	}
	return src, ""
}

// checkHostFileLayer validates a `managed`/`defaults` layer against the entry's
// codec and lowers it to the engine's plain value model.
//
// The shape must match the codec's KIND, because the engine folds layers by
// whole-value replacement for a keyless surface and deep-merge for an object one;
// a mistyped layer would either be silently dropped or blow up at render.
// Rejecting it here means the mistake is reported by `yolo check` with the key
// named, not discovered later as a mysteriously empty file.
//
// The kind comes from codec.KindOf — the same function the engine, the Lua
// boundary, and the absent-layer zero value use — so this check cannot disagree
// with what the renderer will accept.
func checkHostFileLayer(raw any, entry HostFileEntry, itemPath, field string) (any, string) {
	if entry.IsDir {
		return nil, fmt.Sprintf("%s: %s cannot be used with a directory "+
			"(a directory is copied recursively, not composed)", itemPath, quoteValue(field))
	}
	plain := jsonx.Plain(raw)
	kind, known := codec.KindOf(entry.Codec)
	if !known {
		// Unreachable: the codec was either auto-detected from a fixed table or
		// checked against the registry. Skip the shape check rather than reject a
		// value for an unknown reason.
		return plain, ""
	}
	if kind.Matches(plain) {
		return plain, ""
	}
	switch kind {
	case codec.KindScalar:
		return nil, fmt.Sprintf("%s.%s: expected a string for a %s file (got %s). "+
			"A %s file has no keys, so %s is its whole content.",
			itemPath, field, quoteValue(entry.Codec), hostFileShapeName(plain),
			entry.Codec, quoteValue(field))
	case codec.KindArray:
		return nil, fmt.Sprintf("%s.%s: expected a list for a %s file (got %s)",
			itemPath, field, quoteValue(entry.Codec), hostFileShapeName(plain))
	default:
		return nil, fmt.Sprintf("%s.%s: expected a table for a %s file (got %s)",
			itemPath, field, quoteValue(entry.Codec), hostFileShapeName(plain))
	}
}

// hostFileShapeName names a value's JSON shape for an error message.
func hostFileShapeName(v any) string {
	switch v.(type) {
	case map[string]any:
		return "a table"
	case []any:
		return "a list"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case nil:
		return "null"
	default:
		return "a number"
	}
}

// selectedSurfacePaths are the destination paths of every yolo-composed surface a jail with
// these packs renders: core's own plus every SELECTED pack's. A host_files entry may not write
// one, because composing over a surface yolo also renders means two writers racing for one
// file, and whichever runs second wins silently. See hostFileReservedDests.
//
// THE SELECTED PACKS, not every shipped one (OQ-BH15, by DIR-BH1: "a non-selected pack can
// never have an impact"). It used to read packload.Embedded(), every pack compiled into the
// binary, so ~/.codex/config.toml was refused in a claude-only workspace where nothing composes
// it. The selection is the one validation resolves for writable_home_dirs
// (resolveSelectedPacks), so a configured pack's surface is now reserved too once it is
// selected. A pack that selection cannot resolve reserves nothing here, as for
// writable_home_dirs; the two-writers case stays refused at launch for every loaded pack,
// embedded or configured, by SurfaceCollisions.
//
// READ FROM THE PACKS, not duplicated: the real declarations are over there, and a duplicate
// of them drifts.
func selectedSurfacePaths(packs []*packload.Pack) []string {
	paths := []string{}
	for _, p := range packs {
		surfaces, probs := p.Surfaces()
		if len(probs) > 0 {
			continue
		}
		for _, sf := range surfaces {
			paths = append(paths, sf.Path)
		}
	}
	paths = append(paths, corePathsForReservation...)
	sort.Strings(paths)
	return paths
}

// corePathsForReservation are the surfaces CORE renders itself, which belong to no pack.
// Kept as a literal because there is exactly one and reading it back through agentcfg
// would reintroduce the Lua-VM dependency this function exists to avoid.
var corePathsForReservation = []string{
	"~/.config/mise/config.toml",
}

// hostFileReservedDests is the set of home-relative destinations a host_files
// entry may not write, as EXACT paths:
//
//   - every path yolo mounts as a single file or materializes as a symlink
//     (reservedHomeFiles) — composing over a bind mount silently writes into the
//     host's own file, and replacing a symlink breaks the atomic-write path;
//   - every composed surface path of core and the SELECTED packs (selectedSurfacePaths) —
//     a user entry at ~/.claude/settings.json would render the same file the prism
//     renders, and whichever ran last would win, quietly stripping yolo's managed block.
//
// Exact paths, not first segments: `~/.config/mytool/config.json` is the feature's
// central use case, so banning the `.config` segment (as writable_home_dirs
// rightly does — see reservedHomeSegments) would reject the main thing users want.
// Directory roots are NOT reserved here for the same reason: the overlay dirs are
// read-write binds, so composing a NEW file inside one is exactly what should
// work.
//
// The ONE subtree exception is reservedHomeSubtrees — see checkHostFileDest, which
// applies it — because its members are generated from a slug rather than nameable
// here.
func hostFileReservedDests(packs []*packload.Pack) map[string]string {
	surfaces := selectedSurfacePaths(packs)
	dests := make(map[string]string, len(reservedHomeFiles)+len(surfaces))
	for _, f := range reservedHomeFiles {
		dests[f] = "yolo mounts or materializes it directly"
	}
	for _, p := range surfaces {
		dests[strings.TrimPrefix(p, "~/")] = "a selected pack writes it"
	}
	return dests
}

// reservedHomeSubtreeReason returns why clean is refused for lying in (or being) a
// directory yolo owns the contents of, or "" when it is not.
//
// Kept beside the exact-path lookup rather than folded into the map because the two
// rules answer different questions and a map cannot express the second: an exact path
// is one file yolo writes, a subtree is a directory whose CONTENTS yolo generates
// (reservedHomeSubtrees explains the one member). Matching is on cleaned path
// SEGMENTS — `dest == root` or `dest` under `root + "/"` — so `.config/yolo-homework/x`
// merely shares a prefix and stays claimable. A plain strings.HasPrefix would have
// swallowed it.
func reservedHomeSubtreeReason(clean string) string {
	for _, root := range reservedHomeSubtrees {
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return "yolo stages composed home-root files there, keyed by a slug it derives"
		}
	}
	return ""
}

// checkHostFileDest validates a jail DESTINATION and returns it home-relative
// (slash-separated, no leading "~/", no trailing slash), or a reason it is
// rejected.
//
// The path rules mirror writable_home_dirs' — no escaping $HOME, no ':' (podman
// would parse it as a mount option rather than part of the path) — because the
// destination becomes a path under /home/agent the same way. The RESERVATION rule
// differs: see hostFileReservedDests.
//
// PURELY LEXICAL, and that is load-bearing rather than incidental (V1). The verdict is
// a function of the string alone — path.Clean plus two table lookups, no Stat and no
// filepath.EvalSymlinks. Resolving would be worse in BOTH of its outcomes: EvalSymlinks
// errors on a path that does not exist, which is the normal state of a host_files
// destination (bringing the file into being is the feature), so a resolving guard would
// fall back to this same lexical answer for every new destination; and where the path DOES
// exist it would resolve an alias AWAY from the reserved name into whatever it points at,
// turning a rejected spelling into an accepted one. A reservation check that passes because
// the file is not there yet is strictly worse than one that rejects a spelling. Both
// spellings of an aliased file are therefore listed as literals (reservedHomeFiles' A2
// entries) or covered by a subtree (reservedHomeSubtrees), never discovered by walking the
// filesystem.
func checkHostFileDest(s string, reserved map[string]string) (string, string) {
	if s == "" {
		return "", "must not be empty"
	}
	rel := s
	switch {
	case rel == "~":
		return "", "must name a file under $HOME, not the home directory itself"
	case strings.HasPrefix(rel, "~/"):
		rel = rel[2:]
	case strings.HasPrefix(rel, "/"):
		return "", "must be a path under $HOME (write it '~/…'), not an absolute path — " +
			"an arbitrary container path is what 'mounts' is for"
	}
	if strings.ContainsRune(rel, ':') {
		return "", "must not contain ':' — it would be parsed as a podman mount option, not part of the path"
	}
	clean := path.Clean(rel)
	if clean == "." {
		return "", "must name a file under $HOME, not the home directory itself"
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", "must not escape $HOME with '..'"
	}
	why, bad := reserved[clean]
	if !bad {
		why = reservedHomeSubtreeReason(clean)
		bad = why != ""
	}
	if bad {
		return "", fmt.Sprintf("%s is managed by yolo (%s) — writing it from config would "+
			"clobber yolo's own file; pick a different destination",
			quoteValue("~/"+clean), why)
	}
	return clean, ""
}

// checkHostFileSource validates a host SOURCE path. It must be absolute after "~"
// expansion (a relative host path has no meaningful base — the CLI's cwd is not
// where a config author is thinking) and ':'-free for the same podman reason as
// the destination.
func checkHostFileSource(src string) string {
	if src == "" {
		return "must not be empty"
	}
	if !filepath.IsAbs(src) {
		return "must be an absolute host path (or start with '~/'); a relative path has no defined base"
	}
	if strings.ContainsRune(src, ':') {
		return "must not contain ':' — it would be parsed as a podman mount option, not part of the path"
	}
	return ""
}

// probeHostFileSource stats a source-bearing entry's host path. It is host-only
// (see LoadHostFiles' probeSource) and NEVER rejects a missing file: a source that
// does not exist yet is a normal state (a dotfile the user has not created), and
// the surface simply falls back to its defaults layer. What it does catch is a
// file/directory MISMATCH, which is silently wrong rather than merely absent — a
// directory source composed as a single file, or a file entry expecting a tree.
func probeHostFileSource(entry HostFileEntry) string {
	st, err := os.Stat(entry.Source)
	if err != nil {
		return "" // absent is fine; the surface falls back to defaults
	}
	if st.IsDir() && !entry.IsDir {
		return fmt.Sprintf("%s is a directory but the entry composes a single file — "+
			"end the path with '/' to copy the tree, or point at a file",
			quoteValue(entry.Source))
	}
	if !st.IsDir() && entry.IsDir {
		return fmt.Sprintf("%s is a file but the entry is declared as a directory "+
			"(trailing '/') — drop the trailing slash", quoteValue(entry.Source))
	}
	return ""
}

// validateHostFiles enforces the host_files rules as `yolo check` errors: every
// shape rule, plus the per-entry scope rule.
//
// The scope half is the credential boundary's defense-in-depth. LoadHostFiles
// already ignores workspace-scope source-bearing entries entirely, so without
// this check such an entry is a silent no-op that looks like a broken feature.
// ValidateConfig only ever receives the MERGED map and the merge carries no
// provenance, so the only way to tell where an entry came from is to re-read the
// workspace config — one extra file read on a cold path, much cheaper than
// threading provenance through every caller of the merge (the same trade
// validateCacheRelocations makes).
//
// The filesystem probe is skipped inside a jail: the merged config in here is the
// host-written snapshot or the host user config bind-mounted read-only, either
// way carrying HOST paths that are deliberately not in the jail's mount namespace.
// Stat'ing them would turn a valid host config into a fatal error on every nested
// run. Shape and scope rules still apply everywhere.
func validateHostFiles(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	validateHostFilesWithMemo(config, workspace, errs, nil, edit...)
}

func validateHostFilesWithMemo(config *jsonx.OrderedMap, workspace string, errs *[]string, memo *validationMemo, edit ...*editValidationContext) {
	v, present := config.Get(hostFilesKey)
	if !present {
		// Every workspace key survives into the merged map, so an absent key here
		// proves the workspace config has none either — no re-read needed.
		return
	}
	var memoPacks []*packload.Pack
	hasMemoPacks := false
	if (len(edit) == 0 || edit[0] == nil) && memo != nil {
		memoPacks, _ = memo.selected()
		hasMemoPacks = true
	}
	if v != nil {
		var problems []string
		if len(edit) != 0 && edit[0] != nil {
			_, problems = checkHostFiles(v, "merged", !inJail(), edit[0].packs)
		} else if hasMemoPacks {
			_, problems = checkHostFiles(v, "merged", !inJail(), memoPacks)
		} else {
			_, problems = checkHostFiles(v, "merged", !inJail())
		}
		for _, p := range problems {
			add(errs, p)
		}
	}

	// Warnings from the re-read are discarded: this same file was already loaded
	// (and any parse problem already reported) by whoever produced the merged
	// config we were handed.
	wsCfg, wsNode, err := loadValidationWorkspaceConfigWithNode(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	wsValue, atWorkspace := wsCfg.Get(hostFilesKey)
	if !atWorkspace || wsValue == nil {
		return
	}
	// Re-check the WORKSPACE value on its own so the reported indices match what
	// the user wrote in their workspace config, not their position in the merge.
	// For the same reason the refusal is located here, in the workspace files' own
	// record (sources.go): the merged list's entry at this index is someone else's.
	var wsEntries []HostFileEntry
	var wsIndices []int
	if len(edit) != 0 && edit[0] != nil {
		wsEntries, wsIndices, _ = checkHostFilesIndexed(wsValue, "workspace", false, edit[0].packs)
	} else if hasMemoPacks {
		wsEntries, wsIndices, _ = checkHostFilesIndexed(wsValue, "workspace", false, memoPacks)
	} else {
		wsEntries, wsIndices, _ = checkHostFilesIndexed(wsValue, "workspace", false)
	}
	for n, e := range wsEntries {
		i := wsIndices[n]
		if !e.SourceBearing() {
			continue
		}
		msg := fmt.Sprintf("config.%s[%d]: only your own config can set an entry that names a host source, "+
			"so yolo refuses it in a workspace config. Add it to "+paths.UserConfigDisplayPath()+
			" with `yolo config add %s <entry> --user`. An entry with no host source (inline content, "+
			"or only managed or defaults) is allowed here.", hostFilesKey, i, hostFilesKey)
		add(errs, locatedAt(wsNode.key(hostFilesKey).elem(i), msg))
	}
}

// MarshalHostFiles renders resolved entries as the compact JSON that travels in
// the YOLO_HOST_FILES env var — the same single-source-of-truth pattern as
// YOLO_MCP_SERVERS. The host CLI resolves host_files exactly once
// (LoadHostFiles) and hands the result to the entrypoint through this string, so
// the entrypoint never re-reads config and the slugs it derives are guaranteed to
// match the /ctx/host-user/<slug> mount points the CLI emitted.
//
// An empty slice marshals to "" (not "[]") so an unset feature leaves the env var
// empty, which UnmarshalHostFiles reads back as no entries.
func MarshalHostFiles(entries []HostFileEntry) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	b, err := json.Marshal(entries)
	if err != nil {
		return "", fmt.Errorf("marshalling host_files for the entrypoint: %w", err)
	}
	return string(b), nil
}

// UnmarshalHostFiles decodes the YOLO_HOST_FILES env var back into resolved
// entries. An empty or whitespace-only value is no entries with no error — the
// feature simply being off — matching how the entrypoint treats an unset var.
//
// The Managed/Defaults layers round-trip through encoding/json, which re-lands
// them in exactly the plain value model (map[string]any, []any, float64) the
// compose engine type-switches on, so no jsonx types ever reach the renderer.
func UnmarshalHostFiles(s string) ([]HostFileEntry, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var entries []HostFileEntry
	if err := json.Unmarshal([]byte(s), &entries); err != nil {
		return nil, fmt.Errorf("decoding YOLO_HOST_FILES: %w", err)
	}
	return entries, nil
}

// SourceLessHostFiles returns the source-less entries — the ones that cross no
// host file into the jail. They are the half a PURE reader can have: a source-less
// entry copies nothing from the host, so the merged config is its proper source,
// while a source-bearing entry names a host path and is legible only through the
// user-config-only read that IS the credential boundary (see SourceBearing).
//
// ⚠ THIS IS NO LONGER THE WHOLE WIRE ON macos-user, and the change is 2026-09-13
// (DP-L1). That backend used to pass ONLY these through YOLO_HOST_FILES, because a
// source crossed on a /ctx mount it does not have and a source-bearing entry would
// have rendered with no host layer; filtering kept the deficiency explicit rather
// than half-working. The bytes cross now, by a host-side COPY into a sealed, host-owned tree
// the sandbox reads, so macosuser.hostFilesWire emits BOTH halves: these entries from
// the merged config, plus the source-bearing entries the host CLI resolved and staged.
// What survives of the old split is the purity contract above, not a missing mechanism.
func SourceLessHostFiles(entries []HostFileEntry) []HostFileEntry {
	out := make([]HostFileEntry, 0, len(entries))
	for _, e := range entries {
		if !e.SourceBearing() {
			out = append(out, e)
		}
	}
	return out
}

// SourceLessHostFilesFrom reads just the SOURCE-LESS entries out of an
// already-merged config map. It is the PURE counterpart of LoadHostFiles: no user
// config read, no filesystem probe, so a caller that must stay side-effect-free
// (macosuser.BuildRunPlan) can still stage the entries that cross nothing.
//
// Reading source-less entries from the merged map is correct, not a shortcut: they
// are legal at ANY scope precisely because they copy nothing from the host (see
// SourceBearing), so the merge is their proper source. The source-bearing half is
// deliberately unreachable here — it requires the user-config-only read that IS
// the credential boundary.
func SourceLessHostFilesFrom(merged *jsonx.OrderedMap) []HostFileEntry {
	if merged == nil {
		return nil
	}
	v, present := merged.Get(hostFilesKey)
	if !present || v == nil {
		return nil
	}
	entries, _ := checkHostFiles(v, "workspace", false)
	out := SourceLessHostFiles(entries)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// HostFileStaging names what the host CLI must provision so a destination is
// WRITABLE inside the jail. A podman jail's home is a `:ro` bind of its own home
// skeleton (buildHomeSkeleton, internal/cli/run) with read-write binds nested inside
// it, so where a destination lands decides whether the entrypoint's composed write
// succeeds at all — an uncovered path EROFS-fails
// (docs/reference/composed-file-permissions.md §7.5).
type HostFileStaging int

const (
	// HostFileStagingNone: the destination already sits under a read-write bind
	// (`~/.config/…`, `~/.cache/…`, `~/.local/…`, `go/…`, or a SELECTED pack's
	// writable or shared dir). The entrypoint's own MkdirAll+write just works; provisioning
	// anything here would shadow a yolo mount. (A `writable_home_dirs` entry is such a bind
	// too; the run pipeline's hostFileWritableDirs drops a destination under one, since
	// this method sees no config.)
	HostFileStagingNone HostFileStaging = iota

	// HostFileStagingSymlink: a HOME-ROOT file (`~/.npmrc`) — it would land
	// directly in the `:ro` skeleton. The CLI materializes a relative symlink in
	// the skeleton pointing into the writable `~/.config` overlay, the same shape
	// as the skeleton's own .bashrc/.claude.json/.gitconfig redirects.
	//
	// A DIRECTORY bind cannot serve this case (it would make the destination a
	// directory, so the composed write fails "is a directory"), and a
	// pre-created EMPTY backing file is worse: os.Stat on a bind-mounted empty
	// file SUCCEEDS, so HostFileModeOnce's seed-if-absent guard returns early on
	// the very first boot and the file stays empty forever. A DANGLING symlink is
	// the one shape that keeps `once` correct — Stat yields ENOENT until it is
	// seeded, then succeeds.
	HostFileStagingSymlink

	// HostFileStagingWritableDir: a NEW top-level directory (`~/foo/bar.json`) —
	// the parent does not exist in the `:ro` skeleton at all, so the entrypoint's
	// MkdirAll EROFS-fails before any write. The CLI stages the destination's
	// parent as a writable subtree, reusing the writable_home_dirs recipe
	// (backing dir + skeleton mountpoint + a nested rw bind).
	HostFileStagingWritableDir
)

// hostFileWritableRoots are the home-relative first segments already covered by a
// read-write bind in a jail that selected packs, so a destination under one needs no
// staging. Authority: podmanBaseMounts (internal/cli/run/assemble_parts.go) plus the
// writable dirs of the SELECTED packs, which runContainer binds from the workspace
// overlay, and their SHARED dirs, which it binds from the machine store.
//
// The shared dirs were missing, so `~/.claude-shared-credentials/x.json` with claude selected
// was staged a writable subtree AT the shared dir's own destination, a second bind there, and
// podman refused the launch ("duplicate mount destination"). The entry now lands inside the
// shared bind, in the machine store, which is where a file under that dir lives for every
// other writer in the jail too.
//
// THE SELECTED PACKS, NOT EVERY PACK YOLO SHIPS — the maintainer's OQ-BH14 ruling
// (docs/reference/jail-home.md#reserving-a-name-is-not-creating-a-directory).
// This list used to be packload.EmbeddedWritableDirs, and that answered "already under a rw
// bind" for every shipped pack's dir, which is true only when the pack is selected: a
// `~/.codex/x` entry in a claude-only jail got no staging, found no ~/.codex in the
// skeleton, and its write failed EROFS. An unselected pack's dir is now an ordinary path, so
// that entry gets a writable subtree like any other new top-level dir.
//
// `.ssh` is deliberately absent: it is a rw bind, but composing a file into the
// jail's ssh dir from config is not a use case worth blessing implicitly.
//
// A function of its argument, so it reads no pack itself: embeddedlazy_test.go pins that
// loading this package materializes nothing (internal/packload/embedded.go has the history
// of the package-level initializer this used to be).
func hostFileWritableRoots(packs []*packload.Pack) map[string]struct{} {
	roots := map[string]struct{}{
		".config": {}, ".cache": {}, ".local": {}, "go": {}, ".npm-global": {},
	}
	for _, d := range append(packload.WritableDirs(packs), packload.SharedDirs(packs)...) {
		roots[firstHomeSegment(d)] = struct{}{}
	}
	return roots
}

// StagingFor reports what the host CLI must provision for this entry's
// destination in a jail that selected packs. It keys on the destination's FIRST
// SEGMENT, because that is what the mount table keys on: a nested rw bind covers its
// whole subtree, so `.config/mytool/config.json` is writable for the same reason
// `.config/x` is.
//
// packs are the launch's selected packs (hostFileWritableRoots): a dir only an
// unselected pack declares is not bound in that jail, so an entry under it is staged
// like any other.
//
// A directory entry never needs symlink staging (its tree is copied wholesale
// into the destination, and copyTree does its own MkdirAll), but it does still
// need a writable parent, so the dir case falls through the same way.
func (e HostFileEntry) StagingFor(packs []*packload.Pack) HostFileStaging {
	seg, rest := firstHomeSegment(e.Path), strings.Contains(e.Path, "/")
	if _, ok := hostFileWritableRoots(packs)[seg]; ok {
		return HostFileStagingNone
	}
	if !rest {
		// No slash at all: the destination IS a home-root leaf. A file needs the
		// symlink hatch; a bare directory entry needs a writable subtree.
		if e.IsDir {
			return HostFileStagingWritableDir
		}
		return HostFileStagingSymlink
	}
	return HostFileStagingWritableDir
}

// hostFileStagingRoot is the home-relative subtree SymlinkTarget stages into, and
// therefore a destination subtree yolo OWNS: see reservedHomeSubtrees for why the
// reservation covers all of it rather than only the slugs in play.
const hostFileStagingRoot = ".config/yolo-home"

// SymlinkTarget is the home-relative path a HostFileStagingSymlink entry's
// skeleton symlink points at: a private subtree of the writable `~/.config`
// overlay, keyed by the entry's injective slug so two entries can never collide.
//
// Kept under `.config/yolo-home/` rather than the overlay root so a composed
// home-root file is visibly yolo-provisioned and can never collide with a real
// `~/.config` entry a tool expects to own.
func (e HostFileEntry) SymlinkTarget() string {
	return path.Join(hostFileStagingRoot, e.Slug())
}

// WritableParent is the home-relative directory a HostFileStagingWritableDir
// entry needs staged read-write: the destination's parent for a file, or the
// destination itself for a directory entry (whose tree is copied INTO it).
func (e HostFileEntry) WritableParent() string {
	if e.IsDir {
		return e.Path
	}
	if dir := path.Dir(e.Path); dir != "." {
		return dir
	}
	return e.Path
}

// SurfaceCollisions reports each host_files entry whose destination is also a surface some
// LOADED pack composes — the two-writers case OQ-LM6 ruled is a fatal error rather than a merge
// or a precedence rule (docs/reference/providers.md#oq-lm6).
//
// # Why this is not in checkHostFiles
//
// checkHostFiles reserves the surfaces of the selected packs that validation could resolve
// (selectedSurfacePaths), but a configured pack whose tree is not in the store yet resolves
// there as nothing, and the launch fetches and checks it out afterwards. This function takes
// the surface paths of the packs actually LOADED and is called by whoever has them, which is
// the point the collision is certain to be detectable.
//
// # Why it refuses rather than picking a winner
//
// Config claims are keyed by `agent/name`, not by path, which is the only reason one destination
// can be claimed twice and be representable at all. There is no use case for a pack surface and a
// host_files entry owning one file, so the config is wrong and says so — the alternative is a
// silent second writer, and on the maintainer's own machine the colliding path is already
// pack-managed and mounted :ro, so quietly picking a winner corrupts a working config.
//
// surfacePaths may be "~/"-prefixed or home-relative; both spellings are accepted, because the
// callers read them off different structures. Returns one message per colliding entry, in entry
// order, or nil.
//
// cfg is the config the entries were read from and src where its values were written
// (sources.go): each message names the entry by its place in cfg's `host_files` and leads with
// the file and line that entry is written at. Either may be nil, and the message then names the
// key alone, as it does for a destination cfg does not hold.
func SurfaceCollisions(entries []HostFileEntry, surfacePaths []string, cfg *jsonx.OrderedMap, src *Sources) []string {
	if len(entries) == 0 || len(surfacePaths) == 0 {
		return nil
	}
	owned := make(map[string]bool, len(surfacePaths))
	for _, p := range surfacePaths {
		owned[strings.TrimPrefix(p, "~/")] = true
	}
	var out []string
	var at map[string]int // destination -> its index in cfg's host_files, read on the first collision
	for _, e := range entries {
		if !owned[e.Path] {
			continue
		}
		if at == nil {
			at = hostFileIndices(cfg)
		}
		where := "config." + hostFilesKey
		if i, ok := at[e.Path]; ok {
			where += fmt.Sprintf("[%d]", i)
		}
		out = append(out, src.AnnotateOne(fmt.Sprintf(
			"%s: a selected pack already writes %s. Remove the host_files entry, or remove that pack.",
			where, quoteValue("~/"+e.Path))))
	}
	return out
}

// hostFileIndices maps each destination cfg's `host_files` declares to the index of the entry
// declaring it, for a message that names an entry LoadHostFiles returned by its place in the
// list. The two halves LoadHostFiles reads agree on that place: the merged list starts with the
// user scope's, element for element (MergeConfig keeps the base list whole).
func hostFileIndices(cfg *jsonx.OrderedMap) map[string]int {
	out := map[string]int{}
	if cfg == nil {
		return out
	}
	v, present := cfg.Get(hostFilesKey)
	if !present || v == nil {
		return out
	}
	entries, indices, _ := checkHostFilesIndexed(v, "user", false)
	for n, e := range entries {
		out[e.Path] = indices[n]
	}
	return out
}
