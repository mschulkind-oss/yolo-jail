package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

func hostCredTestHome(t *testing.T, enabled bool) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")
	if enabled {
		cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, []byte("host_shared_credentials = true\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func makeCredTestPack(name, bin string, hook packdecl.Contribution) *packload.Pack {
	return &packload.Pack{
		Name: name,
		Decl: &packdecl.Manifest{
			Name: name,
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindProgram, Bin: bin, Via: "npm", Package: bin},
				{Kind: packdecl.KindState, At: hook.At, Scope: "machine"},
				hook,
			},
		},
	}
}

func TestHostCredViewSeedAndHarvestSessionHomeHappyPath(t *testing.T) {
	home := hostCredTestHome(t, true)
	realAuth := filepath.Join(home, ".pi", "agent", "auth.json")
	if err := os.MkdirAll(filepath.Dir(realAuth), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realAuth, []byte(`{"host":"original"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	machineStore := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials", "auth.json")
	if err := os.MkdirAll(filepath.Dir(machineStore), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(machineStore, []byte(`{"meta":{"token":"from-jail"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	piPack := makeCredTestPack("pi", "pi", packdecl.Contribution{
		Kind:     packdecl.KindHook,
		Hook:     "shared_credentials",
		From:     ".pi/agent/auth.json",
		At:       ".pi-shared-credentials",
		HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
	})
	launch := &hostComposition{agent: "pi", packs: []*packload.Pack{piPack}}

	var errw bytes.Buffer
	views, _ := prepareHostCredViews(launch, nil, &errw)
	if !views.Active() {
		t.Fatalf("expected active host cred view, stderr: %s", errw.String())
	}
	if !strings.Contains(errw.String(), "managed host credential view") {
		t.Errorf("expected disclosure on stderr, got: %s", errw.String())
	}

	viewFile := filepath.Join(paths.HostAgentStoreDir("pi"), "auth.json")
	got, err := os.ReadFile(viewFile)
	if err != nil {
		t.Fatalf("read seeded view: %v", err)
	}
	if string(got) != `{"meta":{"token":"from-jail"}}` {
		t.Errorf("seeded view = %q, want machine store bytes", string(got))
	}
	dirInfo, err := os.Stat(paths.HostAgentStoreDir("pi"))
	if err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("view dir perm = %o (%v), want 0700", dirInfo.Mode().Perm(), err)
	}
	fileInfo, err := os.Stat(viewFile)
	if err != nil || fileInfo.Mode().Perm() != 0o600 {
		t.Errorf("view file perm = %o (%v), want 0600", fileInfo.Mode().Perm(), err)
	}

	overrides := views.SessionHomeOverrides("pi", ".pi/agent")
	if overrides["auth.json"] != viewFile {
		t.Errorf("SessionHomeOverrides = %v, want auth.json -> %s", overrides, viewFile)
	}

	// Simulate the agent writing a refreshed login to the host view.
	if err := os.WriteFile(viewFile, []byte(`{"meta":{"token":"refreshed-on-host"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	views.Harvest(&errw)

	harvested, err := os.ReadFile(machineStore)
	if err != nil {
		t.Fatalf("read harvested machine store: %v", err)
	}
	if string(harvested) != `{"meta":{"token":"refreshed-on-host"}}` {
		t.Errorf("machine store = %q, want refreshed host login", string(harvested))
	}

	// Real-home auth.json must never be touched.
	realAfter, err := os.ReadFile(realAuth)
	if err != nil {
		t.Fatal(err)
	}
	if string(realAfter) != `{"host":"original"}` {
		t.Errorf("real home auth.json mutated to %q", string(realAfter))
	}
}

func TestHostCredViewEnvModeAndEmptyStoreSeed(t *testing.T) {
	hostCredTestHome(t, true)
	viewDir := paths.HostAgentStoreDir("envtool")
	if err := os.MkdirAll(viewDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Pre-populate a stale view file; empty machine store must remove it.
	stale := filepath.Join(viewDir, "token.json")
	if err := os.WriteFile(stale, []byte(`{"stale":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	pack := makeCredTestPack("envtool", "envtool", packdecl.Contribution{
		Kind:     packdecl.KindHook,
		Hook:     "shared_credentials",
		From:     ".envtool/token.json",
		At:       ".envtool-shared",
		HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeEnv, Env: "ENVTOOL_CRED_DIR"},
	})
	launch := &hostComposition{agent: "envtool", packs: []*packload.Pack{pack}}

	var errw bytes.Buffer
	views, env := prepareHostCredViews(launch, []string{"PATH=/bin"}, &errw)
	if !views.Active() {
		t.Fatalf("expected active env view, stderr: %s", errw.String())
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale host view should be removed when machine store is absent, got err=%v", err)
	}
	foundEnv := false
	for _, kv := range env {
		if kv == "ENVTOOL_CRED_DIR="+viewDir {
			foundEnv = true
		}
	}
	if !foundEnv {
		t.Errorf("expected ENVTOOL_CRED_DIR=%s in env %v", viewDir, env)
	}

	// Agent logs in and writes to viewFile; harvest populates the machine store.
	if err := os.WriteFile(stale, []byte(`{"fresh":"login"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	views.Harvest(&errw)

	machineStore := filepath.Join(paths.GlobalHome(), ".envtool-shared", "token.json")
	got, err := os.ReadFile(machineStore)
	if err != nil {
		t.Fatalf("read harvested machine store: %v", err)
	}
	if string(got) != `{"fresh":"login"}` {
		t.Errorf("machine store = %q, want fresh login", string(got))
	}
}

func TestHostCredViewConcurrentMtimeConflictResolution(t *testing.T) {
	t.Run("newer host view wins", func(t *testing.T) {
		hostCredTestHome(t, true)
		machineStore := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials", "auth.json")
		if err := os.MkdirAll(filepath.Dir(machineStore), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(machineStore, []byte(`{"v":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		pack := makeCredTestPack("pi", "pi", packdecl.Contribution{
			Kind:     packdecl.KindHook,
			Hook:     "shared_credentials",
			From:     ".pi/agent/auth.json",
			At:       ".pi-shared-credentials",
			HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
		})
		views, _ := prepareHostCredViews(&hostComposition{agent: "pi", packs: []*packload.Pack{pack}}, nil, &bytes.Buffer{})
		viewFile := filepath.Join(paths.HostAgentStoreDir("pi"), "auth.json")

		t1 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
		t2 := t1.Add(10 * time.Second)
		_ = os.WriteFile(machineStore, []byte(`{"v":"jail"}`), 0o600)
		_ = os.Chtimes(machineStore, t1, t1)
		_ = os.WriteFile(viewFile, []byte(`{"v":"host-newer"}`), 0o600)
		_ = os.Chtimes(viewFile, t2, t2)

		var errw bytes.Buffer
		views.Harvest(&errw)
		got, _ := os.ReadFile(machineStore)
		if string(got) != `{"v":"host-newer"}` {
			t.Errorf("got %q, want host-newer", string(got))
		}
	})

	t.Run("newer machine store wins", func(t *testing.T) {
		hostCredTestHome(t, true)
		machineStore := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials", "auth.json")
		if err := os.MkdirAll(filepath.Dir(machineStore), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(machineStore, []byte(`{"v":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		pack := makeCredTestPack("pi", "pi", packdecl.Contribution{
			Kind:     packdecl.KindHook,
			Hook:     "shared_credentials",
			From:     ".pi/agent/auth.json",
			At:       ".pi-shared-credentials",
			HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
		})
		views, _ := prepareHostCredViews(&hostComposition{agent: "pi", packs: []*packload.Pack{pack}}, nil, &bytes.Buffer{})
		viewFile := filepath.Join(paths.HostAgentStoreDir("pi"), "auth.json")

		t1 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
		t2 := t1.Add(10 * time.Second)
		_ = os.WriteFile(viewFile, []byte(`{"v":"host-older"}`), 0o600)
		_ = os.Chtimes(viewFile, t1, t1)
		_ = os.WriteFile(machineStore, []byte(`{"v":"jail-newer"}`), 0o600)
		_ = os.Chtimes(machineStore, t2, t2)

		var errw bytes.Buffer
		views.Harvest(&errw)
		got, _ := os.ReadFile(machineStore)
		if string(got) != `{"v":"jail-newer"}` {
			t.Errorf("got %q, want jail-newer", string(got))
		}
	})

	t.Run("equal mtimes keep machine store and warn naming both paths", func(t *testing.T) {
		hostCredTestHome(t, true)
		machineStore := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials", "auth.json")
		if err := os.MkdirAll(filepath.Dir(machineStore), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(machineStore, []byte(`{"v":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		pack := makeCredTestPack("pi", "pi", packdecl.Contribution{
			Kind:     packdecl.KindHook,
			Hook:     "shared_credentials",
			From:     ".pi/agent/auth.json",
			At:       ".pi-shared-credentials",
			HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
		})
		views, _ := prepareHostCredViews(&hostComposition{agent: "pi", packs: []*packload.Pack{pack}}, nil, &bytes.Buffer{})
		viewFile := filepath.Join(paths.HostAgentStoreDir("pi"), "auth.json")

		same := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
		_ = os.WriteFile(viewFile, []byte(`{"v":"host-tie"}`), 0o600)
		_ = os.Chtimes(viewFile, same, same)
		_ = os.WriteFile(machineStore, []byte(`{"v":"jail-tie"}`), 0o600)
		_ = os.Chtimes(machineStore, same, same)

		var errw bytes.Buffer
		views.Harvest(&errw)
		got, _ := os.ReadFile(machineStore)
		if string(got) != `{"v":"jail-tie"}` {
			t.Errorf("got %q, want jail-tie preserved on equal mtimes", string(got))
		}
		if !strings.Contains(errw.String(), "equal mtimes") || !strings.Contains(errw.String(), "auth.json") {
			t.Errorf("expected equal-mtime warning naming both paths, got: %s", errw.String())
		}
	})
}

func TestHostCredViewBoundaryRejectionsDegradeNonFatally(t *testing.T) {
	t.Run("symlink machine store rejected", func(t *testing.T) {
		home := hostCredTestHome(t, true)
		secret := filepath.Join(home, "secret.txt")
		_ = os.WriteFile(secret, []byte("top-secret"), 0o600)
		machineStore := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials", "auth.json")
		_ = os.MkdirAll(filepath.Dir(machineStore), 0o700)
		if err := os.Symlink(secret, machineStore); err != nil {
			t.Fatal(err)
		}
		pack := makeCredTestPack("pi", "pi", packdecl.Contribution{
			Kind:     packdecl.KindHook,
			Hook:     "shared_credentials",
			From:     ".pi/agent/auth.json",
			At:       ".pi-shared-credentials",
			HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
		})
		var errw bytes.Buffer
		views, _ := prepareHostCredViews(&hostComposition{agent: "pi", packs: []*packload.Pack{pack}}, nil, &errw)
		if views.Active() {
			t.Fatal("symlink machine store must not activate host cred view")
		}
		if !strings.Contains(errw.String(), "yolo config set host_shared_credentials false --user") {
			t.Errorf("warning must name disable command, got: %s", errw.String())
		}
	})

	t.Run("oversized machine store rejected", func(t *testing.T) {
		hostCredTestHome(t, true)
		machineStore := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials", "auth.json")
		_ = os.MkdirAll(filepath.Dir(machineStore), 0o700)
		big := bytes.Repeat([]byte("a"), maxHostCredBytes+1)
		if err := os.WriteFile(machineStore, big, 0o600); err != nil {
			t.Fatal(err)
		}
		pack := makeCredTestPack("pi", "pi", packdecl.Contribution{
			Kind:     packdecl.KindHook,
			Hook:     "shared_credentials",
			From:     ".pi/agent/auth.json",
			At:       ".pi-shared-credentials",
			HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
		})
		var errw bytes.Buffer
		views, _ := prepareHostCredViews(&hostComposition{agent: "pi", packs: []*packload.Pack{pack}}, nil, &errw)
		if views.Active() {
			t.Fatal("oversized machine store must not activate host cred view")
		}
		if !strings.Contains(errw.String(), "exceeds") {
			t.Errorf("warning must mention size limit, got: %s", errw.String())
		}
	})

	t.Run("lock timeout degrades non-fatally", func(t *testing.T) {
		hostCredTestHome(t, true)
		oldTimeout := hostCredLockTimeout
		hostCredLockTimeout = 30 * time.Millisecond
		defer func() { hostCredLockTimeout = oldTimeout }()

		lockPath := paths.HostCredLockPath("pi")
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
			t.Fatal(err)
		}
		held, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		if err := unix.Flock(int(held.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatalf("hold test flock: %v", err)
		}
		defer unix.Flock(int(held.Fd()), unix.LOCK_UN)

		pack := makeCredTestPack("pi", "pi", packdecl.Contribution{
			Kind:     packdecl.KindHook,
			Hook:     "shared_credentials",
			From:     ".pi/agent/auth.json",
			At:       ".pi-shared-credentials",
			HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
		})
		var errw bytes.Buffer
		views, _ := prepareHostCredViews(&hostComposition{agent: "pi", packs: []*packload.Pack{pack}}, nil, &errw)
		if views.Active() {
			t.Fatal("lock timeout must not activate host cred view")
		}
		if !strings.Contains(errw.String(), "timed out") {
			t.Errorf("expected timeout warning, got: %s", errw.String())
		}
	})
}

func TestHostCredViewDisclosesSkippedPackWithoutHostView(t *testing.T) {
	hostCredTestHome(t, true)
	musePack := makeCredTestPack("muse-code", "muse", packdecl.Contribution{
		Kind: packdecl.KindHook,
		Hook: "shared_credentials",
		From: ".config/muse/auth.json",
		At:   ".muse-shared-credentials",
	})
	var errw bytes.Buffer
	views, _ := prepareHostCredViews(&hostComposition{agent: "muse", packs: []*packload.Pack{musePack}}, nil, &errw)
	if views.Active() {
		t.Fatal("pack without host_view must not activate host cred view")
	}
	if !strings.Contains(errw.String(), "without a host_view redirection target") {
		t.Errorf("expected skip disclosure, got: %s", errw.String())
	}
}

func TestHostCredViewSilentWhenOptInOff(t *testing.T) {
	hostCredTestHome(t, false)
	piPack := makeCredTestPack("pi", "pi", packdecl.Contribution{
		Kind:     packdecl.KindHook,
		Hook:     "shared_credentials",
		From:     ".pi/agent/auth.json",
		At:       ".pi-shared-credentials",
		HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
	})
	var errw bytes.Buffer
	views, _ := prepareHostCredViews(&hostComposition{agent: "pi", packs: []*packload.Pack{piPack}}, nil, &errw)
	if views.Active() {
		t.Fatal("default off must not activate host cred view")
	}
	if errw.Len() != 0 {
		t.Errorf("default off must be silent, got: %s", errw.String())
	}
}

func TestHostClaudeViewHonorsHostSharedCredentialsConfig(t *testing.T) {
	hostCredTestHome(t, true)
	t.Setenv(claudeview.SwitchEnv, "")

	claudePack := makeCredTestPack("claude", "claude", packdecl.Contribution{
		Kind: packdecl.KindHook,
		Hook: "shared_credentials",
		From: ".claude/.credentials.json",
		At:   ".claude-shared-credentials",
	})
	// Without claude-oauth-broker promised, hostClaudeView prints the broker-not-active disclosure
	// naming host_shared_credentials = true — proving config activated the Claude view gate.
	launch := &hostComposition{agent: "claude", packs: []*packload.Pack{claudePack}}
	var errw bytes.Buffer
	hostClaudeView(launch, nil, &errw)
	if !strings.Contains(errw.String(), "host_shared_credentials = true") {
		t.Errorf("expected hostClaudeView to honor host_shared_credentials = true, got: %s", errw.String())
	}

	// Explicit YOLO_CLAUDE_CREDENTIAL_VIEW=0 overrides host_shared_credentials = true.
	t.Setenv(claudeview.SwitchEnv, "0")
	errw.Reset()
	hostClaudeView(launch, nil, &errw)
	if errw.Len() != 0 {
		t.Errorf("explicit %s=0 must disable hostClaudeView, got: %s", claudeview.SwitchEnv, errw.String())
	}
}

func TestPrunePreservesMachineScopeCredentialDirs(t *testing.T) {
	home := hostCredTestHome(t, true)
	globalHome := paths.GlobalHomeUnder(home)
	credFile := filepath.Join(globalHome, ".pi-shared-credentials", "auth.json")
	if err := os.MkdirAll(filepath.Dir(credFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credFile, []byte(`{"keep":"me"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Also create a shadowed path that prune DOES sweep, so we know prune actually ran.
	shadowed := filepath.Join(globalHome, ".cache", "junk")
	if err := os.MkdirAll(filepath.Dir(shadowed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shadowed, []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, removed := prune.PruneShadowedHome(globalHome, true)
	if removed == 0 {
		t.Fatal("expected PruneShadowedHome to sweep .cache")
	}
	got, err := os.ReadFile(credFile)
	if err != nil {
		t.Fatalf("machine-scope credential dir was deleted by prune: %v", err)
	}
	if string(got) != `{"keep":"me"}` {
		t.Errorf("credential file altered: %q", string(got))
	}
}
