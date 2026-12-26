package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitremote"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcmdcheck"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const accessUsage = `Usage: yolo access [--json] [<source>|mcp-auth|loopholes] [-- <command>]
       yolo access [--json] --ask -- <command>

Read this jail's broker and loophole standing, or predict a brokered command.
For git push, specify a remote and explicit source:destination refspecs.
Use --ask to file an approval request without running the command.

Examples:
  yolo access --json                     # read this jail's aggregated access standing
  yolo access --json git                 # read this jail's Git broker standing
  yolo access -- gh pr merge 40          # predict before a write
  yolo access -- git push origin HEAD:refs/heads/main
  yolo access --ask -- gh pr merge 40    # file an approval without merging

Diagnostic path: run 'yolo access --json git' for live Git standing, 'yolo access -- <cmd>'
to predict a command before it runs, and 'yolo history' for what already happened.`

const accessSourceTimeout = 5 * time.Second

type accessCallFunc func(op string, args []string, stdin io.Reader) ([]byte, int)

type accessDeps struct {
	sourceTimeout time.Duration
	ghCall        func(ctx context.Context, op string, args []string, stdin io.Reader) ([]byte, int)
	gitCall       func(ctx context.Context, op string, args []string, getenv func(string) string) ([]byte, int)
	callBroker    func(ctx context.Context, loophole, op string, args []string, stdin io.Reader, getenv func(string) string) ([]byte, int)
	mcpCall       func(ctx context.Context, endpoint string) ([]byte, error)
}

type accessSource struct {
	name        string
	loophole    string
	endpointEnv string
	missingStep string
	commands    []string
	forward     func(ctx context.Context, op string, command []string, stdin io.Reader, getenv func(string) string, stderr io.Writer) ([]byte, int)
	postRender  func(out *os.File, body []byte, command []string)
}

// endpoint is the source's endpoint file in this jail, live or launched, "" when neither exists.
func (s accessSource) endpoint(getenv func(string) string) string {
	return svcendpoint.ResolveEndpoint(s.loophole, getenv(s.endpointEnv))
}

func defaultAccessDeps(call accessCallFunc, stderr *os.File) accessDeps {
	deps := accessDeps{
		sourceTimeout: accessSourceTimeout,
		mcpCall:       queryMCPAuthStatus,
	}
	if call != nil {
		deps.ghCall = func(_ context.Context, op string, args []string, stdin io.Reader) ([]byte, int) {
			return call(op, args, stdin)
		}
		deps.callBroker = func(_ context.Context, _ string, op string, args []string, stdin io.Reader, _ func(string) string) ([]byte, int) {
			return call(op, args, stdin)
		}
	}
	deps.gitCall = func(_ context.Context, op string, args []string, getenv func(string) string) ([]byte, int) {
		return gitremote.ForwardAccess(op, args, gitremote.Env{Getenv: getenv, Stderr: stderr})
	}
	return deps
}

func runAccessVerb(args []string) int { return runAccess(args[1:]) }

func runAccess(args []string) int {
	return runAccessWith(args, nil, os.Getenv, os.Stdin, os.Stdout, os.Stderr)
}

func runAccessWith(args []string, call accessCallFunc, getenv func(string) string, stdin io.Reader, stdout, stderr *os.File) int {
	return runAccessWithDeps(args, defaultAccessDeps(call, stderr), getenv, stdin, stdout, stderr)
}

func discoverAccessSources(deps accessDeps, stdout, stderr *os.File) []accessSource {
	packs, _, _, _ := config.UserScopeSelectedPacksWithNotes()
	defer packload.ReleaseEmbedded()
	var sources []accessSource
	seen := map[string]bool{}
	for _, pack := range packs {
		intercepts := packload.Intercepts([]*packload.Pack{pack})
		modules, refusals, warnings, err := packload.ReadableLoopholeModules(pack)
		if err != nil || len(refusals) != 0 || len(warnings) != 0 {
			continue
		}
		for _, module := range modules {
			if module.Decl == nil || (module.Decl.CallBroker == nil && module.Decl.Brokered == nil) {
				continue
			}
			var srcName, program string
			if module.Decl.CallBroker != nil {
				srcName = module.Decl.CallBroker.Source
				program = module.Decl.CallBroker.Program
			} else {
				srcName = module.Decl.Brokered.Source
			}
			if srcName == "" || seen[srcName] {
				continue
			}
			seen[srcName] = true
			cmds := []string{srcName}
			if program != "" && !slices.Contains(cmds, program) {
				cmds = append(cmds, program)
			}
			for _, ic := range intercepts {
				if ic.Name != "" && !slices.Contains(cmds, ic.Name) {
					cmds = append(cmds, ic.Name)
				}
			}
			loophole := module.Name
			endpointEnv := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug(loophole) + paths.ServiceEnvVarSuffix
			src := accessSource{
				name:        srcName,
				loophole:    loophole,
				endpointEnv: endpointEnv,
				missingStep: "ask the human to run `yolo check` on the host, then relaunch",
				commands:    cmds,
			}
			switch {
			case module.Decl.CallBroker != nil:
				progCmds := slices.Clone(cmds)
				src.forward = func(ctx context.Context, op string, command []string, stdin io.Reader, getenv func(string) string, errOut io.Writer) ([]byte, int) {
					if deps.callBroker != nil {
						return deps.callBroker(ctx, loophole, op, command, stdin, getenv)
					}
					return callbroker.ForwardAccess(loophole, op, stripCallBrokerProgram(op, command, progCmds), stdin, getenv, errOut)
				}
			case pack.Official && pack.Name == ghbroker.Source && srcName == ghbroker.Source:
				src.missingStep = "if GitHub access is intended, ask the human to run `yolo pack add github` on the host"
				src.forward = func(ctx context.Context, op string, command []string, stdin io.Reader, getenv func(string) string, errOut io.Writer) ([]byte, int) {
					if deps.ghCall != nil {
						return deps.ghCall(ctx, op, command, stdin)
					}
					return ghbroker.ForwardAccess(op, command, ghbroker.ForwardEnv{
						Getenv: getenv, Stdin: stdin, Stdout: stdout, Stderr: errOut,
					})
				}
			case pack.Official && pack.Name == gitbroker.Source && srcName == gitbroker.Source:
				src.forward = func(ctx context.Context, op string, command []string, _ io.Reader, getenv func(string) string, errOut io.Writer) ([]byte, int) {
					if deps.gitCall != nil {
						return deps.gitCall(ctx, op, command, getenv)
					}
					return gitremote.ForwardAccess(op, command, gitremote.Env{Getenv: getenv, Stderr: errOut})
				}
				src.postRender = func(out *os.File, body []byte, command []string) {
					renderGitPreAsk(out, body, command)
				}
			default:
				continue
			}
			sources = append(sources, src)
		}
	}
	return sources
}

func findAccessSourceByName(sources []accessSource, name string) (accessSource, bool) {
	for _, s := range sources {
		if s.name == name {
			return s, true
		}
	}
	return accessSource{}, false
}

func findAccessSourceByCommand(sources []accessSource, cmd string) (accessSource, bool) {
	for _, s := range sources {
		if slices.Contains(s.commands, cmd) {
			return s, true
		}
	}
	return accessSource{}, false
}

// stripCallBrokerProgram removes a leading program name (e.g. "aws" in
// `yolo access -- aws ec2 describe-instances`) before forwarding to a CLI call
// broker, whose classifier expects only the subcommand arguments just like the
// generated program shim sends.
func stripCallBrokerProgram(op string, command, programs []string) []string {
	if op != "status" && len(command) > 0 && slices.Contains(programs, command[0]) {
		return command[1:]
	}
	return command
}

func isAppleContainerUnadmitted(getenv func(string) string, loophole string) bool {
	return getenv(paths.JailBackendEnv) == "container" && !run.HostServiceAdmittedOn("container", loophole, false)
}

func runAccessWithDeps(args []string, deps accessDeps, getenv func(string) string, stdin io.Reader, stdout, stderr *os.File) int {
	if deps.sourceTimeout <= 0 {
		deps.sourceTimeout = accessSourceTimeout
	}
	if deps.mcpCall == nil {
		deps.mcpCall = queryMCPAuthStatus
	}

	jsonMode, ask := false, false
	source := ""
	var command []string
	beforeDash := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		if beforeDash && a == "--" {
			beforeDash = false
			command = append(command, args[i+1:]...)
			break
		}
		if beforeDash {
			switch a {
			case "--json":
				jsonMode = true
			case "--ask":
				ask = true
			case "--help", "-h":
				fmt.Fprintln(stdout, accessUsage)
				return 0
			default:
				if strings.HasPrefix(a, "-") || source != "" {
					fmt.Fprintln(stderr, accessUsage)
					return ghbroker.ExitUsage
				}
				source = a
			}
			continue
		}
	}
	if ask && len(command) == 0 {
		fmt.Fprintln(stderr, "yolo access: --ask requires a command after --")
		return ghbroker.ExitUsage
	}

	sources := discoverAccessSources(deps, stdout, stderr)
	if len(command) == 0 && source == "" {
		hasAnyEndpoint := getenv(mcpAuthEndpointEnv) != ""
		for _, s := range sources {
			if s.endpoint(getenv) != "" {
				hasAnyEndpoint = true
				break
			}
		}
		if getenv("YOLO_HOST_DIR") == "" && !hasAnyEndpoint {
			env := newDecisionEnvelope(
				"deny",
				"precondition",
				"no broker serves this shell",
				"human",
				[]string{},
				[]string{"yolo approve --json"},
			)
			env.Details = map[string]any{"command": "yolo access"}
			return emitDecisionWithExit(env, ghbroker.ExitUnavailable, stdout, stderr, jsonMode)
		}
		return runAccessAggregate(sources, deps, getenv, stdin, stdout, stderr, jsonMode)
	}

	if len(command) > 0 {
		return runAccessCommand(sources, source, ask, jsonMode, command, getenv, stdin, stdout, stderr)
	}

	if source == "mcp-auth" {
		endpoint := getenv(mcpAuthEndpointEnv)
		if endpoint == "" {
			if getenv("YOLO_HOST_DIR") == "" {
				env := newDecisionEnvelope(
					"deny",
					"precondition",
					"no broker serves this shell",
					"human",
					[]string{},
					[]string{"yolo approve --json"},
				)
				env.Details = map[string]any{"command": "yolo access"}
				return emitDecisionWithExit(env, ghbroker.ExitUnavailable, stdout, stderr, jsonMode)
			}
			env := newDecisionEnvelope(
				"deny",
				"precondition",
				"no mcp-auth-broker endpoint serves this jail",
				"human",
				[]string{},
				[]string{"yolo mcp-auth status"},
			)
			env.Details = map[string]any{"command": "yolo access"}
			return emitDecisionWithExit(env, ghbroker.ExitUnavailable, stdout, stderr, jsonMode)
		}
		ctx, cancel := context.WithTimeout(context.Background(), deps.sourceTimeout)
		defer cancel()
		body, err := deps.mcpCall(ctx, endpoint)
		if err != nil {
			fmt.Fprintf(stderr, "yolo access: mcp-auth-broker unreachable (%v); run `yolo mcp-auth status` on the host, then relaunch\n", err)
			return ghbroker.ExitUnavailable
		}
		if !validMCPAuthStatus(body) {
			fmt.Fprintln(stderr, "yolo access: mcp-auth-broker returned an unsupported status; relaunch with a current yolo build")
			return ghbroker.ExitUnavailable
		}
		if jsonMode {
			_, _ = stdout.Write(body)
			return 0
		}
		renderMCPAuthSection(stdout, body)
		return 0
	}
	if source == "loopholes" {
		snapSection := readLoopholeSnapshotSection(getenv)
		if jsonMode {
			enc := json.NewEncoder(stdout)
			_ = enc.Encode(snapSection)
			return 0
		}
		renderLoopholeSnapshotSection(stdout, snapSection)
		return 0
	}

	src, found := findAccessSourceByName(sources, source)
	if !found {
		if getenv("YOLO_HOST_DIR") == "" {
			fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
		} else {
			fmt.Fprintf(stderr, "yolo access: %s status is not available in this jail; use `yolo check` on the host to inspect selected broker packs\n", termsafe.Visible(source))
		}
		return ghbroker.ExitUnavailable
	}
	if src.endpoint(getenv) == "" {
		if getenv("YOLO_HOST_DIR") == "" {
			fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
			return ghbroker.ExitUnavailable
		}
		if isAppleContainerUnadmitted(getenv, src.loophole) {
			body := degradedBrokerJSON(src.name, "Apple Container does not run host services for jails. Use `yolo --setup podman-self` or run on the host")
			if jsonMode {
				_, _ = stdout.Write(body)
				_, _ = stdout.Write([]byte("\n"))
				return 0
			}
			renderAccessStatus(stdout, body)
			return 0
		}
		fmt.Fprintf(stderr, "yolo access: no %s endpoint serves this jail; %s\n", termsafe.Visible(src.loophole), src.missingStep)
		return ghbroker.ExitUnavailable
	}
	body, code := src.forward(context.Background(), "status", nil, stdin, getenv, stderr)
	if code != 0 {
		return code
	}
	if jsonMode {
		_, _ = stdout.Write(body)
		return 0
	}
	renderAccessStatus(stdout, body)
	return 0
}

func runAccessCommand(sources []accessSource, source string, ask, jsonMode bool, command []string, getenv func(string) string, stdin io.Reader, stdout, stderr *os.File) int {
	var src accessSource
	var found bool
	if source != "" {
		src, found = findAccessSourceByName(sources, source)
	} else {
		src, found = findAccessSourceByCommand(sources, command[0])
	}
	if !found {
		if getenv("YOLO_HOST_DIR") == "" {
			fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
		} else if source != "" {
			fmt.Fprintf(stderr, "yolo access: %s is not a selected broker in this jail; use `yolo check` on the host to inspect selected broker packs\n", termsafe.Visible(source))
		} else {
			fmt.Fprintf(stderr, "yolo access: no selected broker handles %q; %s; run `yolo host-run check -- %s` to see how it is routed\n",
				termsafe.Visible(command[0]), accessCatalogNote(command, getenv), shquote.Join(command))
		}
		return ghbroker.ExitUnavailable
	}
	if src.endpoint(getenv) == "" {
		if getenv("YOLO_HOST_DIR") == "" {
			fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
		} else if isAppleContainerUnadmitted(getenv, src.loophole) {
			fmt.Fprintf(stderr, "yolo access: %s is unreachable on Apple Container (Apple Container does not run host services for jails). Use `yolo --setup podman-self` or run on the host\n", termsafe.Visible(src.loophole))
		} else {
			fmt.Fprintf(stderr, "yolo access: no %s endpoint serves this jail; %s\n", termsafe.Visible(src.loophole), src.missingStep)
		}
		return ghbroker.ExitUnavailable
	}
	op := "evaluate"
	if ask {
		op = "ask"
	}
	body, code := src.forward(context.Background(), op, command, stdin, getenv, stderr)
	if code != 0 {
		return code
	}
	if jsonMode {
		_, _ = stdout.Write(withPredictionExplanation(body))
		return 0
	}
	renderAccessPrediction(stdout, body, command...)
	if op == "evaluate" && src.postRender != nil {
		src.postRender(stdout, body, command)
	}
	return 0
}

func renderAccessStatus(out *os.File, body []byte) {
	var r struct {
		Source       string   `json:"source"`
		State        string   `json:"state"`
		Read         string   `json:"read"`
		Repositories []string `json:"repositories"`
		// DefaultReadOnlyRoots are user-derived read-only roots (OQ-AR2). The broker lists them after
		// the workspace-approved repositories, so they are the trailing entries of Repositories.
		DefaultReadOnlyRoots []string `json:"default_read_only_roots"`
		ScopeGrants          []struct {
			Kind        string `json:"kind"`
			Repo        string `json:"repo"`
			Name        string `json:"name"`
			RepoPattern bool   `json:"repo_pattern"`
		} `json:"scope_grants"`
		Requests []struct {
			ID      string `json:"id"`
			State   string `json:"state"`
			Expires string `json:"expires"`
		} `json:"requests"`
		Grants []struct {
			ID      string `json:"id"`
			Kind    string `json:"kind"`
			Expires string `json:"expires"`
		} `json:"grants"`
		Working []struct {
			ID       string `json:"id"`
			Repo     string `json:"repo"`
			Resource string `json:"resource"`
		} `json:"working_set"`
		Limits struct {
			Pending       int    `json:"pending"`
			PendingCap    int    `json:"pending_cap"`
			CooldownUntil string `json:"cooldown_until"`
		} `json:"limits"`
		AuthorityError    string   `json:"authority_error"`
		AuthorityWarnings []string `json:"authority_warnings"`
		Next              string   `json:"next"`
	}
	if json.Unmarshal(body, &r) != nil {
		fmt.Fprintln(out, "Access readout unavailable: unsupported response")
		return
	}
	fmt.Fprintf(out, "%s broker: %s; read: %s\n", termsafe.Visible(r.Source), termsafe.Visible(r.State), termsafe.Visible(r.Read))
	if r.AuthorityError != "" {
		fmt.Fprintf(out, "  authority withheld: could not read allow.git in user config: %s\n", termsafe.Visible(r.AuthorityError))
	}
	for _, w := range r.AuthorityWarnings {
		fmt.Fprintf(out, "  authority warning: %s\n", termsafe.Visible(w))
	}
	for _, repo := range accessRepositoryLines(r.Repositories, r.DefaultReadOnlyRoots) {
		fmt.Fprintf(out, "  repository: %s\n", termsafe.Visible(repo))
	}
	for _, grant := range r.ScopeGrants {
		// A grant approved as a pattern is spelled as the gate spells it (brokerscope.Grant.String),
		// so it never reads like the inert grant an older build recorded on the same repository.
		repo := termsafe.Visible(grant.Repo)
		if grant.RepoPattern {
			repo = brokerscope.PatternRepoPrefix + repo
		}
		fmt.Fprintf(out, "  approved %s grant for %s %s\n", termsafe.Visible(grant.Kind), repo, termsafe.Visible(grant.Name))
	}
	for _, g := range r.Grants {
		fmt.Fprintf(out, "  grant %s: %s, expires %s\n", termsafe.Visible(g.ID), termsafe.Visible(g.Kind), termsafe.Visible(g.Expires))
	}
	for _, w := range r.Working {
		fmt.Fprintf(out, "  working: %s %s %s\n", termsafe.Visible(w.ID), termsafe.Visible(w.Repo), termsafe.Visible(w.Resource))
	}
	for _, q := range r.Requests {
		fmt.Fprintf(out, "  request %s: %s, expires %s\n", termsafe.Visible(q.ID), termsafe.Visible(q.State), termsafe.Visible(q.Expires))
	}
	fmt.Fprintf(out, "  pending requests: %d/%d\n", r.Limits.Pending, r.Limits.PendingCap)
	if r.Limits.CooldownUntil != "" {
		fmt.Fprintf(out, "  denied-command cooldown until %s\n", termsafe.Visible(r.Limits.CooldownUntil))
	}
	if r.Next != "" {
		fmt.Fprintf(out, "  next: %s\n", termsafe.Visible(r.Next))
	}
}

// accessRepositoryLines tags each repository line with its origin when the broker reports
// default_read_only_roots. Without that field the lines are returned unchanged, so an older broker
// renders as before. The broker appends the defaults after the workspace-approved repositories,
// so the trailing entries are the user-default roots; a default that also repeats a workspace
// root keeps the workspace tag on its first spelling.
func accessRepositoryLines(repos, defaults []string) []string {
	if len(defaults) == 0 {
		return repos
	}
	split := len(repos) - len(defaults)
	out := make([]string, 0, len(repos))
	for i, repo := range repos {
		switch {
		case split >= 0 && i >= split && repo == defaults[i-split]:
			out = append(out, repo+" (user-default, read-only)")
		case split < 0 && slices.Contains(defaults, repo):
			out = append(out, repo+" (user-default, read-only)")
		default:
			out = append(out, repo+" (workspace-approved)")
		}
	}
	return out
}

func renderAccessPrediction(out *os.File, body []byte, command ...string) {
	var r struct {
		Source          string `json:"source"`
		CallUnavailable string `json:"call_unavailable"`
		Call            struct {
			Source    string   `json:"source"`
			Canonical []string `json:"canonical"`
		} `json:"call"`
		Canonical  []string `json:"canonical"`
		Classified []struct {
			Ref       string `json:"ref"`
			CoveredBy string `json:"covered_by"`
		} `json:"classified"`
		CoveredBy     string          `json:"covered_by"`
		ReliesOnUntil *string         `json:"relies_on_until"`
		InputsDigest  string          `json:"inputs_digest"`
		Verdict       string          `json:"verdict"`
		Rule          string          `json:"rule"`
		RequestID     string          `json:"request_id"`
		AuthorityErr  string          `json:"authority_error"`
		Notes         []string        `json:"notes"`
		Next          json.RawMessage `json:"next"`
	}
	if json.Unmarshal(body, &r) != nil {
		fmt.Fprintln(out, "Access prediction unavailable: unsupported response")
		return
	}
	argv := r.Call.Canonical
	if argv == nil {
		argv = r.Canonical
	}
	if len(argv) == 0 {
		argv = command
	}
	quoted := termsafe.Visible(shquote.Join(argv))
	if r.Call.Source == "git" || r.Source == "git" {
		quoted = "git push (broker-selected refs)"
		if r.CallUnavailable != "" {
			quoted = "git push (selection unavailable)"
		}
	}
	fmt.Fprintf(out, "%s → %s\n", quoted, termsafe.Visible(r.Verdict))
	if r.Rule != "" {
		fmt.Fprintf(out, "  rule: %s\n", termsafe.Visible(r.Rule))
	}
	if r.AuthorityErr != "" {
		fmt.Fprintf(out, "  authority withheld: yolo could not read `allow.git` in your user config (%s)\n", termsafe.Visible(r.AuthorityErr))
	}
	for _, note := range r.Notes {
		fmt.Fprintf(out, "  note: %s\n", termsafe.Visible(note))
	}
	if r.CallUnavailable != "" {
		fmt.Fprintf(out, "  call: %s\n", termsafe.Visible(r.CallUnavailable))
	}
	if r.Call.Source == "git" || r.Source == "git" {
		for _, ref := range r.Classified {
			line := "requires approval"
			if ref.CoveredBy != "" {
				line = "covered by " + termsafe.Visible(ref.CoveredBy)
			}
			fmt.Fprintf(out, "  ref %s: %s\n", termsafe.Visible(ref.Ref), line)
		}
		if r.CoveredBy != "" {
			fmt.Fprintf(out, "  covered by: %s\n", termsafe.Visible(r.CoveredBy))
		}
		if r.ReliesOnUntil != nil {
			fmt.Fprintf(out, "  latest reliance: %s\n", termsafe.Visible(*r.ReliesOnUntil))
		}
		fmt.Fprintln(out, "  decision only: a real push rechecks the host and remote; no ref updates sent")
	}
	if r.RequestID != "" {
		fmt.Fprintf(out, "  request: %s (pending; nothing ran)\n", termsafe.Visible(r.RequestID))
	}
	if len(r.Next) > 0 {
		var nextList []struct{ Who, Where, Run, Detail string }
		if json.Unmarshal(r.Next, &nextList) == nil {
			for _, n := range nextList {
				if n.Run != "" {
					fmt.Fprintf(out, "  next (%s, %s): %s\n", termsafe.Visible(n.Who), termsafe.Visible(n.Where), termsafe.Visible(n.Run))
				} else if n.Detail != "" {
					fmt.Fprintf(out, "  next (%s, %s): %s\n", termsafe.Visible(n.Who), termsafe.Visible(n.Where), termsafe.Visible(n.Detail))
				}
			}
		} else {
			var nextText string
			if json.Unmarshal(r.Next, &nextText) == nil && nextText != "" {
				fmt.Fprintf(out, "  next: %s\n", termsafe.Visible(nextText))
			}
		}
	}
}

func renderGitPreAsk(out *os.File, body []byte, command []string) {
	var prediction struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(body, &prediction) != nil || prediction.Verdict != "asks" {
		return
	}
	if accessArgvRoundTripsTerminal(command) {
		fmt.Fprintf(out, "  file this exact request without pushing: %s\n", shquote.Join(append([]string{"yolo", "access", "--ask", "--"}, command...)))
	} else {
		fmt.Fprintln(out, "  exact pre-ask command unavailable: an argument contains invisible or terminal-control bytes; rerun with the original argv and --ask, or ask the human to push from the host")
	}
}

// An exact copyable terminal command must not turn control bytes into different bytes
// after quoting. The original argv still goes to Git and the host unchanged.
func accessArgvRoundTripsTerminal(argv []string) bool {
	for _, arg := range argv {
		if termsafe.HasUnsafe(arg) {
			return false
		}
	}
	return true
}

type accessLoopholeItem struct {
	Loophole string                        `json:"loophole"`
	Pack     string                        `json:"pack"`
	Access   string                        `json:"access,omitempty"`
	Kinds    map[string]loopholegrant.Kind `json:"kinds"`
	Next     map[string]string             `json:"next,omitempty"`
}

type accessLoopholeSection struct {
	State    string               `json:"state"`
	LaunchID string               `json:"launch_id,omitempty"`
	Next     string               `json:"next,omitempty"`
	Items    []accessLoopholeItem `json:"items"`
}

func runAccessAggregate(discovered []accessSource, deps accessDeps, getenv func(string) string, stdin io.Reader, stdout, stderr *os.File, jsonMode bool) int {
	sources := map[string]json.RawMessage{}
	orderedNames := make([]string, 0, len(discovered))
	for _, s := range discovered {
		src := s
		orderedNames = append(orderedNames, src.name)
		endpoint := src.endpoint(getenv)
		if endpoint == "" && isAppleContainerUnadmitted(getenv, src.loophole) {
			sources[src.name] = degradedBrokerJSON(src.name, "Apple Container does not run host services for jails. Use `yolo --setup podman-self` or run on the host")
			continue
		}
		sources[src.name] = fetchBrokerSourceStatus(deps.sourceTimeout, endpoint, src.name, src.missingStep, func(ctx context.Context) ([]byte, int) {
			return src.forward(ctx, "status", nil, stdin, getenv, stderr)
		})
	}
	sources["mcp-auth"] = fetchMCPAuthSourceStatus(deps.sourceTimeout, getenv(mcpAuthEndpointEnv), deps.mcpCall)
	loopholesSection := readLoopholeSnapshotSection(getenv)
	if jsonMode {
		payload := struct {
			Schema    string                     `json:"schema"`
			Sources   map[string]json.RawMessage `json:"sources"`
			Loopholes accessLoopholeSection      `json:"loopholes"`
		}{
			Schema:    "yolo.access/1",
			Sources:   sources,
			Loopholes: loopholesSection,
		}
		_ = json.NewEncoder(stdout).Encode(payload)
		return 0
	}
	for _, name := range orderedNames {
		renderAccessStatus(stdout, sources[name])
	}
	renderMCPAuthSection(stdout, sources["mcp-auth"])
	renderLoopholeSnapshotSection(stdout, loopholesSection)
	return 0
}

func degradedBrokerJSON(source, next string) json.RawMessage {
	b, _ := json.Marshal(struct {
		Schema string `json:"schema"`
		Source string `json:"source"`
		State  string `json:"state"`
		Read   string `json:"read"`
		Next   string `json:"next"`
	}{
		Schema: "yolo.access/1",
		Source: source,
		State:  "unreachable",
		Read:   "",
		Next:   next,
	})
	return b
}

func fetchBrokerSourceStatus(timeout time.Duration, endpoint, source, missingStep string, call func(context.Context) ([]byte, int)) json.RawMessage {
	if endpoint == "" {
		return degradedBrokerJSON(source, source+"-broker: not running in this jail (no endpoint). "+missingStep)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	type result struct {
		body []byte
		code int
	}
	ch := make(chan result, 1)
	go func() {
		b, c := call(ctx)
		ch <- result{body: b, code: c}
	}()
	select {
	case <-ctx.Done():
		return degradedBrokerJSON(source, source+"-broker: timed out after 5s; ask the human to run `yolo check` on the host, then relaunch.")
	case res := <-ch:
		if res.code != 0 || !isValidBrokerStatusJSON(res.body) {
			return degradedBrokerJSON(source, source+"-broker: this jail's broker predates yolo access or returned an unsupported response; relaunch the jail to get one that answers.")
		}
		return json.RawMessage(res.body)
	}
}

func isValidBrokerStatusJSON(body []byte) bool {
	var obj struct {
		Schema string `json:"schema"`
		Source string `json:"source"`
	}
	return json.Unmarshal(body, &obj) == nil && obj.Schema == "yolo.access/1" && obj.Source != ""
}

func fetchMCPAuthSourceStatus(timeout time.Duration, endpoint string, call func(context.Context, string) ([]byte, error)) json.RawMessage {
	if endpoint == "" {
		b, _ := json.Marshal(struct {
			Source string `json:"source"`
			State  string `json:"state"`
			Next   string `json:"next"`
		}{
			Source: "mcp-auth",
			State:  "unreachable",
			Next:   "mcp-auth-broker: unreachable (no endpoint); run `yolo mcp-auth status` on the host, then relaunch.",
		})
		return b
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	type result struct {
		body []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		b, e := call(ctx, endpoint)
		ch <- result{body: b, err: e}
	}()
	select {
	case <-ctx.Done():
		b, _ := json.Marshal(struct {
			Source string `json:"source"`
			State  string `json:"state"`
			Next   string `json:"next"`
		}{
			Source: "mcp-auth",
			State:  "unreachable",
			Next:   "mcp-auth-broker: timed out after 5s; run `yolo mcp-auth status` on the host, then relaunch.",
		})
		return b
	case res := <-ch:
		if res.err != nil || !validMCPAuthStatus(res.body) {
			b, _ := json.Marshal(struct {
				Source string `json:"source"`
				State  string `json:"state"`
				Next   string `json:"next"`
			}{
				Source: "mcp-auth",
				State:  "unreachable",
				Next:   "mcp-auth-broker: this jail's broker returned an unsupported status; relaunch with a current yolo build.",
			})
			return b
		}
		b, _ := json.Marshal(struct {
			Source string          `json:"source"`
			State  string          `json:"state"`
			Status json.RawMessage `json:"status"`
		}{
			Source: "mcp-auth",
			State:  "running",
			Status: json.RawMessage(res.body),
		})
		return b
	}
}

func validMCPAuthStatus(body []byte) bool {
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) != nil {
		return false
	}
	_, err := mcpStatusRows(parsed)
	return err == nil
}

func queryMCPAuthStatus(ctx context.Context, endpoint string) ([]byte, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(accessSourceTimeout)
	}
	conn, err := mcpAuthDial(endpoint, time.Until(deadline))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	req, _ := json.Marshal(map[string]string{"op": "status"})
	if err := frameproto.WriteRequest(conn, req); err != nil {
		return nil, err
	}
	var out []byte
	for {
		frame, err := frameproto.ReadFrame(conn)
		if err != nil {
			return nil, err
		}
		if frame.StreamID == frameproto.StreamStdout {
			out = append(out, frame.Payload...)
		}
		if frame.StreamID == frameproto.StreamExit {
			rc, err := frameproto.ExitCode(frame.Payload)
			if err != nil || rc != 0 {
				return nil, errors.New("status unavailable")
			}
			return out, nil
		}
	}
}

func accessSnapshotWorkspace(getenv func(string) string) string {
	if ws := getenv("YOLO_WORKSPACE"); ws != "" {
		return ws
	}
	if hostDir := getenv("YOLO_HOST_DIR"); hostDir != "" {
		if info, err := os.Stat(paths.WorkspaceStateDir("/workspace")); err == nil && info.IsDir() {
			return "/workspace"
		}
		if info, err := os.Stat(paths.WorkspaceStateDir(hostDir)); err == nil && info.IsDir() {
			return hostDir
		}
		return "/workspace"
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return ""
}

func readLoopholeSnapshotSection(getenv func(string) string) accessLoopholeSection {
	ws := accessSnapshotWorkspace(getenv)
	launchID := getenv(paths.LaunchIDEnv)
	expectedWS := getenv("YOLO_HOST_DIR")
	if expectedWS == "" {
		expectedWS = ws
	}
	snap, err := loopholegrant.ReadSnapshot(ws, launchID, expectedWS)
	if err != nil {
		return accessLoopholeSection{
			State:    "absent",
			LaunchID: launchID,
			Next:     "standing is in the briefing; relaunch the jail to write the access snapshot",
			Items:    []accessLoopholeItem{},
		}
	}
	items := make([]accessLoopholeItem, 0, len(snap.Loopholes))
	for _, lp := range snap.Loopholes {
		next := map[string]string{}
		for kindName, kind := range lp.Kinds {
			switch kind.Standing {
			case loopholegrant.Pending:
				next[kindName] = "ask the human to run `yolo config apply` on the host and answer y"
			case loopholegrant.Requestable:
				next[kindName] = "yolo request " + lp.Pack + " " + kindName
			case loopholegrant.NotAllowed:
				next[kindName] = "yolo allow " + lp.Pack + " on_request " + kindName + ", then yolo request " + lp.Pack + " " + kindName
			}
		}
		if len(next) == 0 {
			next = nil
		}
		items = append(items, accessLoopholeItem{
			Loophole: lp.Loophole,
			Pack:     lp.Pack,
			Access:   lp.Access,
			Kinds:    lp.Kinds,
			Next:     next,
		})
	}
	return accessLoopholeSection{
		State:    "present",
		LaunchID: snap.LaunchID,
		Items:    items,
	}
}

func renderMCPAuthSection(out *os.File, raw []byte) {
	var wrapper struct {
		Source string `json:"source"`
		State  string `json:"state"`
		Next   string `json:"next"`
		Status struct {
			Once []struct {
				Name     string `json:"name"`
				State    string `json:"state"`
				NextStep string `json:"next_step"`
			} `json:"once"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &wrapper) != nil {
		fmt.Fprintln(out, "mcp-auth broker: unreachable; unsupported response")
		return
	}
	if wrapper.State == "" && len(wrapper.Status.Once) == 0 {
		// Direct yolo.mcp-auth.status/1 payload (single-source `yolo access mcp-auth`).
		if json.Unmarshal(raw, &wrapper.Status) == nil {
			wrapper.State = "running"
		}
	}
	if wrapper.State != "running" {
		fmt.Fprintf(out, "mcp-auth broker: %s\n", termsafe.Visible(wrapper.State))
		if wrapper.Next != "" {
			fmt.Fprintf(out, "  next: %s\n", termsafe.Visible(wrapper.Next))
		}
		return
	}
	fmt.Fprintln(out, "mcp-auth broker: running")
	for _, entry := range wrapper.Status.Once {
		line := fmt.Sprintf("  %s: %s", termsafe.Visible(entry.Name), termsafe.Visible(entry.State))
		if entry.NextStep != "" {
			line += " (next: " + termsafe.Visible(entry.NextStep) + ")"
		}
		fmt.Fprintln(out, line)
	}
}

func renderLoopholeSnapshotSection(out *os.File, section accessLoopholeSection) {
	if section.State != "present" {
		fmt.Fprintf(out, "loopholes: %s\n", termsafe.Visible(section.State))
		if section.Next != "" {
			fmt.Fprintf(out, "  next: %s\n", termsafe.Visible(section.Next))
		}
		return
	}
	fmt.Fprintln(out, "loopholes: present")
	for _, item := range section.Items {
		fmt.Fprintf(out, "  %s (%s):\n", termsafe.Visible(item.Loophole), termsafe.Visible(item.Pack))
		kindNames := make([]string, 0, len(item.Kinds))
		for k := range item.Kinds {
			kindNames = append(kindNames, k)
		}
		sort.Strings(kindNames)
		for _, k := range kindNames {
			kind := item.Kinds[k]
			line := fmt.Sprintf("    %s: %s", termsafe.Visible(k), termsafe.Visible(string(kind.Standing)))
			if len(kind.Values) > 0 {
				line += " [" + termsafe.Visible(strings.Join(kind.Values, ", ")) + "]"
			}
			if next := item.Next[k]; next != "" {
				line += " (next: " + termsafe.Visible(next) + ")"
			}
			fmt.Fprintln(out, line)
		}
	}
}

// accessCatalogNote names the loopholes the shipped and selected catalog matches for command,
// read-only: no broker is contacted and no pack is staged. A catalog miss says so.
func accessCatalogNote(command []string, getenv func(string) string) string {
	ctx, cancel := context.WithTimeout(context.Background(), hostRunCheckTimeout)
	defer cancel()
	snap, _ := hostcmdcheck.CollectSnapshot(ctx, hostcmdcheck.CollectInput{Argv: command, Getenv: getenv})
	hits := hostcmdcheck.MatchCatalog(snap.Catalog, snap.HostOS, command)
	if len(hits) == 0 {
		return "no catalog loophole matches it either"
	}
	names := make([]string, 0, len(hits))
	for _, h := range hits {
		names = append(names, termsafe.Visible(h.Loophole))
	}
	return "the catalog loophole(s) that match it are " + strings.Join(names, ", ") + ", which this jail does not select"
}
