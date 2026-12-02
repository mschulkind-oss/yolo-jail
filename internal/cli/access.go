package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitremote"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const accessUsage = `Usage: yolo access [--json] [github|git|mcp-auth|loopholes] [-- <command>]
       yolo access [--json] --ask -- <command>

Read this jail's broker and loophole standing, or predict a brokered command.
For git push, specify a remote and explicit source:destination refspecs.
Use --ask to file an approval request without running the command.

Examples:
  yolo access --json                     # read this jail's aggregated access standing
  yolo access --json git                 # read this jail's Git broker standing
  yolo access -- gh pr merge 40          # predict before a write
  yolo access -- git push origin HEAD:refs/heads/main
  yolo access --ask -- gh pr merge 40    # file an approval without merging`

const accessSourceTimeout = 5 * time.Second

type accessCallFunc func(op string, args []string, stdin io.Reader) ([]byte, int)

type accessDeps struct {
	sourceTimeout time.Duration
	ghCall        func(ctx context.Context, op string, args []string, stdin io.Reader) ([]byte, int)
	gitCall       func(ctx context.Context, op string, args []string, getenv func(string) string) ([]byte, int)
	mcpCall       func(ctx context.Context, endpoint string) ([]byte, error)
}

func defaultAccessDeps(gh accessCallFunc, stderr *os.File) accessDeps {
	return accessDeps{
		sourceTimeout: accessSourceTimeout,
		ghCall: func(_ context.Context, op string, args []string, stdin io.Reader) ([]byte, int) {
			return gh(op, args, stdin)
		},
		gitCall: func(_ context.Context, op string, args []string, getenv func(string) string) ([]byte, int) {
			return gitremote.ForwardAccess(op, args, gitremote.Env{Getenv: getenv, Stderr: stderr})
		},
		mcpCall: queryMCPAuthStatus,
	}
}

func runAccessVerb(args []string) int { return runAccess(args[1:]) }

func runAccess(args []string) int {
	return runAccessWith(args, func(op string, call []string, stdin io.Reader) ([]byte, int) {
		return ghbroker.ForwardAccess(op, call, ghbroker.ForwardEnv{
			Getenv: os.Getenv, Stdin: stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		})
	}, os.Getenv, os.Stdin, os.Stdout, os.Stderr)
}

func runAccessWith(args []string, call accessCallFunc, getenv func(string) string, stdin io.Reader, stdout, stderr *os.File) int {
	return runAccessWithDeps(args, defaultAccessDeps(call, stderr), getenv, stdin, stdout, stderr)
}

func runAccessWithDeps(args []string, deps accessDeps, getenv func(string) string, stdin io.Reader, stdout, stderr *os.File) int {
	if deps.sourceTimeout <= 0 {
		deps.sourceTimeout = accessSourceTimeout
	}
	if deps.ghCall == nil {
		deps.ghCall = func(_ context.Context, op string, call []string, in io.Reader) ([]byte, int) {
			return ghbroker.ForwardAccess(op, call, ghbroker.ForwardEnv{
				Getenv: getenv, Stdin: in, Stdout: stdout, Stderr: stderr,
			})
		}
	}
	if deps.gitCall == nil {
		deps.gitCall = func(_ context.Context, op string, call []string, ge func(string) string) ([]byte, int) {
			return gitremote.ForwardAccess(op, call, gitremote.Env{Getenv: ge, Stderr: stderr})
		}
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
	if len(command) == 0 && source == "" {
		if getenv("YOLO_HOST_DIR") == "" &&
			getenv(ghbroker.EndpointEnv) == "" &&
			getenv(gitremote.EndpointEnv) == "" &&
			getenv(mcpAuthEndpointEnv) == "" {
			fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
			return ghbroker.ExitUnavailable
		}
		return runAccessAggregate(deps, getenv, stdin, stdout, jsonMode)
	}
	if source == "" {
		source = "github"
		if len(command) > 0 && command[0] == "git" {
			source = "git"
		}
	}
	if source == "git" {
		if getenv(gitremote.EndpointEnv) == "" {
			if getenv("YOLO_HOST_DIR") == "" {
				fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
			} else {
				fmt.Fprintln(stderr, "yolo access: no git-broker endpoint serves this jail; ask the human to run `yolo check` on the host, then relaunch")
			}
			return ghbroker.ExitUnavailable
		}
		op := "status"
		if len(command) > 0 {
			op = "evaluate"
			if ask {
				op = "ask"
			}
		}
		body, code := deps.gitCall(context.Background(), op, command, getenv)
		if code != 0 {
			return code
		}
		if jsonMode {
			_, _ = stdout.Write(body)
		} else if op == "status" {
			renderAccessStatus(stdout, body)
		} else {
			renderAccessPrediction(stdout, body)
			if op == "evaluate" {
				renderGitPreAsk(stdout, body, command)
			}
		}
		return 0
	}
	if source == "mcp-auth" && len(command) == 0 {
		endpoint := getenv(mcpAuthEndpointEnv)
		if endpoint == "" {
			if getenv("YOLO_HOST_DIR") == "" {
				fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
			} else {
				fmt.Fprintln(stderr, "yolo access: no mcp-auth-broker endpoint serves this jail; run `yolo mcp-auth status` on the host, then relaunch")
			}
			return ghbroker.ExitUnavailable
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
	if source == "loopholes" && len(command) == 0 {
		snapSection := readLoopholeSnapshotSection(getenv)
		if jsonMode {
			enc := json.NewEncoder(stdout)
			_ = enc.Encode(snapSection)
			return 0
		}
		renderLoopholeSnapshotSection(stdout, snapSection)
		return 0
	}
	if source != "github" {
		fmt.Fprintf(stderr, "yolo access: %s status is not available in this jail; use `yolo check` on the host to inspect selected broker packs\n", termsafe.Visible(source))
		return ghbroker.ExitUnavailable
	}
	if getenv(ghbroker.EndpointEnv) == "" {
		if getenv("YOLO_HOST_DIR") != "" {
			fmt.Fprintln(stderr, "yolo access: no github-broker endpoint serves this jail; if GitHub access is intended, ask the human to run `yolo pack add github` on the host")
		} else {
			fmt.Fprintln(stderr, "yolo access: no broker serves this shell; run `yolo approve --json` on the host for the host-wide view")
		}
		return ghbroker.ExitUnavailable
	}
	op := "status"
	if len(command) > 0 {
		op = "evaluate"
		if ask {
			op = "ask"
		}
	}
	body, code := deps.ghCall(context.Background(), op, command, stdin)
	if code != 0 {
		return code
	}
	if jsonMode {
		_, _ = stdout.Write(body)
		return 0
	}
	if op == "status" {
		renderAccessStatus(stdout, body)
	} else {
		renderAccessPrediction(stdout, body)
	}
	return 0
}

func renderAccessStatus(out *os.File, body []byte) {
	var r struct {
		Source       string   `json:"source"`
		State        string   `json:"state"`
		Read         string   `json:"read"`
		Repositories []string `json:"repositories"`
		ScopeGrants  []struct {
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
		Next string `json:"next"`
	}
	if json.Unmarshal(body, &r) != nil {
		fmt.Fprintln(out, "Access readout unavailable: unsupported response")
		return
	}
	fmt.Fprintf(out, "%s broker: %s; read: %s\n", termsafe.Visible(r.Source), termsafe.Visible(r.State), termsafe.Visible(r.Read))
	for _, repo := range r.Repositories {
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

func renderAccessPrediction(out *os.File, body []byte) {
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
		CoveredBy     string                                     `json:"covered_by"`
		ReliesOnUntil *string                                    `json:"relies_on_until"`
		InputsDigest  string                                     `json:"inputs_digest"`
		Verdict       string                                     `json:"verdict"`
		Rule          string                                     `json:"rule"`
		RequestID     string                                     `json:"request_id"`
		Next          []struct{ Who, Where, Run, Detail string } `json:"next"`
	}
	if json.Unmarshal(body, &r) != nil {
		fmt.Fprintln(out, "Access prediction unavailable: unsupported response")
		return
	}
	argv := r.Call.Canonical
	if argv == nil {
		argv = r.Canonical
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
	for _, n := range r.Next {
		if n.Run != "" {
			fmt.Fprintf(out, "  next (%s, %s): %s\n", termsafe.Visible(n.Who), termsafe.Visible(n.Where), termsafe.Visible(n.Run))
		} else if n.Detail != "" {
			fmt.Fprintf(out, "  next (%s, %s): %s\n", termsafe.Visible(n.Who), termsafe.Visible(n.Where), termsafe.Visible(n.Detail))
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

func runAccessAggregate(deps accessDeps, getenv func(string) string, stdin io.Reader, stdout *os.File, jsonMode bool) int {
	sources := map[string]json.RawMessage{
		"github":   fetchBrokerSourceStatus(deps.sourceTimeout, getenv(ghbroker.EndpointEnv), "github", "if GitHub access is intended, ask the human to run `yolo pack add github` on the host", func(ctx context.Context) ([]byte, int) { return deps.ghCall(ctx, "status", nil, stdin) }),
		"git":      fetchBrokerSourceStatus(deps.sourceTimeout, getenv(gitremote.EndpointEnv), "git", "ask the human to run `yolo check` on the host, then relaunch", func(ctx context.Context) ([]byte, int) { return deps.gitCall(ctx, "status", nil, getenv) }),
		"mcp-auth": fetchMCPAuthSourceStatus(deps.sourceTimeout, getenv(mcpAuthEndpointEnv), deps.mcpCall),
	}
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
	for _, name := range []string{"github", "git"} {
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
	fmt.Fprintf(out, "mcp-auth broker: %s\n", termsafe.Visible(wrapper.State))
	for _, row := range wrapper.Status.Once {
		fmt.Fprintf(out, "  %s: %s\n", termsafe.Visible(row.Name), termsafe.Visible(row.State))
		if row.NextStep != "" {
			fmt.Fprintf(out, "    next: %s\n", termsafe.Visible(row.NextStep))
		}
	}
	if wrapper.Next != "" {
		fmt.Fprintf(out, "  next: %s\n", termsafe.Visible(wrapper.Next))
	}
}

func renderLoopholeSnapshotSection(out *os.File, s accessLoopholeSection) {
	if s.State != "present" {
		fmt.Fprintf(out, "loopholes: %s\n", termsafe.Visible(s.State))
		if s.Next != "" {
			fmt.Fprintf(out, "  next: %s\n", termsafe.Visible(s.Next))
		}
		return
	}
	if len(s.Items) == 0 {
		fmt.Fprintln(out, "loopholes: none")
		return
	}
	fmt.Fprintln(out, "loopholes:")
	for _, item := range s.Items {
		fmt.Fprintf(out, "  %s:\n", termsafe.Visible(item.Loophole))
		names := make([]string, 0, len(item.Kinds))
		for k := range item.Kinds {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			kind := item.Kinds[k]
			line := fmt.Sprintf("    %s: %s", termsafe.Visible(k), termsafe.Visible(string(kind.Standing)))
			if len(kind.Values) > 0 {
				vals := make([]string, len(kind.Values))
				for i, v := range kind.Values {
					vals[i] = termsafe.Visible(v)
				}
				line += " (" + strings.Join(vals, ", ") + ")"
			}
			fmt.Fprintln(out, line)
			if next := item.Next[k]; next != "" {
				fmt.Fprintf(out, "      next: %s\n", termsafe.Visible(next))
			}
		}
	}
}
