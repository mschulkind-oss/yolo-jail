package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/compat"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

type tryTestHarness struct {
	t            *testing.T
	tmp          string
	home         string
	ws           string
	env          tryEnv
	impEnv       importEnv
	stdout       bytes.Buffer
	stderr       bytes.Buffer
	files        map[string][]byte
	envs         map[string]string
	runningJail  bool
	launched     bool
	launchedOpts run.Options
	launchOrder  []string
}

func newTryTestHarness(t *testing.T) *tryTestHarness {
	t.Helper()
	tmp := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	home := filepath.Join(tmp, "home")
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(filepath.Join(home, ".config", "yolo-jail", "workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Chdir(ws)

	h := &tryTestHarness{
		t:     t,
		tmp:   tmp,
		home:  home,
		ws:    ws,
		files: make(map[string][]byte),
		envs:  make(map[string]string),
	}

	readFile := func(p string) ([]byte, error) {
		if data, ok := h.files[p]; ok {
			return data, nil
		}
		return os.ReadFile(p)
	}
	stat := func(p string) (fs.FileInfo, error) {
		if _, ok := h.files[p]; ok {
			return fakeImportFileInfo{name: filepath.Base(p)}, nil
		}
		return os.Stat(p)
	}
	lookupEnv := func(k string) (string, bool) {
		v, ok := h.envs[k]
		return v, ok
	}
	environ := func() []string {
		var out []string
		for k, v := range h.envs {
			out = append(out, k+"="+v)
		}
		return out
	}
	selectSetup := func(flag string) (config.SetupChoice, error) {
		name := flag
		if name == "" {
			name = "podman-self"
		}
		confinement := setup.ConfinementPodman
		switch name {
		case "seatbelt-self", "seatbelt-yolo-account":
			confinement = setup.ConfinementSeatbelt
		case "apple-container-self":
			confinement = setup.ConfinementAppleContainer
		}
		return config.SetupChoice{
			Setup: setup.Setup{Name: name, Confinement: confinement},
		}, nil
	}

	h.env = tryEnv{
		inJail:                func() bool { return false },
		getwd:                 func() (string, error) { return h.ws, nil },
		readFile:              readFile,
		stat:                  stat,
		lookupEnv:             lookupEnv,
		environ:               environ,
		lookPath:              func(string) (string, error) { return "", os.ErrNotExist },
		dsclUserExists:        func(string) (bool, error) { return false, nil },
		appleContainerVersion: func() (string, bool) { return "1.1.0", true },
		user:                  func() string { return "alice" },
		homeDir:               func() string { return h.home },
		goos:                  "linux",
		importedFilePath:      config.ImportedFilePath,
		userConfig:            func() *jsonx.OrderedMap { return &jsonx.OrderedMap{} },
		selectSetup:           selectSetup,
		probeRunningJail: func(string, string) (string, bool) {
			if h.runningJail {
				return "yolo-ws-running", true
			}
			return "", false
		},
		launch: func(opts run.Options) int {
			h.launched = true
			h.launchedOpts = opts
			if h.stderr.Len() > 0 {
				h.launchOrder = append(h.launchOrder, "disclosure-printed")
			}
			h.launchOrder = append(h.launchOrder, "launched")
			return 0
		},
		stdout: &h.stdout,
		stderr: &h.stderr,
	}

	h.impEnv = importEnv{
		inJail:                h.env.inJail,
		getwd:                 h.env.getwd,
		readFile:              h.env.readFile,
		stat:                  h.env.stat,
		lookupEnv:             h.env.lookupEnv,
		environ:               h.env.environ,
		lookPath:              h.env.lookPath,
		dsclUserExists:        h.env.dsclUserExists,
		appleContainerVersion: h.env.appleContainerVersion,
		user:                  h.env.user,
		homeDir:               h.env.homeDir,
		goos:                  h.env.goos,
		importedFilePath:      h.env.importedFilePath,
		userConfig:            h.env.userConfig,
		selectSetup:           h.env.selectSetup,
		stdout:                &bytes.Buffer{},
		stderr:                &bytes.Buffer{},
	}

	return h
}

func TestTryRegisteredInDispatchAndHelp(t *testing.T) {
	if got := Subcommand([]string{"try", "safehouse"}); got != "try" {
		t.Fatalf("Subcommand([try safehouse]) = %q, want try", got)
	}
	h := newTryTestHarness(t)
	if rc := tryMain([]string{"--help"}, h.env); rc != 0 {
		t.Fatalf("try --help returned %d, want 0", rc)
	}
	if !strings.Contains(h.stdout.String(), "yolo try sandvault") || !strings.Contains(h.stdout.String(), "yolo try safehouse") {
		t.Errorf("help output missing tool usages:\n%s", h.stdout.String())
	}
}

func TestTryMissingOrUnknownToolRefuses(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--dry-run"},
		{"--", "--enable=chromium-headless"},
		{"unknown-tool"},
	} {
		h := newTryTestHarness(t)
		rc := tryMain(args, h.env)
		if rc != 2 {
			t.Errorf("args=%v: rc=%d, want 2 (stderr: %s)", args, rc, h.stderr.String())
		}
		errOut := h.stderr.String()
		if !strings.Contains(errOut, "sandvault") || !strings.Contains(errOut, "safehouse") {
			t.Errorf("args=%v: refusal must name both sandvault and safehouse, got:\n%s", args, errOut)
		}
	}
}

func TestTryRefusals(t *testing.T) {
	t.Run("in-jail refusal", func(t *testing.T) {
		h := newTryTestHarness(t)
		h.env.inJail = func() bool { return true }
		rc := tryMain([]string{"safehouse", "--", "claude"}, h.env)
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "host") || !strings.Contains(h.stderr.String(), "yolo try safehouse -- claude") {
			t.Errorf("unexpected in-jail message:\n%s", h.stderr.String())
		}
	})

	t.Run("workspace-scope breach refusal", func(t *testing.T) {
		h := newTryTestHarness(t)
		h.env.getwd = func() (string, error) { return h.home, nil }
		rc := tryMain([]string{"safehouse", "--", "claude"}, h.env)
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "refusing") {
			t.Errorf("expected workspace scope refusal, got:\n%s", h.stderr.String())
		}
	})

	t.Run("running jail refusal names yolo stop", func(t *testing.T) {
		h := newTryTestHarness(t)
		h.runningJail = true
		rc := tryMain([]string{"safehouse", "--", "claude"}, h.env)
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "yolo stop") {
			t.Errorf("expected `yolo stop` in refusal, got:\n%s", h.stderr.String())
		}
	})

	t.Run("existing .imported.toml refusal", func(t *testing.T) {
		h := newTryTestHarness(t)
		impPath := config.ImportedFilePath(h.ws)
		h.files[impPath] = []byte("workspace = \"" + h.ws + "\"\npacks = [\"claude\"]\n")
		rc := tryMain([]string{"safehouse", "--", "claude"}, h.env)
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		errOut := h.stderr.String()
		if !strings.Contains(errOut, "yolo import --remove") || !strings.Contains(errOut, "plain") {
			t.Errorf("expected plain launch and `yolo import --remove` in refusal, got:\n%s", errOut)
		}
	})

	t.Run("seatbelt setups refused", func(t *testing.T) {
		for _, setupName := range []string{"seatbelt-self", "seatbelt-yolo-account"} {
			h := newTryTestHarness(t)
			rc := tryMain([]string{"safehouse", "--setup", setupName, "--", "claude"}, h.env)
			if rc != 1 {
				t.Fatalf("%s: rc=%d, want 1", setupName, rc)
			}
			if !strings.Contains(h.stderr.String(), "not supported") {
				t.Errorf("%s: expected Seatbelt refusal, got:\n%s", setupName, h.stderr.String())
			}
		}
	})

	t.Run("apple container < 1.1.0 refused when locks needed", func(t *testing.T) {
		h := newTryTestHarness(t)
		h.files[filepath.Join(h.ws, ".safehouse")] = []byte("enable=chromium-headless\n")
		h.env.appleContainerVersion = func() (string, bool) { return "1.0.9", true }
		rc := tryMain([]string{"safehouse", "--setup", "apple-container-self", "--trust-workdir-config", "--", "claude"}, h.env)
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "1.1.0") {
			t.Errorf("expected 1.1.0 floor refusal, got:\n%s", h.stderr.String())
		}
	})

	t.Run("policy-only --stdout refused naming yolo import safehouse --dry-run", func(t *testing.T) {
		h := newTryTestHarness(t)
		rc := tryMain([]string{"safehouse", "--", "--stdout", "--enable=chromium-headless", "claude"}, h.env)
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "yolo import safehouse --dry-run --") {
			t.Errorf("expected `yolo import safehouse --dry-run --` in refusal, got:\n%s", h.stderr.String())
		}
	})

	t.Run("policy-only no-command refused even on --dry-run", func(t *testing.T) {
		h := newTryTestHarness(t)
		rc := tryMain([]string{"safehouse", "--dry-run", "--", "--enable=chromium-headless"}, h.env)
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "yolo import safehouse --dry-run --") {
			t.Errorf("expected `yolo import safehouse --dry-run --` in refusal, got:\n%s", h.stderr.String())
		}
	})
}

func TestTryDryRunMatchesImportDryRun(t *testing.T) {
	h := newTryTestHarness(t)
	roDir := filepath.Join(h.tmp, "ro-data")
	if err := os.MkdirAll(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	h.files[filepath.Join(h.ws, ".safehouse")] = []byte("enable=chromium-headless\nadd-dirs-ro=" + roDir + "\n")

	tryArgs := []string{"safehouse", "--trust-workdir-config", "--dry-run", "--", "claude", "--dangerously-skip-permissions", "-p", "hi"}
	impArgs := []string{"safehouse", "--trust-workdir-config", "--dry-run", "--", "claude", "--dangerously-skip-permissions", "-p", "hi"}

	if rc := tryMain(tryArgs, h.env); rc != 0 {
		t.Fatalf("try --dry-run failed (%d): %s", rc, h.stderr.String())
	}
	impOut := &bytes.Buffer{}
	h.impEnv.stdout = impOut
	if rc := importMain(impArgs, h.impEnv); rc != 0 {
		t.Fatalf("import --dry-run failed (%d): %s", rc, h.stderr.String())
	}

	// Extract TOML from both dry-run outputs and compare config keys (P1, NB-D1, NB-D16).
	tryTOML := strings.SplitN(h.stdout.String(), "# In-memory trial layer (no configuration file written)\n", 2)
	if len(tryTOML) != 2 {
		t.Fatalf("try --dry-run missing in-memory layer header:\n%s", h.stdout.String())
	}
	impTOML := strings.SplitN(impOut.String(), "# Would write ", 2)
	if len(impTOML) != 2 {
		t.Fatalf("import --dry-run missing Would write header:\n%s", impOut.String())
	}
	// Strip the "# Would write <path>\n" first line and header comments from import TOML.
	impBody := strings.SplitN(impTOML[1], "\n", 2)[1]

	var tryCfg, impCfg compat.ConfigFragment
	if _, err := toml.Decode(tryTOML[1], &tryCfg); err != nil {
		t.Fatalf("decode try TOML: %v\n%s", err, tryTOML[1])
	}
	if _, err := toml.Decode(impBody, &impCfg); err != nil {
		t.Fatalf("decode import TOML: %v\n%s", err, impBody)
	}
	impCfg.Imported = nil // provenance is not configuration (NB-D16)
	if !reflect.DeepEqual(tryCfg, impCfg) {
		t.Errorf("try vs import config mismatch:\ntry: %+v\nimp: %+v", tryCfg, impCfg)
	}
}

func TestTryLaunchDisclosureInMemoryLayerAndEnvPass(t *testing.T) {
	h := newTryTestHarness(t)
	h.files[filepath.Join(h.ws, ".safehouse")] = []byte("enable=chromium-headless\n")
	h.envs["TRIAL_TOKEN"] = "secret-token-value-never-printed"
	h.envs["UNSET_TOKEN"] = ""

	rc := tryMain([]string{
		"safehouse",
		"--trust-workdir-config",
		"--",
		"--enable=clipboard",
		"--env-pass=TRIAL_TOKEN,PATH,UNSET_TOKEN",
		"claude",
		"--dangerously-skip-permissions",
		"--model",
		"sonnet",
	}, h.env)
	if rc != 0 {
		t.Fatalf("tryMain returned %d\nstderr:\n%s", rc, h.stderr.String())
	}
	if !h.launched {
		t.Fatal("expected launch to be called")
	}
	if !reflect.DeepEqual(h.launchOrder, []string{"disclosure-printed", "launched"}) {
		t.Errorf("disclosure must print before launch/build, got order %v", h.launchOrder)
	}

	disc := h.stderr.String()
	lines := strings.Split(strings.TrimSpace(disc), "\n")
	if !strings.Contains(lines[0], "yolo adds:") {
		t.Errorf("first line must lead with `yolo adds:`, got:\n%s", lines[0])
	}
	for _, want := range []string{
		"backend:",
		"mirrored:",
		"approximated:",
		"not mirrored:",
		"declined:",
		"not needed:",
		"TRIAL_TOKEN",
		"state:        created .yolo/ in this project (untracked in git); undo with: rm -rf .yolo",
		"Keep it: yolo import safehouse",
		config.ImportedFilePath(h.ws),
	} {
		if !strings.Contains(disc, want) {
			t.Errorf("disclosure missing %q:\n%s", want, disc)
		}
	}
	if strings.Contains(disc, "secret-token-value-never-printed") {
		t.Errorf("disclosure leaked env-pass secret value:\n%s", disc)
	}

	// No configuration file written (P3).
	if _, err := os.Stat(config.ImportedFilePath(h.ws)); !os.IsNotExist(err) {
		t.Errorf("yolo try must not write .imported.toml")
	}

	// In-memory TrialLayer and RequiredLocks (NB-D1, NB-D17).
	if h.launchedOpts.TrialLayer == nil || h.launchedOpts.TrialLayer.Tool != "safehouse" {
		t.Fatalf("unexpected TrialLayer: %+v", h.launchedOpts.TrialLayer)
	}
	if !reflect.DeepEqual(h.launchedOpts.TrialLayer.RequiredLocks, []string{".safehouse"}) {
		t.Errorf("RequiredLocks = %v, want [.safehouse]", h.launchedOpts.TrialLayer.RequiredLocks)
	}

	// Trial-only EnvPass (NB-D22).
	if got := h.launchedOpts.TrialEnvPass; !reflect.DeepEqual(got, map[string]string{"TRIAL_TOKEN": "secret-token-value-never-printed"}) {
		t.Errorf("TrialEnvPass = %v, want TRIAL_TOKEN only", got)
	}

	// Skip-permissions stripped (NB-D6).
	if !reflect.DeepEqual(h.launchedOpts.Args, []string{"claude", "--model", "sonnet"}) {
		t.Errorf("Args = %v, want [claude --model sonnet]", h.launchedOpts.Args)
	}

	// When .yolo/ already exists, the state undo line is omitted.
	h2 := newTryTestHarness(t)
	h2.files[filepath.Join(h2.ws, ".safehouse")] = []byte("enable=chromium-headless\n")
	if err := os.MkdirAll(filepath.Join(h2.ws, ".yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rc := tryMain([]string{"safehouse", "--trust-workdir-config", "--", "claude"}, h2.env); rc != 0 {
		t.Fatalf("tryMain returned %d\n%s", rc, h2.stderr.String())
	}
	if strings.Contains(h2.stderr.String(), "rm -rf .yolo") {
		t.Errorf("state undo line should be omitted when .yolo/ already exists:\n%s", h2.stderr.String())
	}
}
