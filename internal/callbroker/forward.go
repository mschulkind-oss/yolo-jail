package callbroker

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// dialForward and forwardNow are the forwarder's dial and clock; tests observe the deadline it sets.
var (
	dialForward = svcendpoint.Dial
	forwardNow  = time.Now
)

// ForwardCLI is the confined side of a selected pack's intercept. The name only
// selects the launch-published endpoint; it cannot assert a host identity or grant.
func ForwardCLI(name, op string, argv []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	refuse := func() int {
		fmt.Fprintln(stderr, "This command's host broker is not running in this jail. Ask the human to run yolo check on the host, which says why, then start a new jail.")
		return 69
	}
	if !loopholedecl.ValidBrokerSourceName(name) || len(argv) == 0 || (op != "act" && op != "evaluate" && op != "ask") {
		fmt.Fprintln(stderr, "This command was started with arguments yolo cannot use, so nothing ran. Run the command the way the pack's documentation shows.")
		return 64
	}
	return forwardCall(name, op, argv, stdin, stdout, stderr, getenv, refuse)
}

// ForwardAccess reads live standing or evaluates/files a call-broker request
// through a selected pack's endpoint for `yolo access`.
func ForwardAccess(name, op string, argv []string, stdin io.Reader, getenv func(string) string, stderr io.Writer) ([]byte, int) {
	refuse := func() int {
		fmt.Fprintln(stderr, "This command's host broker is not running in this jail. Ask the human to run yolo check on the host, which says why, then start a new jail.")
		return 69
	}
	if !loopholedecl.ValidBrokerSourceName(name) || (op != "status" && op != "evaluate" && op != "ask") || (op != "status" && len(argv) == 0) {
		fmt.Fprintln(stderr, "yolo access was given arguments it cannot use, so nothing ran. Run yolo access --help to see how to call it.")
		return nil, 64
	}
	var out limitedBuffer
	out.limit = 1 << 20
	code := forwardCall(name, op, argv, stdin, &out, stderr, getenv, refuse)
	if code != 0 {
		return nil, code
	}
	if out.overflow {
		fmt.Fprintln(stderr, "The broker's answer was too large to read, so nothing ran. Ask the human to run yolo check on the host.")
		return nil, 69
	}
	return out.buf, 0
}

type limitedBuffer struct {
	buf      []byte
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(b.buf)+len(p) > b.limit {
		b.overflow = true
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func forwardCall(name, op string, argv []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, refuse func() int) int {
	endpoint := svcendpoint.ResolveEndpoint(name, getenv(paths.ServiceEnvVarPrefix+paths.ServiceEnvSlug(name)+paths.ServiceEnvVarSuffix))
	if endpoint == "" {
		if refusal, ok := ungrantedRefusal(name, getenv); ok {
			fmt.Fprint(stderr, refusal.Text())
			return loopholegrant.RefusedExit
		}
		return refuse()
	}
	body := map[string]any{"op": op}
	negotiateStdin := false
	if op != "status" {
		body["argv"] = argv
		if name == "aws-broker" {
			if fence := getenv("YOLO_AWS_FENCE"); fence != "" {
				body["aws_fence"] = fence
			}
		}
		if stdin != nil {
			if op == "act" {
				// Defer reading stdin until the host classifier decides whether this
				// command needs upfront buffered stdin (for stdin_sha256 binding) or
				// live full-duplex bidirectional streaming (e.g. ProxyCommand tunnels).
				body["stdin_mode"] = "negotiate"
				negotiateStdin = true
			} else {
				// The handler caps base64 stdin at 4 MiB. Never silently truncate canonical bytes.
				data, err := readBufferedStdin(stdin)
				if err != nil {
					fmt.Fprintln(stderr, "The input to this command is larger than 3 MiB, so nothing ran. Send less input.")
					return 64
				}
				body["stdin"] = base64.StdEncoding.EncodeToString(data)
			}
		}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return refuse()
	}
	conn, err := dialForward(endpoint, forwardDialBudget)
	if err != nil {
		return refuse()
	}
	defer conn.Close()
	deadline := func() time.Time {
		if name == "aws-broker" && op == "act" && isEBSUploadArgv(argv) {
			return forwardNow().Add(ebsUploadBudget + connectionBudget)
		}
		return connectionDeadline(forwardNow())
	}
	_ = conn.SetDeadline(deadline())
	if err := frameproto.WriteRequest(conn, payload); err != nil {
		return refuse()
	}
	var sink *localOutputSink
	defer func() {
		if sink != nil {
			sink.abort()
		}
	}()
	sawStdout := false
	stdinHandled := !negotiateStdin
	streamingStdin := false
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			return refuse()
		}
		if !streamingStdin {
			_ = conn.SetDeadline(deadline())
		}
		switch f.StreamID {
		case frameproto.StreamControl:
			if op != "act" || sawStdout {
				return refuse()
			}
			var ctrl cliControlFrame
			dec := json.NewDecoder(bytes.NewReader(f.Payload))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&ctrl); err != nil {
				return refuse()
			}
			switch {
			case ctrl.BufferStdin:
				if stdinHandled || ctrl.StreamStdin || ctrl.OutputFile != "" {
					return refuse()
				}
				stdinHandled = true
				data, err := readBufferedStdin(stdin)
				if err != nil {
					fmt.Fprintln(stderr, "The input to this command is larger than 3 MiB, so nothing ran. Send less input.")
					return 64
				}
				if err := frameproto.WriteRequest(conn, data); err != nil {
					return refuse()
				}
			case ctrl.StreamStdin:
				if streamingStdin || ctrl.BufferStdin || ctrl.OutputFile != "" {
					return refuse()
				}
				stdinHandled = true
				streamingStdin = true
				// Bidirectional sessions (SSH / rsync / port forwarding) can outlive the
				// short non-streaming command budget and remain idle between frames.
				_ = conn.SetDeadline(time.Time{})
				go pumpStdinFrames(conn, stdin)
			case ctrl.OutputFile != "":
				if sink != nil || ctrl.OutputFile == "-" || strings.ContainsAny(ctrl.OutputFile, "\x00\r\n") {
					return refuse()
				}
				opened, err := openLocalOutputSink(ctrl.OutputFile)
				if err != nil {
					fmt.Fprintf(stderr, "Could not open output file %q: %v. Check that the parent directory exists and is writable, then run the command again.\n", ctrl.OutputFile, err)
					return 1
				}
				sink = opened
			default:
				return refuse()
			}
		case frameproto.StreamStdout:
			sawStdout = true
			if sink != nil {
				if _, err := sink.Write(f.Payload); err != nil {
					fmt.Fprintf(stderr, "Failed writing output file %q: %v. Check free disk space and permissions, then run the command again.\n", sink.dest, err)
					return 1
				}
			} else {
				_, _ = stdout.Write(f.Payload)
			}
		case frameproto.StreamStderr:
			_, _ = stderr.Write(f.Payload)
		case frameproto.StreamExit:
			rc, err := frameproto.ExitCode(f.Payload)
			if err != nil {
				return refuse()
			}
			if sink != nil {
				if rc == 0 {
					if err := sink.commit(); err != nil {
						fmt.Fprintf(stderr, "Failed finishing output file %q: %v. Check free disk space and permissions, then run the command again.\n", sink.dest, err)
						return 1
					}
					sink = nil
				} else {
					sink.abort()
					sink = nil
				}
			}
			return rc
		}
	}
}

func readBufferedStdin(stdin io.Reader) ([]byte, error) {
	if stdin == nil {
		return nil, nil
	}
	if f, ok := stdin.(*os.File); ok && tty.IsTerminalFile(f) {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(stdin, 3<<20+1))
	if err != nil || len(data) > 3<<20 {
		return nil, fmt.Errorf("stdin exceeds 3 MiB")
	}
	return data, nil
}

func pumpStdinFrames(w io.Writer, stdin io.Reader) {
	if stdin == nil {
		_, _ = frameproto.WriteFrame(w, frameproto.StreamStdin, nil)
		return
	}
	buf := make([]byte, 32*1024)
	for {
		n, err := stdin.Read(buf)
		if n > 0 {
			if _, werr := frameproto.WriteFrame(w, frameproto.StreamStdin, buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if err == io.EOF {
				_, _ = frameproto.WriteFrame(w, frameproto.StreamStdin, nil)
			}
			return
		}
	}
}

// localOutputSink streams stdout frames directly to a jail-local file path with
// O(1) memory. Regular file destinations use an atomic temp-file + rename so a
// failed or interrupted transfer never leaves a truncated file behind.
type localOutputSink struct {
	dest    string
	tmpPath string
	file    *os.File
}

func openLocalOutputSink(dest string) (*localOutputSink, error) {
	if info, err := os.Stat(dest); err == nil {
		if info.IsDir() {
			return nil, fmt.Errorf("destination is a directory; pass a file path")
		}
		if !info.Mode().IsRegular() {
			f, err := os.OpenFile(dest, os.O_WRONLY, 0)
			if err != nil {
				return nil, err
			}
			return &localOutputSink{dest: dest, file: f}, nil
		}
	}
	dir := filepath.Dir(dest)
	tmp, err := os.CreateTemp(dir, ".yolo-sink-*")
	if err != nil {
		return nil, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	return &localOutputSink{dest: dest, tmpPath: tmp.Name(), file: tmp}, nil
}

func (s *localOutputSink) Write(p []byte) (int, error) {
	return s.file.Write(p)
}

func (s *localOutputSink) commit() error {
	closeErr := s.file.Close()
	if closeErr != nil {
		if s.tmpPath != "" {
			_ = os.Remove(s.tmpPath)
		}
		return closeErr
	}
	if s.tmpPath != "" {
		if err := os.Rename(s.tmpPath, s.dest); err != nil {
			_ = os.Remove(s.tmpPath)
			return err
		}
	}
	return nil
}

func (s *localOutputSink) abort() {
	if s.file != nil {
		_ = s.file.Close()
	}
	if s.tmpPath != "" {
		_ = os.Remove(s.tmpPath)
	}
}

// ungrantedRefusal is the §5 refusal the launch named for this loophole when it holds no grant
// (YOLO_LOOPHOLE_NO_GRANT_<SLUG>, loopholegrant.Refusal.MarshalEnv). Its absence means the
// broker's endpoint is missing for another reason, so the caller keeps the not-running text.
func ungrantedRefusal(name string, getenv func(string) string) (loopholegrant.Refusal, bool) {
	raw := getenv(paths.LoopholeNoGrantEnv(name))
	if raw == "" {
		return loopholegrant.Refusal{}, false
	}
	return loopholegrant.ParseEnvRefusal(raw, loopholegrant.Refusal{Client: name, Pack: name, Access: name}), true
}
