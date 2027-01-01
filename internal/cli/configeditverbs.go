package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/gitexclude"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

func configEditWorkspace() string {
	if config.InJail() {
		return config.JailWorkspace()
	}
	if workspace, ok := resolveWorkspaceRoot(); ok {
		return workspace
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

func runConfigEditWith(args []string, out, errw io.Writer, workspace string) int {
	return runConfigEditWithMode(args, out, errw, workspace, false)
}

func runConfigEditWithPostWriteCheck(args []string, out, errw io.Writer, workspace string) int {
	return runConfigEditWithMode(args, out, errw, workspace, true)
}

func runConfigEditWithMode(args []string, out, errw io.Writer, workspace string, postWriteCheck bool) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "yolo config: this needs a verb. Usage: yolo config set|add|unset <key> [value] [--user|--project|--local|--file PATH] [--dry-run]")
		return 2
	}
	actionName := args[0]
	var action configedit.Action
	switch actionName {
	case "set":
		action = configedit.Set
	case "add":
		action = configedit.Append
	case "unset":
		action = configedit.Remove
	default:
		fmt.Fprintf(errw, "yolo config: unknown verb %q. Use set, add or unset.\n", actionName)
		return 2
	}

	choice := config.EditTargetChoice{Kind: config.EditTargetAutomatic}
	dryRun := false
	positionals := make([]string, 0, 2)
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--user", "--project", "--local":
			if choice.Kind != config.EditTargetAutomatic {
				fmt.Fprintf(errw, "yolo config %s: choose only one of --user, --project, --local or --file.\n", actionName)
				return 2
			}
			switch args[i] {
			case "--user":
				choice.Kind = config.EditTargetUser
			case "--project":
				choice.Kind = config.EditTargetProject
			case "--local":
				choice.Kind = config.EditTargetLocal
			}
		case "--file":
			if choice.Kind != config.EditTargetAutomatic || i+1 == len(args) {
				fmt.Fprintf(errw, "yolo config %s: --file takes one path and cannot be combined with --user, --project or --local.\n", actionName)
				return 2
			}
			choice = config.EditTargetChoice{Kind: config.EditTargetFile, File: args[i+1]}
			i++
		case "--dry-run":
			dryRun = true
		default:
			if strings.HasPrefix(args[i], "--") {
				fmt.Fprintf(errw, "yolo config %s: unknown flag %q. It takes --user, --project, --local, --file PATH and --dry-run (see `yolo config --help`).\n", actionName, args[i])
				return 2
			}
			positionals = append(positionals, args[i])
		}
	}
	wantPositionals := 1
	if action != configedit.Remove {
		wantPositionals = 2
	}
	if len(positionals) != wantPositionals {
		fmt.Fprintf(errw, "yolo config %s: this needs a key", actionName)
		if action != configedit.Remove {
			fmt.Fprint(errw, " and one value")
		}
		fmt.Fprintln(errw, ". Run `yolo config --help` for the usage.")
		return 2
	}

	key, err := parseConfigEditKey(positionals[0])
	if err != nil {
		fmt.Fprintf(errw, "yolo config %s: invalid key: %v. Run `yolo config-ref` to list the keys.\n", actionName, err)
		return 2
	}
	// RC-D21: no command writes convert_later; the person who wants the conversion offer to stop
	// writes it by hand, once, in the old user file.
	if action != configedit.Remove && len(key) == 1 && !key[0].IsIndex && key[0].Key == config.ConvertLaterKey {
		fmt.Fprintf(errw, "yolo config %s: yolo does not set %s for you, so nothing was written.\n"+
			"To stop launches offering to convert your old config, add \"%s\": true to %s yourself.\n"+
			"To convert it instead, run `yolo config migrate`.\n",
			actionName, config.ConvertLaterKey, config.ConvertLaterKey, paths.UserConfigDisplayPath())
		return 1
	}
	mutation := configedit.Mutation{Action: action, Path: key}
	if configEditNeedsHostForJailedUserScope(key, choice) {
		printConfigEditHostRun(errw, workspace, args)
		return 1
	}
	if action != configedit.Remove {
		// Target discovery gives the actual file format before interpreting a typed value.
		target, resolveErr := configedit.ResolveTarget(workspace, mutation, choice)
		if resolveErr != nil {
			fmt.Fprint(errw, configEditRefusal(resolveErr))
			return 1
		}
		if config.InJail() && target.Role == config.ExplicitEditUser {
			printConfigEditHostRun(errw, workspace, args)
			return 1
		}
		valuePath := key
		if action == configedit.Append {
			valuePath = append(append([]configdoc.Step(nil), key...), configdoc.Step{Key: "*"})
		}
		value, valueErr := parseConfigEditValue(positionals[1], valuePath)
		if valueErr != nil {
			fmt.Fprintf(errw, "yolo config %s: invalid value: %v.\n", actionName, valueErr)
			return 1
		}
		mutation.Value = value
		if action == configedit.Append {
			if source, ok := callRootsSourceFromKey(key); ok {
				if candidate, ok := value.(string); ok {
					if covering, covered := config.FindCoveringCallRoot(workspace, source, candidate); covered {
						where := ""
						if len(covering.Files) > 0 {
							escaped := make([]string, len(covering.Files))
							for i, f := range covering.Files {
								escaped[i] = termsafe.Visible(f)
							}
							where = " (" + strings.Join(escaped, ", ") + ")"
						}
						fmt.Fprintf(errw, "yolo config add: nothing was written. %q is already covered by parent root %q in call_roots.%s%s.\n"+
							"You do not need to add the subpath; run `yolo config why call_roots.%s` to inspect the effective roots.\n",
							termsafe.Visible(candidate), termsafe.Visible(covering.Root), source, where, source)
						return 1
					}
				}
			}
		}
		// OQ-RC10: the generic verbs work for ANY key, so a key the selected file does not hold
		// yet is added, with its missing parent tables, as the named verbs already do.
		mutation, target, ok := addMissingKey(workspace, target, mutation, value, choice, errw)
		if !ok {
			return 1
		}
		return applyConfigEdit(workspace, target, mutation, dryRun, out, errw, postWriteCheck)
	}

	if config.InJail() && choice.Kind == config.EditTargetUser {
		printConfigEditHostRun(errw, workspace, args)
		return 1
	}
	target, err := configedit.ResolveTarget(workspace, mutation, choice)
	if err != nil {
		fmt.Fprint(errw, configEditRefusal(err))
		return 1
	}
	if config.InJail() && target.Role == config.ExplicitEditUser {
		printConfigEditHostRun(errw, workspace, args)
		return 1
	}
	mutation, named, refusal := namedRepoUnset(workspace, target.Format, target.AuthoredPath(), target.ExpectedBytes(), choice)
	if refusal != "" {
		fmt.Fprintf(errw, "yolo config unset: cannot remove %q from %q. %s", positionals[0], target.LogicalPath, refusal)
		return 1
	}
	if !named {
		mutation, err = configEditUnsetMutation(target.Format, key, target.AuthoredPath(), target.ExpectedBytes())
		if err != nil {
			fmt.Fprintf(errw, "yolo config unset: cannot remove %q from %q (%v). Edit that file by hand, then run `yolo check`.", positionals[0], target.LogicalPath, err)
			if target.Role != config.ExplicitEditUser {
				fmt.Fprint(errw, " For a workspace file, also run `yolo config apply` on the host.")
			}
			fmt.Fprintln(errw)
			return 1
		}
	}
	// A removal that empties its `[table]` takes the header too, unless a comment sits in the
	// table (editing.md, the splice).
	mutation.PruneEmptiedTable = mutation.Action == configedit.Remove
	mutation.Path = append([]configdoc.Step(nil), key...)
	if !configEditPathPresent(target.ExpectedBytes(), target.Format, target.AuthoredPath()) {
		effective, loadErr := config.LoadReadableConfig(workspace, true, nil)
		if loadErr != nil {
			fmt.Fprintf(errw, "yolo config unset: yolo could not check whether the key is already absent (%v). Run `yolo config check` to see what is wrong.\n", loadErr)
			return 1
		}
		if !configEditValuePresent(effective, key) {
			mutation = configedit.Mutation{Action: configedit.Remove, Path: append([]configdoc.Step(nil), key...)}
		}
	}
	// Resolve again with the effective authored spelling. The target identity is unchanged,
	// while the mutation intent is checked by ApplyTargeted before any write.
	resolved, err := configedit.ResolveTarget(workspace, mutation, choice)
	if err != nil {
		fmt.Fprint(errw, configEditRefusal(err))
		return 1
	}
	if config.InJail() && resolved.Role == config.ExplicitEditUser {
		printConfigEditHostRun(errw, workspace, args)
		return 1
	}
	return applyConfigEdit(workspace, resolved, mutation, dryRun, out, errw, postWriteCheck)
}

func callRootsSourceFromKey(key []configdoc.Step) (string, bool) {
	if len(key) == 2 && !key[0].IsIndex && key[0].Key == "call_roots" && !key[1].IsIndex && key[1].Key != "" {
		return key[1].Key, true
	}
	if len(key) == 3 && !key[0].IsIndex && key[0].Key == "brokered" && !key[1].IsIndex && key[1].Key != "" && !key[2].IsIndex && key[2].Key == "roots" {
		return key[1].Key, true
	}
	return "", false
}

// addMissingKey turns a set or an add (append) on a key the selected file does not hold into an
// Add of that key (a list holding the one item for an append), re-resolving the target for the
// new intent. A key present in the file, or one ending in an array index, is returned untouched.
func addMissingKey(workspace string, target config.ResolvedEditTarget, mutation configedit.Mutation, value any,
	choice config.EditTargetChoice, errw io.Writer) (configedit.Mutation, config.ResolvedEditTarget, bool) {
	last := mutation.Path[len(mutation.Path)-1]
	if last.IsIndex || configEditPathPresent(target.ExpectedBytes(), target.Format, target.AuthoredPath()) {
		return mutation, target, true
	}
	whenMissing := value
	if mutation.Action == configedit.Append {
		whenMissing = []any{value}
	}
	added := configedit.Mutation{Action: configedit.Add, Path: mutation.Path, Value: whenMissing}
	resolved, err := configedit.ResolveTarget(workspace, added, choice)
	if err != nil {
		fmt.Fprint(errw, configEditRefusal(err))
		return mutation, target, false
	}
	return added, resolved, true
}

type configEditOptions struct {
	postWriteCheck        bool
	summarizeUserWarnings bool
	offerGitExclude       bool
}

func applyConfigEdit(workspace string, target config.ResolvedEditTarget, mutation configedit.Mutation, dryRun bool, out, errw io.Writer, postWriteCheck bool) int {
	return applyConfigEditWithOptions(workspace, target, mutation, dryRun, out, errw, configEditOptions{postWriteCheck: postWriteCheck})
}

func applyConfigEditWithOptions(workspace string, target config.ResolvedEditTarget, mutation configedit.Mutation, dryRun bool, out, errw io.Writer, opts configEditOptions) int {
	// A pack the jail could not read went unchecked; say so once, however many times the edit
	// validated (planned, then actual), so the edit never reads as a full check.
	var unverified []string
	onValidated := func(r config.ValidatedExplicitEditResult) {
		if unverified == nil {
			unverified = r.UnverifiedPacks()
		}
	}
	result, err := configedit.ApplyTargeted(workspace, target, mutation, configedit.ApplyOptions{DryRun: dryRun, OnValidated: onValidated})
	if err != nil {
		fmt.Fprintf(errw, "yolo config: nothing was written. %v\n", err)
		return 1
	}
	for _, note := range unverified {
		fmt.Fprintf(errw, "note: %s\n", note)
	}
	if opts.summarizeUserWarnings {
		writeConfigEditPreexistingForRequest(errw, result)
	} else {
		writeConfigEditPreexisting(errw, result)
	}
	if result.Plan.Noop {
		fmt.Fprintf(out, "%s\nNo change. Nothing was written.\n", result.Path)
		actionNoChange("No change: %s already holds that value; nothing was written.", result.Path)
		return 0
	}
	hunks, safeToDisplay := redactConfigEditHunks(result.Plan.Hunks, target.ExpectedBytes(), result.Plan.Updated, target.Format)
	if dryRun {
		fmt.Fprintf(out, "%s\n", result.Path)
		if safeToDisplay {
			writeConfigEditHunks(out, hunks)
		} else {
			fmt.Fprintln(out, "yolo left out the diff because it could not tell which values are private.")
		}
		fmt.Fprintln(out, "Dry run; nothing was written.")
		actionNoChange("Dry run: %s would change; nothing was written.", result.Path)
		return 0
	}
	fmt.Fprintf(out, "%s\n", result.Path)
	actionStep("wrote %s", result.Path)
	if safeToDisplay {
		writeConfigEditHunks(out, hunks)
	} else {
		fmt.Fprintln(out, "yolo left out the diff because it could not tell which values are private.")
	}
	if target.Role == config.ExplicitEditUser {
		fmt.Fprintln(out, "Written.")
	} else {
		fmt.Fprintln(out, projectWrittenLine(opts.postWriteCheck))
	}
	if opts.offerGitExclude && target.IsProspective() && target.Role == config.ExplicitEditProject && filepath.Base(result.Path) == config.WorkspaceTOMLConfigName {
		path := target.PhysicalPath
		if path == "" {
			path = result.Path
		}
		offerGitExcludeForProjectConfig(out, path, result.Path)
	}
	if opts.postWriteCheck {
		var checkRC int
		if opts.summarizeUserWarnings {
			checkRC = runRequestPostWriteCheck(workspace, out, errw)
		} else {
			checkRC = runConfigPostWriteCheck(workspace, out, errw)
		}
		if checkRC != 0 {
			fmt.Fprintln(errw, "yolo wrote the config file, but `yolo check` found problems in it. Fix what the check reports above before you launch.")
			return checkRC
		}
	}
	return 0
}

func offerGitExcludeForProjectConfig(out io.Writer, physicalPath, logicalPath string) {
	if gitexclude.Check(physicalPath) != gitexclude.NotIgnored {
		return
	}
	line, ok := gitexclude.Line(physicalPath)
	if !ok {
		line = "/" + filepath.Base(logicalPath)
	}
	fmt.Fprintf(out, "Note: %s is not ignored by git. To keep it local to this clone, add `%s` to .git/info/exclude (or commit it if shared).\n",
		filepath.Base(logicalPath), line)
}

// projectWrittenLine is the line after a project edit. When the check runs right after it,
// the line does not ask the reader to run that check again.
func projectWrittenLine(postWriteCheck bool) string {
	if postWriteCheck {
		return "Written. To approve the change, run `yolo config apply` on the host, in this workspace."
	}
	return "Written. Run `yolo config check` in this workspace. To approve the change, run `yolo config apply` on the host, in this workspace."
}

func runConfigPostWriteCheck(workspace string, out, errw io.Writer) int {
	return runConfigCheckAt(nil, workspace, out, errw)
}

func runRequestPostWriteCheck(workspace string, out, errw io.Writer) int {
	return runConfigCheckForRequest(workspace, out, errw)
}

// redactConfigEditHunks suppresses only private-value spans intersecting the displayed hunks.
// It verifies each hunk against both source documents so coordinate or parse uncertainty never
// falls back to printing a possibly private diff.
func redactConfigEditHunks(hunks []configedit.Hunk, before, after []byte, format configdoc.Format) ([]configedit.Hunk, bool) {
	beforeSpans, ok := privateEnvValueSpans(before, format)
	if !ok {
		return nil, false
	}
	afterSpans, ok := privateEnvValueSpans(after, format)
	if !ok {
		return nil, false
	}
	out := make([]configedit.Hunk, len(hunks))
	delta, previousEnd := 0, 0
	for i, hunk := range hunks {
		if hunk.Start < previousEnd || hunk.Start < 0 || hunk.End < hunk.Start || hunk.End > len(before) ||
			!bytes.Equal(hunk.Before, before[hunk.Start:hunk.End]) {
			return nil, false
		}
		afterStart := hunk.Start + delta
		afterEnd := afterStart + len(hunk.After)
		if afterStart < 0 || afterEnd > len(after) || !bytes.Equal(hunk.After, after[afterStart:afterEnd]) {
			return nil, false
		}
		out[i] = configedit.Hunk{
			Start: hunk.Start, End: hunk.End,
			Before: redactHunkSpan(hunk.Before, hunk.Start, hunk.End, beforeSpans),
			After:  redactHunkSpan(hunk.After, afterStart, afterEnd, afterSpans),
		}
		delta += len(hunk.After) - (hunk.End - hunk.Start)
		previousEnd = hunk.End
	}
	return out, true
}

func privateEnvValueSpans(data []byte, format configdoc.Format) ([]configdoc.Span, bool) {
	doc, err := configdoc.Parse(data, format)
	if err != nil {
		return nil, false
	}
	envValue, ok := doc.Values.Get("env")
	if !ok {
		return nil, true
	}
	env, ok := envValue.(*jsonx.OrderedMap)
	if !ok {
		return nil, false
	}
	secretsValue, ok := env.Get("secrets")
	if !ok {
		return nil, true
	}
	secrets, ok := secretsValue.(*jsonx.OrderedMap)
	if !ok {
		return nil, false
	}
	setValue, ok := secrets.Get("set")
	if !ok {
		return nil, true
	}
	set, ok := setValue.(*jsonx.OrderedMap)
	if !ok {
		return nil, false
	}
	spans := make([]configdoc.Span, 0, set.Len())
	for _, name := range set.Keys() {
		span, found, err := doc.Index.Value(configdoc.Step{Key: "env"}, configdoc.Step{Key: "secrets"},
			configdoc.Step{Key: "set"}, configdoc.Step{Key: name})
		if err != nil || !found || span.Start < 0 || span.End > len(data) || span.Start >= span.End {
			return nil, false
		}
		spans = append(spans, span)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	return spans, true
}

func redactHunkSpan(hunk []byte, sourceStart, sourceEnd int, privateSpans []configdoc.Span) []byte {
	redacted := []byte(`"<redacted>"`)
	out := append([]byte(nil), hunk...)
	for i := len(privateSpans) - 1; i >= 0; i-- {
		span := privateSpans[i]
		start := max(span.Start, sourceStart)
		end := min(span.End, sourceEnd)
		if start >= end {
			continue
		}
		localStart, localEnd := start-sourceStart, end-sourceStart
		next := make([]byte, 0, len(out)-(localEnd-localStart)+len(redacted))
		next = append(next, out[:localStart]...)
		next = append(next, redacted...)
		next = append(next, out[localEnd:]...)
		out = next
	}
	return out
}

func writeConfigEditHunks(out io.Writer, hunks []configedit.Hunk) {
	for _, hunk := range hunks {
		fmt.Fprintln(out, "@@")
		writeConfigEditHunkSide(out, '-', hunk.Before)
		writeConfigEditHunkSide(out, '+', hunk.After)
	}
}

// writeConfigEditHunkSide marks every line of one side of a hunk, as a unified diff does.
func writeConfigEditHunkSide(out io.Writer, marker byte, side []byte) {
	if len(side) == 0 {
		return
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(side), "\n"), "\n") {
		fmt.Fprintf(out, "%c%s\n", marker, line)
	}
}

func configEditNeedsHostForJailedUserScope(path []configdoc.Step, choice config.EditTargetChoice) bool {
	if !config.InJail() {
		return false
	}
	rule, ok := configEditSchemaRule(path, configdoc.TOML)
	if !ok {
		return false
	}
	if rule.Scope == config.SchemaScopeWorkspaceOnly {
		return false
	}
	if choice.Kind == config.EditTargetFile && configEditIsCanonicalUserFile(choice.File) {
		return true
	}
	return choice.Kind == config.EditTargetUser || (choice.Kind == config.EditTargetAutomatic && rule.Scope == config.SchemaScopeUserOnly)
}

func configEditIsCanonicalUserFile(file string) bool {
	absolute, err := filepath.Abs(file)
	if err != nil {
		return false
	}
	userDir := filepath.Dir(paths.UserConfigPath())
	for _, name := range []string{paths.UserConfigTOMLName, paths.UserConfigLegacyJSONCName, paths.UserConfigLegacyJSONName} {
		if filepath.Clean(absolute) == filepath.Join(userDir, name) {
			return true
		}
	}
	return false
}

func printConfigEditHostRun(errw io.Writer, workspace string, argv []string) {
	command := shquote.Join(append([]string{"yolo", "config"}, argv...))
	verb := "set"
	if len(argv) > 0 {
		verb = argv[0]
	}
	fmt.Fprintf(errw, "yolo config %s: the user config can only be changed on the host. Ask the human to paste this line into a host terminal:\n"+
		"    yolo host-run -C %s --name config-edit -- %s\n",
		verb, shquote.QuoteDisplay(workspace), command)
}

func configEditPathPresent(data []byte, format configdoc.Format, path []configdoc.Step) bool {
	doc, err := configdoc.Parse(data, format)
	if err != nil {
		return false
	}
	_, found, err := doc.Index.Value(path...)
	return err == nil && found
}

func configEditValuePresent(root any, path []configdoc.Step) bool {
	value := root
	for _, step := range path {
		if step.IsIndex {
			items, ok := value.([]any)
			if !ok || step.Index < 0 || step.Index >= len(items) {
				return false
			}
			value = items[step.Index]
			continue
		}
		object, ok := value.(*jsonx.OrderedMap)
		if !ok {
			return false
		}
		var present bool
		value, present = object.Get(step.Key)
		if !present {
			return false
		}
	}
	return true
}

func configEditUnsetMutation(format configdoc.Format, canonicalPath, authoredPath []configdoc.Step, data []byte) (configedit.Mutation, error) {
	// A KEY NAMED SETUPS REPLACE (config.RemovedSetupKeys) is in no schema any more, yet every
	// refusal of one names this unset as its step (named-setups-plan.md SUP-D17): it removes
	// the line, in JSONC and TOML alike.
	if len(authoredPath) == 1 && !authoredPath[0].IsIndex && config.IsRemovedSetupKey(authoredPath[0].Key) {
		return configedit.Mutation{Action: configedit.Remove, Path: append([]configdoc.Step(nil), authoredPath...)}, nil
	}
	rule, ok := configEditSchemaRule(authoredPath, format)
	if !ok && format == configdoc.JSONC {
		rule, ok = configEditSchemaRule(canonicalPath, configdoc.TOML)
	}
	if !ok {
		return configedit.Mutation{}, fmt.Errorf("yolo does not know how to remove this key")
	}
	// Removal spelling follows the authored schema; scalar shape follows the canonical key.
	if rule.Removal == config.RemovalUnspecified {
		if canonicalRule, canonicalOK := configEditSchemaRule(canonicalPath, configdoc.TOML); canonicalOK {
			rule.Type = canonicalRule.Type
		}
	}
	mutation := configedit.Mutation{Action: configedit.Set, Path: append([]configdoc.Step(nil), authoredPath...)}
	// A plain scalar entry with an "off" spelling (a mise tool's version, RC-D52) is unset by
	// removing this file's line, so a lower file's version shows through, as before the
	// spelling existed; "off", which drops the lower one too, is `yolo config set ... off`.
	if rule.Removal == config.RemovalOffString && rule.Type == config.SchemaTypeString {
		rule.Removal = config.RemovalUnspecified
	}
	// A list key whose TOML `[]` is a clearList reset (RemovalEmptyList, e.g. mounts or packs)
	// is unset by removing its entry from this file rather than writing `[]`, so unsetting does
	// not silently wipe lower layers; an explicit reset is `yolo config set <key> '[]'`.
	if rule.Removal == config.RemovalEmptyList {
		rule.Removal = config.RemovalUnspecified
	}
	switch rule.Removal {
	case config.RemovalNull, config.RemovalTombstone:
		if format != configdoc.JSONC {
			return configedit.Mutation{}, fmt.Errorf("a TOML file cannot remove this key this way")
		}
		mutation.Value = nil
	case config.RemovalOffString:
		if format != configdoc.TOML {
			return configedit.Mutation{}, fmt.Errorf("an old-format file cannot remove this key this way")
		}
		mutation.Value = "off"
	case config.RemovalNativeString:
		if format != configdoc.TOML {
			return configedit.Mutation{}, fmt.Errorf("an old-format file cannot remove this key this way")
		}
		mutation.Value = "native"
	case config.RemovalUnsetList, config.RemovalUnspecified:
		// RemovalUnsetList is `env.set.<NAME>`: RC-D74 removes the entry like any other key;
		// `env.unset` stays the way to hide a name another layer sets.
		// No removal spelling: the unset is this file's entry, removed whole, whatever it
		// holds (a scalar, a list, a table, or a value of the wrong shape), so a lower file's
		// value or the default shows through. Advice names this verb for keys the schema types
		// `any` (`macos_user_shared_tmp`), for tables (`resource_groups`, `setups.<name>`) and
		// for a stray field (`setups.<name>.policy`); each refused here before
		// (TestEveryKeyAdviceNamesForUnsetIsRemovable). A pack's setting,
		// `allow.<pack>.<setting>`, is the same case. A named repository's requests are the
		// exception: namedRepoUnset plans them one request at a time, and a whole broker's
		// table under `[repos.<name>]` stays refused.
		if len(authoredPath) > 2 && !authoredPath[0].IsIndex && authoredPath[0].Key == "repos" {
			value, present, err := configEditAuthoredValue(data, format, authoredPath)
			if err != nil {
				return configedit.Mutation{}, err
			}
			if present && !configEditIsScalar(value) {
				return configedit.Mutation{}, fmt.Errorf("a named repository's requests are removed one at a time, with `yolo config unset repos.<name>.requests.<source>.<capability>`")
			}
		}
		mutation.Action = configedit.Remove
	default:
		return configedit.Mutation{}, fmt.Errorf("yolo does not know how to remove this key")
	}
	return mutation, nil
}

// namedRepoUnset plans an unset under a TOML `[repos.<name>]` table, where the schema stops at the
// broker's any row (`repos.*.requests.*`) and so names no removal. A request the file holds,
// `repos.<name>.requests.<source>.<capability>`, is removed whole, or one item of its list with a
// trailing index; removing a line never needs the declaration that typed it. A request the file
// does not hold is a no-op only when a selected broker declares it, so a misspelled key is refused
// rather than reported as already absent. The repo line itself is not planned here, only refused
// while requests would lose the repository it names (namedRepoLineUnsetRefusal).
// named is false for every other key; a non-empty refusal is complete, with its next step.
func namedRepoUnset(workspace string, format configdoc.Format, path []configdoc.Step, data []byte,
	choice config.EditTargetChoice) (mutation configedit.Mutation, named bool, refusal string) {
	if format != configdoc.TOML || len(path) < 3 || path[0].IsIndex || path[0].Key != "repos" || path[1].IsIndex {
		return configedit.Mutation{}, false, ""
	}
	name := path[1].Key
	unset := func(steps ...string) string {
		parts := make([]string, len(steps))
		for i, step := range steps {
			parts[i] = configKeyComponent(step)
		}
		argv := []string{"yolo", "config", "unset", strings.Join(parts, ".")}
		switch choice.Kind {
		case config.EditTargetLocal:
			argv = append(argv, "--local")
		case config.EditTargetFile:
			argv = append(argv, "--file", choice.File)
		}
		return shquote.Join(argv)
	}
	if len(path) == 3 && !path[2].IsIndex && path[2].Key == "repo" {
		return configedit.Mutation{}, false, namedRepoLineUnsetRefusal(workspace, name, data, unset)
	}
	leaf, index := path, -1
	if len(path) == 6 && path[5].IsIndex {
		leaf, index = path[:5], path[5].Index
	}
	if len(leaf) != 5 || leaf[2].IsIndex || leaf[2].Key != "requests" || leaf[3].IsIndex || leaf[4].IsIndex {
		return configedit.Mutation{}, false, ""
	}
	source, capability := leaf[3].Key, leaf[4].Key
	subject := "repos." + name + ".requests." + source + "." + capability
	whole := unset("repos", name, "requests", source, capability)
	remove := configedit.Mutation{Action: configedit.Remove, Path: append([]configdoc.Step(nil), path...)}

	value, present, err := configEditAuthoredValue(data, format, leaf)
	if err != nil {
		return configedit.Mutation{}, false, ""
	}
	if present {
		items, isList := value.([]any)
		switch {
		case index >= 0 && !isList:
			return configedit.Mutation{}, true, fmt.Sprintf("%s is not a list, so it has no item [%d]; nothing was written.\n"+
				"  Remove the whole line:  %s\n", subject, index, whole)
		case index >= len(items) && isList:
			return configedit.Mutation{}, true, fmt.Sprintf("%s holds %d items, so it has no item [%d]; nothing was written.\n"+
				"  Remove the whole line:  %s\n", subject, len(items), index, whole)
		case !isList && !configEditIsScalar(value):
			return configedit.Mutation{}, true, fmt.Sprintf("%s is a table, which no request is; nothing was written.\n"+
				"  Edit that file by hand, then run `yolo config check` in this workspace.\n", subject)
		}
		return remove, true, ""
	}

	if !bareConfigKey.MatchString(name) {
		return configedit.Mutation{}, true, fmt.Sprintf("%q is not a name: a [repos.<name>] table takes letters, digits, - or _; nothing was written.\n"+
			"  For example:  %s\n", name, unset("repos", "infra", "requests", source, capability))
	}
	if _, held, _ := configEditAuthoredValue(data, format, path[:2]); !held {
		return configedit.Mutation{}, true, fmt.Sprintf("that file holds no [repos.%s] table, so no request under that name; nothing was written.\n"+
			"  The repositories it names: %s.\n", name, namedReposIn(data, format))
	}
	brokers, _, err := allowSelectedBrokers()
	if err != nil {
		return configedit.Mutation{}, true, fmt.Sprintf("cannot read what the selected packs declare: %v; nothing was written.\n"+
			"  Run `yolo check` to see which pack is broken.\n", err)
	}
	var sources []string
	for _, decl := range brokers {
		if decl.Brokered.Source != source {
			sources = append(sources, decl.Brokered.Source)
			continue
		}
		declared := declaredCapabilities(decl)
		switch {
		case !slices.Contains(declared, config.CanonicalCapability(source, capability)):
			return configedit.Mutation{}, true, fmt.Sprintf("%s declares no capability %q, and that file holds no such line; nothing was written.\n"+
				"  Declared: %s.\n  For example:  %s\n", source, capability, strings.Join(declared, ", "),
				unset("repos", name, "requests", source, declared[len(declared)-1]))
		case capability == decl.ReadCapability:
			return configedit.Mutation{}, true, fmt.Sprintf("%s %s is not requested by a project; your user config allows it for every project. Nothing was written.\n"+
				"  On the host:  yolo allow %s %s\n", source, capability, source, capability)
		}
		return remove, true, ""
	}
	sort.Strings(sources)
	listed := "none"
	if len(sources) > 0 {
		listed = strings.Join(sources, ", ")
	}
	return configedit.Mutation{}, true, fmt.Sprintf("no selected pack declares a broker named %q, and that file holds no such line; nothing was written.\n"+
		"  The brokers the selected packs declare: %s.\n", source, listed)
}

// namedReposIn lists the names of the `[repos.<name>]` tables data holds, "none" with none.
func namedReposIn(data []byte, format configdoc.Format) string {
	value, _, _ := configEditAuthoredValue(data, format, []configdoc.Step{{Key: "repos"}})
	tables, _ := value.(*jsonx.OrderedMap)
	if tables == nil || tables.Len() == 0 {
		return "none"
	}
	names := append([]string(nil), tables.Keys()...)
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// namedRepoLineUnsetRefusal refuses to unset `repos.<name>.repo` while the workspace still holds a
// request under that name which would be left with no repository: with no repo line a name is the
// clone's remote of that name on the broker's host (config's namedRequestTarget, GW-D76), so the
// unset stands only when every broker with a request has that remote. It is "" when the unset may
// go on. unset spells the command that removes one key from the selected file.
func namedRepoLineUnsetRefusal(workspace, name string, data []byte, unset func(steps ...string) string) string {
	// The effective config holds a request any workspace file writes; when it cannot be read the
	// selected file alone is asked.
	var root *jsonx.OrderedMap
	if cfg, err := config.LoadReadableConfig(workspace, false, func(string) {}); err == nil {
		root = cfg
	} else if doc, parseErr := configdoc.Parse(data, configdoc.TOML); parseErr == nil {
		root = doc.Values
	}
	value, _ := configValueAt(root, "repos", name, "requests")
	requests, _ := value.(*jsonx.OrderedMap)
	if requests == nil {
		return ""
	}
	brokers, _, _ := allowSelectedBrokers()
	var commands []string
	orphaned := false
	for _, source := range requests.Keys() {
		table, _ := requests.Get(source)
		lines, _ := table.(*jsonx.OrderedMap)
		if lines == nil || lines.Len() == 0 {
			continue
		}
		for _, capability := range lines.Keys() {
			commands = append(commands, unset("repos", name, "requests", source, capability))
		}
		if !cloneRemoteNamesRepo(workspace, name, source, brokers) {
			orphaned = true
		}
	}
	if !orphaned {
		return ""
	}
	return fmt.Sprintf("repos.%s still holds requests, and this clone has no remote named %s to name their repository once the repo line is gone; nothing was written.\n"+
		"  Remove each request first:\n    %s\n", name, name, strings.Join(commands, "\n    "))
}

// cloneRemoteNamesRepo reports whether the clone has a remote called name on the host source's
// broker serves, which is the repository a `[repos.<name>]` table with no repo line names.
func cloneRemoteNamesRepo(workspace, name, source string, brokers []config.ReadableBrokerDeclaration) bool {
	for _, decl := range brokers {
		if decl.Brokered.Source != source || decl.Brokered.RemoteHost == brokerscope.AnyRemoteHost {
			continue
		}
		for _, remote := range brokerscope.ReadRemotes(workspace, decl.Brokered.RemoteHost).Remotes {
			if remote.Name == name {
				return true
			}
		}
	}
	return false
}

// isAllowPackSetting reports whether path is `allow.<pack>.<setting>`: exactly three keys, the
// first `allow`, none an index.
func isAllowPackSetting(path []configdoc.Step) bool {
	if len(path) != 3 || path[0].Key != "allow" {
		return false
	}
	for _, step := range path {
		if step.IsIndex || step.Key == "" {
			return false
		}
	}
	return true
}

func configEditAuthoredValue(data []byte, format configdoc.Format, path []configdoc.Step) (any, bool, error) {
	doc, err := configdoc.Parse(data, format)
	if err != nil {
		return nil, false, fmt.Errorf("cannot inspect authored config value: %w", err)
	}
	var value any = doc.Values
	for _, step := range path {
		if step.IsIndex {
			items, ok := value.([]any)
			if !ok || step.Index < 0 || step.Index >= len(items) {
				return nil, false, nil
			}
			value = items[step.Index]
			continue
		}
		object, ok := value.(*jsonx.OrderedMap)
		if !ok {
			return nil, false, nil
		}
		var present bool
		value, present = object.Get(step.Key)
		if !present {
			return nil, false, nil
		}
	}
	return value, true, nil
}

func configEditIsScalar(value any) bool {
	if value == nil {
		return false
	}
	kind := reflect.ValueOf(value).Kind()
	switch kind {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func parseConfigEditValue(raw string, path []configdoc.Step) (any, error) {
	rule, ok := configEditSchemaRule(path, configdoc.TOML)
	if !ok {
		return nil, fmt.Errorf("key has no value type in the readable config schema")
	}
	if rule.Type == config.SchemaTypeString && !looksLikeTOMLString(raw) {
		return raw, nil
	}
	value, err := parseTOMLConfigValue(raw)
	if err != nil {
		// A mixed element (a package name that may also be a table) accepts a bare word as a string.
		// So does a pack's setting (Any here), so `yolo config set allow.aws-auth.profile sso`,
		// the form every advice line names, writes the profile rather than a TOML error.
		if (rule.Type == config.SchemaTypeMixed || (rule.Type == config.SchemaTypeAny && isAllowPackSetting(path))) &&
			!strings.ContainsAny(raw, "\"'[]{}=#, \t\n") {
			return raw, nil
		}
		return nil, err
	}
	if rule.Type == config.SchemaTypeString {
		if _, ok := value.(string); !ok {
			return nil, fmt.Errorf("expected a string; quote it as a TOML string if needed")
		}
	}
	return value, nil
}

func looksLikeTOMLString(raw string) bool {
	return strings.HasPrefix(raw, "\"") || strings.HasPrefix(raw, "'")
}

func parseTOMLConfigValue(raw string) (any, error) {
	doc, err := configdoc.Parse([]byte("value = "+raw+"\n"), configdoc.TOML)
	if err != nil {
		return nil, fmt.Errorf("expected a TOML value: %w; quote strings in your shell as '\"value\"'", err)
	}
	keys := doc.Values.Keys()
	if len(keys) != 1 || keys[0] != "value" {
		return nil, fmt.Errorf("expected one TOML value; additional top-level keys are not accepted")
	}
	value, ok := doc.Values.Get("value")
	if !ok {
		return nil, fmt.Errorf("TOML value was not parsed")
	}
	return value, nil
}

func configEditSchemaRule(path []configdoc.Step, format configdoc.Format) (config.SchemaKey, bool) {
	parts := make([]string, len(path))
	for i, step := range path {
		if step.IsIndex {
			parts[i] = "*"
		} else {
			parts[i] = step.Key
		}
	}
	var rules []config.SchemaKey
	if format == configdoc.TOML {
		rules = config.ReadableSchemaKeys()
	} else {
		rules = config.SchemaKeys()
	}
	bestWildcards := len(parts) + 1
	var selected config.SchemaKey
	for _, candidate := range rules {
		candidateParts := strings.Split(candidate.Path, ".")
		if len(candidateParts) != len(parts) {
			continue
		}
		wildcards, matches := 0, true
		for i, component := range candidateParts {
			if component == "*" {
				wildcards++
				continue
			}
			if component != parts[i] {
				matches = false
				break
			}
		}
		if matches && wildcards < bestWildcards {
			selected = candidate
			bestWildcards = wildcards
		}
	}
	return selected, bestWildcards <= len(parts)
}

func parseConfigEditKey(raw string) ([]configdoc.Step, error) {
	var steps []configdoc.Step
	for i := 0; i < len(raw); {
		if raw[i] == '.' {
			return nil, fmt.Errorf("empty key component")
		}
		if raw[i] == '[' {
			i++
			start := i
			for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
				i++
			}
			if start == i || i >= len(raw) || raw[i] != ']' {
				return nil, fmt.Errorf("array indexes must be non-negative integers in brackets")
			}
			index, err := strconv.Atoi(raw[start:i])
			if err != nil {
				return nil, err
			}
			i++
			steps = append(steps, configdoc.Step{Index: index, IsIndex: true})
		} else {
			component, next, err := parseConfigKeyComponent(raw, i)
			if err != nil {
				return nil, err
			}
			i = next
			steps = append(steps, configdoc.Step{Key: component})
		}
		if i == len(raw) {
			break
		}
		if raw[i] == '.' {
			i++
			if i == len(raw) {
				return nil, fmt.Errorf("empty key component")
			}
			continue
		}
		if raw[i] != '[' {
			return nil, fmt.Errorf("expected dot or array index after byte %d", i)
		}
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("key is empty")
	}
	return steps, nil
}

func parseConfigKeyComponent(raw string, start int) (string, int, error) {
	if raw[start] == '"' {
		for i := start + 1; i < len(raw); i++ {
			if raw[i] == '\\' {
				i++
				continue
			}
			if raw[i] == '"' {
				value, err := strconv.Unquote(raw[start : i+1])
				return value, i + 1, err
			}
		}
		return "", start, fmt.Errorf("unterminated quoted key component")
	}
	if raw[start] == '\'' {
		end := strings.IndexByte(raw[start+1:], '\'')
		if end < 0 {
			return "", start, fmt.Errorf("unterminated literal key component")
		}
		end += start + 1
		return raw[start+1 : end], end + 1, nil
	}
	end := start
	for end < len(raw) && raw[end] != '.' && raw[end] != '[' {
		if raw[end] == ']' || raw[end] == ' ' || raw[end] == '\t' || raw[end] == '\n' {
			return "", start, fmt.Errorf("invalid byte in unquoted key component")
		}
		end++
	}
	if end == start {
		return "", start, fmt.Errorf("empty key component")
	}
	return raw[start:end], end, nil
}

// configEditRefusal words a target-resolution failure. A config the graph cannot read (a value of
// the wrong shape, such as a scalar where a table is needed) gets its next step: the edit verbs
// cannot repair a file they cannot read.
func configEditRefusal(err error) string {
	msg := fmt.Sprintf("yolo config: nothing was written. %v", err)
	if strings.Contains(err.Error(), "read config graph for edit target") {
		msg += ". Fix the value named above in that file by hand, run `yolo check`, then run the command again"
	}
	return msg + "\n"
}
