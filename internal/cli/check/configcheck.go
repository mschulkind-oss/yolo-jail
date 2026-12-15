package check

// configcheck.go is `yolo config check`: docs/reference/config/validation.md.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// ConfigCheck validates the readable user and workspace configuration without entering the
// machine-readiness Check pipeline. It intentionally does not call Check: that pipeline ensures
// storage and probes runtimes, Nix, binaries, services and the image.
func ConfigCheck(opts Options) int {
	if opts.Workspace == "" {
		if wd, err := os.Getwd(); err == nil {
			opts.Workspace = wd
		} else {
			opts.Workspace = "."
		}
	}
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.PathExists == nil {
		opts.PathExists = func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		}
	}
	if opts.Writable == nil {
		opts.Writable = writableReal
	}
	isTTYStdout := opts.IsTTYStdout
	if isTTYStdout == nil {
		isTTYStdout = func() bool { return tty.IsTerminalFile(os.Stdout) }
	}
	color := tty.Color(opts.Getenv, opts.Color, isTTYStdout())
	r := newReporter(outfmt.Sink(opts.Stdout, opts.Format), color && !outfmt.IsJSON(opts.Format))
	r.mode = "config"
	r.scope = "user+workspace"
	r.sectionHeader("Config Check")
	r.blank()

	// Reuse the broad check's source-reading and provenance path. This only reads config and
	// emits disclosure; machine probes remain below the separate Check entrypoint.
	userConfig, workspaceConfig, src, parseFailed := opts.sectionConfigFilesWithStrictness(r, opts.Workspace, true)
	if parseFailed {
		r.setScopeNotReached([]string{"merged config semantics", "selected-pack declarations and cross-pack checks"})
		r.sectionHeader("Scope")
		r.setScopeNotChecked(configCheckScopeEntries(opts.inJail()))
		r.renderScopeNotChecked()
		r.blank()
		return finishConfigCheck(opts, r)
	}
	merged := mergeScopes(userConfig, workspaceConfig, src, opts.Workspace)
	selection, _, packErr := config.UserScopeSelectedPackResolution()
	var resolver config.LoopholeResolver
	if packErr == nil {
		// Keep validating declarations that were readable. An unavailable sibling is reported
		// below as partial coverage; it must not turn known module settings into unknown names.
		resolver = config.SelectedPackLoopholeResolver(selection.Packs())
	}
	validationOptions := config.ValidationOptions{SkipLocalCloneGit: true, SkipHostPathFacts: opts.inJail()}
	errors, warnings := config.ValidateConfigWithOptions(merged, opts.Workspace, resolver, validationOptions)
	warnings = append(warnings, workspaceEmptyListResetWarnings(userConfig, workspaceConfig, src.orNone().workspace)...)
	warnings = append(warnings, config.RedundantCallRootWarnings(workspaceConfig, src.orNone().workspace, resolver)...)
	if choice, setupErr := opts.checkSetup(merged); setupErr == nil {
		warnings = append(warnings, seatbeltContainerCtxEnvWarnings(opts.Workspace, merged, choice, r.configWarn)...)
	}
	if source := src.orNone().merged; source != nil {
		errors = source.Annotate(errors)
		warnings = source.Annotate(warnings)
	}
	if packErr == nil && selection.Complete() {
		modelGapWarnings, modelGapErr := config.ReadableModelGapWarnings(
			merged, userConfig, workspaceConfig, src.orNone().user, src.orNone().workspace, selection.Packs(),
		)
		if modelGapErr != nil {
			if len(errors) == 0 {
				errors = append(errors, modelGapErr.Error())
			}
		} else {
			warnings = append(warnings, modelGapWarnings...)
		}
	}
	launch := &config.CapabilityLaunch{
		Packs: func() ([]*packload.Pack, bool) { return selection.Packs(), selection.Complete() },
		ProfileSets: func(packs []*packload.Pack) map[string][]string {
			return packload.ProfileSets(config.ConfigProfileSets(merged, packs))
		},
	}
	capErrors, capWarnings := capabilityGap(merged, opts.Getenv(allowUnmetCapabilitiesEnv), launch)
	errors = append(errors, capErrors...)
	warnings = append(warnings, capWarnings...)
	errors = append(errors, profileDeclarationGap(merged, selection.Packs(), selection.Complete(),
		func(selected []*packload.Pack) (map[string]packload.UserProfile, error) {
			return config.LoadSelectableProfiles(nil, merged, selected)
		}, func() []*packload.Pack { return selection.Packs() })...)
	collisionFindings := selectedPackCollisionFindings(selection.Packs())
	suppressedUser := 0
	if opts.SummarizeUserWarnings {
		suppressedUser = len(src.orNone().userNotices)
		var suppressedMerged int
		warnings, suppressedMerged = filterUserConfigWarnings(warnings, src.orNone().user, src.orNone().workspace)
		suppressedUser += suppressedMerged
	}
	r.sectionHeader("Merged Configuration")
	for _, msg := range warnings {
		r.warn(termsafe.VisibleLines(msg), configNote(msg, opts.Workspace, configRecheck(r.mode)))
	}
	if suppressedUser > 0 {
		noun := "warnings"
		if suppressedUser == 1 {
			noun = "warning"
		}
		r.note(fmt.Sprintf("%d unrelated personal.toml %s suppressed (run `yolo config check` to inspect).", suppressedUser, noun))
	}
	for _, msg := range errors {
		r.fail(termsafe.VisibleLines(msg), configNote(msg, opts.Workspace, configRecheck(r.mode)))
	}
	if !opts.inJail() {
		for _, source := range config.SourcesNamingNever(userConfig) {
			for _, launch := range brokersIgnoringNeverSeam(source) {
				r.fail("allow."+source+".never is not seen by the running "+source+" broker (launch "+termsafe.Visible(launch)+"): it was started by a yolo that predates never, so the jail would keep running what the line forbids",
					"stop the jail with `yolo stop`, then launch it again so its broker reads never")
			}
		}
	}
	inheritFailed := false
	if len(errors) == 0 {
		inheritFailed = opts.reportInheritedScope(r, opts.Workspace, "")
	}
	if len(errors) == 0 && !inheritFailed && len(collisionFindings) == 0 {
		if r.warned > 0 {
			noun := "warnings"
			if r.warned == 1 {
				noun = "warning"
			}
			r.ok(fmt.Sprintf("Merged config is semantically valid (with %d %s)", r.warned, noun))
		} else {
			r.ok("Merged config is semantically valid")
		}
	}
	r.sectionHeader("Selected Packs")
	for _, finding := range collisionFindings {
		r.fail(finding.message, finding.note)
	}
	configPackCoverage(r, selection, packErr)
	// A `local` clone is read by git, read-only and without the network; a jail's snapshot names host paths
	// this process cannot see.
	if packErr == nil && !opts.inJail() {
		if entries, err := config.LoadPacksForWorkspace(opts.Workspace, r.configWarn); err == nil {
			reportLocalClones(r, entries)
		}
	}

	r.sectionHeader("Scope")
	r.setScopeNotChecked(configCheckScopeEntries(opts.inJail()))
	r.renderScopeNotChecked()
	r.blank()
	return finishConfigCheck(opts, r)
}

// brokersIgnoringNeverSeam names the launches of the running brokers of source that predate `never`.
// A seam so the finding is tested without a live broker.
var brokersIgnoringNeverSeam = func(source string) []string {
	files, err := brokerscope.EveryLiveFile(context.Background(), source)
	if err != nil {
		return nil
	}
	return callbrokerinput.BrokersIgnoringNever(files)
}

func finishConfigCheck(opts Options, r *reporter) int {
	r.sectionHeader("Summary")
	var parts []string
	if r.passed > 0 || r.failed == 0 {
		parts = append(parts, r.styledCount(r.passed, "passed", ansiGreen))
	}
	if r.failed > 0 {
		parts = append(parts, r.styledCount(r.failed, "failed", ansiRed))
	}
	if r.warned > 0 {
		parts = append(parts, r.styledCount(r.warned, "warnings", ansiYellow))
	}
	if r.skipped > 0 {
		parts = append(parts, r.styledCount(r.skipped, "pack checks skipped", ansiDimBadge))
	}
	r.line("  " + strings.Join(parts, ", "))
	r.blank()
	rc := 0
	if r.failed > 0 {
		rc = 1
	}
	return finish(opts.Stdout, opts.Stderr, opts.Format, r, rc)
}

func filterUserConfigWarnings(warnings []string, userSrc, wsSrc *config.Sources) (kept []string, suppressed int) {
	wsLabels := make(map[string]bool)
	for _, label := range wsSrc.FileLabels() {
		wsLabels[label] = true
	}
	var userLabels []string
	for _, label := range userSrc.FileLabels() {
		if !wsLabels[label] && filepath.Base(label) == "personal.toml" {
			userLabels = append(userLabels, label)
		}
	}
	for _, msg := range warnings {
		if warningMatchesAnyLabel(msg, userLabels) || strings.Contains(msg, "personal.toml:") {
			suppressed++
			continue
		}
		kept = append(kept, msg)
	}
	return kept, suppressed
}

func warningMatchesAnyLabel(msg string, labels []string) bool {
	for _, label := range labels {
		if strings.HasPrefix(msg, label+":") || strings.Contains(msg, " "+label+":") || strings.Contains(msg, label+" on the host") {
			return true
		}
	}
	return false
}

// seatbeltContainerCtxEnvWarnings warns when an env value resolved for a Seatbelt setup
// names /ctx (paths.ContainerContextDir), which does not exist on Seatbelt; $YOLO_CONTEXT_DIR
// is the portable spelling expanded on both containers and Seatbelt.
func seatbeltContainerCtxEnvWarnings(workspace string, merged *jsonx.OrderedMap, choice config.SetupChoice, warn config.Warn) []string {
	if choice.Setup.Confinement != setup.ConfinementSeatbelt {
		return nil
	}
	hydrated := config.ResolveEnvForSetup(workspace, merged, choice.Setup, warn)
	vals := hydrated.Values()
	var warnings []string
	for _, k := range vals.Keys() {
		v, _ := vals.Get(k)
		s, ok := v.(string)
		if !ok || (s != paths.ContainerContextDir && !strings.HasPrefix(s, paths.ContainerContextDir+"/")) {
			continue
		}
		prefix := "env." + k
		if places := hydrated.Places(k); len(places) > 0 && places[len(places)-1].Key != "" {
			prefix = "config." + places[len(places)-1].Key + "." + k
		}
		portable := "$" + paths.ContextDirEnv + strings.TrimPrefix(s, paths.ContainerContextDir)
		warnings = append(warnings, fmt.Sprintf(
			"%s: value %q names %s, which does not exist on Seatbelt setup %s; use %q instead (or override it under [env.for.%s.set])",
			prefix, s, paths.ContainerContextDir, choice.Setup.Name, portable, choice.Setup.Name))
	}
	return warnings
}

// configPackCoverage reports only gaps that prevent reading selected fetched-pack declarations.
// A readable malformed declaration remains a FAIL; it is never downgraded to skipped coverage.
func configPackCoverage(r *reporter, selection config.PackSelection, loadErr error) {
	if loadErr != nil {
		return // ValidateConfig reports malformed/unreadable user configuration.
	}
	for _, unresolved := range selection.Unresolved {
		name := unresolved.Entry.Name
		if errors.Is(unresolved.Err, config.ErrPackUnverifiableInJail) {
			r.skip("Selected pack "+name+" declaration checks skipped", unresolved.Err.Error())
			continue
		}
		if errors.Is(unresolved.Err, packsrc.ErrNotFetched) ||
			errors.Is(unresolved.Err, packsrc.ErrNotCheckedOut) ||
			errors.Is(unresolved.Err, packsrc.ErrRevisionMissing) ||
			errors.Is(unresolved.Err, packsrc.ErrGitUnavailable) ||
			errors.Is(unresolved.Err, packsrc.ErrDefaultRefUnavailable) {
			note := unresolved.Err.Error()
			if errors.Is(unresolved.Err, packsrc.ErrGitUnavailable) {
				note += "; install or repair Git, then rerun `yolo config check`"
			} else {
				note += "; run `yolo pack install` to fetch or check out the selected pack, then rerun `yolo config check`"
			}
			r.skip("Selected pack "+name+" declaration checks skipped", note)
			continue
		}
		r.fail("Selected pack "+name+" declarations could not be validated", unresolved.Err.Error())
	}
	if selection.ClosureErr != nil {
		r.fail("Selected pack closure could not be validated", selection.ClosureErr.Error())
	}
}

func configCheckScopeEntries(inJail bool) []ScopeEntry {
	entries := []ScopeEntry{
		{Area: "Runtime availability and executable resolution", Reason: "machine readiness is outside config validation", Verb: "yolo check"},
		{Area: "Nix", Reason: "machine readiness is outside config validation", Verb: "yolo check"},
		{Area: "Image, services, and loophole liveness", Reason: "machine readiness is outside config validation", Verb: "yolo check"},
		{Area: "Entrypoint dry-run", Reason: "it renders more than the selected declarations", Verb: "yolo check"},
		{Area: "Config-change approval", Reason: "approval is separate from validation", Verb: "yolo check --accept-config-changes"},
		{Area: "Local-clone repository status", Reason: "Git outside an existing fetched-pack store is not run by config validation", Verb: "yolo check"},
		{Area: "Disk inventory and reclaim", Reason: "not part of config validation", Verb: "yolo stores / yolo prune"},
	}
	if inJail {
		entries = append(entries, ScopeEntry{Area: "Host paths and mounts", Reason: "this is a generated snapshot; host facts are unverified", Verb: "run `yolo config check` on the host"})
	}
	return entries
}

// ConfigCheckHelp is the public help text for the config-only command.
func ConfigCheckHelp(out io.Writer) {
	fmt.Fprintln(out, `Usage: yolo config check [--json | --format json]

Validate the readable user and workspace configuration. This is not a machine-readiness check;
use 'yolo check' for runtime, Nix, service, and image readiness.

Flags:
  --json                   Render the same findings as JSON.
  --format json            Render the same findings as JSON.
  --help, -h               Show this help.`)
}
