package callbroker

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

func TestSelectedCLIForwarderReachesAuthenticatedCoreHandlerWithoutWriteAuthority(t *testing.T) {
	h, _, marker, store := testCallHandler(t)
	root := filepath.Dir(marker)
	shortSocketDir, err := os.MkdirTemp(os.TempDir(), "cbf-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortSocketDir) })
	socket := filepath.Join(shortSocketDir, "upstream.sock")
	if len(socket) > 103 {
		t.Fatalf("fixture Unix socket path is too long (%d bytes): %q", len(socket), socket)
	}
	t.Logf("fixture upstream Unix socket path is %d bytes", len(socket))
	endpointDir := filepath.Join(root, "launch")
	if err := os.Mkdir(endpointDir, 0700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(endpointDir, "tasks.endpoint")
	stop := make(chan struct{})
	server := make(chan error, 1)
	front := make(chan error, 1)
	serverDone, frontStarted, frontDone := false, false, false
	go func() { server <- hostservice.ServeFrontedUnix(h.Handle, socket, stop) }()
	t.Cleanup(func() {
		close(stop)
		if !serverDone {
			select {
			case <-server:
			case <-time.After(5 * time.Second):
				t.Error("upstream server did not stop")
			}
		}
		if frontStarted && !frontDone {
			select {
			case <-front:
			case <-time.After(5 * time.Second):
				t.Error("front server did not stop")
			}
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		select {
		case err := <-server:
			serverDone = true
			t.Fatalf("upstream socket %q (%d bytes) failed before readiness: %v", socket, len(socket), err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("upstream socket %q (%d bytes) was not ready before timeout", socket, len(socket))
		}
		time.Sleep(time.Millisecond)
	}
	go func() { front <- svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, stop) }()
	frontStarted = true
	for !svcendpoint.Probe(endpoint) {
		select {
		case err := <-front:
			frontDone = true
			t.Fatalf("front failed before readiness: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("front not ready")
		}
		time.Sleep(time.Millisecond)
	}
	key := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug("tasks") + paths.ServiceEnvVarSuffix
	// The fixture pack's intercept uses the ordinary entrypoint-generated shell
	// content and the shipped yolo binary, not a private handler test adapter.
	binary := filepath.Join(root, "bin", "yolo")
	goTool, err := callBrokerTestGoTool()
	if err != nil {
		t.Fatalf("locate Go compiler for fixture forwarder: %v", err)
	}
	build := callBrokerTestBuild(goTool, binary, "../../cmd/yolo")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture's real forwarder binary: %v %s", err, output)
	}
	shimRoot := filepath.Join(root, "packroot", "test-pack")
	if err := os.MkdirAll(shimRoot, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"test-pack","contributes":[{"kind":"intercept","bin":"tasks","forward":["yolo","internal","call-broker-forward","tasks","--"]}]}`
	if err := os.WriteFile(filepath.Join(shimRoot, "pack.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	jailHome := filepath.Join(root, "jail-home")
	if err := os.Mkdir(jailHome, 0700); err != nil {
		t.Fatal(err)
	}
	boot := entrypoint.NewEnv(map[string]string{"JAIL_HOME": jailHome, "YOLO_PACK_ROOT": filepath.Dir(shimRoot)})
	if err := entrypoint.GenerateShims(boot); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(boot.BlockDir(), "tasks")
	if _, err := os.Stat(shim); err != nil {
		t.Fatalf("selected pack intercept missing: %v", err)
	}
	invoke := func(argv ...string) (int, string) {
		t.Helper()
		cmd := exec.Command(shim, argv...)
		cmd.Env = append(os.Environ(), key+"="+endpoint, "PATH="+filepath.Dir(binary)+":"+os.Getenv("PATH"))
		output, err := cmd.CombinedOutput()
		if err == nil {
			return 0, string(output)
		}
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), string(output)
		}
		t.Fatalf("fixture intercept failed to launch: %v", err)
		return -1, ""
	}
	if rc, output := invoke("read"); rc != 0 || !strings.Contains(output, `"ok":true`) {
		t.Fatalf("intercept read %d %q", rc, output)
	}
	if rc, _ := invoke("update", "a1"); rc != 75 {
		t.Fatalf("intercept write without live authority: %d", rc)
	}
	forward := func(op string, argv ...string) (int, string) {
		t.Helper()
		var out, errors bytes.Buffer
		rc := ForwardCLI("tasks", op, argv, nil, &out, &errors, func(k string) string {
			if k == key {
				return endpoint
			}
			return ""
		})
		return rc, out.String() + errors.String()
	}
	if rc, output := forward("act", "read"); rc != 0 || !strings.Contains(output, `"ok":true`) {
		t.Fatalf("selected read %d %q", rc, output)
	}
	if rc, output := forward("evaluate", "update", "a1"); rc != 0 || !strings.Contains(output, `"verdict":"asks"`) {
		t.Fatalf("prediction %d %q", rc, output)
	}
	if rc, _ := forward("ask", "update", "a1"); rc != 0 {
		t.Fatalf("ask: %d", rc)
	}
	if rc, _ := forward("act", "update", "a1"); rc != 75 {
		t.Fatalf("write without live authority: %d", rc)
	}
	if rc, _ := forward("act", "update", "a1", "b1"); rc != 64 {
		t.Fatalf("whole refused multiwrite: %d", rc)
	}
	if rc := ForwardCLI("tasks", "act", []string{"read"}, nil, &bytes.Buffer{}, &bytes.Buffer{}, func(string) string { return "" }); rc != 69 {
		t.Fatalf("unselected forward: %d", rc)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("forwarder ran host write: %v", err)
	}
	requests, grants, err := store.List()
	if err != nil || len(requests) != 0 || len(grants) != 0 {
		t.Fatalf("inert pack mutated store: %v %v %v", requests, grants, err)
	}
}

// End-to-end YOLO-JAIL-68 regression test through CLIHandler + ForwardCLI:
// binary stdout containing repeated occurrences of a 2-byte routed profile ("qa")
// plus NUL and high bytes survives byte-for-byte, while a real secret token is
// still redacted across the wire.
func TestForwardCLIBinaryStdoutPreservedWithShortRoutedProfile(t *testing.T) {
	var payload bytes.Buffer
	payload.Write([]byte("PK\x03\x04\x14\x00\x00\x00\x08\x00"))
	for i := 0; i < 166; i++ {
		payload.Write([]byte{0x00, byte(0x80 + (i % 0x80)), 'q', 'a', 0xff, 0x0a})
	}
	payloadFile := filepath.Join(shortCallBrokerTempDir(t), "fixture.zip")
	if err := os.WriteFile(payloadFile, payload.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SYNTHETIC_STATIC_KEY", "static-key-value")
	t.Setenv("SYNTHETIC_PROFILE_HOST", "qa")
	onceFixtureTOML = routedFixtureTOML
	onceFixtureProgram = func(home, marker string) string {
		return "#!/bin/sh\ncase \"$1\" in\n" +
			" read) cat '" + payloadFile + "' ;;\n" +
			" read-beta) printf 'token=%s profile=%s' \"$SYNTHETIC_HOST_TOKEN\" \"$SYNTHETIC_PROFILE_HOST\" ;;\n" +
			" *) exit 13 ;;\nesac\n"
	}
	t.Cleanup(func() { onceFixtureTOML, onceFixtureProgram = "", nil })
	f := selectedOnceFixture(t)
	routeAlpha(t, f, "qa")

	shortSocketDir := shortCallBrokerTempDir(t)
	socket := filepath.Join(shortSocketDir, "upstream.sock")
	endpointDir := filepath.Join(shortSocketDir, f.h.input.FrontJailID)
	if err := os.Mkdir(endpointDir, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(endpointDir, "tasks.endpoint")
	stop := make(chan struct{})
	server := make(chan error, 1)
	front := make(chan error, 1)
	go func() { server <- hostservice.ServeFrontedUnix(f.h.Handle, socket, stop) }()
	t.Cleanup(func() {
		close(stop)
		select {
		case <-server:
		case <-time.After(5 * time.Second):
			t.Error("upstream server did not stop")
		}
		select {
		case <-front:
		case <-time.After(5 * time.Second):
			t.Error("front server did not stop")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upstream socket not ready")
		}
		time.Sleep(time.Millisecond)
	}
	go func() { front <- svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, stop) }()
	for !svcendpoint.Probe(endpoint) {
		if time.Now().After(deadline) {
			t.Fatal("front not ready")
		}
		time.Sleep(time.Millisecond)
	}

	key := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug("tasks") + paths.ServiceEnvVarSuffix
	getenv := func(k string) string {
		if k == key {
			return endpoint
		}
		return ""
	}

	var out, errOut bytes.Buffer
	rc := ForwardCLI("tasks", "act", []string{"read"}, nil, &out, &errOut, getenv)
	if rc != 0 || errOut.Len() != 0 {
		t.Fatalf("ForwardCLI binary read failed: rc=%d stderr=%q", rc, errOut.String())
	}
	if !bytes.Equal(out.Bytes(), payload.Bytes()) {
		t.Fatalf("ForwardCLI corrupted binary stdout: got %d bytes, want %d bytes (delta=%+d)",
			out.Len(), payload.Len(), out.Len()-payload.Len())
	}

	out.Reset()
	errOut.Reset()
	rc = ForwardCLI("tasks", "act", []string{"read-beta"}, nil, &out, &errOut, getenv)
	if rc != 0 || out.String() != "token=synthetic-only-host-value profile=qa" {
		t.Fatalf("ForwardCLI raw output preservation failed: rc=%d stdout=%q stderr=%q",
			rc, out.String(), errOut.String())
	}
}

// End-to-end YOLO-JAIL-69 streaming test through CLIHandler + ForwardCLI:
// a >36 MiB binary payload (exceeding the removed 32 MiB cap) containing NULs,
// high bytes, and the host token streams live with exact byte-for-byte identity
// and zero redaction.
func TestForwardCLIStreamsOver36MiBBinaryPayloadWithoutCapOrRedaction(t *testing.T) {
	const totalBytes = 37 << 20 // 37 MiB > 32 MiB old cap
	payloadFile := filepath.Join(shortCallBrokerTempDir(t), "large.bin")
	fOut, err := os.OpenFile(payloadFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	wantHash := sha256.New()
	block := make([]byte, 1<<20)
	for i := range block {
		block[i] = byte(i * 31)
	}
	// Embed the host token inside the binary stream to verify zero redaction.
	copy(block[4096:], "synthetic-only-host-value")
	for written := 0; written < totalBytes; written += len(block) {
		block[0] = byte(written >> 20)
		if _, err := fOut.Write(block); err != nil {
			_ = fOut.Close()
			t.Fatal(err)
		}
		_, _ = wantHash.Write(block)
	}
	if err := fOut.Close(); err != nil {
		t.Fatal(err)
	}
	wantSum := wantHash.Sum(nil)

	onceFixtureProgram = func(home, marker string) string {
		return "#!/bin/sh\ncase \"$1\" in\n read) cat '" + payloadFile + "' ;;\n *) exit 13 ;;\nesac\n"
	}
	t.Cleanup(func() { onceFixtureProgram = nil })
	f := selectedOnceFixture(t)

	shortSocketDir := shortCallBrokerTempDir(t)
	socket := filepath.Join(shortSocketDir, "upstream.sock")
	endpointDir := filepath.Join(shortSocketDir, f.h.input.FrontJailID)
	if err := os.Mkdir(endpointDir, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(endpointDir, "tasks.endpoint")
	stop := make(chan struct{})
	server := make(chan error, 1)
	front := make(chan error, 1)
	go func() { server <- hostservice.ServeFrontedUnix(f.h.Handle, socket, stop) }()
	t.Cleanup(func() {
		close(stop)
		select {
		case <-server:
		case <-time.After(5 * time.Second):
			t.Error("upstream server did not stop")
		}
		select {
		case <-front:
		case <-time.After(5 * time.Second):
			t.Error("front server did not stop")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upstream socket not ready")
		}
		time.Sleep(time.Millisecond)
	}
	go func() { front <- svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, stop) }()
	for !svcendpoint.Probe(endpoint) {
		if time.Now().After(deadline) {
			t.Fatal("front not ready")
		}
		time.Sleep(time.Millisecond)
	}

	key := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug("tasks") + paths.ServiceEnvVarSuffix
	getenv := func(k string) string {
		if k == key {
			return endpoint
		}
		return ""
	}

	gotHash := sha256.New()
	var gotBytes int64
	var errOut bytes.Buffer
	rc := ForwardCLI("tasks", "act", []string{"read"}, nil, hashCountWriter{h: gotHash, n: &gotBytes}, &errOut, getenv)
	if rc != 0 || errOut.Len() != 0 {
		t.Fatalf("ForwardCLI 37 MiB stream failed: rc=%d stderr=%q", rc, errOut.String())
	}
	if gotBytes != totalBytes {
		t.Fatalf("streamed byte count = %d, want %d", gotBytes, totalBytes)
	}
	if !bytes.Equal(gotHash.Sum(nil), wantSum) {
		t.Fatalf("streamed 37 MiB payload SHA-256 mismatch")
	}
}

type hashCountWriter struct {
	h interface{ Write([]byte) (int, error) }
	n *int64
}

func (w hashCountWriter) Write(p []byte) (int, error) {
	*w.n += int64(len(p))
	return w.h.Write(p)
}

// Generic pack-declared local output sink test (zero vendor logic in core):
// a classifier sets Classification.OutputFile and rewrites the host command to
// stream to stdout. ForwardCLI streams the multi-MB binary payload directly into
// the local file atomically without writing a single byte to stdout, and aborts
// cleanly without leaving a partial file when the host command exits non-zero.
func TestForwardCLIGenericOutputFileStreamsMultiMBToLocalFile(t *testing.T) {
	const totalBytes = 4 << 20 // 4 MiB
	tmpDir := shortCallBrokerTempDir(t)
	payloadFile := filepath.Join(tmpDir, "source.bin")
	payload := make([]byte, totalBytes)
	for i := range payload {
		payload[i] = byte((i*37 + i>>8) & 0xff)
	}
	if err := os.WriteFile(payloadFile, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(tmpDir, "out")
	if err := os.Mkdir(outDir, 0o700); err != nil {
		t.Fatal(err)
	}
	destOK := filepath.Join(outDir, "artifact.bin")
	destFail := filepath.Join(outDir, "failed.bin")

	onceFixtureProgram = func(home, marker string) string {
		return "#!/bin/sh\ncase \"$1\" in\n" +
			" stream-ok) cat '" + payloadFile + "' ;;\n" +
			" stream-fail) printf 'partial-bytes'; printf 'boom\\n' >&2; exit 13 ;;\n" +
			" *) exit 1 ;;\nesac\n"
	}
	t.Cleanup(func() { onceFixtureProgram = nil })
	f := selectedOnceFixture(t)

	emptySHA := fmt.Sprintf("%x", sha256.Sum256(nil))
	classifierScript := fmt.Sprintf(`
body=$(cat)
case "$body" in
  *'"fetch-fail"'*)
    printf '%%s' '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["stream-fail"],"stdin_sha256":%q,"output_file":%q,"reads":[[{"type":"task","id":"a1"},{"type":"project","id":"team:alpha"}]]}}'
    ;;
  *)
    printf '%%s' '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["stream-ok"],"stdin_sha256":%q,"output_file":%q,"reads":[[{"type":"task","id":"a1"},{"type":"project","id":"team:alpha"}]]}}'
    ;;
esac
`, emptySHA, destFail, emptySHA, destOK)
	f.h.classifier.Identities = fixtureClassifier(t, classifierScript).Identities

	socket := filepath.Join(tmpDir, "upstream.sock")
	endpointDir := filepath.Join(tmpDir, f.h.input.FrontJailID)
	if err := os.Mkdir(endpointDir, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(endpointDir, "tasks.endpoint")
	stop := make(chan struct{})
	server := make(chan error, 1)
	front := make(chan error, 1)
	go func() { server <- hostservice.ServeFrontedUnix(f.h.Handle, socket, stop) }()
	t.Cleanup(func() {
		close(stop)
		select {
		case <-server:
		case <-time.After(5 * time.Second):
			t.Error("upstream server did not stop")
		}
		select {
		case <-front:
		case <-time.After(5 * time.Second):
			t.Error("front server did not stop")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upstream socket not ready")
		}
		time.Sleep(time.Millisecond)
	}
	go func() { front <- svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, stop) }()
	for !svcendpoint.Probe(endpoint) {
		if time.Now().After(deadline) {
			t.Fatal("front not ready")
		}
		time.Sleep(time.Millisecond)
	}

	key := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug("tasks") + paths.ServiceEnvVarSuffix
	getenv := func(k string) string {
		if k == key {
			return endpoint
		}
		return ""
	}

	// 1. Successful multi-MB stream writes exact bytes to destOK and nothing to stdout.
	var out, errOut bytes.Buffer
	rc := ForwardCLI("tasks", "act", []string{"fetch", destOK}, nil, &out, &errOut, getenv)
	if rc != 0 || out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("ForwardCLI OutputFile success failed: rc=%d stdout=%d stderr=%q", rc, out.Len(), errOut.String())
	}
	got, err := os.ReadFile(destOK)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("output file mismatch: got %d bytes, want %d bytes", len(got), len(payload))
	}

	// 2. Non-zero exit aborts atomic sink: destFail is not created and no temp file leaks.
	out.Reset()
	errOut.Reset()
	rc = ForwardCLI("tasks", "act", []string{"fetch-fail", destFail}, nil, &out, &errOut, getenv)
	if rc != 13 || out.Len() != 0 || !strings.Contains(errOut.String(), "boom") {
		t.Fatalf("ForwardCLI OutputFile failure path: rc=%d stdout=%d stderr=%q", rc, out.Len(), errOut.String())
	}
	if _, err := os.Stat(destFail); !os.IsNotExist(err) {
		t.Fatalf("failed transfer left destination file behind: %v", err)
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "artifact.bin" {
		t.Fatalf("unexpected files left in output dir: %v", entries)
	}
}

// End-to-end YOLO-JAIL-120 bidirectional StreamStdin test through CLIHandler + ForwardCLI:
// simulates OpenSSH ProxyCommand where stdin stays open waiting for a server banner first,
// then exchanges >4 MiB full-duplex binary traffic (exceeding the 3 MiB buffered stdin cap)
// before closing stdin cleanly.
func TestForwardCLIBidirectionalStreamStdinProxyCommand(t *testing.T) {
	tmpDir := shortCallBrokerTempDir(t)

	// Host program emits a server banner immediately (before reading stdin), then
	// echoes all binary stdin back to stdout byte-for-byte until stdin EOF.
	onceFixtureProgram = func(home, marker string) string {
		return "#!/bin/sh\nset -eu\nprintf 'SSH-2.0-SSM-READY\\n'\nexec cat\n"
	}
	t.Cleanup(func() { onceFixtureProgram = nil })
	f := selectedOnceFixture(t)

	emptySHA := fmt.Sprintf("%x", sha256.Sum256(nil))
	classifierScript := fmt.Sprintf(`
cat >/dev/null
printf '%%s' '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["tunnel"],"stdin_sha256":%q,"stream_stdin":true,"reads":[[{"type":"task","id":"a1"},{"type":"project","id":"team:alpha"}]]}}'
`, emptySHA)
	f.h.classifier.Identities = fixtureClassifier(t, classifierScript).Identities

	socket := filepath.Join(tmpDir, "upstream.sock")
	endpointDir := filepath.Join(tmpDir, f.h.input.FrontJailID)
	if err := os.Mkdir(endpointDir, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(endpointDir, "tasks.endpoint")
	stop := make(chan struct{})
	server := make(chan error, 1)
	front := make(chan error, 1)
	go func() { server <- hostservice.ServeFrontedUnix(f.h.Handle, socket, stop) }()
	t.Cleanup(func() {
		close(stop)
		select {
		case <-server:
		case <-time.After(5 * time.Second):
			t.Error("upstream server did not stop")
		}
		select {
		case <-front:
		case <-time.After(5 * time.Second):
			t.Error("front server did not stop")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upstream socket not ready")
		}
		time.Sleep(time.Millisecond)
	}
	go func() { front <- svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, stop) }()
	for !svcendpoint.Probe(endpoint) {
		if time.Now().After(deadline) {
			t.Fatal("front not ready")
		}
		time.Sleep(time.Millisecond)
	}

	key := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug("tasks") + paths.ServiceEnvVarSuffix
	getenv := func(k string) string {
		if k == key {
			return endpoint
		}
		return ""
	}

	// Open pipes on both sides (just like OpenSSH ProxyCommand): stdin stays open
	// until the client receives the server's SSH-2.0-SSM-READY banner on stdout.
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var errOut bytes.Buffer

	rcCh := make(chan int, 1)
	go func() {
		rcCh <- ForwardCLI("tasks", "act", []string{"tunnel"}, stdinR, stdoutW, &errOut, getenv)
		_ = stdoutW.Close()
	}()

	// 1. Wait for server banner BEFORE writing a single byte to stdin (proves no upfront ReadAll deadlock).
	const banner = "SSH-2.0-SSM-READY\n"
	gotBanner := make([]byte, len(banner))
	if _, err := io.ReadFull(stdoutR, gotBanner); err != nil {
		t.Fatalf("reading server banner failed (possible stdin deadlock): %v stderr=%q", err, errOut.String())
	}
	if string(gotBanner) != banner {
		t.Fatalf("banner=%q, want %q", string(gotBanner), banner)
	}

	// 2. Stream 4 MiB of binary data (>3 MiB buffered stdin limit) concurrently in both directions.
	const payloadSize = 4 << 20
	want := make([]byte, payloadSize)
	for i := range want {
		want[i] = byte((i*31 + 17) & 0xff)
	}
	writeErrCh := make(chan error, 1)
	go func() {
		_, err := stdinW.Write(want)
		closeErr := stdinW.Close()
		if err == nil {
			err = closeErr
		}
		writeErrCh <- err
	}()

	got, readErr := io.ReadAll(stdoutR)
	if readErr != nil {
		t.Fatalf("reading echoed stream: %v", readErr)
	}
	if err := <-writeErrCh; err != nil {
		t.Fatalf("writing streaming stdin: %v", err)
	}
	if rc := <-rcCh; rc != 0 {
		t.Fatalf("ForwardCLI bidirectional stream rc=%d stderr=%q", rc, errOut.String())
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("streamed binary mismatch: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func TestCallBrokerForwardAWSFenceSelector(t *testing.T) {
	for _, op := range []string{"act", "evaluate", "ask", "status"} {
		t.Run(op, func(t *testing.T) {
			server, client := net.Pipe()
			old := dialForward
			t.Cleanup(func() { dialForward = old })
			dialForward = func(string, time.Duration) (net.Conn, error) { return client, nil }
			request := make(chan []byte, 1)
			go func() {
				defer server.Close()
				raw, _ := frameproto.ReadRequestBytes(server)
				request <- raw
				_, _ = frameproto.WriteExit(server, 0)
			}()
			getenv := func(key string) string {
				if key == "YOLO_AWS_FENCE" {
					return "dev"
				}
				if strings.HasSuffix(key, paths.ServiceEnvVarSuffix) {
					return "endpoint"
				}
				return ""
			}
			var out, errOut bytes.Buffer
			argv := []string{"ec2", "describe-instances"}
			if op == "status" {
				argv = nil
			}
			rc := 0
			if op == "act" {
				rc = ForwardCLI("aws-broker", op, argv, nil, &out, &errOut, getenv)
			} else {
				_, rc = ForwardAccess("aws-broker", op, argv, nil, getenv, &errOut)
			}
			if rc != 0 {
				t.Fatalf("exit=%d: %s", rc, &errOut)
			}
			var body map[string]any
			if err := json.Unmarshal(<-request, &body); err != nil {
				t.Fatal(err)
			}
			want := "dev"
			if op == "status" {
				want = ""
			}
			got, _ := body["aws_fence"].(string)
			if got != want {
				t.Fatalf("wire selector=%q, want %q: %v", got, want, body)
			}
		})
	}
}
