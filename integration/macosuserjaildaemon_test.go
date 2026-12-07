package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

// TestMacosUserJailDaemonRunsConfinedInTheGuest is the jail-daemon section of
// docs/reference/macos-user-nix-and-features.md on the hardware, built on OQ-DP8 and OQ-DP9 of
// docs/reference/declaration-parity.md: a loophole's jail daemon, and the macos-user launch must
// stage a DARWIN yolo-jaild into the sandbox's own prefix, start `yolo-jaild supervise` under the
// session's Seatbelt profile as the sandbox account, and have the daemon bind — then leave no
// supervisor behind when the command exits.
//
// THE SUBJECT IS A LOCAL PACK'S COPY OF THE OPENAI REFRESH ADAPTER. Until HS-D15
// (docs/reference/host-notch-services.md, the doorway rule, 2026-09-29) a bare `"packs":
// ["claude"]` handed the guest the shipped adapter; since then the shipped manifest declares
// `jail_daemon.host_cmd`, so the launch opens that doorway outside the sandbox and no shipped
// pack hands the guest anything (TestMacosUserOpensTheCodexDoorwayOutsideTheSandbox covers the
// doorway). A pack that declares the same loophole WITHOUT a host argv still runs its jail daemon
// in the guest, which is what this test measures, so the conventional local pack declares one:
// the shipped manifest, less `host_cmd`. The plan's hello-daemon shape, whose argv names its
// module directory, has a test of its own below (TestMacosUserRunsAModuleDirJailDaemonInTheGuest).
//
// WHAT ONLY THIS TEST CAN SEE, every item of it unexecuted before: that the Go-built darwin
// yolo-jaild is signed well enough for the kernel to exec from macosuser.StateDir()/bin; that
// sandbox-exec admits the supervisor and the adapter it execs; that the adapter can READ its
// host-owned 0600 daemon env file through the `user:` ACE (its log says "serving on", not
// "idling, serving nothing"); that it can write its log under the sandbox home; and that the
// stop's SIGTERM, relayed by `sudo -n`, ends the supervisor.
//
// THE SUPERVISOR IS LOOKED FOR FROM THE HOST, never from inside the session. The first Mac run
// (36575801495) listed processes from the agent's own shell and found no supervisor, with
// every other assertion green: yolo-jaild resolved to the staged prefix, the launch disclosed
// the daemon, and the adapter's log — which only the supervisor opens, and which lives in this
// run's fresh per-workspace home — said "serving on". Two faults in the PROBE made that
// listing blind:
//
//   - The supervisor is confined (OQ-DP9) by its OWN sandbox-exec, so to the agent's sandbox
//     it is another process, and the profile hides another process from the agent
//     (seatbelt.go's cross-process-procargs-deny and cross-process-pidinfo-deny). The only
//     yolo-jaild line the agent's `ps` returned was the probe's OWN bash, whose argv quotes
//     the script — the same-sandbox case the profile re-allows. The supervisor, the adapter
//     and the root sudo above them are all older than that bash, and none of them appeared
//     ahead of it. That they are hidden rather than merely sorted later is inferred from
//     BSD ps's pid order, not measured; the host-side check below does not depend on it.
//   - That bash line quoted the whole script, "=== END ===" included, so section() cut the
//     listing at the marker INSIDE the argv. parseJailDaemonProbe now refuses a marker that
//     appears twice rather than returning a silently shortened section.
//
// So the host polls its own `ps` for the supervisor while the probe waits, and hands what it
// saw back through a file in the workspace; the probe echoes it, and the probe's own output
// never contains a process listing.
func TestMacosUserJailDaemonRunsConfinedInTheGuest(t *testing.T) {
	requireMacosUser(t)
	packHome(t, `{"packs": []}`)
	writeLocalGuestAdapterPack(t)
	ws := macosUserWorkspace(t, `{}`)
	seen := filepath.Join(ws, ".yolo-it-jaild-seen")
	uid := sandboxUID(t)

	watch := watchForGuestSupervisor(uid, seen)
	t.Cleanup(func() { watch.stop() }) // a Fatalf below must not leave the poll running
	r := macosUserRunProbe(t, "jail-daemon", ws, jailDaemonProbeScript(seen))
	hostSaw, lastListing := watch.stop()

	// The setup's home, as the launch binds it (macosUserHome): SupervisorLogPath takes a HOME, not
	// the workspace, since slice 6a-ii put each setup's home under .yolo/setups/<setup>/home.
	home := macosUserHome(ws, "account")
	logDir := filepath.Dir(macosuser.SupervisorLogPath(home))
	diag := func() string {
		return fmt.Sprintf("\n--- the supervisor's logs: %s (in the sandbox: ~/.local/state/yolo-jail-daemons; "+
			"supervisor.log is the supervisor's own stdout and stderr, and the launch quotes "+
			"sudo's or sandbox-exec's refusal itself)\n%s"+
			"\n--- the host's last listing of %s's processes and of any sudo naming %s:\n%s"+
			"\n--- launch stdout:\n%s\n--- launch stderr:\n%s",
			logDir, dumpDir(logDir), macosuser.SandboxUser, macosuser.JaildName, lastListing,
			r.stdout, r.stderr)
	}

	probe, err := parseJailDaemonProbe(r.stdout)
	if err != nil {
		t.Fatalf("the probe's output does not parse: %v%s", err, diag())
	}
	var resolved string
	for _, line := range strings.Split(probe.probe, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "JAILD="); ok {
			resolved = v
		}
	}
	sessionJaild := filepath.Join(requireSessionGuestBinary(t, resolved, macosuser.JaildName, diag),
		macosuser.JaildName)
	if !strings.Contains(r.combined(), "Started openai-auth-broker inside the sandbox") {
		t.Errorf("the launch did not disclose the guest's jail daemon%s", diag())
	}
	// JD-8: the guest wrote its own supervisor.log as the sandbox account, the host user can read
	// it, and it carries the readiness line the launch waited for before saying "Started".
	if b, err := os.ReadFile(macosuser.SupervisorLogPath(home)); err != nil {
		t.Errorf("the host cannot read the supervisor's log: %v%s", err, diag())
	} else if !strings.Contains(string(b), supervisor.StartedLinePrefix+"openai-auth-broker") {
		t.Errorf("the supervisor's log has no readiness line for the adapter:\n%s%s", b, diag())
	}
	if strings.Contains(probe.log, "spawn failed:") || !strings.Contains(probe.log, "serving on") {
		t.Errorf("the OpenAI adapter did not start and serve in the guest (spawn failed, or no "+
			"caller token read from the daemon env file):\n%s%s", probe.log, diag())
	}
	// The host saw it while the session ran, as the SANDBOX account, with the declared argv.
	if hostSaw == "" {
		t.Errorf("the host saw no `%s supervise` run as %s (uid %s) during the session. The "+
			"probe waited for the host's answer and got: %q%s",
			sessionJaild, macosuser.SandboxUser, uid,
			strings.TrimSpace(probe.seen), diag())
	} else if !strings.Contains(probe.seen, sessionJaild+" supervise") {
		t.Errorf("the host saw the supervisor (%s) but the probe finished before the answer "+
			"reached it (it read %q), so the session's own timing is off%s",
			hostSaw, strings.TrimSpace(probe.seen), diag())
	}

	// Nothing survives the session: the stop is SIGTERM to the supervisor's process group.
	requireNoGuestSupervisorLeft(t, diag)

	// And the in-jail binary is the SANDBOX's, never on the host's PATH (OQ-DP8).
	if p, err := exec.LookPath("yolo-jaild"); err == nil {
		t.Errorf("yolo-jaild resolves on the HOST's PATH (%s); the host ship set is {yolo}", p)
	}
}

// requireNoGuestSupervisorLeft fails t when a yolo-jaild of the sandbox account is still running
// 20 s after the session returned: the stop is SIGTERM to the supervisor's process group.
func requireNoGuestSupervisorLeft(t *testing.T, diag func() string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		left, _ := exec.Command("pgrep", "-u", macosuser.SandboxUser, "-f", "yolo-jaild").Output()
		if strings.TrimSpace(string(left)) == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("a yolo-jaild of %s survives the session (pids %s)%s", macosuser.SandboxUser,
				strings.TrimSpace(string(left)), diag())
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// TestMacosUserRunsAPackServiceJailDaemonInTheGuest is the one guest rule on the hardware
// (docs/reference/macos-user-provisioning.md JD-9, under OQ-DP8): a pack SERVICE that
// declares a jail daemon and no host half, from the conventional local pack, runs confined in the
// guest as a container runs it, instead of being declined as one whose host half runs here. The
// daemon writes one line and stays up; the probe waits for that line in its log, which the
// supervisor opens under the sandbox home, and the session's end must stop the supervisor. The
// line ends with "token-set" when the service's caller token is in the daemon's environment, so
// the log records only whether the token arrived, never its value.
//
// WHAT ONLY THIS TEST CAN SEE: that the guest's supervisor really starts a service's daemon (the
// unit tests stop at the payload handed to it), and that the service's caller token, which the
// unit tests see only in the supervisor's env file, reaches the daemon's environment.
func TestMacosUserRunsAPackServiceJailDaemonInTheGuest(t *testing.T) {
	requireMacosUser(t)
	packHome(t, `{"packs": []}`)
	writeLocalPackFiles(t, map[string]localPackFile{
		"pack.json": {body: `{"contributes": [{"kind": "service", "name": "acme-svc",
			"jail_daemon": {"cmd": ["/bin/sh", "-c",
				"echo acme-svc-up ${YOLO_SERVICE_ACME_SVC_TOKEN:+token-set}; exec /bin/sleep 600"]}}]}`},
	})
	ws := macosUserWorkspace(t, `{}`)
	logRel := ".local/state/yolo-jail-daemons/acme-svc.log"
	r := macosUserRunProbe(t, "guest-service", ws, guestLogProbeScript(logRel, "acme-svc-up"))
	hostLog := filepath.Join(macosUserHome(ws, "account"), ".local", "state", "yolo-jail-daemons", "acme-svc.log")
	diag := func() string {
		return fmt.Sprintf("\n--- the daemons' logs:\n%s\n--- launch stdout:\n%s\n--- launch stderr:\n%s",
			dumpDir(filepath.Dir(hostLog)), r.stdout, r.stderr)
	}
	if strings.Contains(r.combined(), "acme-svc: /bin/sh") {
		t.Errorf("the launch declined the service's jail daemon, which has no host half%s", diag())
	}
	// Either verb: "Starting" is the same disclosure from a supervisor that had not yet said it
	// was supervising when the launch stopped waiting (macosuser.jailDaemonDisclosure), which a
	// slow runner produces; the daemon's own log line below is what proves it ran.
	if !strings.Contains(r.combined(), "Started acme-svc inside the sandbox") &&
		!strings.Contains(r.combined(), "Starting acme-svc inside the sandbox") {
		t.Errorf("the launch did not disclose the guest's service daemon%s", diag())
	}
	b, err := os.ReadFile(hostLog)
	if err != nil || !strings.Contains(string(b), "acme-svc-up") {
		t.Errorf("the service's daemon did not write its line to %s (err %v)%s", hostLog, err, diag())
	} else if !strings.Contains(string(b), "acme-svc-up token-set") {
		t.Errorf("the service's daemon ran without its caller token, YOLO_SERVICE_ACME_SVC_TOKEN, "+
			"in its environment%s", diag())
	}
	requireNoGuestSupervisorLeft(t, diag)
}

// TestMacosUserRunsAModuleDirJailDaemonInTheGuest is the hello-daemon shape on the hardware
// (docs/reference/macos-user-provisioning.md JD-10): a loophole jail daemon whose argv is
// `{jail_loophole_dir}/bin/hello`, a 0755 script its pack ships, runs in the guest from the
// sandbox's root-owned copy of the launch's staged packs (macosuser.StagedPackRoot). The script
// prints the path it was run from and stays up, so its log says the copy's path, which proves the
// token resolved there, that the copy kept the exec bit, and that the sandbox account may exec it.
func TestMacosUserRunsAModuleDirJailDaemonInTheGuest(t *testing.T) {
	requireMacosUser(t)
	packHome(t, `{"packs": []}`)
	writeLocalPackFiles(t, map[string]localPackFile{
		"pack.json": {body: `{"contributes": [{"kind": "loophole", "from": "loopholes/hello-guest"}]}`},
		"loopholes/hello-guest/manifest.jsonc": {body: `{"name": "hello-guest",
			"description": "the hello-daemon shape as a guest jail daemon (integration fixture)",
			"version": 1, "transport": "none",
			"jail_daemon": {"cmd": ["{jail_loophole_dir}/bin/hello"]}}`},
		"loopholes/hello-guest/bin/hello": {body: "#!/bin/sh\necho \"hello from $0\"\nexec /bin/sleep 600\n", mode: 0o755},
	})
	ws := macosUserWorkspace(t, `{}`)
	logRel := ".local/state/yolo-jail-daemons/hello-guest.log"
	r := macosUserRunProbe(t, "guest-module-dir", ws, guestLogProbeScript(logRel, "hello from"))
	hostLog := filepath.Join(macosUserHome(ws, "account"), ".local", "state", "yolo-jail-daemons", "hello-guest.log")
	diag := func() string {
		return fmt.Sprintf("\n--- the daemons' logs:\n%s\n--- launch stdout:\n%s\n--- launch stderr:\n%s",
			dumpDir(filepath.Dir(hostLog)), r.stdout, r.stderr)
	}
	if strings.Contains(r.combined(), "hello-guest: ") && strings.Contains(r.combined(), "Declined:") {
		t.Errorf("the launch declined the module-dir jail daemon%s", diag())
	}
	if !strings.Contains(r.combined(), "Started hello-guest inside the sandbox") {
		t.Errorf("the launch did not disclose the guest's module-dir daemon%s", diag())
	}
	want := "hello from " + filepath.Dir(macosuser.StagedPackRoot("x", "")) + "/"
	if b, err := os.ReadFile(hostLog); err != nil || !strings.Contains(string(b), want) {
		t.Errorf("the module-dir program did not run from the staged copy (want %q in %s, err %v)%s",
			want, hostLog, err, diag())
	}
	requireNoGuestSupervisorLeft(t, diag)
}

// localPackFile is one file of a conventional local pack fixture; mode 0 means 0644.
type localPackFile struct {
	body string
	mode os.FileMode
}

// writeLocalPackFiles writes the conventional local pack (~/.config/yolo-jail/local, which every
// launch appends to its selection) from files, keyed by pack-relative slash path, under the HOME
// packHome set.
func writeLocalPackFiles(t *testing.T, files map[string]localPackFile) {
	t.Helper()
	local := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "local")
	for rel, f := range files {
		path := filepath.Join(local, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := f.mode
		if mode == 0 {
			mode = 0o644
		}
		if err := os.WriteFile(path, []byte(f.body), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

// guestLogProbeScript is a session script that waits up to 30 s for the daemon log at logRel
// (under the sandbox home) to contain want, then prints it between markers.
func guestLogProbeScript(logRel, want string) string {
	log := "$HOME/" + logRel
	return strings.Join([]string{
		`for i in $(seq 1 150); do grep -q '` + want + `' "` + log + `" 2>/dev/null && break; sleep 0.2; done`,
		`echo "=== LOG ==="`,
		`cat "` + log + `" 2>&1 || echo "NO LOG"`,
		`echo "=== END ==="`,
	}, "\n")
}

// localGuestAdapterManifest is packs/codex-auth's loophole manifest less `jail_daemon.host_cmd`:
// the host service and the refresh adapter as they were before HS-D15, so the adapter is a
// jail daemon the macos-user guest runs.
const localGuestAdapterManifest = `{
  "name": "openai-auth-broker",
  "description": "the OpenAI refresh adapter as a guest jail daemon (integration fixture)",
  "version": 1,
  "transport": "loopback-tls",
  "lifecycle": "spawned",
  "host_daemon": {
    "cmd": ["yolo", "internal", "daemon", "openai-auth-broker",
            "--socket", "{socket}", "--state-file", "{state}/credentials.json"],
    "publishes": "socket",
    "detach": true
  },
  "jail_daemon": {
    "cmd": ["yolo-jaild", "openai-auth-adapter", "--listen", "{listen}"],
    "listen": "127.0.0.1:1460",
    "restart": "on-failure",
    "caller_token": true
  },
  "state_files": [".mount-sentinel"]
}`

// writeLocalGuestAdapterPack writes the conventional local pack (~/.config/yolo-jail/local, which
// every launch appends to its selection) shipping localGuestAdapterManifest, under the HOME
// packHome set.
func writeLocalGuestAdapterPack(t *testing.T) {
	t.Helper()
	local := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "local")
	mod := filepath.Join(local, "loopholes", "openai-auth-broker")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(localGuestAdapterManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"contributes": [{"kind": "loophole", "from": "loopholes/openai-auth-broker"}]}`
	if err := os.WriteFile(filepath.Join(local, "pack.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The probe's section markers, in the order it prints them.
const (
	jdProbeMarker = "=== PROBE ==="
	jdLogMarker   = "=== LOG ==="
	jdSeenMarker  = "=== SEEN ==="
	jdEndMarker   = "=== END ==="
)

// jailDaemonProbeScript is the session's script. It waits for the adapter's log to say
// "serving on", then for the host's answer at seen, and prints both. It prints NO process
// listing: a listing from inside the sandbox cannot see the confined supervisor, and would
// quote this script — markers and all — back into the output.
func jailDaemonProbeScript(seen string) string {
	log := "$HOME/.local/state/yolo-jail-daemons/openai-auth-broker.log"
	return strings.Join([]string{
		`echo "` + jdProbeMarker + `"`,
		`echo "JAILD=$(command -v yolo-jaild || echo NONE)"`,
		`for i in $(seq 1 50); do grep -q 'serving on' "` + log + `" 2>/dev/null && break; sleep 0.2; done`,
		// The host's poll runs every 250 ms; 30 s is for a slow first exec of a freshly
		// staged binary, whose signature the kernel checks once.
		`for i in $(seq 1 150); do [ -s "` + seen + `" ] && break; sleep 0.2; done`,
		`echo "` + jdLogMarker + `"`,
		`cat "` + log + `" 2>&1 || echo "NO LOG"`,
		`echo "` + jdSeenMarker + `"`,
		`cat "` + seen + `" 2>/dev/null || echo "THE HOST SAW NO SUPERVISOR"`,
		`echo "` + jdEndMarker + `"`,
	}, "\n")
}

// jailDaemonProbe is the probe's output, one field per section.
type jailDaemonProbe struct{ probe, log, seen string }

// parseJailDaemonProbe splits the probe's stdout into its sections, and REFUSES output in
// which a marker appears more than once: section() takes the first occurrence of each, so a
// section whose body quotes a marker — as a process listing of the probe's own shell does —
// would be cut short there and read as a result.
func parseJailDaemonProbe(stdout string) (jailDaemonProbe, error) {
	for _, m := range []string{jdProbeMarker, jdLogMarker, jdSeenMarker, jdEndMarker} {
		switch n := strings.Count(stdout, m); {
		case n == 0:
			return jailDaemonProbe{}, fmt.Errorf("no %q in the output", m)
		case n > 1:
			return jailDaemonProbe{}, fmt.Errorf("%q appears %d times, so a section quotes "+
				"a marker and would be cut short at it", m, n)
		}
	}
	return jailDaemonProbe{
		probe: section(stdout, jdProbeMarker, jdLogMarker),
		log:   section(stdout, jdLogMarker, jdSeenMarker),
		seen:  section(stdout, jdSeenMarker, jdEndMarker),
	}, nil
}

// guestSupervisorLine returns the line of a host listing (`ps -axww -o uid=,pid=,command=`)
// that is the guest's supervisor: run by uid, its command beginning with the staged
// yolo-jaild and `supervise`. Beginning with, so the root `sudo` that started it — whose
// argv names the same words further along — is never mistaken for it; the `env`,
// `sandbox-exec` and env-file reader between them exec in place and leave no line.
func guestSupervisorLine(listing, uid string) string {
	guestPrefix := macosuser.GuestBinDir("") + "/"
	for _, line := range strings.Split(listing, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != uid {
			continue
		}
		cmd := strings.Join(f[2:], " ")
		if strings.HasPrefix(cmd, guestPrefix) && strings.Contains(cmd, "/yolo-jaild supervise") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// relevantListing is the part of a host listing worth printing on failure: every process of
// uid, and every line naming yolo-jaild (the root sudo above the supervisor included).
func relevantListing(listing, uid string) string {
	var out []string
	for _, line := range strings.Split(listing, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && (f[0] == uid || strings.Contains(line, macosuser.JaildName)) {
			out = append(out, strings.TrimSpace(line))
		}
	}
	if len(out) == 0 {
		return "(none)"
	}
	return strings.Join(out, "\n")
}

// supervisorWatch polls the host's process table during a session.
type supervisorWatch struct {
	quit chan struct{}
	done chan struct{}
	once sync.Once
	mu   sync.Mutex
	saw  string
	last string
}

// watchForGuestSupervisor polls until it sees the supervisor, then writes its line to seen,
// where the session's probe is waiting for it.
//
// The listing is hostProcessListing's, which includes `ps` AS THE SANDBOX ACCOUNT, through the
// one run-as rule: the supervisor is that account's process, and whether a `ps` run by another
// uid may read its command line is not something this suite has measured on macOS, while its own
// uid may. Never root (OQ-DM1): the root sudo above the supervisor may then list without its
// arguments, which only a failure listing reads.
func watchForGuestSupervisor(uid, seen string) *supervisorWatch {
	w := &supervisorWatch{quit: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			listing := hostProcessListing()
			line := guestSupervisorLine(listing, uid)
			w.mu.Lock()
			w.last = relevantListing(listing, uid)
			w.mu.Unlock()
			if line != "" {
				_ = os.WriteFile(seen, []byte(line+"\n"), 0o644)
				w.mu.Lock()
				w.saw = line
				w.mu.Unlock()
				return
			}
			select {
			case <-w.quit:
				return
			case <-tick.C:
			}
		}
	}()
	return w
}

// stop ends the poll and returns the supervisor line it saw ("" for none) and its last
// listing of what was relevant.
func (w *supervisorWatch) stop() (saw, last string) {
	w.once.Do(func() { close(w.quit) })
	<-w.done
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.saw, w.last
}

// hostProcessListing is the machine's process table seen by BOTH accounts, the sandbox
// account's listing (through the run-as rule) followed by the invoking user's, so each process
// is listed at least once by its own uid, whose command line that uid can surely read. The
// supervisor watch looks for a sandbox process; the doorway watch (watchForDoorway) for one of
// the invoking user's. A process can appear twice, which neither reader minds.
func hostProcessListing() string {
	args := []string{"-axww", "-o", "uid=,pid=,command="}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	asSandbox, _ := sandboxCommand(ctx, append([]string{"/bin/ps"}, args...)...).Output()
	asUser, _ := exec.CommandContext(ctx, "/bin/ps", args...).Output()
	return string(asSandbox) + string(asUser)
}

// sandboxUID is the sandbox account's numeric uid, which a `ps` listing prints unabridged
// (BSD ps may truncate a user NAME column).
func sandboxUID(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("id", "-u", macosuser.SandboxUser).Output()
	if err != nil {
		t.Fatalf("id -u %s: %v — the gate admitted a host with no sandbox account", macosuser.SandboxUser, err)
	}
	return strings.TrimSpace(string(out))
}

// dumpDir lists dir's files with their contents, for a failure message.
func dumpDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Sprintf("(unreadable: %v)\n", err)
	}
	var b strings.Builder
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			fmt.Fprintf(&b, "== %s (unreadable: %v)\n", e.Name(), err)
			continue
		}
		fmt.Fprintf(&b, "== %s\n%s\n", e.Name(), data)
	}
	if b.Len() == 0 {
		return "(empty)\n"
	}
	return b.String()
}
