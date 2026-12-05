package compat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTranslateSandVault(t *testing.T) {
	const user = "alice"
	const workdir = "/Users/Shared/sv-alice/myrepo"

	t.Run("basic claude with browser", func(t *testing.T) {
		inv := &SandVaultInvocation{
			Command: "claude",
			RawCmd:  "cl",
			Flags: SandVaultFlags{
				Browser: true,
			},
			Args: []string{"fix", "bug"},
		}

		env := &DetectEnv{
			User:    user,
			WorkDir: workdir,
		}

		res, err := TranslateSandVault(env, inv, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if !reflect.DeepEqual(res.Config.Packs, []string{"claude", "chrome-devtools"}) {
			t.Errorf("got packs %v, want [claude chrome-devtools]", res.Config.Packs)
		}
		if !reflect.DeepEqual(res.Command, []string{"claude", "fix", "bug"}) {
			t.Errorf("got command %v, want [claude fix bug]", res.Command)
		}

		mirrored := res.Report.EntriesFor(KindMirrored)
		if len(mirrored) == 0 {
			t.Errorf("expected mirrored entries for claude")
		}
		approx := res.Report.EntriesFor(KindApproximated)
		if len(approx) == 0 {
			t.Errorf("expected approximated entries for browser and workspace")
		}
	})

	t.Run("declined no-sandbox and not mirrored ios", func(t *testing.T) {
		inv := &SandVaultInvocation{
			Command: "pi",
			RawCmd:  "pi",
			Flags: SandVaultFlags{
				NoSandbox: true,
				IOS:       true,
			},
		}

		env := &DetectEnv{
			User:    user,
			WorkDir: workdir,
		}

		res, err := TranslateSandVault(env, inv, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		declined := res.Report.EntriesFor(KindDeclined)
		if len(declined) == 0 {
			t.Errorf("expected declined entry for -x/--no-sandbox")
		}
		notMirrored := res.Report.EntriesFor(KindNotMirrored)
		foundIOS := false
		for _, e := range notMirrored {
			if strings.Contains(e.Input, "-i / --ios") {
				foundIOS = true
			}
		}
		if !foundIOS {
			t.Errorf("expected not mirrored entry for --ios")
		}
	})

	t.Run("workspace outside shared area refuses", func(t *testing.T) {
		inv := &SandVaultInvocation{
			Command: "claude",
		}
		env := &DetectEnv{
			User:    user,
			WorkDir: "/Users/alice/projects/webapp",
		}
		_, err := TranslateSandVault(env, inv, true)
		if err == nil {
			t.Fatalf("expected refusal for workspace outside shared area, got nil")
		}
	})

	t.Run("unknown flag reports unknown with stamped version", func(t *testing.T) {
		inv := &SandVaultInvocation{
			Command: "claude",
			Flags: SandVaultFlags{
				UnknownFlags: []string{"--custom-flag"},
			},
		}
		env := &DetectEnv{
			User:    user,
			WorkDir: workdir,
		}
		res, err := TranslateSandVault(env, inv, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Report.UnknownItems) == 0 {
			t.Fatalf("expected unknown item recorded")
		}
		if !strings.Contains(res.Report.UnknownItems[0], "1.32.0") {
			t.Errorf("expected unknown item naming 1.32.0, got %q", res.Report.UnknownItems[0])
		}
	})
}

func TestTranslateSafehouse(t *testing.T) {
	const workdir = "/Users/alice/projects/webapp"
	const home = "/Users/alice"

	t.Run("mount deduplication per NB-D18", func(t *testing.T) {
		inv := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				AddDirsRO: []string{"/path/one/data", "/path/two/data", "/path/three/data"},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
		}
		trust := TrustDecision{Trusted: false}

		res, err := TranslateSafehouse(env, inv, nil, trust, true, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(res.Config.Mounts) != 3 {
			t.Fatalf("got %d mounts, want 3", len(res.Config.Mounts))
		}
		if res.Config.Mounts[0].At != "/ctx/data" {
			t.Errorf("mount[0].At = %q, want /ctx/data", res.Config.Mounts[0].At)
		}
		if res.Config.Mounts[1].At != "/ctx/data-2" {
			t.Errorf("mount[1].At = %q, want /ctx/data-2", res.Config.Mounts[1].At)
		}
		if res.Config.Mounts[2].At != "/ctx/data-3" {
			t.Errorf("mount[2].At = %q, want /ctx/data-3", res.Config.Mounts[2].At)
		}
	})

	t.Run("credential dir ro mount noted", func(t *testing.T) {
		inv := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				AddDirsRO: []string{"~/.aws"},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
		}
		trust := TrustDecision{Trusted: false}

		res, err := TranslateSafehouse(env, inv, nil, trust, true, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		approx := res.Report.EntriesFor(KindApproximated)
		foundCred := false
		for _, e := range approx {
			if strings.Contains(e.Summary, "hands host credentials in") {
				foundCred = true
			}
		}
		if !foundCred {
			t.Errorf("expected credential directory notice in report")
		}
	})

	t.Run("env file inside workspace is locked and hashed", func(t *testing.T) {
		envFilePath := filepath.Join(workdir, ".env.secret")
		envFileContent := "DB_PASS=xyz\nAPI_URL=https://example.com\n"
		expectedSum := sha256.Sum256([]byte(envFileContent))
		expectedHash := hex.EncodeToString(expectedSum[:])

		inv := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				EnvFiles: []string{".env.secret"},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			ReadFile: func(path string) ([]byte, error) {
				if path == envFilePath {
					return []byte(envFileContent), nil
				}
				return nil, errors.New("file not found")
			},
		}
		trust := TrustDecision{Trusted: false}

		res, err := TranslateSafehouse(env, inv, nil, trust, true, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if res.Config.Env == nil || len(res.Config.Env.Files) != 1 || res.Config.Env.Files[0] != envFilePath {
			t.Errorf("got Env.Files %v, want [%s]", res.Config.Env, envFilePath)
		}
		if !reflect.DeepEqual(res.Config.WorkspaceReadonly, []string{".env.secret"}) {
			t.Errorf("got WorkspaceReadonly %v, want [.env.secret]", res.Config.WorkspaceReadonly)
		}
		if len(res.RequiredLocks) != 1 || res.RequiredLocks[0].Path != ".env.secret" || res.RequiredLocks[0].SHA256 != expectedHash {
			t.Errorf("got RequiredLocks %v, want [{.env.secret %s}]", res.RequiredLocks, expectedHash)
		}
	})

	t.Run("env file with $-expansion refuses per NB-D12", func(t *testing.T) {
		envFilePath := filepath.Join(workdir, ".env")
		badContents := []string{
			"URL=$BASE_URL/api\n",
			"TOKEN=${SECRET_TOKEN}\n",
			"BUILD=$(git rev-parse HEAD)\n",
			"HASH=`git log -1`\n",
			"PATH=/usr/local/bin:$PATH\n",
			"YOLO_SETTING=1\n",
		}

		for _, bad := range badContents {
			inv := &SafehouseInvocation{
				Command:    "claude",
				HasCommand: true,
				Flags: SafehouseFlags{
					EnvFiles: []string{".env"},
				},
			}
			env := &DetectEnv{
				HomeDir: home,
				WorkDir: workdir,
				ReadFile: func(path string) ([]byte, error) {
					if path == envFilePath {
						return []byte(bad), nil
					}
					return nil, errors.New("not found")
				},
			}

			_, err := TranslateSafehouse(env, inv, nil, TrustDecision{}, true, false)
			if err == nil {
				t.Fatalf("for content %q, expected refusal, got nil", bad)
			}
			refusal, ok := err.(*RefusalError)
			if !ok {
				t.Errorf("expected RefusalError, got %T: %v", err, err)
			}
			if !strings.Contains(refusal.NextStep, "copy") {
				t.Errorf("expected NextStep naming copy, got %q", refusal.NextStep)
			}
		}
	})

	t.Run("trusted .safehouse is locked, untrusted is ignored", func(t *testing.T) {
		dotSafehouse := filepath.Join(workdir, ".safehouse")
		content := "add-dirs-ro = /Users/alice/extra\n"
		sum := sha256.Sum256([]byte(content))
		hash := hex.EncodeToString(sum[:])

		fileCfg := &SafehouseFileConfig{
			AddDirsRO: []string{"/Users/alice/extra"},
		}

		inv := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			ReadFile: func(path string) ([]byte, error) {
				if path == dotSafehouse {
					return []byte(content), nil
				}
				return nil, errors.New("not found")
			},
		}

		// Untrusted: ignored
		resUntrusted, err := TranslateSafehouse(env, inv, fileCfg, TrustDecision{Trusted: false}, true, false)
		if err != nil {
			t.Fatalf("unexpected error for untrusted: %v", err)
		}
		if len(resUntrusted.Config.Mounts) != 0 {
			t.Errorf("untrusted should not have mounts, got %v", resUntrusted.Config.Mounts)
		}
		if len(resUntrusted.RequiredLocks) != 0 {
			t.Errorf("untrusted should not lock .safehouse, got %v", resUntrusted.RequiredLocks)
		}

		// Trusted: read and locked
		resTrusted, err := TranslateSafehouse(env, inv, fileCfg, TrustDecision{Trusted: true}, true, false)
		if err != nil {
			t.Fatalf("unexpected error for trusted: %v", err)
		}
		if len(resTrusted.Config.Mounts) != 1 {
			t.Errorf("trusted should have 1 mount, got %v", resTrusted.Config.Mounts)
		}
		if len(resTrusted.RequiredLocks) != 1 || resTrusted.RequiredLocks[0].Path != ".safehouse" || resTrusted.RequiredLocks[0].SHA256 != hash {
			t.Errorf("trusted should lock .safehouse with hash %s, got %v", hash, resTrusted.RequiredLocks)
		}
	})

	t.Run("appended profile with (deny refuses unless --without-profile", func(t *testing.T) {
		profPath := filepath.Join(workdir, "custom.sb")
		profContent := `(version 1)
(allow default)
(deny file-write* (subpath "/secret"))
`
		invRefuse := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				AppendProfiles: []string{"custom.sb"},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			ReadFile: func(path string) ([]byte, error) {
				if path == profPath {
					return []byte(profContent), nil
				}
				return nil, errors.New("not found")
			},
		}

		_, err := TranslateSafehouse(env, invRefuse, nil, TrustDecision{}, true, false)
		if err == nil {
			t.Fatalf("expected refusal for (deny in profile, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "(deny rules") {
			t.Errorf("expected RefusalError naming (deny rules, got %v", err)
		}
		if !strings.Contains(refusal.NextStep, "--without-profile") {
			t.Errorf("expected NextStep naming --without-profile, got %q", refusal.NextStep)
		}

		// With --without-profile: succeeds, drops profile and quotes denies
		invDrop := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				AppendProfiles:  []string{"custom.sb"},
				WithoutProfiles: []string{"custom.sb"},
			},
		}
		res, err := TranslateSafehouse(env, invDrop, nil, TrustDecision{}, true, false)
		if err != nil {
			t.Fatalf("unexpected error when --without-profile passed: %v", err)
		}
		entries := res.Report.EntriesFor(KindNotNeeded)
		foundDrop := false
		for _, e := range entries {
			if strings.Contains(e.Summary, "dropped via --without-profile") && strings.Contains(e.Summary, "(deny file-write*") {
				foundDrop = true
			}
		}
		if !foundDrop {
			t.Errorf("expected dropped profile with quoted denies in report")
		}
	})

	t.Run("--env-pass trial vs import handling per NB-D22", func(t *testing.T) {
		inv := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				EnvPass: []string{"MY_API_KEY", "PATH", "UNSET_VAR"},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
			LookupEnv: func(key string) (string, bool) {
				if key == "MY_API_KEY" {
					return "supersecret", true
				}
				if key == "PATH" {
					return "/usr/bin", true
				}
				return "", false
			},
		}

		// Trial: passes MY_API_KEY, declines PATH, skips UNSET_VAR
		resTrial, err := TranslateSafehouse(env, inv, nil, TrustDecision{}, true, false)
		if err != nil {
			t.Fatalf("unexpected error on trial: %v", err)
		}
		if resTrial.EnvPass["MY_API_KEY"] != "supersecret" {
			t.Errorf("expected MY_API_KEY passed on trial, got %v", resTrial.EnvPass)
		}
		if _, hasPath := resTrial.EnvPass["PATH"]; hasPath {
			t.Errorf("reserved PATH must not be passed into EnvPass")
		}

		declined := resTrial.Report.EntriesFor(KindDeclined)
		foundPathDeclined := false
		for _, e := range declined {
			if strings.Contains(e.Input, "PATH") {
				foundPathDeclined = true
			}
		}
		if !foundPathDeclined {
			t.Errorf("expected reserved PATH to be declined in report")
		}

		// Import: not mirrored
		resImport, err := TranslateSafehouse(env, inv, nil, TrustDecision{}, false, false)
		if err != nil {
			t.Fatalf("unexpected error on import: %v", err)
		}
		if len(resImport.EnvPass) != 0 {
			t.Errorf("import must never pass EnvPass, got %v", resImport.EnvPass)
		}
		notMirrored := resImport.Report.EntriesFor(KindNotMirrored)
		foundEnvPass := false
		for _, e := range notMirrored {
			if strings.Contains(e.Input, "--env-pass") {
				foundEnvPass = true
			}
		}
		if !foundEnvPass {
			t.Errorf("expected --env-pass reported as not mirrored on import")
		}
	})

	t.Run("policy-only no-command refuses trial/import write but allowed in dry-run", func(t *testing.T) {
		inv := &SafehouseInvocation{
			HasCommand: false,
			Flags: SafehouseFlags{
				Enables: []string{"chromium-headless"},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
		}

		// Refuses without dry run
		_, err := TranslateSafehouse(env, inv, nil, TrustDecision{}, false, false)
		if err == nil {
			t.Fatalf("expected refusal for no command on import write, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "no wrapped command") {
			t.Errorf("expected RefusalError naming no wrapped command, got %v", err)
		}

		// Allowed in dry run
		res, err := TranslateSafehouse(env, inv, nil, TrustDecision{}, false, true)
		if err != nil {
			t.Fatalf("unexpected error on dry run: %v", err)
		}
		if !reflect.DeepEqual(res.Config.Packs, []string{"chrome-devtools"}) {
			t.Errorf("got packs %v, want [chrome-devtools]", res.Config.Packs)
		}
	})

	t.Run("writable mount breaching mount rules refuses", func(t *testing.T) {
		// Inside workspace
		invWS := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				AddDirs: []string{filepath.Join(workdir, "sub")},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
		}
		_, err := TranslateSafehouse(env, invWS, nil, TrustDecision{}, true, false)
		if err == nil {
			t.Fatalf("expected refusal when writable mount is inside workspace, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "sits inside the workspace") {
			t.Errorf("expected RefusalError naming workspace breach, got %v", err)
		}

		// Breaching home directory
		invHome := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				AddDirs: []string{home},
			},
		}
		_, err = TranslateSafehouse(env, invHome, nil, TrustDecision{}, true, false)
		if err == nil {
			t.Fatalf("expected refusal when writable mount is home dir, got nil")
		}
		refusal, ok = err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "breaches mount rules") {
			t.Errorf("expected RefusalError naming mount rules breach, got %v", err)
		}
	})

	t.Run("unknown feature and flag reported with Safehouse 0.12.0 version", func(t *testing.T) {
		inv := &SafehouseInvocation{
			Command:    "claude",
			HasCommand: true,
			Flags: SafehouseFlags{
				Enables:      []string{"totally-unknown-feature"},
				UnknownFlags: []string{"--custom-flag"},
			},
		}
		env := &DetectEnv{
			HomeDir: home,
			WorkDir: workdir,
		}

		res, err := TranslateSafehouse(env, inv, nil, TrustDecision{}, true, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Report.UnknownItems) < 2 {
			t.Fatalf("expected at least 2 unknown items, got %d", len(res.Report.UnknownItems))
		}
		for _, item := range res.Report.UnknownItems {
			if !strings.Contains(item, "0.12.0") {
				t.Errorf("expected unknown item to name 0.12.0, got %q", item)
			}
		}
	})
}
