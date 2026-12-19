package config

// workspacepacks.go implements workspace-selected packs (docs/reference/workspace-packs.md,
// WP-D1 through WP-D5):
//
//   - WP-D1: a workspace config may name shipped packs, by bare name only, when every
//     contribution in the pack (and its `needs` closure) stays inside the jail.
//   - WP-D3: user-scope `workspace_packs` boolean/map policy (default true) lets a user veto
//     individual or all workspace-only packs machine-wide without refusing the whole launch.
//   - WP-D4: unadmittable bare-name entries (not shipped by this build, or failing the
//     workspace verdict) skip loudly at launch with a next step, while erroring in
//     `yolo config check` and `yolo check`. Structural and source-form violations remain hard
//     validation errors at both check and launch.
//   - WP-D5: `yolo host --` does not honor workspace-selected packs and reads the workspace
//     `packs` key read-only to print a one-line notice per omitted workspace-only pack.

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const workspacePacksKey = "workspace_packs"

// WorkspacePackVetoCommand is the command that vetoes a workspace-selected pack in user scope.
func WorkspacePackVetoCommand(pack string) string {
	return "yolo config set " + workspacePacksKey + "." + pack + " false --user"
}

// WorkspacePacksWire renders the user's `workspace_packs` value as compact JSON, "" when absent.
func WorkspacePacksWire() string {
	return workspacePacksWire(UserScopeConfigOrEmpty())
}

func workspacePacksWire(cfg *jsonx.OrderedMap) string {
	if cfg == nil {
		return ""
	}
	v, present := cfg.Get(workspacePacksKey)
	if !present || v == nil {
		return ""
	}
	wire, err := jsonx.DumpsCompact(v)
	if err != nil {
		return ""
	}
	return wire
}

// WorkspacePacksAllows reports whether the user-scope `workspace_packs` policy allows pack.
// Absent or empty wire defaults to true (allow all admitted workspace packs).
func WorkspacePacksAllows(wire, pack string) bool {
	allowed, _ := PackPolicyDecision(wire, pack)
	return allowed
}

// validateWorkspacePacksPolicy shape-checks `workspace_packs` (same boolean/map shape as
// `host_floor`) and refuses it at workspace scope.
func validateWorkspacePacksPolicy(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	v, present := config.Get(workspacePacksKey)
	if !present {
		return
	}
	if v != nil {
		if prob := packBoolPolicyProblem(v); prob != "" {
			add(errs, "config."+workspacePacksKey+": "+prob)
		}
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	if wsValue, atWorkspace := wsCfg.Get(workspacePacksKey); atWorkspace && wsValue != nil {
		add(errs, "config."+workspacePacksKey+": only your own config can set this, so yolo refuses it in a workspace config. "+
			"Set it in "+paths.UserConfigDisplayPath()+" with `yolo config set "+workspacePacksKey+
			" <value> --user`, then remove it here with `yolo config unset "+workspacePacksKey+" --project`.")
	}
}

// WorkspacePackStatus classifies one bare-name entry from a workspace config's `packs` list.
type WorkspacePackStatus int

const (
	// WorkspacePackAdmitted: shipped, passes workspace verdict (own + needs closure), not vetoed,
	// and not already in user scope.
	WorkspacePackAdmitted WorkspacePackStatus = iota
	// WorkspacePackAlsoUser: also selected in user scope (user entry wins).
	WorkspacePackAlsoUser
	// WorkspacePackVetoed: admitted, workspace-only, vetoed by user's `workspace_packs`.
	WorkspacePackVetoed
	// WorkspacePackNotShipped: bare name is not shipped by this yolo build.
	WorkspacePackNotShipped
	// WorkspacePackRefused: shipped pack (or a pack in its `needs` closure) failed the workspace verdict.
	WorkspacePackRefused
)

// WorkspacePackOutcome is the evaluation of one bare-name entry in workspace `packs`.
type WorkspacePackOutcome struct {
	Name     string
	File     string // display basename, e.g. "yolo-jail.toml"
	Status   WorkspacePackStatus
	Reason   string
	NextStep string
	Entry    PackEntry // populated for WorkspacePackAdmitted
}

// WorkspacePacksResult is the full evaluation of a workspace config's `packs` key.
type WorkspacePacksResult struct {
	// StructuralErrors are hard validation errors at BOTH check and launch (non-list, non-string,
	// source URLs, local paths, object form).
	StructuralErrors []string
	// DuplicateWarnings warn on duplicate bare names within workspace scope.
	DuplicateWarnings []string
	// Outcomes holds one outcome per distinct bare name in workspace `packs`, in config order.
	Outcomes []WorkspacePackOutcome
}

// AdmittedEntries returns the admitted, non-vetoed, workspace-only pack entries in config order.
func (r WorkspacePacksResult) AdmittedEntries() []PackEntry {
	var out []PackEntry
	for _, o := range r.Outcomes {
		if o.Status == WorkspacePackAdmitted {
			out = append(out, o.Entry)
		}
	}
	return out
}

// CheckErrors returns every error `yolo config check` / `yolo check` must report for workspace
// `packs`: structural errors PLUS unadmittable bare-name entries (WP-D4).
func (r WorkspacePacksResult) CheckErrors() []string {
	out := append([]string(nil), r.StructuralErrors...)
	for _, o := range r.Outcomes {
		switch o.Status {
		case WorkspacePackNotShipped, WorkspacePackRefused:
			out = append(out, fmt.Sprintf("config.packs: %s (%s): %s — %s",
				o.Name, o.File, o.Reason, o.NextStep))
		}
	}
	return out
}

// LaunchWarnings returns the non-suppressible warnings for unadmittable bare-name entries
// skipped at launch (WP-D4).
func (r WorkspacePacksResult) LaunchWarnings() []string {
	var out []string
	for _, o := range r.Outcomes {
		switch o.Status {
		case WorkspacePackNotShipped, WorkspacePackRefused:
			out = append(out, fmt.Sprintf("pack %s (from %s): skipped — %s. %s",
				o.Name, o.File, o.Reason, o.NextStep))
		}
	}
	return out
}

// WorkspaceFileByPack maps each admitted workspace-only pack name to its workspace config file.
func (r WorkspacePacksResult) WorkspaceFileByPack() map[string]string {
	if len(r.Outcomes) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, o := range r.Outcomes {
		if o.Status == WorkspacePackAdmitted {
			out[o.Name] = o.File
		}
	}
	return out
}

// WorkspacePackRef is one bare pack name read from a workspace config (used by `yolo host --`
// to print its WP-D5 omission notice without running staging or full validation).
type WorkspacePackRef struct {
	Name string
	File string
}

// ReadWorkspacePackRefs reads bare-name strings from the workspace's `packs` key read-only,
// ignoring non-bare entries and malformed files. Used by `yolo host --` (WP-D5).
func ReadWorkspacePackRefs(workspace string) []WorkspacePackRef {
	if workspace == "" {
		return nil
	}
	wsCfg, src, err := LoadWorkspaceConfigWithSources(workspace, false, func(string) {})
	if err != nil || wsCfg == nil {
		return nil
	}
	v, present := wsCfg.Get(packsKey)
	if !present || v == nil {
		return nil
	}
	list, ok := asList(v)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	var out []WorkspacePackRef
	for i, raw := range list {
		file := workspacePackItemFile(src, i)
		if s, ok := asStr(raw); ok {
			s = strings.TrimSpace(s)
			if !isWorkspaceBarePackName(s) || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, WorkspacePackRef{
				Name: s,
				File: file,
			})
			continue
		}
		if entry, ok := parseWorkspaceGitPackEntry(raw, i, file, "packs", nil); ok && !seen[entry.Name] {
			seen[entry.Name] = true
			out = append(out, WorkspacePackRef{
				Name: entry.Name,
				File: file,
			})
		}
	}
	return out
}

// isWorkspaceBarePackName reports whether s is syntactically a bare pack name (no URL scheme,
// no path separators, no colon, not empty, not ".", "..", or "~...").
func isWorkspaceBarePackName(s string) bool {
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, "~") {
		return false
	}
	if strings.ContainsAny(s, "/\\: \t\r\n") {
		return false
	}
	return true
}

func workspacePackItemFile(src *Sources, idx int) string {
	if src != nil {
		if locs := src.Locations(fmt.Sprintf("config.%s[%d]", packsKey, idx)); len(locs) > 0 {
			return locationBasename(locs[0])
		}
		if locs := src.Locations("config." + packsKey); len(locs) > 0 {
			return locationBasename(locs[0])
		}
	}
	return WorkspaceTOMLConfigName
}

func locationBasename(loc string) string {
	path := loc
	// Strip trailing ":line:col" or ":line" from Locations output.
	for i := 0; i < 2; i++ {
		if idx := strings.LastIndexByte(path, ':'); idx > 0 {
			tail := path[idx+1:]
			allDigits := len(tail) > 0
			for j := 0; j < len(tail); j++ {
				if tail[j] < '0' || tail[j] > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				path = path[:idx]
			}
		}
	}
	base := filepath.Base(path)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return WorkspaceTOMLConfigName
	}
	return base
}

// EvaluateWorkspacePacks evaluates the workspace config's `packs` key against WP-D1, WP-D3, and
// WP-D4. It never fetches or mutates state.
func EvaluateWorkspacePacks(workspace string, userEntries []PackEntry, policyWire string,
	embeddedFS fs.FS, embeddedNames []string, edit ...*editValidationContext) WorkspacePacksResult {
	var res WorkspacePacksResult
	if workspace == "" && (len(edit) == 0 || edit[0] == nil) {
		return res
	}
	wsCfg, src, err := loadValidationWorkspaceConfigWithSources(workspace, edit...)
	if err != nil || wsCfg == nil {
		return res
	}
	v, present := wsCfg.Get(packsKey)
	if !present || v == nil {
		return res
	}
	list, ok := asList(v)
	if !ok {
		res.StructuralErrors = append(res.StructuralErrors,
			"config."+packsKey+": expected a list of bare shipped pack names")
		return res
	}
	if len(list) == 0 {
		return res
	}

	userSelected := map[string]bool{}
	for _, e := range userEntries {
		if e.Implicit || e.ByDefault {
			continue
		}
		if e.Name != "" {
			userSelected[e.Name] = true
		}
		if e.EmbeddedName != "" {
			userSelected[e.EmbeddedName] = true
		}
	}

	// Build a ProviderKeyIndex from all shipped packs (plus any resolvable user packs) so check 5
	// catches any credential-steering pointer regardless of which other packs are selected.
	pkIndex := buildWorkspaceProviderKeyIndex(userEntries, embeddedFS, embeddedNames)

	seen := map[string]string{} // import identity -> first file
	for i, raw := range list {
		itemPath := fmt.Sprintf("config.%s[%d]", packsKey, i)
		file := workspacePackItemFile(src, i)
		s, isStr := asStr(raw)
		if !isStr {
			entry, errMsg := parseWorkspaceGitPackEntryWithError(raw, i, file, itemPath, embeddedNames)
			if errMsg != "" {
				res.StructuralErrors = append(res.StructuralErrors, errMsg)
				continue
			}
			id := entry.ImportIdentity()
			if firstFile, dup := seen[id]; dup {
				res.DuplicateWarnings = append(res.DuplicateWarnings, fmt.Sprintf(
					"%s: duplicate workspace pack %q (already named in %s) — listed once",
					itemPath, entry.Name, firstFile))
				continue
			}
			seen[id] = file
			if userSelected[entry.Name] {
				res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
					Name:   entry.Name,
					File:   file,
					Status: WorkspacePackAlsoUser,
				})
				continue
			}
			if !WorkspacePacksAllows(policyWire, entry.Name) {
				res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
					Name:   entry.Name,
					File:   file,
					Status: WorkspacePackVetoed,
					Reason: "vetoed by user-scope `workspace_packs`",
				})
				continue
			}
			if resolved, rErr := ResolvePack(entry, ResolvePackSpec{ReadOnlyStore: true}); rErr == nil && resolved.Pack != nil && resolved.Pack.Decl != nil {
				if probs := checkPackDeclWorkspaceVerdict(resolved.Pack.Decl, embeddedFS, pkIndex); len(probs) > 0 {
					res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
						Name:     entry.Name,
						File:     file,
						Status:   WorkspacePackRefused,
						Reason:   "cannot be selected at workspace scope (" + strings.Join(probs, "; ") + ")",
						NextStep: fmt.Sprintf("run `yolo pack add %s` on the host to select it in your user config", entry.Name),
					})
					continue
				}
			}
			res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
				Name:   entry.Name,
				File:   file,
				Status: WorkspacePackAdmitted,
				Entry:  entry,
			})
			continue
		}
		s = strings.TrimSpace(s)
		if !isWorkspaceBarePackName(s) {
			res.StructuralErrors = append(res.StructuralErrors, fmt.Sprintf(
				"%s: %q is not a bare pack name (workspace %s accepts bare shipped pack names only, "+
					"never file://, git+, or local paths) — remove it here and run `yolo pack add` on the host "+
					"to add it to %s; for workspace-scoped skill-only Git repos, use `[skill_imports.<handle>]` instead",
				itemPath, s, packsKey, paths.UserConfigDisplayPath()))
			continue
		}
		if firstFile, dup := seen[s]; dup {
			res.DuplicateWarnings = append(res.DuplicateWarnings, fmt.Sprintf(
				"%s: duplicate workspace pack %q (already named in %s) — listed once",
				itemPath, s, firstFile))
			continue
		}
		seen[s] = file

		// Rule 2: if user scope already selects this pack, user entry wins.
		if userSelected[s] {
			res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
				Name:   s,
				File:   file,
				Status: WorkspacePackAlsoUser,
			})
			continue
		}

		// Check if shipped by this build.
		if _, shipped := embeddedPackNameFromNames(s, embeddedNames); !shipped {
			reason := fmt.Sprintf("pack %q is not shipped by this yolo build", s)
			if now, renamed := renamedEmbeddedPackFromFS(s, embeddedFS); renamed {
				reason = fmt.Sprintf("pack %q was renamed to %q", s, now)
			}
			res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
				Name:     s,
				File:     file,
				Status:   WorkspacePackNotShipped,
				Reason:   reason,
				NextStep: fmt.Sprintf("upgrade yolo to a version that ships %q, or remove it from %s", s, file),
			})
			continue
		}

		// Evaluate the pack AND its `needs` closure against the workspace verdict.
		if probs := checkEmbeddedPackWorkspaceVerdict(s, embeddedFS, pkIndex); len(probs) > 0 {
			res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
				Name:     s,
				File:     file,
				Status:   WorkspacePackRefused,
				Reason:   "cannot be selected at workspace scope (" + strings.Join(probs, "; ") + ")",
				NextStep: fmt.Sprintf("run `yolo pack add %s` on the host to select it in your user config", s),
			})
			continue
		}

		// Rule 8 (WP-D3): check user-scope `workspace_packs` veto.
		if !WorkspacePacksAllows(policyWire, s) {
			res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
				Name:   s,
				File:   file,
				Status: WorkspacePackVetoed,
				Reason: "vetoed by user-scope `workspace_packs`",
			})
			continue
		}

		entry := EmbeddedPackEntry(s)
		entry.WorkspaceFile = file
		res.Outcomes = append(res.Outcomes, WorkspacePackOutcome{
			Name:   s,
			File:   file,
			Status: WorkspacePackAdmitted,
			Entry:  entry,
		})
	}
	return res
}

// checkEmbeddedPackWorkspaceVerdict loads the shipped pack named `name` from embeddedFS, walks
// its transitive `needs` closure, and returns every workspace-admission problem across the pack
// and its closure.
func checkEmbeddedPackWorkspaceVerdict(name string, embeddedFS fs.FS, pkIndex *packdecl.ProviderKeyIndex) []string {
	if embeddedFS == nil {
		return []string{"embedded packs are unavailable in this build"}
	}
	p, ok := embeddedPackDeclarationFromFS(embeddedFS, name)
	if !ok || p == nil || p.Decl == nil {
		return []string{fmt.Sprintf("could not read shipped pack %q", name)}
	}
	return checkPackDeclWorkspaceVerdict(p.Decl, embeddedFS, pkIndex)
}

// CheckWorkspacePackAdmission checks a loaded pack's manifest against the jail-only workspace
// admission rules (WP-D1), including its transitive `needs` closure.
func CheckWorkspacePackAdmission(p *packload.Pack) []string {
	if p == nil || p.Decl == nil {
		return nil
	}
	embeddedFS := packload.EmbeddedFS()
	embeddedNames := packload.EmbeddedNames()
	pkIndex := buildWorkspaceProviderKeyIndex(nil, embeddedFS, embeddedNames)
	return checkPackDeclWorkspaceVerdict(p.Decl, embeddedFS, pkIndex)
}

func checkPackDeclWorkspaceVerdict(decl *packdecl.Manifest, embeddedFS fs.FS, pkIndex *packdecl.ProviderKeyIndex) []string {
	var out []string
	for _, prob := range packdecl.CheckWorkspaceAdmission(decl, pkIndex) {
		out = append(out, prob.String())
	}

	// Walk transitive `needs` closure (both unconditional and conditional needs — a workspace pack
	// that could pull in a refused pack under any bin set is refused).
	visited := map[string]bool{decl.Name: true}
	queue := make([]string, 0, len(decl.Needs))
	for _, n := range decl.Needs {
		if n.Pack != "" && !visited[n.Pack] {
			visited[n.Pack] = true
			queue = append(queue, n.Pack)
		}
	}
	for len(queue) > 0 {
		depName := queue[0]
		queue = queue[1:]
		dep, ok := embeddedPackDeclarationFromFS(embeddedFS, depName)
		if !ok || dep == nil || dep.Decl == nil {
			out = append(out, fmt.Sprintf("via needs %q: pack is not shipped by this build", depName))
			continue
		}
		for _, prob := range packdecl.CheckWorkspaceAdmission(dep.Decl, pkIndex) {
			out = append(out, fmt.Sprintf("via needs %q: %s", depName, prob.String()))
		}
		for _, n := range dep.Decl.Needs {
			if n.Pack != "" && !visited[n.Pack] {
				visited[n.Pack] = true
				queue = append(queue, n.Pack)
			}
		}
	}
	return out
}

func parseWorkspaceGitPackEntry(raw any, index int, file, origin string, embeddedNames []string) (PackEntry, bool) {
	entry, errMsg := parseWorkspaceGitPackEntryWithError(raw, index, file, origin, embeddedNames)
	return entry, errMsg == ""
}

func parseWorkspaceGitPackEntryWithError(raw any, index int, file, itemPath string, embeddedNames []string) (PackEntry, string) {
	obj, ok := raw.(packsrc.Object)
	if !ok {
		return PackEntry{}, fmt.Sprintf(
			"%s: workspace %s accepts bare shipped pack names or { git = URL, ... } tables only — "+
				"remove it here and run `yolo pack add <name>` on the host to configure it in %s",
			itemPath, packsKey, paths.UserConfigDisplayPath())
	}
	rest := any(obj)
	var local string
	var standaloneLocal string
	var dirty bool
	if !strings.HasSuffix(file, ".jsonc") && !strings.HasSuffix(file, ".json") {
		var localErr error
		rest, local, standaloneLocal, dirty, localErr = splitLocalKey(obj, index)
		if localErr != nil {
			return PackEntry{}, itemPath + " (" + file + "): " + localErr.Error()
		}
	}
	if standaloneLocal != "" {
		if file != WorkspaceLocalTOMLConfigName {
			return PackEntry{}, fmt.Sprintf(
				"%s (%s): remote-less { local = … } packs belong in %s (use `yolo pack add <path> --project-local`), "+
					"or add a git remote for a dual { git = …, local = … } entry",
				itemPath, file, WorkspaceLocalTOMLConfigName)
		}
		ref, err := packsrc.ParseStandaloneLocalPackReference(rest, standaloneLocal, itemPath)
		if err != nil {
			return PackEntry{}, fmt.Sprintf("%s (%s): %v", itemPath, file, err)
		}
		return PackEntry{
			Subdir:         ref.Subdir,
			Skills:         ref.Skills,
			Source:         ref.Source,
			Name:           ref.Name,
			SourceID:       ref.SourceID,
			LocalPath:      ref.LocalPath,
			Namespace:      ref.Namespace,
			NamespaceOwner: ref.NamespaceOwner,
			Landing:        ref.Landing,
			WorkspaceFile:  file,
			ConfigOrigin:   itemPath + " (" + file + ")",
		}, ""
	}
	shipped := map[string]bool{}
	for _, n := range embeddedNames {
		shipped[n] = true
	}
	ref, err := packsrc.ParsePackReference(rest, map[string]packsrc.SourceDefinition{}, readableLocalPackRoot(), paths.Home(), itemPath, shipped)
	if err != nil {
		return PackEntry{}, fmt.Sprintf(
			"%s: workspace %s accepts bare shipped pack names or { git = URL, ... } tables only (%v) — "+
				"remove it here and run `yolo pack add <name>` on the host to configure it in %s",
			itemPath, packsKey, err, paths.UserConfigDisplayPath())
	}
	if ref.EmbeddedName != "" || ref.LocalPath != "" || !strings.HasPrefix(ref.Source, "git+") {
		return PackEntry{}, fmt.Sprintf(
			"%s: workspace %s accepts bare shipped pack names or { git = URL, ... } tables only — "+
				"remove it here and run `yolo pack add <name>` on the host to configure it in %s",
			itemPath, packsKey, paths.UserConfigDisplayPath())
	}
	return PackEntry{
		Subdir:          ref.Subdir,
		Skills:          ref.Skills,
		Source:          ref.Source,
		Name:            ref.Name,
		SourceID:        ref.SourceID,
		Local:           local,
		LocalDirty:      dirty,
		AllowDefaultRef: ref.AllowDefaultRef,
		Namespace:       ref.Namespace,
		NamespaceOwner:  ref.NamespaceOwner,
		Landing:         ref.Landing,
		WorkspaceFile:   file,
		ConfigOrigin:    itemPath + " (" + file + ")",
	}, ""
}

func buildWorkspaceProviderKeyIndex(userEntries []PackEntry, embeddedFS fs.FS, embeddedNames []string) *packdecl.ProviderKeyIndex {
	var manifests []*packdecl.Manifest
	if embeddedFS != nil {
		for _, name := range embeddedNames {
			if p, ok := embeddedPackDeclarationFromFS(embeddedFS, name); ok && p != nil && p.Decl != nil {
				manifests = append(manifests, p.Decl)
			}
		}
	}
	for _, e := range userEntries {
		if e.Embedded() || e.Implicit || e.ByDefault {
			continue
		}
		if res, err := ResolvePack(e, ResolvePackSpec{ReadOnlyStore: true}); err == nil && res.Pack != nil && res.Pack.Decl != nil {
			manifests = append(manifests, res.Pack.Decl)
		}
	}
	return packdecl.BuildProviderKeyIndex(manifests)
}

// LoadEffectivePacks returns the unified pack selection for a workspace launch or validation:
// admitted non-vetoed workspace packs FIRST, then user-scope configured packs, then implicit
// default-selected packs and the local pack LAST (workspace < user < needs < local).
//
// Validation (`resolveSelectedPacksForWorkspace`) and the launch (`stagePacks`, `capabilityLaunch`)
// all call this single function so they can never disagree on what is selected or reserved.
func LoadEffectivePacks(workspace string, warn Warn) ([]PackEntry, WorkspacePacksResult, error) {
	return LoadEffectivePacksWithTrial(workspace, nil, warn)
}

// LoadEffectivePacksWithTrial is LoadEffectivePacks with an in-memory trial layer applied at
// `--user-layer` precedence (NB-D1, NB-D14).
func LoadEffectivePacksWithTrial(workspace string, trial *TrialLayer, warn Warn) ([]PackEntry, WorkspacePacksResult, error) {
	if warn == nil {
		warn = func(string) {}
	}
	var userEntries []PackEntry
	var err error
	if trial != nil {
		var problems []string
		userEntries, problems, err = loadPackEntriesForContext(workspace, trial, warn)
		for _, p := range locateInUserScope(problems) {
			warn(p + " — entry skipped")
		}
	} else {
		userEntries, err = LoadPacksForWorkspace(workspace, warn)
	}
	if err != nil {
		return nil, WorkspacePacksResult{}, err
	}
	wsRes := EvaluateWorkspacePacks(
		workspace,
		userEntries,
		WorkspacePacksWire(),
		packload.EmbeddedFS(),
		packload.EmbeddedNames(),
	)
	return mergeEffectivePackEntries(userEntries, wsRes), wsRes, nil
}

// mergeEffectivePackEntries combines workspace-admitted entries (first) with user entries,
// annotating any user entry that was also named by the workspace config.
func mergeEffectivePackEntries(userEntries []PackEntry, wsRes WorkspacePacksResult) []PackEntry {
	alsoWS := map[string]string{}
	for _, o := range wsRes.Outcomes {
		if o.Status == WorkspacePackAlsoUser {
			alsoWS[o.Name] = o.File
		}
	}
	admitted := wsRes.AdmittedEntries()
	out := make([]PackEntry, 0, len(admitted)+len(userEntries))
	out = append(out, admitted...)
	for _, e := range userEntries {
		if file, ok := alsoWS[e.Name]; ok {
			e.AlsoNamedByWorkspaceFile = file
		} else if e.EmbeddedName != "" {
			if file, ok := alsoWS[e.EmbeddedName]; ok {
				e.AlsoNamedByWorkspaceFile = file
			}
		}
		out = append(out, e)
	}
	return out
}

// WorkspacePacksApprovalBlock builds the labeled "Workspace packs" disclosure block for the
// config-change approval presentation (docs/reference/workspace-packs.md WP-D2). When a workspace
// config change adds admitted workspace packs, each newly added pack is summarized with its
// footprint (programs, MCP servers, postures, boot checks, workspace state, shims, skills, etc.)
// so the collaborator sees what a bare name actually installs and configures before answering y/N.
func WorkspacePacksApprovalBlock(oldJSON, currentJSON string) []string {
	oldNames := workspacePackNamesFromJSON(oldJSON)
	curNames := workspacePackNamesFromJSON(currentJSON)
	if len(curNames) == 0 && len(oldNames) == 0 {
		return nil
	}
	oldSet := map[string]bool{}
	for _, n := range oldNames {
		oldSet[n] = true
	}
	curSet := map[string]bool{}
	for _, n := range curNames {
		curSet[n] = true
	}

	embeddedFS := packload.EmbeddedFS()
	embeddedNames := packload.EmbeddedNames()
	pkIndex := buildWorkspaceProviderKeyIndex(nil, embeddedFS, embeddedNames)

	var lines []string
	for _, name := range curNames {
		if oldSet[name] {
			continue
		}
		if _, shipped := embeddedPackNameFromNames(name, embeddedNames); !shipped {
			continue
		}
		if probs := checkEmbeddedPackWorkspaceVerdict(name, embeddedFS, pkIndex); len(probs) > 0 {
			continue
		}
		p, ok := embeddedPackDeclarationFromFS(embeddedFS, name)
		if !ok || p == nil || p.Decl == nil {
			continue
		}
		summary := summarizePackFootprintForApproval(p.Decl)
		if summary == "" {
			lines = append(lines, fmt.Sprintf("  + %s", name))
		} else {
			lines = append(lines, fmt.Sprintf("  + %s: %s", name, summary))
		}
	}
	for _, name := range oldNames {
		if !curSet[name] {
			lines = append(lines, fmt.Sprintf("  - %s (removed)", name))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return append([]string{"Workspace packs:"}, lines...)
}

func workspacePackNamesFromJSON(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	v, err := jsonx.Decode([]byte(raw))
	if err != nil {
		return nil
	}
	m, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return nil
	}
	rawPacks, present := m.Get(packsKey)
	if !present || rawPacks == nil {
		return nil
	}
	list, ok := asList(rawPacks)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, item := range list {
		s, isStr := asStr(item)
		if !isStr {
			continue
		}
		s = strings.TrimSpace(s)
		if !isWorkspaceBarePackName(s) || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func summarizePackFootprintForApproval(m *packdecl.Manifest) string {
	if m == nil {
		return ""
	}
	var parts []string
	seen := map[string]bool{}
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		parts = append(parts, s)
	}
	for _, c := range m.Contributions() {
		switch c.Kind {
		case packdecl.KindProgram:
			if c.Provides() {
				add(fmt.Sprintf("installs %s (%s)", c.Bin, c.Via))
			} else if c.Bin != "" {
				add(fmt.Sprintf("requires %s", c.Bin))
			}
		case packdecl.KindMCP:
			add(fmt.Sprintf("MCP server %s", c.Name))
		case packdecl.KindAutonomy:
			add("autonomy postures")
		case packdecl.KindHook:
			add(fmt.Sprintf("hook %s", c.Hook))
		case packdecl.KindState:
			add(fmt.Sprintf("workspace state %s", c.At))
		case packdecl.KindDirectory:
			if c.At != "" {
				add(fmt.Sprintf("directory map %s", c.At))
			} else if c.AddsTo != "" {
				add(fmt.Sprintf("directory map additions to %s", c.AddsTo))
			}
		case packdecl.KindBlockedTool:
			add(fmt.Sprintf("blocked-tool shim %s", c.Bin))
		case packdecl.KindSkills:
			add("skills")
		case packdecl.KindBriefing:
			add("briefing prose")
		case packdecl.KindFiles:
			add(fmt.Sprintf("files %s", c.At))
		case packdecl.KindConfig:
			add("config surface")
		case packdecl.KindConfigOverlay:
			add(fmt.Sprintf("config overlay %s", c.Surface))
		case packdecl.KindConfigList:
			add(fmt.Sprintf("config list %s", c.Surface))
		case packdecl.KindEnv:
			add("env vars")
		case packdecl.KindInstructions:
			add("repo instructions")
		case packdecl.KindModels:
			add("model entries")
		case packdecl.KindAdapter:
			add("protocol adapter")
		case packdecl.KindService:
			add(fmt.Sprintf("in-jail service %s", c.Name))
		}
	}
	return strings.Join(parts, "; ")
}
