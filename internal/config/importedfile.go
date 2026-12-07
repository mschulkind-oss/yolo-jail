package config

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/json5"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// importedfile.go implements the per-workspace `.imported.toml` user layer and the in-memory
// trial layer (docs/reference/sandvault-safehouse-compat.md#the-import, #the-trial, NB-D2, NB-D14, NB-D16, NB-D17).
//
// Like workspacefile.go, `.imported.toml` lives in ~/.config/yolo-jail/workspaces/ and uses the
// exact same stem (`<slug>-<12-hex-sha256>`), but it is TOML, holds only `workspace`, `[imported]`
// provenance, `packs`, `mounts`, `env.files`, `workspace_readonly`, and `setup`, and is merged at
// `--user-layer` precedence for jail launches and their inspection commands only.

const (
	importedFileWorkspaceKey  = "workspace"
	importedFileProvenanceKey = "imported"
	importedFileSetupKey      = "setup"
)

var (
	knownImportedFileKeys = set(
		importedFileWorkspaceKey,
		importedFileProvenanceKey,
		packsKey,
		mountsKey,
		"env",
		"workspace_readonly",
		importedFileSetupKey,
	)
	knownImportedProvenanceKeys = set(
		"tool",
		"version",
		"date",
		"source_files",
		"lock_hashes",
	)
	knownImportedEnvKeys = set("files")
)

// TrialLayer carries an in-memory translated TOML fragment for one workspace (`yolo try`).
// It is parsed and merged through the exact same user-layer reader as `.imported.toml` (NB-D1, NB-D16).
type TrialLayer struct {
	Workspace     string
	Tool          string
	TOML          []byte
	RequiredLocks []string
}

// ImportedFile is the parsed `.imported.toml` (or in-memory TrialLayer) for one workspace.
type ImportedFile struct {
	Path            string
	Exists          bool
	Applies         bool
	Named           string
	Tool            string
	Version         string
	Date            string
	SourceFiles     []string
	LockHashes      map[string]string
	RequiredLocks   []string
	Setup           string
	Problems        []string
	MismatchWarning string
	Config          *jsonx.OrderedMap
	Node            *srcNode
}

// ImportedFilePath returns workspace's per-workspace `.imported.toml` path, reusing
// WorkspaceFilePath's stem and resolveWorkspaceForFile resolver.
func ImportedFilePath(workspace string) string {
	return workspaceFileStem(workspace) + ".imported.toml"
}

// ReadImportedFile reads and validates workspace's `.imported.toml` without recording provenance.
func ReadImportedFile(workspace string) *ImportedFile {
	return readImportedFile(workspace, false)
}

func readImportedFile(workspace string, record bool) *ImportedFile {
	path := ImportedFilePath(workspace)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &ImportedFile{Path: path, Exists: false}
		}
		return &ImportedFile{
			Path:     path,
			Exists:   true,
			Problems: []string{fmt.Sprintf("%s: cannot read imported file: %v. Fix permissions or remove it with `yolo import --remove`.", path, err)},
		}
	}
	return parseImportedTOML(data, path, workspace, record, true)
}

// ParseTrialLayer parses an in-memory TrialLayer through the same reader as `.imported.toml`.
func ParseTrialLayer(trial *TrialLayer, record bool) *ImportedFile {
	if trial == nil {
		return nil
	}
	label := "<trial>"
	if trial.Tool != "" {
		label = "<trial:" + trial.Tool + ">"
	}
	imp := parseImportedTOML(trial.TOML, label, trial.Workspace, record, false)
	if imp.Tool == "" {
		imp.Tool = trial.Tool
	}
	if len(trial.RequiredLocks) > 0 {
		seen := make(map[string]bool, len(imp.RequiredLocks))
		for _, p := range imp.RequiredLocks {
			seen[p] = true
		}
		for _, p := range trial.RequiredLocks {
			if p != "" && !seen[p] {
				seen[p] = true
				imp.RequiredLocks = append(imp.RequiredLocks, p)
			}
		}
		sort.Strings(imp.RequiredLocks)
	}
	return imp
}

func parseImportedTOML(data []byte, label, workspace string, record, checkWorkspace bool) *ImportedFile {
	imp := &ImportedFile{
		Path:       label,
		Exists:     true,
		LockHashes: make(map[string]string),
	}
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		imp.Problems = append(imp.Problems, fmt.Sprintf("%s: invalid TOML: %v. Fix the syntax or re-run `yolo import`.", label, err))
		return imp
	}
	if err := normalizeTOMLNumbers(doc.Values); err != nil {
		imp.Problems = append(imp.Problems, fmt.Sprintf("%s: %v. Fix the value or re-run `yolo import`.", label, err))
		return imp
	}
	f := &srcFile{path: label, data: data, format: configdoc.TOML, document: doc}
	var rootNode *srcNode
	if record {
		rootNode = fileTree(f, doc.Values)
	}
	at := func(steps ...json5.Step) string { return srcOrigin{file: f, steps: steps}.String() }

	for _, k := range doc.Values.Keys() {
		if _, ok := knownImportedFileKeys[k]; !ok {
			imp.Problems = append(imp.Problems, fmt.Sprintf(
				"%s: %q is not an allowed key in an imported file (allowed: workspace, imported, packs, mounts, env.files, workspace_readonly, setup). Remove it from %s or move it to your user config.",
				at(json5.Key(k)), k, label,
			))
		}
	}

	if envVal, present := doc.Values.Get("env"); present && envVal != nil {
		envMap, ok := asMap(envVal)
		if !ok {
			imp.Problems = append(imp.Problems, fmt.Sprintf(
				"%s: `env` must be a table with only `files`. Remove it from %s or fix its format.",
				at(json5.Key("env")), label,
			))
		} else {
			for _, k := range envMap.Keys() {
				if _, ok := knownImportedEnvKeys[k]; !ok {
					imp.Problems = append(imp.Problems, fmt.Sprintf(
						"%s: `env.%s` is not allowed in an imported file (only `env.files` is allowed). Remove it from %s or move it to your user config.",
						at(json5.Key("env"), json5.Key(k)), k, label,
					))
				}
			}
		}
	}

	if provVal, present := doc.Values.Get(importedFileProvenanceKey); present && provVal != nil {
		provMap, ok := asMap(provVal)
		if !ok {
			imp.Problems = append(imp.Problems, fmt.Sprintf(
				"%s: `[imported]` must be a provenance table. Re-run `yolo import --replace`.",
				at(json5.Key(importedFileProvenanceKey)),
			))
		} else {
			for _, k := range provMap.Keys() {
				if _, ok := knownImportedProvenanceKeys[k]; !ok {
					imp.Problems = append(imp.Problems, fmt.Sprintf(
						"%s: `imported.%s` is not a recognized provenance key. Remove it or re-run `yolo import --replace`.",
						at(json5.Key(importedFileProvenanceKey), json5.Key(k)), k,
					))
				}
			}
			if v, ok := provMap.Get("tool"); ok {
				if s, ok := v.(string); ok {
					imp.Tool = s
				}
			}
			if v, ok := provMap.Get("version"); ok {
				if s, ok := v.(string); ok {
					imp.Version = s
				}
			}
			if v, ok := provMap.Get("date"); ok {
				if s, ok := v.(string); ok {
					imp.Date = s
				}
			}
			if v, ok := provMap.Get("source_files"); ok {
				if list, ok := asList(v); ok {
					for _, item := range list {
						if s, ok := item.(string); ok {
							imp.SourceFiles = append(imp.SourceFiles, s)
						}
					}
				}
			}
			if v, ok := provMap.Get("lock_hashes"); ok {
				if hm, ok := asMap(v); ok {
					for _, k := range hm.Keys() {
						hv, _ := hm.Get(k)
						if hs, ok := hv.(string); ok {
							imp.LockHashes[k] = hs
						}
						imp.RequiredLocks = append(imp.RequiredLocks, k)
					}
					sort.Strings(imp.RequiredLocks)
				}
			}
		}
	}

	if sv, ok := doc.Values.Get(importedFileSetupKey); ok {
		if s, ok := sv.(string); ok {
			imp.Setup = s
		}
	}

	if checkWorkspace {
		nv, _ := doc.Values.Get(importedFileWorkspaceKey)
		named, _ := nv.(string)
		imp.Named = named
		resolved := resolveWorkspaceForFile(workspace)
		matches := named != "" &&
			brokeredWorkspaceKeyProblem(named) == "" &&
			resolveWorkspaceForFile(named) == resolved
		if !matches {
			imp.Applies = false
			imp.MismatchWarning = fmt.Sprintf(
				"%s: workspace %q does not match %s — ignoring imported file. Run `yolo import --remove` to clear it or re-import from the matching workspace.",
				label, named, workspace,
			)
			return imp
		}
	}

	if len(imp.Problems) > 0 {
		imp.Applies = false
		return imp
	}

	cfg := jsonx.NewOrderedMap()
	for _, k := range doc.Values.Keys() {
		if k == importedFileWorkspaceKey || k == importedFileProvenanceKey {
			continue
		}
		v, _ := doc.Values.Get(k)
		cfg.Set(k, v)
	}
	imp.Config = cfg
	if rootNode != nil {
		imp.Node = rootNode.without(importedFileWorkspaceKey).without(importedFileProvenanceKey)
	}
	imp.Applies = true
	return imp
}

// RequiredSourceLocksForFile returns the sorted required source lock targets from
// workspace's `.imported.toml` (when it applies).
func RequiredSourceLocksForFile(workspace string) []string {
	return RequiredSourceLocksForWorkspace(workspace, nil)
}

// RequiredSourceLocksForWorkspace returns the sorted required source lock targets for workspace
// from either trial (if non-nil) or the workspace's `.imported.toml` (when it applies).
func RequiredSourceLocksForWorkspace(workspace string, trial *TrialLayer) []string {
	if trial != nil {
		imp := ParseTrialLayer(trial, false)
		if imp == nil {
			return nil
		}
		return imp.RequiredLocks
	}
	if workspace == "" {
		return nil
	}
	imp := ReadImportedFile(workspace)
	if !imp.Applies {
		return nil
	}
	return imp.RequiredLocks
}

// loadImportedLayerForContext loads either trial (if non-nil) or workspace's `.imported.toml`.
func loadImportedLayerForContext(workspace string, trial *TrialLayer, strict, record bool, warn Warn) (*ImportedFile, error) {
	if warn == nil {
		warn = func(string) {}
	}
	if trial != nil {
		imp := ParseTrialLayer(trial, record)
		if imp != nil && len(imp.Problems) > 0 {
			return nil, fmt.Errorf("%s", strings.Join(imp.Problems, "\n"))
		}
		return imp, nil
	}
	if workspace == "" {
		return nil, nil
	}
	imp := readImportedFile(workspace, record)
	if !imp.Exists {
		return nil, nil
	}
	if imp.MismatchWarning != "" {
		warn(imp.MismatchWarning)
		return nil, nil
	}
	if len(imp.Problems) > 0 {
		if strict {
			return nil, fmt.Errorf("%s", strings.Join(imp.Problems, "\n"))
		}
		for _, p := range imp.Problems {
			warn(p)
		}
		return nil, nil
	}
	return imp, nil
}

// applyImportedLayerToUserScope merges an ImportedFile at `--user-layer` precedence over base,
// dropping and naming exact duplicates (NB-D14).
func applyImportedLayerToUserScope(base *jsonx.OrderedMap, baseNode *srcNode, imp *ImportedFile, readableBase, record bool, warn Warn) (*jsonx.OrderedMap, *srcNode) {
	if imp == nil || !imp.Applies || imp.Config == nil || imp.Config.Len() == 0 {
		return base, baseNode
	}
	if warn == nil {
		warn = func(string) {}
	}
	if base == nil {
		base = jsonx.NewOrderedMap()
	}
	filtered, filteredNode := deduplicateImportedLayer(base, imp.Config, imp.Node, imp.Path, warn)
	if filtered == nil || filtered.Len() == 0 {
		return base, baseNode
	}
	// Preserve legacy user entries if base is legacy JSONC by projecting if needed,
	// matching applyReadableUserLayerWithInputUse's TOML-over-user merge.
	merged, mergedNode := mergeReadableConfigMode(base, filtered, baseNode, filteredNode, nil, true)
	return merged, mergedNode
}

// deduplicateImportedLayer removes exact duplicates in impCfg against base and names each
// dropped entry via warn (NB-D14).
func deduplicateImportedLayer(base, impCfg *jsonx.OrderedMap, impNode *srcNode, label string, warn Warn) (*jsonx.OrderedMap, *srcNode) {
	out := jsonx.NewOrderedMap()
	var outNode *srcNode
	if impNode != nil {
		outNode = &srcNode{
			writers: impNode.writerList(),
			keys:    make(map[string]*srcNode, len(impNode.keys)),
		}
	}
	for _, key := range impCfg.Keys() {
		val, _ := impCfg.Get(key)
		switch key {
		case packsKey:
			filtered, fNode := deduplicateImportedPacks(base, val, impNode.key(key), label, warn)
			if len(filtered) > 0 {
				out.Set(key, filtered)
				if outNode != nil && fNode != nil {
					outNode.keys[key] = fNode
				}
			}
		case mountsKey:
			filtered, fNode := deduplicateImportedMounts(base, val, impNode.key(key), label, warn)
			if len(filtered) > 0 {
				out.Set(key, filtered)
				if outNode != nil && fNode != nil {
					outNode.keys[key] = fNode
				}
			}
		case "env":
			filtered, fNode := deduplicateImportedEnvFiles(base, val, impNode.key(key), label, warn)
			if filtered != nil && filtered.Len() > 0 {
				out.Set(key, filtered)
				if outNode != nil && fNode != nil {
					outNode.keys[key] = fNode
				}
			}
		case "workspace_readonly":
			filtered, fNode := deduplicateImportedStrings(base, "workspace_readonly", val, impNode.key(key), label, warn)
			if len(filtered) > 0 {
				out.Set(key, filtered)
				if outNode != nil && fNode != nil {
					outNode.keys[key] = fNode
				}
			}
		default:
			out.Set(key, val)
			if outNode != nil && impNode.key(key) != nil {
				outNode.keys[key] = impNode.key(key)
			}
		}
	}
	return out, outNode
}

func existingPackHandles(base *jsonx.OrderedMap) map[string]bool {
	out := map[string]bool{}
	if base == nil {
		return out
	}
	v, ok := base.Get(packsKey)
	if !ok || v == nil {
		return out
	}
	list, ok := asList(v)
	if !ok {
		return out
	}
	for _, item := range list {
		switch e := item.(type) {
		case string:
			out[e] = true
			out[strings.TrimPrefix(e, "yolo/")] = true
		case *jsonx.OrderedMap:
			if n, ok := e.Get("name"); ok {
				if s, ok := n.(string); ok {
					out[s] = true
					out[strings.TrimPrefix(s, "yolo/")] = true
				}
			}
		}
	}
	return out
}

func deduplicateImportedPacks(base *jsonx.OrderedMap, val any, node *srcNode, label string, warn Warn) ([]any, *srcNode) {
	list, ok := asList(val)
	if !ok {
		return nil, nil
	}
	existing := existingPackHandles(base)
	var kept []any
	var keptElems []*srcNode
	for i, item := range list {
		name := ""
		switch e := item.(type) {
		case string:
			name = e
		case *jsonx.OrderedMap:
			if n, ok := e.Get("name"); ok {
				name, _ = n.(string)
			}
		}
		norm := strings.TrimPrefix(name, "yolo/")
		if name != "" && (existing[name] || existing[norm]) {
			warn(fmt.Sprintf("%s: dropped duplicate pack %q (already in user config)", label, name))
			continue
		}
		if name != "" {
			existing[name] = true
			existing[norm] = true
		}
		kept = append(kept, item)
		if node != nil {
			keptElems = append(keptElems, node.elem(i))
		}
	}
	if node != nil && len(kept) > 0 {
		return kept, &srcNode{writers: node.writerList(), elems: keptElems}
	}
	return kept, nil
}

func deduplicateImportedMounts(base *jsonx.OrderedMap, val any, node *srcNode, label string, warn Warn) ([]any, *srcNode) {
	list, ok := asList(val)
	if !ok {
		return nil, nil
	}
	existingMounts := ParseMounts(base)
	type pair struct{ host, at string }
	seen := make(map[pair]bool, len(existingMounts))
	for _, m := range existingMounts {
		seen[pair{expandUser(m.Host), m.At}] = true
	}
	var kept []any
	var keptElems []*srcNode
	for i, item := range list {
		tmp := jsonx.NewOrderedMap()
		tmp.Set(mountsKey, []any{item})
		parsed := ParseMounts(tmp)
		if len(parsed) == 1 {
			p := pair{expandUser(parsed[0].Host), parsed[0].At}
			if seen[p] {
				warn(fmt.Sprintf("%s: dropped duplicate mount %s -> %s (already in user config)", label, parsed[0].Host, parsed[0].At))
				continue
			}
			seen[p] = true
		}
		kept = append(kept, item)
		if node != nil {
			keptElems = append(keptElems, node.elem(i))
		}
	}
	if node != nil && len(kept) > 0 {
		return kept, &srcNode{writers: node.writerList(), elems: keptElems}
	}
	return kept, nil
}

func deduplicateImportedEnvFiles(base *jsonx.OrderedMap, val any, node *srcNode, label string, warn Warn) (*jsonx.OrderedMap, *srcNode) {
	m, ok := asMap(val)
	if !ok {
		return nil, nil
	}
	filesVal, ok := m.Get("files")
	if !ok || filesVal == nil {
		return nil, nil
	}
	list, ok := asList(filesVal)
	if !ok {
		return nil, nil
	}
	seen := map[string]bool{}
	if base != nil {
		if bEnv, ok := base.Get("env"); ok {
			if bEnvMap, ok := asMap(bEnv); ok {
				if bFiles, ok := bEnvMap.Get("files"); ok {
					if bList, ok := asList(bFiles); ok {
						for _, item := range bList {
							if s, ok := item.(string); ok {
								seen[s] = true
							}
						}
					}
				}
			}
		}
	}
	var kept []any
	var keptElems []*srcNode
	filesNode := node.key("files")
	for i, item := range list {
		s, ok := item.(string)
		if ok && seen[s] {
			warn(fmt.Sprintf("%s: dropped duplicate env.files entry %q (already in user config)", label, s))
			continue
		}
		if ok {
			seen[s] = true
		}
		kept = append(kept, item)
		if filesNode != nil {
			keptElems = append(keptElems, filesNode.elem(i))
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}
	out := jsonx.NewOrderedMap()
	out.Set("files", kept)
	if node != nil {
		outNode := &srcNode{
			writers: node.writerList(),
			keys: map[string]*srcNode{
				"files": {writers: filesNode.writerList(), elems: keptElems},
			},
		}
		return out, outNode
	}
	return out, nil
}

func deduplicateImportedStrings(base *jsonx.OrderedMap, key string, val any, node *srcNode, label string, warn Warn) ([]any, *srcNode) {
	list, ok := asList(val)
	if !ok {
		return nil, nil
	}
	seen := map[string]bool{}
	if base != nil {
		if bv, ok := base.Get(key); ok {
			if bList, ok := asList(bv); ok {
				for _, item := range bList {
					if s, ok := item.(string); ok {
						seen[s] = true
					}
				}
			}
		}
	}
	var kept []any
	var keptElems []*srcNode
	for i, item := range list {
		s, ok := item.(string)
		if ok && seen[s] {
			warn(fmt.Sprintf("%s: dropped duplicate %s entry %q (already in user config)", label, key, s))
			continue
		}
		if ok {
			seen[s] = true
		}
		kept = append(kept, item)
		if node != nil {
			keptElems = append(keptElems, node.elem(i))
		}
	}
	if node != nil && len(kept) > 0 {
		return kept, &srcNode{writers: node.writerList(), elems: keptElems}
	}
	return kept, nil
}

// ApplyRequiredSourceLocks unions required source lock targets into effective `workspace_readonly`
// after all workspace/local/include composition, surviving legacy JSONC `null` and `[]` (NB-D17).
func ApplyRequiredSourceLocks(cfg *jsonx.OrderedMap, src *Sources, locks []string) (*jsonx.OrderedMap, *Sources) {
	if len(locks) == 0 {
		return cfg, src
	}
	merged, node := applyRequiredSourceLocksNode(cfg, src.node(), locks, nil)
	return merged, sourcesOf(node)
}

func applyRequiredSourceLocksNode(cfg *jsonx.OrderedMap, node *srcNode, locks []string, imp *ImportedFile) (*jsonx.OrderedMap, *srcNode) {
	if len(locks) == 0 {
		return cfg, node
	}
	if cfg == nil {
		cfg = jsonx.NewOrderedMap()
	}
	seen := map[string]bool{}
	var out []any
	if existing, ok := cfg.Get("workspace_readonly"); ok && existing != nil {
		if list, ok := asList(existing); ok {
			for _, item := range list {
				if s, ok := item.(string); ok && s != "" && !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			}
		}
	}
	for _, lock := range locks {
		if lock != "" && !seen[lock] {
			seen[lock] = true
			out = append(out, lock)
		}
	}
	cfg.Set("workspace_readonly", out)
	if node != nil && imp != nil && imp.Node != nil {
		if roNode := imp.Node.key("workspace_readonly"); roNode != nil {
			if node.keys == nil {
				node.keys = map[string]*srcNode{}
			}
			if cur := node.keys["workspace_readonly"]; cur == nil || len(cur.writers) == 0 {
				node.keys["workspace_readonly"] = roNode
			} else {
				node.keys["workspace_readonly"] = &srcNode{
					writers: concatWriters(cur.writerList(), roNode.writerList()),
				}
			}
		}
	}
	return cfg, node
}

// validateImportedFile reports `.imported.toml` parse/key refusals as errors and workspace-mismatch
// notices as warnings (NB-D2).
func validateImportedFile(workspace string, errs, warns *[]string) {
	if workspace == "" {
		return
	}
	imp := ReadImportedFile(workspace)
	if !imp.Exists {
		return
	}
	for _, p := range imp.Problems {
		add(errs, p)
	}
	if imp.MismatchWarning != "" {
		add(warns, imp.MismatchWarning)
	}
}
