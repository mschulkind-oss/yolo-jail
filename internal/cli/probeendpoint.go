package cli

// probeendpoint.go is `yolo internal probe-endpoint`: the witness `yolo config apply` runs INSIDE a
// jail after its background yolo process has started a host broker there. Only the jail can answer
// whether the read-only mount shows the file and its network reaches the port. Hidden: its caller is
// that apply (internal/cli/run/liveapplybrokers.go).

import (
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const probeEndpointUsage = "usage: yolo internal " + run.ProbeEndpointVerb + " <name> --cert-sha256 <hex> [--timeout <duration>]"

// probeEndpointRetry is the wait between attempts.
const probeEndpointRetry = 200 * time.Millisecond

// runProbeEndpoint exits 0 once the live endpoint is proven, 1 when it was not in time, with the last
// reason on stderr, and 2 on misuse.
func runProbeEndpoint(args []string, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "" || args[0][0] == '-' {
		fmt.Fprintln(stderr, probeEndpointUsage)
		return 2
	}
	fs := flag.NewFlagSet(run.ProbeEndpointVerb, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cert := fs.String("cert-sha256", "", "")
	timeout := fs.Duration("timeout", 5*time.Second, "")
	if err := fs.Parse(args[1:]); err != nil || *cert == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, probeEndpointUsage)
		return 2
	}
	deadline := time.Now().Add(*timeout)
	for {
		// The first attempt always runs; only retries stop at the deadline.
		err := probeLiveEndpoint(svcendpoint.LiveEndpointPath(args[0]), *cert, deadline)
		if err == nil {
			return 0
		}
		if time.Until(deadline) <= probeEndpointRetry {
			fmt.Fprintln(stderr, termsafe.Visible(err.Error()))
			return 1
		}
		time.Sleep(probeEndpointRetry)
	}
}

// probeLiveEndpoint is one attempt: a regular file, a readable endpoint, the certificate the keeper
// reported, then a pinned TLS handshake with the token accepted.
func probeLiveEndpoint(path, certSHA string, deadline time.Time) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	ep, err := svcendpoint.Read(path)
	if err != nil {
		return err
	}
	if got := ep.CertSHA256(); got != certSHA {
		return fmt.Errorf("%s pins certificate %s, not the %s this jail's background yolo process published", path, got, certSHA)
	}
	conn, err := svcendpoint.DialUntil(path, deadline)
	if err != nil {
		return err
	}
	return conn.Close()
}
