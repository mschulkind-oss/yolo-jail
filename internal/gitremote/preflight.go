package gitremote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
)

// PushPreflight is a client-side candidate, NOT a host-verified remote state or an
// authorization. No caller may transmit it until the host implements its own fresh
// receive-pack advertisement and verifies every old ID before deciding.
type PushPreflight struct {
	Commands         []gitproto.Command
	PushOptions      []string
	OldOIDsUntrusted bool
}

// PreparePush uses git's own dry-run selection through the yolo remote helper. It
// intentionally accepts only explicit destination refs: git's porcelain does not
// provide sufficient evidence to reconstruct implicit, wildcard or matching pushes.
// This is not exposed by ForwardAccess while the host has no verifier.
func PreparePush(remote string, arguments []string, dir string) (PushPreflight, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return preparePushContext(ctx, remote, arguments, dir)
}

func preparePushContext(ctx context.Context, remote string, arguments []string, dir string) (PushPreflight, error) {
	refuse := func(reason string) (PushPreflight, error) {
		return PushPreflight{}, fmt.Errorf("yolo could not predict this push: %s. Run `git push` with an explicit source:refs/heads/name (or :refs/heads/name to delete) to get the broker's answer", reason)
	}
	if !strings.HasPrefix(remote, "yolo::") || len(remote) == len("yolo::") {
		return refuse("the remote is not routed through the yolo git helper")
	}
	matches, err := effectivePushRouteMatches(ctx, dir, remote)
	if err != nil {
		return PushPreflight{}, preflightGitFailure(err, "cannot resolve Git's effective push URL before contacting the remote", refuse)
	}
	if !matches {
		return refuse("a git URL rewrite (insteadOf or pushInsteadOf) changes where the helper sends this push, so remove that rewrite and try again")
	}
	var specs, cliOptions, forceFlags []string
	for i := 0; i < len(arguments); i++ {
		arg := arguments[i]
		switch {
		case arg == "-o" || arg == "--push-option":
			if i+1 >= len(arguments) {
				return refuse("a push option has no value")
			}
			i++
			cliOptions = append(cliOptions, arguments[i])
		case strings.HasPrefix(arg, "--push-option="):
			cliOptions = append(cliOptions, strings.TrimPrefix(arg, "--push-option="))
		case strings.HasPrefix(arg, "-o") && len(arg) > 2:
			cliOptions = append(cliOptions, arg[2:])
		case isForcePushFlag(arg):
			forceFlags = append(forceFlags, arg)
		case strings.HasPrefix(arg, "-"):
			return refuse("yolo does not support the push flag " + arg)
		default:
			specs = append(specs, arg)
		}
	}
	if len(specs) == 0 {
		return refuse("the push names no explicit refspec")
	}
	for n, s := range specs {
		if !strings.Contains(s, ":") {
			full, err := resolveBareBranch(ctx, dir, s)
			if err != nil {
				return PushPreflight{}, preflightGitFailure(err, "ambiguous or unsupported refspec "+s, refuse)
			}
			if full == "" {
				return refuse("the refspec " + s + " is ambiguous or not supported")
			}
			s = full
			specs[n] = s
		}
		plain := strings.TrimPrefix(s, "+")
		source, dest, ok := strings.Cut(plain, ":")
		if !ok || dest == "" || strings.ContainsAny(plain, "*^~?[") || (source != "" && strings.HasPrefix(source, "-")) {
			return refuse("the refspec " + s + " is ambiguous or not supported")
		}
		valid, err := validDestination(ctx, dir, dest)
		if err != nil {
			return PushPreflight{}, preflightGitFailure(err, "ambiguous or unsupported refspec "+s, refuse)
		}
		if !valid {
			return refuse("the refspec " + s + " is ambiguous or not supported")
		}
	}
	options := cliOptions
	if len(cliOptions) == 0 {
		out, err := gitOutput(ctx, dir, "config", "--null", "--get-all", "push.pushOption")
		if err != nil {
			if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 1 {
				return PushPreflight{}, preflightGitFailure(err, "cannot read effective push.pushOption config", refuse)
			}
		} else {
			for _, option := range bytesToOptions(out) {
				if option == "" {
					options = nil // An empty configured value resets earlier push.pushOption values.
					continue
				}
				options = append(options, option)
			}
		}
	}
	for _, o := range options {
		if strings.ContainsAny(o, "\x00\n") {
			return refuse("a push option in effect cannot be sent to the broker")
		}
	}
	// Resolve only explicit sources, before contacting the remote. Git itself remains
	// responsible for deciding whether each ref updates, rejects or is up-to-date.
	resolved := make(map[string]string, len(specs))
	// fullSource maps a spec to the full ref name git reports for its source in
	// the trial push (git prints refs/heads/main for a source spelled main).
	fullSource := make(map[string]string, len(specs))
	for _, s := range specs {
		source, _, _ := strings.Cut(strings.TrimPrefix(s, "+"), ":")
		if source == "" {
			continue
		}
		id, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--end-of-options", source+"^{object}")
		if err != nil {
			return PushPreflight{}, preflightGitFailure(err, "local source "+source+" has no unambiguous object ID", refuse)
		}
		if !objectID(strings.TrimSpace(string(id))) {
			return refuse("the source " + source + " does not name exactly one commit in this repository")
		}
		resolved[s] = strings.TrimSpace(string(id))
		// A leading "-" was refused above; rev-parse echoes --end-of-options as output.
		if full, err := gitOutput(ctx, dir, "rev-parse", "--symbolic-full-name", source); err == nil {
			if names := strings.Fields(string(full)); len(names) == 1 {
				fullSource[s] = names[0]
			}
		}
	}
	// --no-verify keeps the repository's own .git/hooks/pre-push out of policy
	// prediction: the answer must come from the host broker, not from local hooks (AX-D1).
	dryArgs := []string{"push", "--dry-run", "--porcelain", "--no-verify"}
	for _, o := range cliOptions {
		dryArgs = append(dryArgs, "--push-option="+o)
	}
	dryArgs = append(dryArgs, forceFlags...)
	dryArgs = append(dryArgs, remote)
	dryArgs = append(dryArgs, specs...)
	dry, err := gitOutput(ctx, dir, dryArgs...)
	if err != nil {
		var termination *GitGroupTerminationError
		var exit *exec.ExitError
		if !errors.As(err, &termination) && errors.As(err, &exit) {
			return PushPreflight{}, &DryRunFailure{Cause: classifyDryRunFailure(dry), Stderr: strings.TrimSpace(string(dry))}
		}
		return PushPreflight{}, preflightGitFailure(err, "git's trial push failed (the ref may be rejected or the remote may be unreachable)", refuse)
	}
	// The remote's old IDs come from a separate helper-mediated read and are
	// explicitly untrusted. The later host verifier must check a fresh advertisement.
	oldBytes, err := gitOutput(ctx, dir, "ls-remote", "--refs", remote)
	if err != nil {
		return PushPreflight{}, preflightGitFailure(err, "cannot read the remote's candidate old refs through the helper", refuse)
	}
	old := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(oldBytes)), "\n") {
		if line == "" {
			continue
		}
		id, ref, ok := strings.Cut(line, "\t")
		if !ok || !objectID(id) || old[ref] != "" {
			return refuse("the remote's list of refs is ambiguous")
		}
		old[ref] = id
	}
	result := PushPreflight{PushOptions: options, OldOIDsUntrusted: true}
	seen := map[string]bool{}
	lines := strings.Split(strings.TrimSpace(string(dry)), "\n")
	if len(lines) < 3 || !strings.HasPrefix(lines[0], "To ") || lines[len(lines)-1] != "Done" {
		return refuse("git's trial push did not report every ref")
	}
	for _, line := range lines[1 : len(lines)-1] {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			return refuse("git's trial push returned a result yolo does not know")
		}
		if fields[0] != "*" && fields[0] != " " && fields[0] != "+" && fields[0] != "-" && fields[0] != "=" {
			return refuse("git's trial push rejected or skipped a ref (" + fields[0] + ")")
		}
		src, dst, ok := strings.Cut(fields[1], ":")
		if !ok {
			return refuse("git's trial push did not name the ref it selected")
		}
		var spec string
		for _, s := range specs {
			a, b, _ := strings.Cut(strings.TrimPrefix(s, "+"), ":")
			if (a == src || fullSource[s] != "" && fullSource[s] == src) && b == dst {
				if spec != "" {
					return refuse("more than one refspec selects the same ref")
				}
				spec = s
			}
		}
		if spec == "" || seen[spec] {
			return refuse("git's trial push selected a ref that none of your refspecs names")
		}
		seen[spec] = true
		if fields[0] == "=" || strings.Contains(fields[2], "[up to date]") {
			return refuse("this ref is already up to date, so there is nothing to push")
		}
		id := resolved[spec]
		prior := old[dst]
		if fields[0] == "*" && prior != "" || fields[0] != "*" && prior == "" {
			return refuse("the remote ref changed during the trial push")
		}
		if id == "" {
			width := 40
			if prior != "" {
				width = len(prior)
			}
			id = strings.Repeat("0", width)
		}
		if prior == "" {
			prior = strings.Repeat("0", len(id))
		}
		if len(prior) != len(id) {
			return refuse("the remote and this repository use different object ID formats")
		}
		result.Commands = append(result.Commands, gitproto.Command{Old: prior, New: id, Ref: dst})
	}
	if len(seen) != len(specs) || len(result.Commands) == 0 {
		return refuse("git's trial push did not select every ref you named")
	}
	return result, nil
}

// isForcePushFlag reports the standard force flags yolo passes through to git's
// trial push: -f, --force, and --force-with-lease with or without a value.
func isForcePushFlag(arg string) bool {
	return arg == "-f" || arg == "--force" || arg == "--force-with-lease" || strings.HasPrefix(arg, "--force-with-lease=")
}

// resolveBareBranch turns a bare local branch name (optionally prefixed with +)
// into name-to-name refs/heads form. It returns "" when the name is not exactly
// one local branch: a full ref, a pattern, a missing branch, or a name that a tag
// also uses (git itself calls that ambiguous).
func resolveBareBranch(ctx context.Context, dir, spec string) (string, error) {
	force := strings.HasPrefix(spec, "+")
	name := strings.TrimPrefix(spec, "+")
	if name == "" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "refs/") || strings.ContainsAny(name, "*^~?[\\ ") {
		return "", nil
	}
	exists := func(ref string) (bool, error) {
		_, err := gitOutput(ctx, dir, "show-ref", "--verify", "--quiet", ref)
		if err == nil {
			return true, nil
		}
		if e, ok := err.(*exec.ExitError); ok && e.ExitCode() == 1 {
			return false, nil
		}
		return false, err
	}
	branch, err := exists("refs/heads/" + name)
	if err != nil || !branch {
		return "", err
	}
	tag, err := exists("refs/tags/" + name)
	if err != nil || tag {
		return "", err
	}
	full := "refs/heads/" + name + ":refs/heads/" + name
	if force {
		full = "+" + full
	}
	return full, nil
}

// urlRewrite is one effective url.<base>.insteadOf or pushInsteadOf entry.
type urlRewrite struct {
	base   string
	prefix string
}

// effectivePushRouteMatches reads Git's effective rewrite list, including included and
// command-scope config, then applies Git's longest-prefix and pushInsteadOf precedence.
// Push and the separate ls-remote read must both remain on the helper URL.
func effectivePushRouteMatches(ctx context.Context, dir, remote string) (bool, error) {
	out, err := gitOutput(ctx, dir, "config", "--null", "--get-regexp", `^url\..*\.(insteadof|pushinsteadof)$`)
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok && e.ExitCode() == 1 {
			return true, nil
		}
		return false, err
	}
	if len(out) == 0 {
		return true, nil
	}
	var insteadOf, pushInsteadOf []urlRewrite
	for _, record := range bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0}) {
		key, value, ok := bytes.Cut(record, []byte{'\n'})
		if !ok {
			return false, fmt.Errorf("malformed Git URL rewrite config entry")
		}
		keyText := string(key)
		lowerKey := strings.ToLower(keyText)
		suffix := ".insteadof"
		target := &insteadOf
		if strings.HasSuffix(lowerKey, ".pushinsteadof") {
			suffix = ".pushinsteadof"
			target = &pushInsteadOf
		} else if !strings.HasSuffix(lowerKey, suffix) {
			continue
		}
		if !strings.HasPrefix(lowerKey, "url.") {
			return false, fmt.Errorf("malformed Git URL rewrite key %q", keyText)
		}
		base := keyText[len("url.") : len(keyText)-len(suffix)]
		*target = append(*target, urlRewrite{base: base, prefix: string(value)})
	}
	pushURL, pushMatched := applyURLRewrite(remote, pushInsteadOf)
	if !pushMatched {
		pushURL, _ = applyURLRewrite(remote, insteadOf)
	}
	fetchURL, _ := applyURLRewrite(remote, insteadOf)
	return pushURL == remote && fetchURL == remote, nil
}

// applyURLRewrite uses the first longest matching prefix, as Git does when config entries tie.
func applyURLRewrite(remote string, rewrites []urlRewrite) (string, bool) {
	longest := -1
	result := remote
	for _, rewrite := range rewrites {
		if len(rewrite.prefix) > longest && strings.HasPrefix(remote, rewrite.prefix) {
			longest = len(rewrite.prefix)
			result = rewrite.base + remote[len(rewrite.prefix):]
		}
	}
	return result, longest >= 0
}

func objectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func validDestination(ctx context.Context, dir, s string) (bool, error) {
	if !(strings.HasPrefix(s, "refs/heads/") || strings.HasPrefix(s, "refs/tags/")) {
		return false, nil
	}
	_, err := gitOutput(ctx, dir, "check-ref-format", s)
	return err == nil, err
}
func bytesToOptions(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	parts := bytes.Split(bytes.TrimSuffix(b, []byte{0}), []byte{0})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, string(p))
	}
	return out
}

// Every Git subprocess shares the caller's absolute deadline. The capture is capped
// across both streams, including a helper that floods before producing any refs.
const maxPreflightOutput = 1 << 20

// killOwnedGitGroup is called only while the leader is unreaped. Its PID still
// reserves the process-group ID, so a negative signal cannot hit a reused group.
func killOwnedGitGroup(pid int, signal func(int, syscall.Signal) error) error {
	return signal(-pid, syscall.SIGKILL)
}

var gitPreflightGroupSignal = syscall.Kill

func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return gitOutputWithGroupSignal(ctx, dir, gitPreflightGroupSignal, args...)
}

func gitOutputWithGroupSignal(ctx context.Context, dir string, signal func(int, syscall.Signal) error, args ...string) ([]byte, error) {
	return gitOutputWithReapHook(ctx, dir, signal, nil, args...)
}

func gitOutputWithReapHook(ctx context.Context, dir string, signal func(int, syscall.Signal) error, beforeReap func(), args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := exec.Command("git", args...)
	c.Dir = dir
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	c.Stdout, c.Stderr = writer, writer
	if err := c.Start(); err != nil {
		_ = writer.Close()
		return nil, err
	}
	_ = writer.Close()
	var groupCancel sync.Once
	var groupSignalErr error
	cancelGroup := func() { groupCancel.Do(func() { groupSignalErr = killOwnedGitGroup(c.Process.Pid, signal) }) }
	readDone := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			// Complete the owned group signal before closing an inherited FD.
			cancelGroup()
			_ = reader.Close()
		case <-readDone:
		}
	}()
	var out bytes.Buffer
	_, readErr := io.CopyN(&out, reader, maxPreflightOutput+1)
	if out.Len() > maxPreflightOutput {
		cancelGroup()
		readErr = errors.New("git preflight output exceeds limit")
	}
	close(readDone)
	<-watchDone
	// This is the final cancellation decision while Git's leader still reserves
	// its process group. Never resample ctx after Wait: a later deadline cannot
	// truthfully claim to have signaled a group whose identity has been released.
	outcomeErr := ctx.Err()
	if outcomeErr != nil {
		cancelGroup()
	} else if readErr == nil || errors.Is(readErr, io.EOF) {
		// EOF alone does not imply Git exited. Observe its exit without reaping
		// so a deadline can still signal the reserved group before Cmd.Wait.
		if err := waitUnreapedGit(ctx, c.Process.Pid); err != nil {
			outcomeErr = err
			cancelGroup()
		} else if err := ctx.Err(); err != nil {
			// A deadline coincident with observing exit still cancels before reap.
			outcomeErr = err
			cancelGroup()
		}
	}
	if groupSignalErr != nil {
		// A denied group kill cannot justify an unbounded Cmd.Wait. Poll only
		// briefly while the group identity is reserved; release the live process
		// handle if it does not exit, and disclose that it remains unreaped.
		return nil, failedGitGroupSignal(c, groupSignalErr, outcomeErr, readErr)
	}
	if beforeReap != nil {
		beforeReap()
	}
	waitErr := c.Wait()
	if outcomeErr != nil {
		return nil, outcomeErr
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	if waitErr != nil {
		// Keep what Git printed so a caller can name the cause of a failed run.
		return append([]byte(nil), out.Bytes()...), waitErr
	}
	return append([]byte(nil), out.Bytes()...), nil
}
