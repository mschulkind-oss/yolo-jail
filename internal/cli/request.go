package cli

// request.go is `yolo request`, the named verb for a project's broker request
// (docs/reference/config/editing.md#the-commands; the `requests` section is docs/reference/config/user-config.md#what-a-jail-may-do-with-your-logins, RC-D12 and
// RC-D13). It writes the project file, which is the agent's to edit, so it runs in a jail too;
// then it runs `yolo check` and names `yolo config apply`, the host step that approves it.
// A request outside the user's ceiling is reported and skipped, never refused: the project
// file is shared, and the ceiling is each person's own.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

const requestUsage = `usage: yolo request <source> <capability> [resource] [--local] [--dry-run]
       yolo request github <table>.<cell> [--ask] [--local]
       yolo request <pack> <kind> [value...] [--local] [--dry-run]

Ask, in this project's config, for a host feature this project needs, such as pushing a
branch or opening PRs. yolo then runs ` + "`yolo check`" + `. The human approves the request on the
host with ` + "`yolo config apply`" + `. If your user config does not let projects ask for that
feature, yolo says so and the project runs without it.

Examples:
  yolo request git push main            a branch the jail may push (--local: this workspace's local
                                       file, not the project file; every form but working-set takes it)
  yolo request git new_branches         the jail may create branches
  yolo request github create_pr
  yolo request github working_set.merge_prs   a GitHub write cell: it runs unasked here (--ask: it asks;
                                       --local: this workspace's local file, not the project file)
  yolo request repos.infra.github all.comment_issues --ask   the same, on the repository named infra
  yolo request github working-set 70   ask for an item to join the working set (a broker request; the
                                       user answers it with yolo approve r-<id>)
  yolo request github runs nightly.yml  a workflow the jail may run and re-run on the default branch,
                                       and cancel any run
  yolo request github approve_runs 'github-actions[bot]'  an actor whose held runs the jail may approve
  yolo request repos infra github.com/acme/infra   name a repository for this project (--local: this
                                       workspace's local file, not the project file)
  yolo request repos.infra.github runs deploy.yml  the same request, on the repository named infra
  yolo request repos infra github.com/acme/other  a repository beyond this one's own remotes
  yolo request journal read             the jail may read your user journal
  yolo request aws read s3://my-bucket/  add an S3 bucket to this workspace's call_roots.aws
  yolo request host-processes view postgres redis-server  the host processes the jail may see`

func runRequest(args []string) int {
	rest := args
	if len(rest) > 0 {
		rest = rest[1:]
	}
	return requestRunW(rest, os.Stdout, os.Stderr)
}

func requestRunW(args []string, out, errw io.Writer) int {
	return requestRunIn("", args, out, errw)
}

// requestRunIn is the verb against a named workspace; "" is the one the verb resolves from where
// it runs.
func requestRunIn(workspace string, args []string, out, errw io.Writer) int {
	dryRun, local, ask := false, false, false
	var positionals []string
	for _, a := range args {
		switch {
		case isHelpToken(a):
			fmt.Fprintln(out, requestUsage)
			return 0
		case a == "--dry-run":
			dryRun = true
		case a == "--local":
			local = true
		case a == "--ask":
			ask = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo request: unknown flag %q\n\n%s\n", a, requestUsage)
			return 2
		default:
			positionals = append(positionals, a)
		}
	}
	if len(positionals) < 2 {
		fmt.Fprintln(errw, requestUsage)
		return 2
	}
	// The hand-over request files a broker request; it writes no config (GW-D82).
	if positionals[0] == "github" && positionals[1] == "working-set" {
		if local || ask {
			flag := "--local"
			if ask {
				flag = "--ask"
			}
			fmt.Fprintf(errw, "yolo request: github working-set writes no config file, so %s does not apply.\n"+
				"  Run it without --local or --ask:  yolo request github working-set <item>\n", flag)
			return 2
		}
		return requestWorkingSet(positionals[2:], dryRun, out, errw)
	}
	if positionals[0] == "auth_services" {
		return requestAuthServicesRun(workspace, positionals[1:], local, dryRun, out, errw)
	}
	if positionals[0] == "mcp_servers" {
		return requestMCPServersRun(workspace, positionals[1:], local, dryRun, out, errw)
	}
	if positionals[0] == "artifacts" {
		return requestArtifactsRun(workspace, positionals[1:], local, dryRun, out, errw)
	}
	// `repos` is the repository form, read ahead of every source and pack (GW-D77).
	if isReposWord(positionals[0]) {
		return requestReposRun(workspace, positionals, local, ask, dryRun, out, errw)
	}
	source, capability := positionals[0], positionals[1]
	// A former spelling (`dispatch_workflows`) requests the capability that replaced it.
	capability = config.CanonicalCapability(source, capability)

	brokers, packSettings, err := allowSelectedBrokers()
	if err != nil {
		fmt.Fprintf(errw, "yolo request: yolo could not read what your selected packs declare (%v).\n"+
			"  Run `yolo check` to see which pack is broken.\n", err)
		return 1
	}
	// A cell path (GW-D46): `<table>.<cell>`, written under requests.<source>, with --ask and --local.
	for _, b := range brokers {
		if b.Brokered.Source == source {
			if _, _, ok := brokerCellPath(b, capability); ok {
				if len(positionals) != 2 {
					fmt.Fprintln(errw, requestUsage)
					return 2
				}
				return requestCell(workspace, "", source, b, capability, ask, local, dryRun, out, errw)
			}
			break
		}
	}
	// A call-broker write cell path: `<table>.<cell>`, e.g. `all.ec2_mutate`.
	cbDecl, hasCallBroker := findSelectedCallBroker(source, packSettings)
	if hasCallBroker {
		if table, cell, ok := callBrokerWriteCellPath(cbDecl.CallBroker, capability); ok {
			if len(positionals) != 2 {
				fmt.Fprintln(errw, requestUsage)
				return 2
			}
			return requestCallBrokerCell(workspace, cbDecl.CallBroker, source, table, cell, ask, local, dryRun, out, errw)
		}
	}
	if ask {
		fmt.Fprintf(errw, "yolo request: --ask applies to a GitHub cell only, such as working_set.merge_prs.\n\n%s\n", requestUsage)
		return 2
	}
	if len(positionals) == 3 {
		if hasCallBroker {
			return requestCallBrokerRoot(workspace, cbDecl, source, capability, positionals[2], local, dryRun, out, errw)
		}
	}
	if grants, ok := findGrantDeclaringPack(source, packSettings); ok {
		var cells []string
		if hasCallBroker {
			cells = callBrokerWriteCellTokens(cbDecl.CallBroker)
		}
		return requestLoopholeKind(workspace, grants, cells, capability, positionals[2:], local, dryRun, out, errw)
	}
	if len(positionals) > 3 {
		fmt.Fprintln(errw, requestUsage)
		return 2
	}
	resource := ""
	if len(positionals) == 3 {
		resource = positionals[2]
	}
	decl, rc := findDeclaredBroker("request", source, brokers, packSettings, errw)
	if rc != 0 {
		return rc
	}
	key := "requests." + configKeyComponent(source) + "." + configKeyComponent(capability)

	var verb, value string
	if capability == "repos" {
		if decl.Brokered.RemoteHost == brokerscope.AnyRemoteHost {
			fmt.Fprintf(errw, "yolo request: %s reaches this workspace's own remotes on any host, so it takes no repository list.\n"+
				"  Add the remote to the workspace instead (git remote add <name> <url>), then run `yolo check`.\n", source)
			return 1
		}
		// The repository form is retired (GW-D75): a repository is its own [repos.<name>] table.
		repo := "OWNER/REPO"
		if brokerscope.ValidRepo(resource) {
			repo = resource
		}
		fmt.Fprintf(errw, "yolo request: %s repos is retired, because a repository is a named table now. Declare it with:\n"+
			"  yolo request repos <alias> %s/%s\n", source, decl.Brokered.RemoteHost, repo)
		return 1
	}
	var refusal string
	verb, value, refusal = requestCapabilityEdit(decl, source, capability, resource)
	if refusal != "" {
		fmt.Fprint(errw, refusal)
		return 1
	}

	if workspace == "" {
		workspace = configEditWorkspace()
	}
	if !dryRun {
		if done, code := requestReportStanding(workspace, source, capability, requestGrantKind(decl, capability), value, key, out); done {
			return code
		}
	}
	rc = requestWriteEdit(workspace, key, verb, value, localChoice(local), dryRun, out, errw)
	if dryRun {
		return rc
	}
	if rc != 0 && !requestWritten(workspace, []string{"requests", source, capability}, value) {
		return rc
	}

	skipped := capability != "repos" && !requestWithinCeiling(workspace, source, capability)
	side := jailhistory.SideHost
	if config.InJail() {
		side = jailhistory.SideJail
	}
	var vals []string
	if value != "" {
		vals = []string{value}
	}
	jailhistory.AppendBestEffort(workspace, jailhistory.Event{
		Launch:     jailhistory.LaunchIDFromEnv(),
		By:         side,
		Kind:       jailhistory.KindConfigRequested,
		Source:     source,
		Capability: capability,
		Key:        key,
		Values:     vals,
	})
	if skipped {
		reportRequestSkipped(out, source, capability, requestDescription(capability, value))
		jailhistory.AppendBestEffort(workspace, jailhistory.Event{
			Launch:     jailhistory.LaunchIDFromEnv(),
			By:         side,
			Kind:       jailhistory.KindConfigRequestSkipped,
			Source:     source,
			Capability: capability,
			Values:     vals,
			Next:       "yolo allow " + source + " on_request " + capability,
		})
	}
	fmt.Fprintln(out, requestApprovalLine(skipped))
	return rc
}

// requestCapabilityEdit is the edit a request for capability and resource makes on the broker decl:
// verb "add" with the value appended, or "set" with "true" for a yes/no request. Otherwise refusal
// is what to print, naming the request by subject (`github`, or `repos.infra.github`).
func requestCapabilityEdit(decl config.ReadableBrokerDeclaration, subject, capability, resource string) (verb, value, refusal string) {
	source := decl.Brokered.Source
	cmd := "yolo request " + subject
	declared := declaredCapabilities(decl)
	switch {
	case !slices.Contains(declared, capability):
		hint := ""
		if subject == source {
			hint = ", and repos for a repository"
		}
		return "", "", fmt.Sprintf("yolo request: %s declares no capability %q. Declared: %s%s%s.\n"+
			"  For example:  %s %s\n", subject, capability, strings.Join(declared, ", "), cellDeclaredNote(decl), hint, cmd, declared[len(declared)-1])
	case capability == decl.ReadCapability:
		// The readable schema has no requests.<source>.<read capability> key: the read is the
		// user's to allow for every project, so the step is the user's verb, on the host.
		return "", "", fmt.Sprintf("yolo request: %s %s is not requested by a project; your user config allows it for every project.\n"+
			"  On the host:  yolo allow %s %s\n", subject, capability, source, capability)
	case requestGrantKind(decl, capability) == brokerscope.KindRuns:
		if resource == "" || !brokerscope.ValidGrantWorkflow(resource) {
			return "", "", fmt.Sprintf("yolo request: %s %s takes one workflow file name, such as nightly.yml, or * for every workflow; got %q.\n"+
				"  For example:  %s %s nightly.yml\n", subject, capability, resource, cmd, capability)
		}
		return "add", resource, ""
	case requestGrantKind(decl, capability) == brokerscope.KindApproveRun,
		requestGrantKind(decl, capability) == brokerscope.KindApproveForkRuns:
		if resource == "" || !brokerscope.ValidGrantActor(resource) {
			return "", "", fmt.Sprintf("yolo request: %s %s takes one GitHub login, such as 'github-actions[bot]', or * for every actor; got %q.\n"+
				"  For example:  %s %s 'github-actions[bot]'\n", subject, capability, resource, cmd, capability)
		}
		return "add", resource, ""
	case requestGrantKind(decl, capability) == brokerscope.KindReleases:
		if resource == "" || !brokerscope.ValidGrantRelease(resource) {
			return "", "", fmt.Sprintf("yolo request: %s %s takes \"draft\" or \"publish\"; got %q.\n"+
				"  For example:  %s %s draft\n", subject, capability, resource, cmd, capability)
		}
		return "add", resource, ""
	case requestGrantKind(decl, capability) == brokerscope.KindProjects:
		if resource == "" || !brokerscope.ValidGrantProject(resource) {
			return "", "", fmt.Sprintf("yolo request: %s %s takes one project board <owner>/<number>, such as acme/5; got %q.\n"+
				"  For example:  %s %s acme/5\n", subject, capability, resource, cmd, capability)
		}
		return "add", resource, ""
	case requestGrantKind(decl, capability) == brokerscope.KindDispatchRefs || requestTakesRef(decl, capability):
		if resource == "" || !brokerscope.ValidGrantRefPattern(resource) {
			return "", "", fmt.Sprintf("yolo request: %s %s takes one ref name git accepts, such as main or patch/*; got %q.\n"+
				"  For example:  %s %s main\n", subject, capability, resource, cmd, capability)
		}
		return "add", resource, ""
	default:
		if resource != "" {
			return "", "", fmt.Sprintf("yolo request: %s %s is a yes/no request and takes no %q.\n"+
				"  Run:  %s %s\n", subject, capability, resource, cmd, capability)
		}
		return "set", "true", ""
	}
}

func requestNamedVerbEditUnless(workspace, key string, action configedit.Action, value any, choice config.EditTargetChoice, dryRun bool, out, errw io.Writer) int {
	return namedVerbEditSeededWithOptions(requestConvertFirst, workspace, key, action, value, nil, nil, choice, dryRun,
		configEditOptions{postWriteCheck: !dryRun, summarizeUserWarnings: true, offerGitExclude: true}, out, errw)
}

// requestWriteEdit writes one request into the file choice selects: an append to the list at key,
// or the yes/no set to true.
func requestWriteEdit(workspace, key, verb, value string, choice config.EditTargetChoice, dryRun bool, out, errw io.Writer) int {
	if verb == "add" {
		return requestNamedVerbEditUnless(workspace, key, configedit.Append, value, choice, dryRun, out, errw)
	}
	return requestNamedVerbEditUnless(workspace, key, configedit.Set, true, choice, dryRun, out, errw)
}

// requestApprovalLine is the host step after a written request. Approving the project's change
// alone does not turn on a capability the user config does not allow, so a skipped request names
// the allow command, which offers the approval itself when the human runs it in this workspace.
func requestApprovalLine(skipped bool) string {
	if skipped {
		return "Approving this project's change with `yolo config apply` does not turn it on until it is allowed. " +
			"Run in this workspace on the host, the `yolo allow` command above allows it and then offers the change for approval."
	}
	return "To approve it, the human runs `yolo config apply` on the host, in this workspace, and answers y."
}

// reportRequestSkipped says a written request is outside what the user config allows, so the project runs
// without it, and names the command that allows it.
func reportRequestSkipped(out io.Writer, source, capability, description string) {
	allowArgv := []string{"yolo", "allow", source, "on_request", capability}
	fmt.Fprintf(out, "This project requests %s %s, but your user config does not allow %s on request, "+
		"so this project runs without it.\n  To allow it for every project you work on (in your config, not this file):\n    %s\n",
		source, description, capability, strings.Join(allowArgv, " "))
	if config.InJail() {
		// An allow is the human's own answer: never a `yolo host-run` line.
		fmt.Fprintln(out, "  (From this jail: the human runs it directly in a host terminal, not through `yolo host-run`.)")
	}
}

// requestLoopholeKind writes a grant-declaring pack's request (docs/reference/loophole-grants.md
// §4.2) in the shape config.ResolveLoopholeGrants reads: `<kind> = true` for a plain kind, the
// values appended to `<kind> = [...]` for a valued one. Then, as for a broker, it reports a request
// outside the ceiling and names the host step.
func requestLoopholeKind(workspace string, decl config.LoopholeGrantDeclaration, callBrokerCells []string, kind string, values []string,
	local, dryRun bool, out, errw io.Writer) int {
	g, ok := loopholeGrantKind(decl, kind)
	if !ok {
		example := decl.Grants[0]
		exampleArgs := example.Kind
		if example.Valued {
			exampleArgs += " <" + loopholeValueNoun(example) + ">"
		}
		note := ""
		if len(callBrokerCells) > 0 {
			note = "; call-broker cells: " + strings.Join(callBrokerCells, ", ")
		}
		fmt.Fprintf(errw, "yolo request: %s declares no grant kind %q. Declared: %s%s.\n  For example:  yolo request %s %s\n",
			decl.Pack, kind, strings.Join(loopholeGrantKindNames(decl), ", "), note, decl.Pack, exampleArgs)
		return 1
	}
	if !g.Valued && len(values) > 0 {
		fmt.Fprintf(errw, "yolo request: %s %s is a yes/no request and takes no %q.\n  Run:  yolo request %s %s\n",
			decl.Pack, kind, strings.Join(values, " "), decl.Pack, kind)
		return 1
	}
	if g.Valued && (len(values) == 0 || slices.Contains(values, "")) {
		fmt.Fprintf(errw, "yolo request: %s %s carries %s; name at least one, none empty.\n"+
			"  For example:  yolo request %s %s <%s>\n",
			decl.Pack, kind, loopholeValueNoun(g), decl.Pack, kind, loopholeValueNoun(g))
		return 1
	}
	if g.Valued {
		if err := loopholedecl.ValidateGrantValues(g, values); err != nil {
			fmt.Fprintf(errw, "yolo request: %s %s: %v\n  For example:  yolo request %s %s <%s>\n",
				decl.Pack, kind, err, decl.Pack, kind, loopholeValueNoun(g))
			return 1
		}
	}

	if workspace == "" {
		workspace = configEditWorkspace()
	}
	key := "requests." + configKeyComponent(decl.Pack) + "." + configKeyComponent(kind)
	var rc int
	if g.Valued {
		rc = requestAppendValues(workspace, key, values, localChoice(local), dryRun, out, errw)
	} else {
		rc = requestNamedVerbEditUnless(workspace, key, configedit.Set, true,
			localChoice(local), dryRun, out, errw)
	}
	if dryRun {
		return rc
	}
	if rc != 0 && !loopholeRequestWritten(workspace, decl.Pack, kind, g.Valued, values) {
		return rc
	}
	// The gate's own reading (config.LoopholeRequestAdmitted: the legacy projection and a legacy
	// user config's admission, LC-D14, included), so the verb and the gate cannot disagree.
	if !config.LoopholeRequestAdmitted(workspace, decl, kind) {
		description := kind
		if g.Valued {
			description += " " + strings.Join(values, ", ")
		}
		reportRequestSkipped(out, decl.Pack, kind, description)
		fmt.Fprintln(out, requestApprovalLine(true))
		return rc
	}
	fmt.Fprintln(out, requestApprovalLine(false))
	return rc
}

// localChoice is the edit target of a request: the workspace's local file with --local, else the
// project file.
func localChoice(local bool) config.EditTargetChoice {
	if local {
		return config.EditTargetChoice{Kind: config.EditTargetLocal}
	}
	return config.EditTargetChoice{Kind: config.EditTargetProject}
}

// requestAppendValues adds values to the project's list at key: the whole list in one edit when the
// file has none yet, each value appended (a value already listed is no change) when it has, then
// one post-write check.
func requestAppendValues(workspace, key string, values []string, project config.EditTargetChoice, dryRun bool, out, errw io.Writer) int {
	path, err := parseConfigEditKey(key)
	if err != nil {
		fmt.Fprintf(errw, "yolo request: invalid key: %v. Run `yolo config-ref` to list the keys.\n", err)
		return 2
	}
	first := configedit.Mutation{Action: configedit.Append, Path: path, Value: values[0]}
	target, err := configedit.ResolveTarget(workspace, first, project)
	if err != nil {
		fmt.Fprint(errw, configEditRefusal(err))
		return 1
	}
	if msg := requestConvertFirst(target); msg != "" {
		fmt.Fprintln(errw, msg)
		return 1
	}
	if !configEditPathPresent(target.ExpectedBytes(), target.Format, target.AuthoredPath()) {
		var list []any
		for _, v := range values {
			if !slices.Contains(list, any(v)) {
				list = append(list, v)
			}
		}
		added := configedit.Mutation{Action: configedit.Add, Path: path, Value: list}
		resolved, err := configedit.ResolveTarget(workspace, added, project)
		if err != nil {
			fmt.Fprint(errw, configEditRefusal(err))
			return 1
		}
		return applyConfigEditWithOptions(workspace, resolved, added, dryRun, out, errw, configEditOptions{
			postWriteCheck:        !dryRun,
			summarizeUserWarnings: true,
			offerGitExclude:       true,
		})
	}
	for _, v := range values {
		m := configedit.Mutation{Action: configedit.Append, Path: path, Value: v}
		resolved, err := configedit.ResolveTarget(workspace, m, project)
		if err != nil {
			fmt.Fprint(errw, configEditRefusal(err))
			return 1
		}
		if rc := applyConfigEditWithOptions(workspace, resolved, m, dryRun, out, errw, configEditOptions{
			summarizeUserWarnings: true,
			offerGitExclude:       true,
		}); rc != 0 {
			return rc
		}
	}
	if dryRun {
		return 0
	}
	if rc := runRequestPostWriteCheck(workspace, out, errw); rc != 0 {
		fmt.Fprintln(errw, "yolo wrote the config file, but `yolo check` found problems in it. Fix what the check reports above before you launch.")
		return rc
	}
	return 0
}

// loopholeRequestWritten reports whether the request is in the effective config after a post-write
// check that did not pass: the file was written, so the verb still says what follows.
func loopholeRequestWritten(workspace, pack, kind string, valued bool, values []string) bool {
	cfg, err := config.LoadReadableConfig(workspace, false, func(string) {})
	if err != nil {
		return false
	}
	got, ok := configValueAt(cfg, "requests", pack, kind)
	if !ok {
		return false
	}
	if !valued {
		return got == true
	}
	items, isList := got.([]any)
	if !isList {
		return false
	}
	for _, v := range values {
		if !slices.Contains(items, any(v)) {
			return false
		}
	}
	return true
}

// requestConvertFirst refuses a `requests` write into a legacy JSONC project file that still
// carries `brokered`: one file would then hold both vocabularies for the same grants. A JSONC
// project file without `brokered` is written, since the gate reads `requests` from it.
func requestConvertFirst(target config.ResolvedEditTarget) string {
	if target.Format != configdoc.JSONC ||
		!configEditPathPresent(target.ExpectedBytes(), target.Format, []configdoc.Step{{Key: "brokered"}}) {
		return ""
	}
	return "yolo request: " + config.ConvertFirstRefusal(target.PhysicalPath, "a `requests` entry beside its legacy `brokered` grants")
}

func requestDescription(capability, value string) string {
	if value == "true" {
		return capability
	}
	return capability + " " + value
}

// requestTakesRef reports whether the capability is a grant kind that names something (a ref or
// a workflow), which makes its request a list of names rather than a yes/no.
func requestTakesRef(decl config.ReadableBrokerDeclaration, capability string) bool {
	return brokerscope.GrantTakesName(requestGrantKind(decl, capability))
}

// requestGrantKind is the grant kind the capability maps to, "" for the read capability or one
// the source does not declare.
func requestGrantKind(decl config.ReadableBrokerDeclaration, capability string) string {
	if capability == decl.ReadCapability {
		return ""
	}
	for kind, mapped := range decl.KindCapabilities {
		if mapped == capability {
			return kind
		}
	}
	return ""
}

// requestWritten reports whether the request at keys (its path in the composed config) holds value
// after a post-write check that did not pass: the file was written, so the verb still says what follows.
func requestWritten(workspace string, keys []string, value string) bool {
	cfg, err := config.LoadReadableConfig(workspace, false, func(string) {})
	if err != nil {
		return false
	}
	got, ok := configValueAt(cfg, keys...)
	if !ok {
		return false
	}
	if items, isList := got.([]any); isList {
		return slices.Contains(items, any(value))
	}
	if text, isText := got.(string); isText {
		return text == value
	}
	return value == "true" && got == true
}

// requestWithinCeiling reports whether the user config allows the capability always or on
// request. A user config still on the legacy `brokered` grants has no `allow` table, and its
// ceiling is not this check's to judge, so it counts as within.
func requestWithinCeiling(workspace, source, capability string) bool {
	cfg, err := config.LoadReadableConfig(workspace, false, func(string) {})
	if err != nil {
		return true
	}
	if _, legacy := cfg.Get("brokered"); legacy {
		if _, readable := cfg.Get("allow"); !readable {
			return true
		}
	}
	for _, list := range []string{"always", "on_request"} {
		if got, ok := configValueAt(cfg, "allow", source, list); ok {
			if items, isList := got.([]any); isList && slices.Contains(items, any(capability)) {
				return true
			}
		}
	}
	return false
}

// configValueAt walks object keys through a composed config.
func configValueAt(cfg *jsonx.OrderedMap, keys ...string) (any, bool) {
	var value any = cfg
	for _, key := range keys {
		object, ok := value.(*jsonx.OrderedMap)
		if !ok || object == nil {
			return nil, false
		}
		value, ok = object.Get(key)
		if !ok {
			return nil, false
		}
	}
	return value, true
}

// liveScopeGrant is one approved grant in a running broker's `scope_grants` readout.
type liveScopeGrant struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// requestLiveGrants reads the running broker's scope_grants for source. ok is false when no broker
// answers (no endpoint, host side, or an unreadable reply): the live standing is then unknown. It
// is a variable so a test can stand in for the broker.
var requestLiveGrants = func(source string) (grants []liveScopeGrant, ok bool) {
	sources := discoverAccessSources(defaultAccessDeps(nil, os.Stderr), os.Stdout, os.Stderr)
	src, found := findAccessSourceByName(sources, source)
	if !found || src.endpoint(os.Getenv) == "" {
		return nil, false
	}
	body, code := src.forward(context.Background(), "status", nil, nil, os.Getenv, io.Discard)
	if code != 0 {
		return nil, false
	}
	var r struct {
		ScopeGrants []liveScopeGrant `json:"scope_grants"`
	}
	if json.Unmarshal(body, &r) != nil {
		return nil, false
	}
	return r.ScopeGrants, true
}

// requestReportStanding says where a request already stands before the verb writes anything or
// names a host step. A capability the running broker already grants needs no host action; one
// already in the project config but not yet granted waits on `yolo config apply`. done is false
// when the request is new, or the live standing is unknown and nothing is written yet.
func requestReportStanding(workspace, source, capability, kind, value, key string, out io.Writer) (done bool, rc int) {
	what := requestDescription(capability, value)
	if kind != "" {
		if grants, ok := requestLiveGrants(source); ok {
			for _, g := range grants {
				if g.Kind == kind && (value == "" || value == "true" || g.Name == value) {
					fmt.Fprintf(out, "%s is already granted and active in this jail. No host action is needed.\n", what)
					return true, 0
				}
			}
		}
	}
	if requestWritten(workspace, []string{"requests", source, capability}, value) {
		fmt.Fprintf(out, "%s is already requested in this project's config (%s) and is waiting on the human to run `yolo config apply` on the host, in this workspace.\n", what, key)
		return true, 0
	}
	return false, 0
}
