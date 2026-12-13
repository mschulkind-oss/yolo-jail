package callbroker

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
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
	endpoint := getenv(paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug(name) + paths.ServiceEnvVarSuffix)
	if endpoint == "" {
		return refuse()
	}
	body := map[string]any{"op": op}
	if op != "status" {
		body["argv"] = argv
		// The handler caps base64 stdin at 4 MiB. Never silently truncate canonical bytes.
		if stdin != nil {
			data, err := io.ReadAll(io.LimitReader(stdin, 3<<20+1))
			if err != nil || len(data) > 3<<20 {
				fmt.Fprintln(stderr, "The input to this command is larger than 3 MiB, so nothing ran. Send less input.")
				return 64
			}
			body["stdin"] = base64.StdEncoding.EncodeToString(data)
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
	_ = conn.SetDeadline(connectionDeadline(forwardNow()))
	if err := frameproto.WriteRequest(conn, payload); err != nil {
		return refuse()
	}
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			return refuse()
		}
		_ = conn.SetDeadline(connectionDeadline(forwardNow()))
		switch f.StreamID {
		case frameproto.StreamStdout:
			_, _ = stdout.Write(f.Payload)
		case frameproto.StreamStderr:
			_, _ = stderr.Write(f.Payload)
		case frameproto.StreamExit:
			rc, err := frameproto.ExitCode(f.Payload)
			if err != nil {
				return refuse()
			}
			return rc
		}
	}
}
