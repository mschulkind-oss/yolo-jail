package entrypoint

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// hydrationCorpus is the writer->reader round-trip corpus for the
// yolo-user-env.sh export-line grammar, a contract between the host that
// writes the file and the entrypoint that reads it. It exercises the ${KEY:-'value'} default form (launch env wins),
// the embedded single-quote escape, bare/single/double forms, comments, and
// blank lines. The plain-form lines (SINGLE, DOUBLE, BARE) are the per-entry
// CHANNEL grammar — they override launch env, the def-form default's inverse —
// which is the per-entry delivery contract's precedence half.
const hydrationCorpus = `# Auto-generated from yolo-jail.jsonc env config.
# Override by editing this file or workspace .env (mise).
export FOO=${FOO:-'bar baz'}
export QUOTED=${QUOTED:-'it'\''s a test'}
export EMPTY=${EMPTY:-''}
export SINGLE='literal single'
export SINGLE_ESC='a'\''b'
export DOUBLE="double val"
export BARE=bareword
export BARE_EMPTY=
export MULTI=${MULTI:-'x'\''y'\''z'}

not an export line
export = malformed
`

// TestHydrateEnvFromUserEnvFile validates the Go hydrator against the committed
// corpus (the ${KEY:-'value'} default form, embedded quotes, bare/single/double,
// and the two precedences: a def-form default loses to launch env, a plain-form
// channel line beats it).
func TestHydrateEnvFromUserEnvFile(t *testing.T) {
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "yolo-user-env.sh"), []byte(hydrationCorpus), 0o644); err != nil {
		t.Fatal(err)
	}
	// SINGLE is plain-form in the corpus, so the launch value must LOSE to it —
	// the channel override. FOO is def-form, so the launch value WINS.
	e := NewEnv(map[string]string{"JAIL_HOME": home, "FOO": "LAUNCH_WINS", "SINGLE": "LAUNCH_LOSES"})
	before := map[string]string{}
	for k, v := range e.Vars {
		before[k] = v
	}
	hydrateEnvFromUserEnvFile(e)
	delta := map[string]string{}
	for k, v := range e.Vars {
		if bv, existed := before[k]; existed && bv == v {
			continue
		}
		delta[k] = v
	}

	// FOO should NOT appear (launch env wins over the default).
	if _, ok := delta["FOO"]; ok {
		t.Error("FOO should not be in delta — launch env must win over a def-form default")
	}
	// SINGLE should appear with the FILE's value (a plain-form channel line beats
	// the environment — the per-entry delivery's precedence).
	if delta["SINGLE"] != "literal single" {
		t.Errorf("SINGLE = %q, want the file's plain-form value — a channel line overrides the environment", delta["SINGLE"])
	}
	// Keys from the corpus that had no launch override should appear.
	for _, key := range []string{"QUOTED", "EMPTY", "SINGLE", "SINGLE_ESC", "DOUBLE", "BARE", "BARE_EMPTY", "MULTI"} {
		if _, ok := delta[key]; !ok {
			t.Errorf("expected %s in delta", key)
		}
	}
	if delta["QUOTED"] != "it's a test" {
		t.Errorf("QUOTED = %q, want %q", delta["QUOTED"], "it's a test")
	}
	if delta["SINGLE"] != "literal single" {
		t.Errorf("SINGLE = %q", delta["SINGLE"])
	}
	if delta["DOUBLE"] != "double val" {
		t.Errorf("DOUBLE = %q", delta["DOUBLE"])
	}
	if delta["BARE"] != "bareword" {
		t.Errorf("BARE = %q", delta["BARE"])
	}
}

func TestHydrateEntryChannelReplacesFrozenSelection(t *testing.T) {
	home := t.TempDir()
	writeTestUserEnv(t, home, `export OTHER=${OTHER:-'default'}
# --- per-entry channel (rewritten by every yolo launch) ---
export YOLO_PROVIDERS='{}'
export YOLO_PROFILES='{"codex":{"provider":"openai-codex"}}'
export YOLO_USE_PROFILES='{"claude":"codex"}'
`)
	e := NewEnv(map[string]string{
		"JAIL_HOME":         home,
		"YOLO_PROVIDERS":    `{"stale":true}`,
		"YOLO_PROFILES":     `{"stale":{"provider":"stale"}}`,
		"YOLO_USE_PROFILES": `{"pi":"stale"}`,
	})
	if !HydrateEntryChannel(e) {
		t.Fatal("HydrateEntryChannel = false, want complete channel")
	}
	if got := e.Getenv("YOLO_USE_PROFILES"); got != `{"claude":"codex"}` {
		t.Errorf("YOLO_USE_PROFILES = %s", got)
	}
	if got := e.Getenv("OTHER"); got != "" {
		t.Errorf("default outside channel leaked into channel hydration: %q", got)
	}
}

func TestHydrateEntryChannelRejectsTornWrite(t *testing.T) {
	home := t.TempDir()
	writeTestUserEnv(t, home, "# --- per-entry channel (rewritten by every yolo launch) ---\nexport YOLO_PROVIDERS='{}'\n")
	e := NewEnv(map[string]string{"JAIL_HOME": home})
	if HydrateEntryChannel(e) {
		t.Fatal("HydrateEntryChannel accepted an incomplete channel")
	}
}

func writeTestUserEnv(t *testing.T, home, content string) {
	t.Helper()
	path := filepath.Join(home, ".config", "yolo-user-env.sh")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The entry-parsing table moved to portforwardtarget_test.go's
// TestForwardEntryPortsSplitsLocalFromHost when forwardEntryPort widened to
// return both ports — same cases, plus the host port each one resolves to.

func TestEnvWith(t *testing.T) {
	base := []string{"A=1", "B=2", "PYTHONPATH=old"}
	got := envWith(base, "PYTHONPATH", "new")
	want := []string{"A=1", "B=2", "PYTHONPATH=new"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("envWith override: got %v want %v", got, want)
	}
	got2 := envWith([]string{"A=1"}, "NEW", "v")
	want2 := []string{"A=1", "NEW=v"}
	if !reflect.DeepEqual(got2, want2) {
		t.Errorf("envWith append: got %v want %v", got2, want2)
	}
}

func TestSplitLines(t *testing.T) {
	if got := splitLines("a\nb\n"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("trailing newline dropped: %v", got)
	}
	if got := splitLines("a\nb"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("no trailing newline: %v", got)
	}
	if got := splitLines(""); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
}

func TestCopyTree(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "nvim")
	if err := os.MkdirAll(filepath.Join(src, "lua"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "init.lua"), []byte("-- init"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "lua", "opts.lua"), []byte("-- opts"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "lua", "opts.lua"))
	if err != nil || string(got) != "-- opts" {
		t.Errorf("nested file not copied: %q %v", got, err)
	}
}

func TestSupervisorIsAliveMissing(t *testing.T) {
	if supervisorIsAlive(filepath.Join(t.TempDir(), "nope.pid")) {
		t.Error("missing pid file should be not-alive")
	}
	// Our own PID is alive.
	pidFile := filepath.Join(t.TempDir(), "self.pid")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !supervisorIsAlive(pidFile) {
		t.Error("own pid should be alive")
	}
	// Garbage content -> not alive.
	if err := os.WriteFile(pidFile, []byte("not-a-pid"), 0o644); err != nil {
		t.Fatal(err)
	}
	if supervisorIsAlive(pidFile) {
		t.Error("garbage pid should be not-alive")
	}
}

func TestSetupCgroupDelegationMessages(t *testing.T) {
	prev := cgdSocket
	t.Cleanup(func() { cgdSocket = prev })

	// Absent socket.
	cgdSocket = filepath.Join(t.TempDir(), "nope.sock")
	var sb strings.Builder
	setupCgroupDelegation(&sb)
	if got := sb.String(); got != "  cgroup delegate: not available (no host daemon socket)\n" {
		t.Errorf("absent socket message: %q", got)
	}

	// Present socket (a regular file suffices for the Stat existence check).
	present := filepath.Join(t.TempDir(), "cgd.sock")
	if err := os.WriteFile(present, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cgdSocket = present
	sb.Reset()
	setupCgroupDelegation(&sb)
	if got := sb.String(); got != "  cgroup delegate: available (host-side daemon)\n" {
		t.Errorf("present socket message: %q", got)
	}
}

func TestHydrationCorpusKeysDeterministic(t *testing.T) {
	// Guard: the Go hydrator must set exactly these keys (excluding FOO which is
	// launch-preset, and excluding the malformed lines).
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "yolo-user-env.sh"), []byte(hydrationCorpus), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEnv(map[string]string{"JAIL_HOME": home, "FOO": "LAUNCH_WINS"})
	before := map[string]struct{}{}
	for k := range e.Vars {
		before[k] = struct{}{}
	}
	hydrateEnvFromUserEnvFile(e)

	got := map[string]string{}
	var keys []string
	for k, v := range e.Vars {
		if _, existed := before[k]; existed && k != "FOO" {
			continue
		}
		got[k] = v
		keys = append(keys, k)
	}
	sort.Strings(keys)

	want := map[string]string{
		"FOO":        "LAUNCH_WINS", // launch env beats the file default
		"QUOTED":     "it's a test",
		"EMPTY":      "",
		"SINGLE":     "literal single",
		"SINGLE_ESC": "a'b",
		"DOUBLE":     "double val",
		"BARE":       "bareword",
		"BARE_EMPTY": "",
		"MULTI":      "x'y'z",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hydration keys/values mismatch\n  got:  %#v\n  want: %#v", got, want)
	}
}

// --- small test helpers ---

// decodeFirst decodes a one-element JSON array through jsonx (so integers are
// jsonInt, matching what start_container_port_forwarding feeds forwardEntryPort)
// and returns the first element.
func decodeFirst(t *testing.T, arrJSON string) any {
	t.Helper()
	dec, err := jsonx.Decode([]byte(arrJSON))
	if err != nil {
		t.Fatalf("jsonx.Decode(%q): %v", arrJSON, err)
	}
	arr, ok := dec.([]any)
	if !ok || len(arr) == 0 {
		t.Fatalf("bad array json %q", arrJSON)
	}
	return arr[0]
}

func assertPanics(t *testing.T, fn func(), label string) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Errorf("expected panic for %s, got none", label)
		}
	}()
	fn()
}

// THE BOOT REFUSAL NAMES WHAT FAILED AS A BOOT STEP, never as a "config generator". Its list
// holds every genStep failure, and two kinds are no generator at all: the jail-daemon
// supervisor's readiness wait, where a required daemon such as the wire bridge cannot publish
// its endpoint, and the reachability witness. "1 config generator(s) failed" over a daemon that
// cannot bind its port sends the reader to the pack configs instead of to the port
// (docs/reference/loopback-tls-reachability.md, the background to OQ-R8).
func TestBootRefusalDoesNotCallADaemonAConfigGenerator(t *testing.T) {
	e := testEnv(t)
	runSteps(&bootRun{e: e, target: bootContainer}, []bootStep{{
		name: "start_jail_daemon_supervisor",
		gen: func(*Env) error {
			return errors.New(`jail daemon "wire-bridge" cannot publish its required endpoint: ` +
				`cannot bind 127.0.0.1:1461: address already in use`)
		},
	}})
	err := genFailuresError(e)
	if err == nil {
		t.Fatal("a failed supervisor step must refuse the boot; genFailuresError returned nil")
	}
	msg := err.Error()
	if strings.Contains(msg, "config generator") {
		t.Errorf("the refusal calls the jail-daemon supervisor a config generator:\n%s", msg)
	}
	for _, want := range []string{"yolo did not start the jail", "1 start-up step failed",
		"starting the jail's background services", `"wire-bridge"`, "address already in use"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, msg)
		}
	}
}

func TestGenFailuresErrorOnAttachRefusesWithoutColdBootWording(t *testing.T) {
	t.Run("service_refusal", func(t *testing.T) {
		e := testEnv(t)
		e.attachSession = true
		e.refuseService("host-processes unusable from inside the jail", true)

		err := genFailuresError(e)
		if err == nil {
			t.Fatal("expected refusal error")
		}
		msg := err.Error()
		for _, forbid := range []string{
			"yolo did not start the jail",
			"yolo removes this container now",
			paths.HoldOnRefusalEnv,
		} {
			if strings.Contains(msg, forbid) {
				t.Errorf("attach refusal printed cold-boot text %q:\n%s", forbid, msg)
			}
		}
		for _, want := range []string{
			"yolo did not attach to the running jail",
			"host services are gone",
			"yolo stop",
			"relaunch",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("attach refusal missing %q:\n%s", want, msg)
			}
		}
	})

	t.Run("step_failure", func(t *testing.T) {
		e := testEnv(t)
		e.attachSession = true
		runSteps(&bootRun{e: e, target: bootContainer}, []bootStep{{
			name: "probe_service_reachability",
			gen:  func(*Env) error { return errors.New("probe failed") },
		}})

		err := genFailuresError(e)
		if err == nil {
			t.Fatal("expected refusal error")
		}
		msg := err.Error()
		for _, forbid := range []string{
			"yolo did not start the jail",
			"yolo removes this container now",
			paths.HoldOnRefusalEnv,
		} {
			if strings.Contains(msg, forbid) {
				t.Errorf("attach refusal printed cold-boot text %q:\n%s", forbid, msg)
			}
		}
		for _, want := range []string{
			"yolo did not attach to the running jail",
			"yolo stop",
			"relaunch",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("attach refusal missing %q:\n%s", want, msg)
			}
		}
	})
}
