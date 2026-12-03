package packdecl

// directory.go declares and validates the `directory` contribution kind (KindDirectory;
// docs/reference/agent-directory-map.md, The directory contribution kind).
//
// Each agent pack declares its agent's home-relative directory root(s) and classifies the paths
// under them as state, cache, or yours. Derived statuses (composed, laid, retired) are never
// written in a map and are refused as unknown classes; another pack may add entries under an
// owned root via `adds_to`.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

// Declared classes for directory map entries (docs/reference/agent-directory-map.md, Declared classes).
const (
	DirectoryClassState = "state"
	DirectoryClassCache = "cache"
	DirectoryClassYours = "yours"
)

// DirectoryEntry is one entry under a `directory` contribution's `entries` map.
//
// In both JSON and TOML an author may write either a bare class string ("yours") or a table/object
// carrying optional marks and attributes ({ class = "state", relocated_by = [...] }).
type DirectoryEntry struct {
	Class       string   `json:"class,omitempty"`
	Credential  bool     `json:"credential,omitempty"`
	Transient   bool     `json:"transient,omitempty"`
	Executes    bool     `json:"executes,omitempty"`
	Shadows     string   `json:"shadows,omitempty"`
	RelocatedBy []string `json:"relocated_by,omitempty"`
	Note        string   `json:"note,omitempty"`

	// UnknownFields records any keys on an object entry that this build does not know.
	// Strict validation refuses them; DecodeTolerant reports them in skipped and clears them
	// so a jail on an older build still boots (docs/reference/agent-directory-map.md, Declaration shape and rules).
	UnknownFields []string `json:"-"`
}

// UnmarshalJSON accepts either a bare class string ("cache") or an object.
func (e *DirectoryEntry) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("empty directory entry")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*e = DirectoryEntry{Class: s}
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return fmt.Errorf("directory entry must be a class string or an object: %w", err)
	}
	var out DirectoryEntry
	for k, v := range raw {
		switch k {
		case "class":
			if err := json.Unmarshal(v, &out.Class); err != nil {
				return fmt.Errorf("class: %w", err)
			}
		case "credential":
			if err := json.Unmarshal(v, &out.Credential); err != nil {
				return fmt.Errorf("credential: %w", err)
			}
		case "transient":
			if err := json.Unmarshal(v, &out.Transient); err != nil {
				return fmt.Errorf("transient: %w", err)
			}
		case "executes":
			if err := json.Unmarshal(v, &out.Executes); err != nil {
				return fmt.Errorf("executes: %w", err)
			}
		case "shadows":
			if err := json.Unmarshal(v, &out.Shadows); err != nil {
				return fmt.Errorf("shadows: %w", err)
			}
		case "relocated_by":
			if err := json.Unmarshal(v, &out.RelocatedBy); err != nil {
				return fmt.Errorf("relocated_by: %w", err)
			}
		case "note":
			if err := json.Unmarshal(v, &out.Note); err != nil {
				return fmt.Errorf("note: %w", err)
			}
		default:
			out.UnknownFields = append(out.UnknownFields, k)
		}
	}
	sort.Strings(out.UnknownFields)
	*e = out
	return nil
}

// MarshalJSON encodes a class-only entry as a bare string and any attributed entry as an object.
func (e DirectoryEntry) MarshalJSON() ([]byte, error) {
	if !e.Credential && !e.Transient && !e.Executes && e.Shadows == "" && len(e.RelocatedBy) == 0 && e.Note == "" && e.Class != "" {
		return json.Marshal(e.Class)
	}
	type alias DirectoryEntry
	return json.Marshal(alias(e))
}

// DirectoryContributions returns the manifest's `directory` contributions in declaration order.
func (m *Manifest) DirectoryContributions() []Contribution {
	if m == nil {
		return nil
	}
	var out []Contribution
	for _, c := range m.Contributions() {
		if c.Kind == KindDirectory {
			out = append(out, c)
		}
	}
	return out
}

// coreOwnedWholeDirs are directories no pack may claim whole as a directory root
// (docs/reference/agent-directory-map.md, Declaration shape and rules). A subdirectory of one (e.g. ".config/opencode") is allowed.
var coreOwnedWholeDirs = map[string]bool{
	".":       true,
	".config": true,
	".local":  true,
	".cache":  true,
	".yolo":   true,
}

func validateDirectoryClass(field, class string) string {
	switch class {
	case DirectoryClassState, DirectoryClassCache, DirectoryClassYours:
		return ""
	case "composed", "laid", "retired":
		return fmt.Sprintf("%s: %q is a derived status, not a declared class — declare the vendor class (state, cache or yours); composed, laid and retired are derived from the contributions that cause them", field, class)
	default:
		return fmt.Sprintf("%s: unknown directory class %q (expected state, cache or yours)", field, class)
	}
}

func normalizeDirectoryRoot(p string) string {
	p = strings.TrimPrefix(p, "~/")
	p = strings.TrimSuffix(p, "/")
	return path.Clean(p)
}

func validateDirectoryContribution(label string, c Contribution) []string {
	var problems []string

	hasAt := c.At != ""
	hasAddsTo := c.AddsTo != ""
	switch {
	case !hasAt && !hasAddsTo:
		problems = append(problems, label+`: kind "directory" needs "at" (to own a root) or "adds_to" (to add entries under another pack's root)`)
	case hasAt && hasAddsTo:
		problems = append(problems, label+`: kind "directory" must set either "at" or "adds_to", not both`)
	}

	rootField := label + ".at"
	rootVal := c.At
	if hasAddsTo {
		rootField = label + ".adds_to"
		rootVal = c.AddsTo
	}
	if rootVal != "" {
		problems = appendPathProblems(problems, rootField, rootVal)
		norm := normalizeDirectoryRoot(rootVal)
		if coreOwnedWholeDirs[norm] {
			problems = append(problems, fmt.Sprintf("%s: %q may not be a directory root — a root may not be the home itself or a core-owned directory whole (.config, .local, .cache, .yolo); declare a subdirectory instead", rootField, rootVal))
		}
	}

	// Single-file or opaque-directory root vs walked directory root.
	if c.DirectoryClass != "" {
		if hasAddsTo {
			problems = append(problems, label+`: "adds_to" cannot set a root-level "class"`)
		}
		if msg := validateDirectoryClass(label+".class", c.DirectoryClass); msg != "" {
			problems = append(problems, msg)
		}
		if len(c.DirectoryEntries) > 0 {
			problems = append(problems, label+`: a root with root-level "class" is opaque (or a single file) and must not declare "entries"`)
		}
	} else if hasAddsTo && len(c.DirectoryEntries) == 0 {
		problems = append(problems, label+`: "adds_to" needs at least one entry in "entries"`)
	}
	if c.DirectoryCredential && hasAddsTo {
		problems = append(problems, label+`: "adds_to" cannot set root-level "credential"`)
	}

	keys := make([]string, 0, len(c.DirectoryEntries))
	for k := range c.DirectoryEntries {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		entry := c.DirectoryEntries[k]
		entryLabel := fmt.Sprintf("%s.entries[%q]", label, k)
		problems = append(problems, validateDirectoryEntryKey(entryLabel, k)...)
		for _, uf := range entry.UnknownFields {
			problems = append(problems, fmt.Sprintf("%s: unknown field %q", entryLabel, uf))
		}
		if entry.Class != "" {
			if msg := validateDirectoryClass(entryLabel+".class", entry.Class); msg != "" {
				problems = append(problems, msg)
			}
		} else if !strings.HasSuffix(k, "/") {
			// A walked-strict directory may omit `class`, because its children carry classes.
			// A file entry must declare a class.
			problems = append(problems, entryLabel+`: file entry must declare a "class" (state, cache or yours)`)
		}
		if entry.Shadows != "" {
			problems = appendPathProblems(problems, entryLabel+".shadows", entry.Shadows)
			clean := path.Clean(strings.TrimSuffix(entry.Shadows, "/"))
			if clean == "." || clean == "" {
				problems = append(problems, entryLabel+`.shadows: must name a relative path under the root`)
			}
		}
		for i, v := range entry.RelocatedBy {
			if strings.TrimSpace(v) == "" {
				problems = append(problems, fmt.Sprintf("%s.relocated_by[%d]: must not be empty", entryLabel, i))
			}
		}
	}
	return problems
}

func validateDirectoryEntryKey(label, key string) []string {
	var problems []string
	if key == "" {
		return []string{label + ": entry path must not be empty"}
	}
	if strings.HasPrefix(key, "/") {
		return []string{label + ": must be relative to the root, not absolute (" + key + ")"}
	}
	trimmed := strings.TrimSuffix(key, "/")
	if trimmed == "" || trimmed == "." {
		return []string{label + ": must not name the root itself (" + key + ")"}
	}
	if strings.Contains(trimmed, "**") {
		problems = append(problems, label+": multi-segment glob \"**\" is not allowed; globs match one path segment ("+key+")")
	}
	segs := strings.Split(trimmed, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			problems = append(problems, label+": invalid path segment in "+key)
			continue
		}
		if strings.ContainsAny(seg, "*?[") {
			if _, err := path.Match(seg, "probe"); err != nil {
				problems = append(problems, fmt.Sprintf("%s: malformed glob %q: %v", label, seg, err))
			}
		}
	}
	return problems
}

// stripDirectoryEntryUnknownFields clears UnknownFields from every directory contribution entry
// and returns skip notes for DecodeTolerant.
func stripDirectoryEntryUnknownFields(contribs []Contribution) []string {
	var skipped []string
	for i := range contribs {
		if contribs[i].Kind != KindDirectory || len(contribs[i].DirectoryEntries) == 0 {
			continue
		}
		keys := make([]string, 0, len(contribs[i].DirectoryEntries))
		for k := range contribs[i].DirectoryEntries {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			e := contribs[i].DirectoryEntries[k]
			if len(e.UnknownFields) == 0 {
				continue
			}
			for _, uf := range e.UnknownFields {
				skipped = append(skipped, fmt.Sprintf("contributes[%d].entries[%q]: skipping unknown field %q; update yolo to read it", i, k, uf))
			}
			e.UnknownFields = nil
			contribs[i].DirectoryEntries[k] = e
		}
	}
	return skipped
}

// validateDirectoryCredentials enforces the one "declared twice" refusal in
// docs/reference/agent-directory-map.md (What is derived, and the one "declared twice" refusal):
// an entry in a pack's `directory` contribution may not set `credential: true` at a path that the
// SAME pack's `shared_credentials` hook already declares in `from`.
func (m *Manifest) validateDirectoryCredentials() []string {
	if m == nil {
		return nil
	}
	sharedCreds := map[string]bool{}
	for _, h := range m.HookContributions() {
		if h.Name == "shared_credentials" && h.File != "" {
			sharedCreds[normalizeDirectoryRoot(h.File)] = true
		}
	}
	if len(sharedCreds) == 0 {
		return nil
	}
	var problems []string
	for i, c := range m.Contributions() {
		if c.Kind != KindDirectory {
			continue
		}
		root := c.At
		if root == "" {
			root = c.AddsTo
		}
		if root == "" {
			continue
		}
		normRoot := normalizeDirectoryRoot(root)
		keys := make([]string, 0, len(c.DirectoryEntries))
		for k := range c.DirectoryEntries {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			e := c.DirectoryEntries[k]
			if !e.Credential {
				continue
			}
			full := path.Join(normRoot, strings.TrimSuffix(k, "/"))
			if sharedCreds[full] {
				problems = append(problems, fmt.Sprintf(
					"contributes[%d].entries[%q]: credential: true is declared twice — this pack's shared_credentials hook already marks %q as a credential (remove credential: true from the directory entry)",
					i, k, full))
			}
		}
	}
	return problems
}
