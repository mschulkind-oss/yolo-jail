package entrypoint

// reachabilitynative_test.go covers the witness's macos-user half: the faultUnreadable class (an
// endpoint the sandbox account may not open), the native-sandbox wording a `shared` disposition
// gets on a DarwinEnvFrom Env, and RunServiceProbe, the stage the macos-user launch runs it as
// (internal/macosuser/serviceprobe.go, through `yolo internal probe-services`).

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A PERMISSION ERROR ON A PATH IS faultUnreadable, and only on a path. svcendpoint passes the
// stat's or open's EACCES/EPERM through unattributed (readPathError), and it used to land in the
// transport default, reported as a network fault on the one backend with no network hop. The
// same errno on a SOCKET — a sandbox denying connect(2) — is still a transport failure.
func TestClassifierFilesAPathPermissionErrorAsUnreadable(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EACCES, syscall.EPERM} {
		pathErr := &fs.PathError{Op: "open", Path: "/private/tmp/x/serial.endpoint", Err: errno}
		for name, err := range map[string]error{
			"bare":    pathErr,
			"wrapped": fmt.Errorf("svcendpoint: reading: %w", pathErr),
		} {
			if got := classifyReachability(err); got != faultUnreadable {
				t.Errorf("%s %v classified %d, want faultUnreadable", name, errno, got)
			}
		}
		connect := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", errno)}
		if got := classifyReachability(connect); got != faultUnreachable {
			t.Errorf("a connect(2) %v classified %d, want faultUnreachable: it is the network, "+
				"not a file", errno, got)
		}
	}
	if got := classifyReachability(errors.New("dial tcp 127.0.0.1:1: connection refused")); got != faultUnreachable {
		t.Errorf("an unattributed dial error left the transport default: %d", got)
	}
}

// AN ENDPOINT THIS USER MAY NOT READ, END TO END: the probe reports it UNREADABLE (never
// unreachable), names the file, gives no network paragraph, and escalates under `shared`.
//
// Skipped as root, which reads a 0000 file regardless — and the jail this repo is developed in
// runs as root, so this half runs in CI (uid 1001) and on a Mac.
func TestAnUnreadableEndpointIsReportedAsUnreadableAndRefuses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a 0000 file; run as a non-root uid (CI, or `sudo -u nobody`) to exercise EACCES")
	}
	shrinkReachabilityBudget(t)
	path := liveEndpoint(t, servicesDir(t), "serial")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	out, err := runProbe(t, map[string]string{
		"JAIL_HOME":              t.TempDir(),
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
		paths.SerialEndpointEnv:  path,
	})
	if !strings.Contains(out, "cannot read the connection details") || !strings.Contains(out, "may not open it") || !strings.Contains(out, path) {
		t.Errorf("an unreadable endpoint is not reported as unreadable:\n%s", out)
	}
	if strings.Contains(out, "cannot connect to the host service") || strings.Contains(out, "rootless network stack") {
		t.Errorf("an unreadable endpoint is reported as a network fault:\n%s", out)
	}
	if err == nil {
		t.Errorf("an unreadable endpoint under `shared` did not refuse (OQ-R4):\n%s", out)
	}
}

// THE UNREADABLE REMEDY IS THE BACKEND'S. On macos-user it names the ACL entry the launch
// stages for the sandbox account (macosuser.EndpointGrantCommands) and the macOS command that
// shows it; in a container it names the mode and `ls -l`.
func TestTheUnreadableRemedyNamesTheACLEntryOnAMac(t *testing.T) {
	res := reachabilityResult{
		svc:   serviceEndpoint{name: "serial", path: "/private/tmp/yolo-host-services-x/serial.endpoint"},
		fault: faultUnreadable,
		err:   &fs.PathError{Op: "open", Path: "/private/tmp/yolo-host-services-x/serial.endpoint", Err: syscall.EACCES},
	}
	res.native, res.user = true, "_yolojail"
	mac := reachabilityWarning(res)
	for _, want := range []string{"may not open it", "user:_yolojail allow read", "allow search",
		"ls -le /private/tmp/yolo-host-services-x/serial.endpoint", "ls -led /private/tmp/yolo-host-services-x"} {
		if !strings.Contains(mac, want) {
			t.Errorf("the macos-user remedy does not carry %q:\n%s", want, mac)
		}
	}
	res.native = false
	linux := reachabilityWarning(res)
	if strings.Contains(linux, "ls -le") || strings.Contains(linux, "_yolojail") ||
		!strings.Contains(linux, "ls -l /private/tmp/yolo-host-services-x/serial.endpoint") {
		t.Errorf("the container remedy is not the container's:\n%s", linux)
	}
}

// probeDarwin runs the witness over a DarwinEnvFrom Env — the Env `yolo internal
// probe-services` builds — and returns what it said and the gate's verdict.
func probeDarwin(t *testing.T, vars map[string]string) (string, error) {
	t.Helper()
	return probeDarwinEnv(t, withNamedWorkspace(t, vars))
}

// withNamedWorkspace is vars naming a temporary workspace when they name none, as every macos-user
// launch does: without one the witness says on stderr that it keeps no record.
func withNamedWorkspace(t *testing.T, vars map[string]string) map[string]string {
	t.Helper()
	if vars["YOLO_DARWIN_WORKSPACE"] != "" {
		return vars
	}
	out := map[string]string{"YOLO_DARWIN_WORKSPACE": t.TempDir()}
	for k, v := range vars {
		out[k] = v
	}
	return out
}

// probeDarwinEnv is probeDarwin over vars exactly as given.
func probeDarwinEnv(t *testing.T, vars map[string]string) (string, error) {
	t.Helper()
	var out strings.Builder
	e := DarwinEnvFrom(vars, t.TempDir())
	e.Stderr = &out
	err := RunServiceProbe(e)
	return out.String(), err
}

// `shared` ON A NATIVE SANDBOX SPEAKS OF THE MAC, NOT OF A CONTAINER, and still names the hatch.
// The container's shared paragraph begins with --net=host and podman-in-podman, which a Mac user
// would go looking for; the native one says the address is the Mac's own loopback and points at
// `yolo check` on that Mac. And the container keeps its own (a regression guard on the switch).
func TestASharedNativeSandboxGetsTheMacWordingAndTheHatch(t *testing.T) {
	shrinkReachabilityBudget(t)
	out, err := probeDarwin(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
	}))
	if err == nil {
		t.Fatalf("an unreachable service under `shared` did not refuse:\n%s", out)
	}
	for _, want := range []string{"uses the Mac's own network", "`yolo check` on this Mac",
		paths.AllowUnreachableServicesEnv + "=1"} {
		if !strings.Contains(out, want) {
			t.Errorf("the native refusal does not carry %q:\n%s", want, out)
		}
	}
	for _, never := range []string{"--net=host", "podman", "namespace of whatever launched it", "container mounted"} {
		if strings.Contains(out, never) {
			t.Errorf("the native refusal speaks of a container (%q):\n%s", never, out)
		}
	}

	container, cerr := runProbe(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
	}))
	if cerr == nil || !strings.Contains(container, "uses the network of the program that launched it") || strings.Contains(container, "Mac's own") {
		t.Errorf("the container's shared wording changed:\n%s", container)
	}
}

// RunServiceProbe IS THE BOOT'S DECISION: nil for a healthy service, an error for an unusable
// one under `shared`, nil again with the hatch (which it says so).
func TestRunServiceProbeIsTheBootsDecision(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	if out, err := probeDarwin(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
		paths.SerialEndpointEnv:  liveEndpoint(t, dir, "serial"),
	}); err != nil || out != "" {
		t.Errorf("a reachable service: err %v, output:\n%s", err, out)
	}
	missing := map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
		paths.SerialEndpointEnv:  dir + "/absent.endpoint",
	}
	if _, err := probeDarwin(t, missing); err == nil {
		t.Error("an unpublished endpoint under `shared` did not refuse")
	}
	missing[paths.AllowUnreachableServicesEnv] = "1"
	if out, err := probeDarwin(t, missing); err != nil || !strings.Contains(out, "so the jail starts although") {
		t.Errorf("the hatch: err %v, output:\n%s", err, out)
	}
}

// THE WITNESS WRITES THE BOOT LOG ONLY FOR A WORKSPACE THE LAUNCH NAMED (attachDarwinBootLog's
// rule): an Env without YOLO_DARWIN_WORKSPACE is a test or a hand-run, and its WorkspaceDir may be
// the container's literal /workspace, the live jail's own. Here its Workspace points at a temp dir
// so a missing guard shows up as a file there rather than as a write into the running jail.
// And with the variable, the record lands, and the Env's writers are handed back afterwards.
func TestRunServiceProbeLogsOnlyForANamedWorkspace(t *testing.T) {
	shrinkReachabilityBudget(t)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
		paths.SerialEndpointEnv:  liveEndpoint(t, servicesDir(t), "serial"),
	}
	e := DarwinEnvFrom(vars, t.TempDir())
	e.Workspace = ws
	var out strings.Builder
	e.Stderr = &out
	if err := RunServiceProbe(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(BootLogPath(ws)); !os.IsNotExist(err) {
		t.Errorf("the witness wrote %s for an Env naming no workspace (%v)", BootLogPath(ws), err)
	}

	vars["YOLO_DARWIN_WORKSPACE"] = ws
	e = DarwinEnvFrom(vars, t.TempDir())
	e.Stderr = &out
	if err := RunServiceProbe(e); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(BootLogPath(ws))
	if err != nil || !strings.Contains(string(b), "witness passed") {
		t.Errorf("the named workspace's boot log has no witness record (%v):\n%s", err, b)
	}
	if e.Stderr != &out || e.LogOnly != nil {
		t.Errorf("RunServiceProbe left its log's writers on the Env (Stderr %T, LogOnly %v)", e.Stderr, e.LogOnly)
	}
}

// A WITNESS RECORD THAT CANNOT BE KEPT SAYS WHY, on stderr: a boot.log ending at the bootstrap's
// record otherwise reads as "the witness never ran" (the macOS nightly's
// TestMacosUserServiceProbeRefusesAnEndpointTheSandboxCannotRead, whose log said nothing). Both of
// attachWitnessLog's failure paths: no workspace named, and an open that fails (here a linked
// .yolo, which paths.OpenWorkspaceStateFile refuses).
func TestAttachWitnessLogSaysWhyItKeptNoRecord(t *testing.T) {
	shrinkReachabilityBudget(t)
	vars := map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
		paths.SerialEndpointEnv:  liveEndpoint(t, servicesDir(t), "serial"),
	}
	out, err := probeDarwinEnv(t, vars)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "does not know which workspace this is") {
		t.Errorf("an Env naming no workspace kept no record and did not say why:\n%s", out)
	}

	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(ws, ".yolo")); err != nil {
		t.Fatal(err)
	}
	vars["YOLO_DARWIN_WORKSPACE"] = ws
	out, err = probeDarwin(t, vars)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"could not be appended to " + BootLogPath(ws), ".yolo"} {
		if !strings.Contains(out, want) {
			t.Errorf("a failed boot-log open does not say %q on stderr:\n%s", want, out)
		}
	}
}

// THE ACCOUNT'S LAYOUT LINKS DO NOT REFUSE ITS OWN WORKSPACE. On the macos-user account the
// probe's HOME is the sandbox home, whose ~/.config links into <workspace>/.yolo/home/config
// (DeriveDarwinHomeLayout). Once that holds a yolo-jail directory, a scope guard judged by the
// process HOME resolves "yolo's config directory" into the workspace and refuses to create its
// .yolo, so the witness's record was silently lost. Judged by the account's boundary
// (witnessScopeHome), the record lands.
func TestWitnessLogSurvivesTheSandboxHomesConfigLink(t *testing.T) {
	shrinkReachabilityBudget(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "ws")
	home := filepath.Join(base, "sandbox-home")
	sidecarConfig := filepath.Join(paths.LegacyHomeState(ws), "config")
	for _, d := range []string{filepath.Join(sidecarConfig, "yolo-jail"), home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(sidecarConfig, filepath.Join(home, ".config")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv(paths.DarwinRealHomeEnv, "")
	if paths.WorkspaceScopeBreach(ws) == nil {
		t.Fatal("fixture: the process-HOME scope guard does not refuse the workspace, so this test cannot see the defect")
	}

	var out strings.Builder
	e := DarwinEnvFrom(map[string]string{
		"YOLO_DARWIN_WORKSPACE":  ws,
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
		paths.SerialEndpointEnv:  liveEndpoint(t, servicesDir(t), "serial"),
	}, home)
	e.Stderr = &out
	if err := RunServiceProbe(e); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(BootLogPath(ws))
	if err != nil || !strings.Contains(string(b), "witness passed") {
		t.Errorf("the witness kept no record under the account's layout (%v):\n%s\nstderr:\n%s", err, b, out.String())
	}
	if paths.WorkspaceScopeBreach(ws) == nil {
		t.Error("the witness left its scope guard in place for the rest of the process")
	}
}
