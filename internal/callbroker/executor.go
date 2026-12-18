package callbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/awsec2"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// streamCaptureLimit bounds the in-memory prefix captured during live streaming
// for post-execution classifier extraction (joins_working_set) and error hints.
const streamCaptureLimit = classifierLimit / 4

// pinnedCLI is a host-only executor identity; the jail cannot set its path,
// working directory, environment or credential destination. The handler invokes
// it only after the current authority transaction admits a classified call.
type pinnedCLI struct {
	bin          string
	path         string
	sha256       string
	env          []string
	packExecutor bool
}

var hostEnvName = regexp.MustCompile(`\A[A-Z_][A-Z0-9_]*\z`)

func captureHostEnv(envFromHost []string) ([]string, error) {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	seen := map[string]bool{"PATH": true, "HOME": true}
	for _, name := range envFromHost {
		if !hostEnvName.MatchString(name) {
			return nil, errors.New("the pack declares host environment names that are not valid, so nothing ran. This is a bug in the pack: report it to the pack's author")
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env, nil
}

func resolvePinnedProgramIdentity(role, token, expectedPack string, identities map[string]loopholedecl.CallBrokerProgramIdentity) (loopholedecl.CallBrokerProgramIdentity, error) {
	if !strings.HasPrefix(token, "{program:") || !strings.HasSuffix(token, "}") {
		return loopholedecl.CallBrokerProgramIdentity{}, fmt.Errorf("selected %s is not a {program:<bin>} identity", role)
	}
	name := strings.TrimSuffix(strings.TrimPrefix(token, "{program:"), "}")
	identity, ok := identities[name]
	if !ok || identity.Bin != name || identity.Path == "" || identity.SHA256 == "" || !filepath.IsAbs(identity.Path) {
		return loopholedecl.CallBrokerProgramIdentity{}, fmt.Errorf("selected %s identity is unavailable", role)
	}
	if expectedPack != "" && identity.Pack != "" && identity.Pack != expectedPack {
		return loopholedecl.CallBrokerProgramIdentity{}, fmt.Errorf("selected %s identity pack mismatch", role)
	}
	resolved, err := filepath.EvalSymlinks(identity.Path)
	if err != nil || resolved != identity.Path {
		return loopholedecl.CallBrokerProgramIdentity{}, fmt.Errorf("selected %s path changed", role)
	}
	file, err := os.Open(identity.Path)
	if err != nil {
		return loopholedecl.CallBrokerProgramIdentity{}, err
	}
	info, statErr := file.Stat()
	if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		file.Close()
		return loopholedecl.CallBrokerProgramIdentity{}, fmt.Errorf("selected %s is not a regular executable", role)
	}
	h := sha256.New()
	_, err = io.Copy(h, file)
	closeErr := file.Close()
	if err != nil || closeErr != nil || hex.EncodeToString(h.Sum(nil)) != identity.SHA256 {
		return loopholedecl.CallBrokerProgramIdentity{}, fmt.Errorf("selected %s checksum changed", role)
	}
	return identity, nil
}

func pinPackExecutor(executor, expectedPack string, identities map[string]loopholedecl.CallBrokerProgramIdentity, envFromHost []string) (pinnedCLI, error) {
	identity, err := resolvePinnedProgramIdentity("executor", executor, expectedPack, identities)
	if err != nil {
		return pinnedCLI{}, fmt.Errorf("%w. Restart the jail with the pack selected", err)
	}
	env, err := captureHostEnv(envFromHost)
	if err != nil {
		return pinnedCLI{}, err
	}
	return pinnedCLI{
		bin:          identity.Bin,
		path:         identity.Path,
		sha256:       identity.SHA256,
		env:          env,
		packExecutor: true,
	}, nil
}

func pinCLI(program string, envFromHost []string) (pinnedCLI, error) {
	if program == "" {
		return pinnedCLI{}, errors.New("the host program this pack runs is missing, so nothing ran. Install it on the host, then run the command again")
	}
	path, err := exec.LookPath(program)
	if err != nil {
		return pinnedCLI{}, fmt.Errorf("the host program %q is not available (%w), so nothing ran. Install it on the host, then run the command again", program, err)
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return pinnedCLI{}, fmt.Errorf("the host program %q changed after the jail started (%w), so nothing ran. Restart the jail", program, err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return pinnedCLI{}, err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return pinnedCLI{}, errors.New("the host program this pack runs is not a regular executable file, so nothing ran. Reinstall it on the host, then run the command again")
	}
	env, err := captureHostEnv(envFromHost)
	if err != nil {
		return pinnedCLI{}, err
	}
	p := pinnedCLI{bin: program, path: path, env: env}
	if p.sha256, err = p.checksum(); err != nil {
		return pinnedCLI{}, err
	}
	return p, nil
}

type CLIResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

func (p pinnedCLI) checksum() (string, error) {
	f, err := os.Open(p.path)
	if err != nil {
		return "", errors.New("the host program changed after the jail started, so nothing ran. Restart the jail")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", errors.New("the host program can no longer be run, so nothing ran. Reinstall it on the host, then run the command again")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", errors.New("yolo cannot check the host program, so nothing ran. Reinstall it on the host, then run the command again")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (p pinnedCLI) unchanged() error {
	got, err := p.checksum()
	if err != nil {
		return err
	}
	if got != p.sha256 {
		return errors.New("the host program changed after the jail started, so nothing ran. Restart the jail")
	}
	return nil
}

type completedExecutionError struct{ err error }

type completedWriteResponseError struct{ err error }

// hostLimitError is a refusal caused by a limit the broker itself enforces. Its message
// names only the limit, never host output, so it is safe to show the jail.
type hostLimitError struct {
	msg string
	err error
}

func (e hostLimitError) Error() string { return e.err.Error() }
func (e hostLimitError) Unwrap() error { return e.err }

// hostLimitMessage returns the plain refusal for a timeout failure.
func hostLimitMessage(err error) (string, bool) {
	var limit hostLimitError
	if errors.As(err, &limit) {
		return limit.msg, true
	}
	return "", false
}

func (e completedExecutionError) Error() string { return e.err.Error() }
func (e completedExecutionError) Unwrap() error { return e.err }

func (e completedWriteResponseError) Error() string { return e.err.Error() }
func (e completedWriteResponseError) Unwrap() error { return e.err }

func completedWriteResponse(err error) bool {
	var completed completedWriteResponseError
	return errors.As(err, &completed)
}

func executionCompleted(err error) bool {
	var completed completedExecutionError
	return errors.As(err, &completed)
}

type packExecutorInput struct {
	Argv        []string     `json:"argv"`
	StdinSHA256 string       `json:"stdin_sha256"`
	Stdin       string       `json:"stdin,omitempty"`
	Reads       [][]Resource `json:"reads,omitempty"`
	Writes      []Write      `json:"writes,omitempty"`
}

// run uses only a previously validated canonical call. It cannot be called by
// the jail or classifier: the live daemon must first verify the same digest
// against its store and spend an exact grant in the dispatch transaction.
func (p pinnedCLI) run(ctx context.Context, canonical Classification, originalStdin []byte) (CLIResult, error) {
	if p.path == "" || !filepath.IsAbs(p.path) || len(canonical.Argv) == 0 ||
		canonical.StdinSHA256 != fmt.Sprintf("%x", sha256.Sum256(originalStdin)) {
		return CLIResult{}, errors.New("the command or its input changed after yolo checked it, so nothing ran. Run the command again")
	}
	for _, word := range canonical.Argv {
		if strings.ContainsRune(word, 0) {
			return CLIResult{}, errors.New("the pack built a command yolo cannot run, so nothing ran. This is a bug in the pack: report it to the pack's author. Running it again will fail the same way")
		}
	}
	if err := p.unchanged(); err != nil {
		return CLIResult{}, err
	}
	var cmd *exec.Cmd
	if p.packExecutor {
		payload, err := json.Marshal(packExecutorInput{
			Argv:        canonical.Argv,
			StdinSHA256: canonical.StdinSHA256,
			Stdin:       base64.StdEncoding.EncodeToString(originalStdin),
			Reads:       canonical.Reads,
			Writes:      canonical.Writes,
		})
		if err != nil {
			return CLIResult{}, fmt.Errorf("cannot encode canonical call for pack executor: %w", err)
		}
		cmd = exec.Command(p.path)
		cmd.Stdin = bytes.NewReader(payload)
	} else {
		cmd = exec.Command(p.path, canonical.Argv...)
		cmd.Stdin = bytes.NewReader(originalStdin)
	}
	cmd.Dir = "/"
	// A routed call runs on a copy of the captured environment with its declared edit
	// applied; the pinned environment itself is never mutated (design 7.1).
	rc := routedContextOf(ctx)
	cmd.Env = rc.environment(p.env)
	if fence, ok := awsEC2FenceOf(ctx); ok {
		cmd.Env = awsec2.ApplyFenceEnv(cmd.Env, fence)
	}
	if se := streamExecutionOf(ctx); se != nil {
		return p.runStreaming(se, rc, canonical, cmd)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := runOwnedGroup(ctx, cmd)
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return CLIResult{}, fmt.Errorf("the host program failed (%w), so the command did not finish. Check that the program works on the host, then run the command again", err)
	}
	if ctx.Err() != nil {
		stopped := fmt.Errorf("the host program timed out or was stopped (%w). Check the host, then run the command again", ctx.Err())
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return CLIResult{}, hostLimitError{msg: fmt.Sprintf("the host program did not finish within the %d-second command limit, so it was stopped and nothing was returned. Try a smaller request, then run the command again", int(cliHandlerCallBudget/time.Second)), err: stopped}
		}
		return CLIResult{}, stopped
	}
	result := CLIResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if err == nil {
		return result, nil
	}
	result.ExitCode = exit.ExitCode()
	var lastByte byte
	if len(result.Stderr) > 0 {
		lastByte = result.Stderr[len(result.Stderr)-1]
	}
	if hint := awsNoCredentialsHint(p.bin, rc, canonical, result.Stderr, lastByte, int64(len(result.Stderr))); len(hint) > 0 {
		result.Stderr = append(result.Stderr, hint...)
	}
	if hint := awsSessionManagerPluginHint(p.bin, result.Stderr, lastByte, int64(len(result.Stderr))); len(hint) > 0 {
		result.Stderr = append(result.Stderr, hint...)
	}
	return result, nil
}

func (p pinnedCLI) runStreaming(se *streamExecution, rc *routedContext, canonical Classification, cmd *exec.Cmd) (CLIResult, error) {
	runCtx, cancelRun := context.WithCancel(se.execCtx)
	defer cancelRun()
	var stdinW *io.PipeWriter
	if canonical.StreamStdin {
		var stdinR *io.PipeReader
		stdinR, stdinW = io.Pipe()
		cmd.Stdin = stdinR
		defer stdinR.Close()
		defer stdinW.Close()
	} else {
		gone, stopWatch := watchDisconnect(se.conn)
		defer stopWatch()
		watchDone := make(chan struct{})
		defer close(watchDone)
		go func() {
			select {
			case <-gone:
				cancelRun()
			case <-watchDone:
			}
		}()
	}
	stdoutW := &teeStreamWriter{sink: se.stdout, onErr: cancelRun, limit: streamCaptureLimit}
	stderrW := &teeStreamWriter{sink: se.stderr, onErr: cancelRun, limit: streamCaptureLimit}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	se.streamed.Store(true)
	if canonical.OutputFile != "" && se.control != nil {
		ctrl, err := json.Marshal(cliControlFrame{OutputFile: canonical.OutputFile})
		if err != nil {
			return CLIResult{}, fmt.Errorf("cannot encode output sink control frame: %w", err)
		}
		if err := se.control(ctrl); err != nil {
			return CLIResult{}, fmt.Errorf("the host program output stream closed (%w)", err)
		}
	}
	if canonical.StreamStdin && se.control != nil {
		ctrl, err := json.Marshal(cliControlFrame{StreamStdin: true})
		if err != nil {
			return CLIResult{}, fmt.Errorf("cannot encode stream stdin control frame: %w", err)
		}
		if err := se.control(ctrl); err != nil {
			return CLIResult{}, fmt.Errorf("the host program input stream closed (%w)", err)
		}
		// Pump client StreamStdin frames into cmd.Stdin. This goroutine owns reading
		// se.conn so no second reader (such as watchDisconnect) races with frame boundaries;
		// a client disconnect closes stdinW and cancels runCtx to reap the host process group.
		go func(w *io.PipeWriter) {
			defer w.Close()
			for {
				f, err := frameproto.ReadFrameBounded(se.conn, 1<<20)
				if err != nil {
					cancelRun()
					return
				}
				if f.StreamID != frameproto.StreamStdin {
					cancelRun()
					return
				}
				if len(f.Payload) == 0 {
					_ = w.Close()
					continue
				}
				if _, err := w.Write(f.Payload); err != nil {
					return
				}
			}
		}(stdinW)
	}
	err := runOwnedGroup(runCtx, cmd)
	if stdinW != nil {
		_ = stdinW.Close()
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return CLIResult{}, fmt.Errorf("the host program failed (%w), so the command did not finish. Check that the program works on the host, then run the command again", err)
	}
	if runCtx.Err() != nil {
		return CLIResult{}, fmt.Errorf("the host program was stopped (%w). Check the host, then run the command again", runCtx.Err())
	}
	if stdoutW.writeErr != nil {
		return CLIResult{}, fmt.Errorf("the host program output stream closed (%w)", stdoutW.writeErr)
	}
	if stderrW.writeErr != nil {
		return CLIResult{}, fmt.Errorf("the host program error stream closed (%w)", stderrW.writeErr)
	}
	result := CLIResult{Stdout: stdoutW.capture.Bytes(), Stderr: stderrW.capture.Bytes()}
	if err == nil {
		return result, nil
	}
	result.ExitCode = exit.ExitCode()
	if hint := awsNoCredentialsHint(p.bin, rc, canonical, result.Stderr, stderrW.lastByte, stderrW.total); len(hint) > 0 {
		_ = se.stderr(hint)
		result.Stderr = append(result.Stderr, hint...)
	}
	if hint := awsSessionManagerPluginHint(p.bin, result.Stderr, stderrW.lastByte, stderrW.total); len(hint) > 0 {
		_ = se.stderr(hint)
		result.Stderr = append(result.Stderr, hint...)
	}
	return result, nil
}

// awsSessionManagerPluginHint appends a Happy Path hint when host `aws ssm start-session`
// fails because `session-manager-plugin` is not installed on the host.
func awsSessionManagerPluginHint(bin string, stderr []byte, lastByte byte, total int64) []byte {
	if bin != "aws" {
		return nil
	}
	if !bytes.Contains(stderr, []byte("SessionManagerPlugin is not found")) {
		return nil
	}
	prefix := ""
	if total > 0 && lastByte != '\n' {
		prefix = "\n"
	}
	return []byte(fmt.Sprintf(
		"%syolo: `session-manager-plugin` is not installed on the host (SSM sessions run on the host, not inside the jail).\n"+
			"Ask the human to install AWS Session Manager Plugin on the host, then run the command again.\n",
		prefix,
	))
}

// awsNoCredentialsHint appends a plain-English Happy Path hint when the host `aws` CLI fails
// with NoCredentials / "Unable to locate credentials". Inside the jail, AWS CLI's own advice
// (`run "aws login"`) is a dead end because host credentials are routed on the host.
func awsNoCredentialsHint(bin string, rc *routedContext, canonical Classification, stderr []byte, lastByte byte, total int64) []byte {
	if bin != "aws" {
		return nil
	}
	if !bytes.Contains(stderr, []byte("Unable to locate credentials")) && !bytes.Contains(stderr, []byte("NoCredentials")) {
		return nil
	}
	prefix := ""
	if total > 0 && lastByte != '\n' {
		prefix = "\n"
	}
	if rc != nil && rc.Name != "" {
		return []byte(fmt.Sprintf(
			"%syolo: host AWS context %q had no active credentials (running `aws login` inside the jail cannot reach the host login).\n"+
				"Ask the human to refresh or check that AWS profile on the host.\n",
			prefix, rc.Name,
		))
	}
	target := awsBucketHintTarget(canonical)
	return []byte(fmt.Sprintf(
		"%syolo: the host's default AWS login had no credentials (no AWS_PROFILE was routed for this call, and running `aws login` inside the jail cannot reach the host login).\n"+
			"Ask the human to route a named host AWS profile on the host, for example:\n"+
			"  yolo allow aws read %s --profile <name>\n",
		prefix, target,
	))
}

func awsBucketHintTarget(canonical Classification) string {
	extract := func(chain []Resource) string {
		for _, r := range chain {
			if rest, ok := strings.CutPrefix(r.ID, "s3://"); ok && rest != "" {
				bucket, _, _ := strings.Cut(rest, "/")
				if bucket != "" {
					return "s3://" + bucket + "/"
				}
			}
		}
		return ""
	}
	for _, chain := range canonical.Reads {
		if target := extract(chain); target != "" {
			return target
		}
	}
	for _, w := range canonical.Writes {
		if target := extract(w.Chain); target != "" {
			return target
		}
	}
	return "s3://<bucket>/"
}

type cliControlFrame struct {
	OutputFile  string `json:"output_file,omitempty"`
	BufferStdin bool   `json:"buffer_stdin,omitempty"`
	StreamStdin bool   `json:"stream_stdin,omitempty"`
}

type streamExecution struct {
	execCtx    context.Context
	cancelExec context.CancelFunc
	conn       net.Conn
	stdout     func([]byte) error
	stderr     func([]byte) error
	control    func([]byte) error
	streamed   atomic.Bool
}

type streamExecutionKey struct{}

func newStreamExecution(shutdown context.Context, s *hostservice.Session) *streamExecution {
	execCtx, cancel := context.WithCancel(shutdown)
	return &streamExecution{
		execCtx:    execCtx,
		cancelExec: cancel,
		conn:       s.Conn(),
		stdout:     s.WriteStdout,
		stderr:     s.WriteStderr,
		control:    s.WriteControl,
	}
}

func (se *streamExecution) close() {
	if se != nil && se.cancelExec != nil {
		se.cancelExec()
	}
}

func withStreamExecution(ctx context.Context, se *streamExecution) context.Context {
	if se == nil {
		return ctx
	}
	return context.WithValue(ctx, streamExecutionKey{}, se)
}

func withoutStreamExecution(ctx context.Context) context.Context {
	return context.WithValue(ctx, streamExecutionKey{}, (*streamExecution)(nil))
}

func streamExecutionOf(ctx context.Context) *streamExecution {
	se, _ := ctx.Value(streamExecutionKey{}).(*streamExecution)
	return se
}

type teeStreamWriter struct {
	sink     func([]byte) error
	onErr    func()
	capture  bytes.Buffer
	limit    int
	lastByte byte
	total    int64
	writeErr error
}

func (w *teeStreamWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.lastByte = p[len(p)-1]
	w.total += int64(len(p))
	if rem := w.limit - w.capture.Len(); rem > 0 {
		n := len(p)
		if n > rem {
			n = rem
		}
		_, _ = w.capture.Write(p[:n])
	}
	if err := w.sink(p); err != nil {
		w.writeErr = err
		if w.onErr != nil {
			w.onErr()
		}
		return 0, err
	}
	return len(p), nil
}
