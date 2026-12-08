package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/compat"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

type fakeImportFileInfo struct{ name string }

func (f fakeImportFileInfo) Name() string       { return f.name }
func (f fakeImportFileInfo) Size() int64        { return 0 }
func (f fakeImportFileInfo) Mode() fs.FileMode  { return 0o644 }
func (f fakeImportFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeImportFileInfo) IsDir() bool        { return false }
func (f fakeImportFileInfo) Sys() any           { return nil }

type importTestHarness struct {
	t      *testing.T
	tmp    string
	home   string
	ws     string
	env    importEnv
	stdout bytes.Buffer
	stderr bytes.Buffer
	files  map[string][]byte
	envs   map[string]string
}

func newImportTestHarness(t *testing.T) *importTestHarness {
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

	h := &importTestHarness{
		t:     t,
		tmp:   tmp,
		home:  home,
		ws:    ws,
		files: make(map[string][]byte),
		envs:  make(map[string]string),
	}
	h.env = importEnv{
		inJail: func() bool { return false },
		getwd:  func() (string, error) { return h.ws, nil },
		readFile: func(p string) ([]byte, error) {
			if data, ok := h.files[p]; ok {
				return data, nil
			}
			return os.ReadFile(p)
		},
		stat: func(p string) (fs.FileInfo, error) {
			if _, ok := h.files[p]; ok {
				return fakeImportFileInfo{name: filepath.Base(p)}, nil
			}
			return os.Stat(p)
		},
		lookupEnv: func(k string) (string, bool) {
			v, ok := h.envs[k]
			return v, ok
		},
		environ: func() []string {
			var out []string
			for k, v := range h.envs {
				out = append(out, k+"="+v)
			}
			return out
		},
		lookPath: func(file string) (string, error) {
			return "", os.ErrNotExist
		},
		dsclUserExists: func(string) (bool, error) { return false, nil },
		appleContainerVersion: func() (string, bool) {
			return "1.1.0", true
		},
		user:             func() string { return "alice" },
		homeDir:          func() string { return h.home },
		goos:             "linux",
		importedFilePath: config.ImportedFilePath,
		userConfig:       func() *jsonx.OrderedMap { return jsonx.NewOrderedMap() },
		selectSetup: func(flag string) (config.SetupChoice, error) {
			name := flag
			if name == "" {
				name = "podman-self"
			}
			s, err := setup.Lookup(name, nil)
			if err != nil {
				return config.SetupChoice{}, err
			}
			return config.SetupChoice{Setup: s, Source: setup.FromFlag}, nil
		},
		stdout: &h.stdout,
		stderr: &h.stderr,
	}
	return h
}

func (h *importTestHarness) run(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	return importMain(args, h.env)
}

func TestImportRegisteredAndHelp(t *testing.T) {
	if _, ok := registry["import"]; !ok {
		t.Fatal("dispatch registry missing `import`")
	}
	h := newImportTestHarness(t)
	if rc := h.run("--help"); rc != 0 {
		t.Fatalf("yolo import --help rc=%d, stderr=%s", rc, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "yolo import sandvault") ||
		!strings.Contains(h.stdout.String(), "yolo import safehouse") ||
		!strings.Contains(h.stdout.String(), "--remove") ||
		!strings.Contains(h.stdout.String(), "--global") {
		t.Fatalf("unexpected help output:\n%s", h.stdout.String())
	}
}

func TestImportHostOnlyGuard(t *testing.T) {
	h := newImportTestHarness(t)
	h.env.inJail = func() bool { return true }
	rc := h.run("safehouse", "--", "claude")
	if rc != 1 {
		t.Fatalf("in-jail rc=%d, want 1", rc)
	}
	if !strings.Contains(h.stderr.String(), "yolo import safehouse -- claude") {
		t.Fatalf("expected host command in stderr, got:\n%s", h.stderr.String())
	}
}

func TestImportWorkspaceScopeGuard(t *testing.T) {
	h := newImportTestHarness(t)
	h.env.getwd = func() (string, error) { return h.home, nil }
	rc := h.run("safehouse", "--", "claude")
	if rc != 1 {
		t.Fatalf("home workspace rc=%d, want 1", rc)
	}
	if !strings.Contains(h.stderr.String(), "refusing") {
		t.Fatalf("expected workspace scope refusal, got:\n%s", h.stderr.String())
	}
}

func TestImportRefusesSeatbeltSetups(t *testing.T) {
	for _, sname := range []string{"seatbelt-self", "seatbelt-yolo-account"} {
		t.Run("flag "+sname, func(t *testing.T) {
			h := newImportTestHarness(t)
			rc := h.run("safehouse", "--setup", sname, "--", "claude")
			if rc != 1 {
				t.Fatalf("rc=%d, want 1", rc)
			}
			if !strings.Contains(h.stderr.String(), sname) || !strings.Contains(h.stderr.String(), "podman-self") {
				t.Fatalf("expected seatbelt refusal naming %s and podman-self, got:\n%s", sname, h.stderr.String())
			}
			if _, err := os.Stat(config.ImportedFilePath(h.ws)); !os.IsNotExist(err) {
				t.Fatal("seatbelt refusal must not write .imported.toml")
			}
		})
	}

	t.Run("config selected seatbelt-self", func(t *testing.T) {
		h := newImportTestHarness(t)
		cfgDir := filepath.Join(h.home, ".config", "yolo-jail")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("setup = \"seatbelt-self\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rc := h.run("safehouse", "--", "claude")
		if rc != 1 {
			t.Fatalf("rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "seatbelt-self") {
			t.Fatalf("expected config-selected seatbelt refusal, got:\n%s", h.stderr.String())
		}
	})
}

func TestImportRefusesAppleContainerUnsupportedRO(t *testing.T) {
	for _, tc := range []struct {
		name string
		ver  string
		ok   bool
	}{
		{"old version 0.12.3", "0.12.3", true},
		{"unknown version", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newImportTestHarness(t)
			h.files[filepath.Join(h.ws, ".safehouse")] = []byte("enable=all-agents\n")
			h.env.appleContainerVersion = func() (string, bool) { return tc.ver, tc.ok }
			rc := h.run("safehouse", "--setup", "apple-container-self", "--trust-workdir-config", "--", "claude")
			if rc != 1 {
				t.Fatalf("rc=%d, want 1", rc)
			}
			if !strings.Contains(h.stderr.String(), "1.1.0") || !strings.Contains(h.stderr.String(), "podman-self") {
				t.Fatalf("expected Apple Container 1.1.0 refusal, got:\n%s", h.stderr.String())
			}
			if _, err := os.Stat(config.ImportedFilePath(h.ws)); !os.IsNotExist(err) {
				t.Fatal("AC < 1.1.0 refusal must not write .imported.toml")
			}
		})
	}

	t.Run("supported 1.1.0 succeeds", func(t *testing.T) {
		h := newImportTestHarness(t)
		h.files[filepath.Join(h.ws, ".safehouse")] = []byte("enable=all-agents\n")
		h.env.appleContainerVersion = func() (string, bool) { return "1.1.0", true }
		rc := h.run("safehouse", "--setup", "apple-container-self", "--trust-workdir-config", "--", "claude")
		if rc != 0 {
			t.Fatalf("rc=%d, want 0; stderr=%s", rc, h.stderr.String())
		}
	})
}

func TestImportWriteDiffReplaceHashDriftAndRemove(t *testing.T) {
	h := newImportTestHarness(t)
	dotSH := filepath.Join(h.ws, ".safehouse")
	if err := os.WriteFile(dotSH, []byte("add-dirs-ro=/tmp/ro1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Initial write
	rc := h.run("safehouse", "--trust-workdir-config", "--", "claude")
	if rc != 0 {
		t.Fatalf("initial import rc=%d, stderr=%s", rc, h.stderr.String())
	}
	impPath := config.ImportedFilePath(h.ws)
	if !strings.Contains(h.stdout.String(), "Wrote "+impPath) ||
		!strings.Contains(h.stdout.String(), "Applies from the next fresh launch.") {
		t.Fatalf("unexpected write output:\n%s", h.stdout.String())
	}
	imp := config.ReadImportedFile(h.ws)
	if !imp.Applies || imp.Tool != "safehouse" {
		t.Fatalf("ReadImportedFile failed: %+v", imp)
	}

	// Ensure no leftover temp files
	entries, err := os.ReadDir(filepath.Dir(impPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.Contains(ent.Name(), ".tmp-") {
			t.Fatalf("leftover temp file: %s", ent.Name())
		}
	}

	// Mutate .safehouse -> source hash drift
	if err := os.WriteFile(dotSH, []byte("add-dirs-ro=/tmp/ro2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Re-import without --replace prints diff and exits 1
	rc = h.run("safehouse", "--trust-workdir-config", "--", "codex")
	if rc != 1 {
		t.Fatalf("re-import without --replace rc=%d, want 1", rc)
	}
	if !strings.Contains(h.stderr.String(), "Source file hash drift detected: .safehouse") {
		t.Fatalf("expected hash drift notice in stderr, got:\n%s", h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "--- existing ") || !strings.Contains(h.stdout.String(), "+++ new ") {
		t.Fatalf("expected diff in stdout, got:\n%s", h.stdout.String())
	}
	if !strings.Contains(h.stderr.String(), "--replace") {
		t.Fatalf("expected --replace hint in stderr, got:\n%s", h.stderr.String())
	}

	// Re-import with --replace prints diff first, then overwrites atomically
	rc = h.run("safehouse", "--trust-workdir-config", "--replace", "--", "codex")
	if rc != 0 {
		t.Fatalf("re-import --replace rc=%d, stderr=%s", rc, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Source file hash drift detected: .safehouse") ||
		!strings.Contains(h.stdout.String(), "--- existing ") {
		t.Fatalf("expected diff printed first on --replace after hash drift, got:\n%s", h.stdout.String())
	}
	imp = config.ReadImportedFile(h.ws)
	if !imp.Applies {
		t.Fatalf("re-read failed after --replace: %+v", imp)
	}

	// --remove deletes the file regardless of tool
	rc = h.run("--remove")
	if rc != 0 {
		t.Fatalf("--remove rc=%d, stderr=%s", rc, h.stderr.String())
	}
	if _, err := os.Stat(impPath); !os.IsNotExist(err) {
		t.Fatal(".imported.toml still exists after --remove")
	}
	// Idempotent --remove
	if rc = h.run("--remove"); rc != 0 {
		t.Fatalf("idempotent --remove rc=%d, stderr=%s", rc, h.stderr.String())
	}
}

func TestImportDryRunAndGlobalWriteNothing(t *testing.T) {
	h := newImportTestHarness(t)
	impPath := config.ImportedFilePath(h.ws)

	// --dry-run
	rc := h.run("safehouse", "--dry-run", "--", "claude")
	if rc != 0 {
		t.Fatalf("--dry-run rc=%d, stderr=%s", rc, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Import report (safehouse") ||
		!strings.Contains(h.stdout.String(), "packs = [\"claude\"]") {
		t.Fatalf("unexpected --dry-run output:\n%s", h.stdout.String())
	}
	if _, err := os.Stat(impPath); !os.IsNotExist(err) {
		t.Fatal("--dry-run must not write .imported.toml")
	}

	// --global (OQ-NB4)
	rc = h.run("safehouse", "--global", "--", "claude")
	if rc != 0 {
		t.Fatalf("--global rc=%d, stderr=%s", rc, h.stderr.String())
	}
	out := h.stdout.String()
	if !strings.Contains(out, "packs = [\"claude\"]") {
		t.Fatalf("expected packs in --global output:\n%s", out)
	}
	if strings.Contains(out, "workspace =") || strings.Contains(out, "[imported]") {
		t.Fatalf("--global must not include workspace or [imported]:\n%s", out)
	}
	if _, err := os.Stat(impPath); !os.IsNotExist(err) {
		t.Fatal("--global must not write .imported.toml")
	}
}

func TestImportDegenerateCasesAndSecrets(t *testing.T) {
	t.Run("nothing detected", func(t *testing.T) {
		h := newImportTestHarness(t)
		rc := h.run()
		if rc != 1 {
			t.Fatalf("nothing detected rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "no SandVault or Agent Safehouse setup detected") {
			t.Fatalf("unexpected stderr:\n%s", h.stderr.String())
		}
	})

	t.Run("both tools detected", func(t *testing.T) {
		h := newImportTestHarness(t)
		marker := filepath.Join(h.home, ".config", "codeofhonor", "sandvault", "install")
		h.files[marker] = []byte("installed")
		h.files["/Users/Shared/sv-alice"] = []byte{}
		h.env.dsclUserExists = func(acct string) (bool, error) { return acct == "sandvault-alice", nil }
		h.files[filepath.Join(h.ws, ".safehouse")] = []byte("enable=all-agents\n")

		rc := h.run()
		if rc != 1 {
			t.Fatalf("both detected rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "yolo import sandvault") ||
			!strings.Contains(h.stderr.String(), "yolo import safehouse") {
			t.Fatalf("expected both spellings in stderr, got:\n%s", h.stderr.String())
		}
	})

	t.Run("empty result writes no file", func(t *testing.T) {
		h := newImportTestHarness(t)
		// --explain alone produces no config keys
		rc := h.run("safehouse", "--dry-run", "--", "--explain")
		if rc != 0 {
			t.Fatalf("empty dry-run rc=%d, stderr=%s", rc, h.stderr.String())
		}
		if !strings.Contains(h.stdout.String(), "No configuration keys to import; no file written.") {
			t.Fatalf("expected empty-result message, got:\n%s", h.stdout.String())
		}
		if _, err := os.Stat(config.ImportedFilePath(h.ws)); !os.IsNotExist(err) {
			t.Fatal("empty result must not write .imported.toml")
		}
	})

	t.Run("policy-only no-command allowed in dry-run, refused for write", func(t *testing.T) {
		h := newImportTestHarness(t)
		h.files[filepath.Join(h.ws, ".safehouse")] = []byte("add-dirs-ro=/tmp/ro1\n")

		rc := h.run("safehouse", "--trust-workdir-config", "--dry-run")
		if rc != 0 {
			t.Fatalf("policy-only --dry-run rc=%d, want 0; stderr=%s", rc, h.stderr.String())
		}

		rc = h.run("safehouse", "--trust-workdir-config")
		if rc != 1 {
			t.Fatalf("policy-only write rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "has no wrapped command") {
			t.Fatalf("expected policy-only refusal, got:\n%s", h.stderr.String())
		}
	})

	t.Run("stdout before command refused even in dry-run; after command allowed", func(t *testing.T) {
		h := newImportTestHarness(t)
		rc := h.run("safehouse", "--dry-run", "--", "--stdout", "claude")
		if rc != 1 {
			t.Fatalf("--stdout before command rc=%d, want 1", rc)
		}
		if !strings.Contains(h.stderr.String(), "--stdout") {
			t.Fatalf("expected --stdout refusal, got:\n%s", h.stderr.String())
		}

		rc = h.run("safehouse", "--dry-run", "--", "claude", "--stdout")
		if rc != 0 {
			t.Fatalf("--stdout after command rc=%d, want 0; stderr=%s", rc, h.stderr.String())
		}
	})

	t.Run("no secret values or env-pass entries ever written", func(t *testing.T) {
		h := newImportTestHarness(t)
		h.envs["MY_SECRET_KEY"] = "super-secret-value-123"
		rc := h.run("safehouse", "--", "--env-pass=MY_SECRET_KEY", "claude")
		if rc != 0 {
			t.Fatalf("rc=%d, stderr=%s", rc, h.stderr.String())
		}
		data, err := os.ReadFile(config.ImportedFilePath(h.ws))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "MY_SECRET_KEY") || strings.Contains(string(data), "super-secret-value-123") {
			t.Fatalf("secret or env-pass leaked into .imported.toml:\n%s", string(data))
		}
		if !strings.Contains(h.stdout.String(), "not mirrored") || !strings.Contains(h.stdout.String(), "--env-pass") {
			t.Fatalf("expected --env-pass reported as not mirrored:\n%s", h.stdout.String())
		}
	})
}

func TestImportSandVault(t *testing.T) {
	h := newImportTestHarness(t)
	svWS := "/Users/Shared/sv-alice/myproj"
	h.env.getwd = func() (string, error) { return svWS, nil }
	h.env.importedFilePath = func(ws string) string {
		return filepath.Join(h.home, ".config", "yolo-jail", "workspaces", "myproj.imported.toml")
	}
	marker := filepath.Join(h.home, ".config", "codeofhonor", "sandvault", "install")
	h.files[marker] = []byte("installed")
	h.files["/Users/Shared/sv-alice"] = []byte{}
	h.env.dsclUserExists = func(acct string) (bool, error) { return acct == "sandvault-alice", nil }
	h.envs["SANDVAULT_ARGS"] = "--browser"

	rc := h.run("sandvault", "claude")
	if rc != 0 {
		t.Fatalf("sandvault import rc=%d, stderr=%s", rc, h.stderr.String())
	}
	data, err := os.ReadFile(h.env.importedFilePath(svWS))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `tool = "sandvault"`) ||
		!strings.Contains(text, `"claude"`) ||
		!strings.Contains(text, `"chrome-devtools"`) {
		t.Fatalf("unexpected sandvault .imported.toml:\n%s", text)
	}
}

func TestEncodeImportTOMLNeverEmitsEmptyListResets(t *testing.T) {
	cfg := compat.ConfigFragment{
		Workspace:         "/tmp/ws",
		Packs:             []string{},
		Mounts:            []compat.MountFragment{},
		Env:               &compat.EnvFragment{Files: []string{}},
		WorkspaceReadonly: []string{},
		Imported: &compat.Provenance{
			Tool:        "safehouse",
			Version:     "1",
			Date:        "2026-12-08T00:00:00Z",
			SourceFiles: []string{},
			LockHashes:  map[string]string{},
		},
	}
	got, err := encodeImportTOML(cfg, "# header\n")
	if err != nil {
		t.Fatalf("encodeImportTOML: %v", err)
	}
	text := string(got)
	if strings.Contains(text, "= []") || strings.Contains(text, "[env]") {
		t.Fatalf("encodeImportTOML emitted empty-list reset or empty [env]:\n%s", text)
	}
}
