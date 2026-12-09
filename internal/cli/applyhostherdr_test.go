package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHostApplyHerdrPackG3AndG4 drives real `yolo host apply` (applyHost) into a scratch
// HOME for the shipped `herdr` pack (G3 owner-gating on `pi`) and every G4 row of
// docs/reference/herdr-agent-integration.md#host-notch-ownership-and-existing-files (absent, byte-identical adopt, pristine-older
// archive+replace, newer-marker leave, user-edit refuse, symlink refuse).
func TestHostApplyHerdrPackG3AndG4(t *testing.T) {
	t.Run("G3: herdr without pi writes nothing and creates no .pi directory", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("YOLO_PACK_ROOT", "")
		t.Setenv("YOLO_VERSION", "")
		selectPacksWith(t, home, `"herdr"`, `,"host_management":"own"`)
		t.Chdir(t.TempDir())

		var out, errw bytes.Buffer
		if rc := applyHost(&out, &errw, false, true, strings.NewReader("")); rc != 0 {
			t.Fatalf("host apply rc=%d\n%s%s", rc, out.String(), errw.String())
		}
		if _, err := os.Lstat(filepath.Join(home, ".pi")); !os.IsNotExist(err) {
			t.Fatalf("selecting herdr without pi must not create ~/.pi, got err=%v", err)
		}
	})

	t.Run("G3+G4: shipped herdr with pi delivers and adopts byte-identical file", func(t *testing.T) {
		// Lightweight local `pi` pack so applyHost tests the real shipped `herdr` pack and its
		// `when_pack = "pi"` gate without invoking npm to install pi on the host floor.
		piStub := t.TempDir()
		writeFile(t, filepath.Join(piStub, "pack.toml"), `name = "pi"`+"\n")
		piAndHerdr := `{"source":"file://` + piStub + `","name":"pi"},"herdr"`

		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("YOLO_PACK_ROOT", "")
		t.Setenv("YOLO_VERSION", "")
		selectPacksWith(t, home, piAndHerdr, `,"host_management":"own"`)
		t.Chdir(t.TempDir())

		var out, errw bytes.Buffer
		if rc := applyHost(&out, &errw, false, true, strings.NewReader("")); rc != 0 {
			t.Fatalf("host apply rc=%d\n%s%s", rc, out.String(), errw.String())
		}
		dest := filepath.Join(home, ".pi", "agent", "extensions", "herdr-agent-state.ts")
		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("expected delivered pi extension at %s: %v\n%s%s", dest, err, out.String(), errw.String())
		}
		if !strings.Contains(string(data), "HERDR_INTEGRATION_ID=pi") {
			t.Errorf("delivered file missing HERDR_INTEGRATION_ID=pi")
		}

		// Now test adoption on a fresh HOME that already holds the exact bytes from herdr's installer.
		home2 := t.TempDir()
		t.Setenv("HOME", home2)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home2, ".config"))
		selectPacksWith(t, home2, piAndHerdr, `,"host_management":"own"`)
		dest2 := filepath.Join(home2, ".pi", "agent", "extensions", "herdr-agent-state.ts")
		writeFile(t, dest2, string(data))

		out.Reset()
		errw.Reset()
		if rc := applyHost(&out, &errw, false, true, strings.NewReader("")); rc != 0 {
			t.Fatalf("adopt host apply rc=%d\n%s%s", rc, out.String(), errw.String())
		}
		combined := out.String() + errw.String()
		if !strings.Contains(combined, "adopted: already herdr's v9 file") {
			t.Errorf("expected adoption line in output, got:\n%s", combined)
		}
	})

	t.Run("G4: pristine-older, newer-marker, user-edit, and symlink through applyHost", func(t *testing.T) {
		pin := "// HERDR_INTEGRATION_ID=pi\n// HERDR_INTEGRATION_VERSION=9\npin\n"
		older := "// HERDR_INTEGRATION_ID=pi\n// HERDR_INTEGRATION_VERSION=8\nolder\n"
		newer := "// HERDR_INTEGRATION_ID=pi\n// HERDR_INTEGRATION_VERSION=12\nnewer\n"
		olderSum := sha256.Sum256([]byte(older))
		olderHex := hex.EncodeToString(olderSum[:])
		pinSum := sha256.Sum256([]byte(pin))
		pinHex := hex.EncodeToString(pinSum[:])

		local := t.TempDir()
		writeFile(t, filepath.Join(local, "files", "pi", "herdr-agent-state.ts"), pin)
		writeFile(t, filepath.Join(local, "provenance.json"), `{
  "upstream": "herdr",
  "tag": "v0.9.5",
  "version": "0.9.5",
  "marker_key": "HERDR_INTEGRATION_VERSION=",
  "files": {
    "files/pi/herdr-agent-state.ts": {
      "agent": "pi",
      "into": ".pi/agent/extensions/herdr-agent-state.ts",
      "sha256": "`+pinHex+`",
      "marker": 9,
      "pristine_older": { "`+olderHex+`": "v0.9.0 (v8)" }
    }
  }
}`)
		writeFile(t, filepath.Join(local, "pack.toml"), `
name = "herdr-local"
[[files]]
from = "files/pi/herdr-agent-state.ts"
into = ".pi/agent/extensions/herdr-agent-state.ts"
provenance = "provenance.json"
`)

		runApply := func(t *testing.T, setup func(dest string)) (string, string) {
			t.Helper()
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("YOLO_PACK_ROOT", "")
			t.Setenv("YOLO_VERSION", "")
			selectPacksWith(t, home, `{"source":"file://`+local+`","name":"herdr-local"}`, `,"host_management":"own"`)
			t.Chdir(t.TempDir())
			dest := filepath.Join(home, ".pi", "agent", "extensions", "herdr-agent-state.ts")
			setup(dest)
			var out, errw bytes.Buffer
			if rc := applyHost(&out, &errw, false, true, strings.NewReader("")); rc != 0 {
				t.Fatalf("host apply rc=%d\n%s%s", rc, out.String(), errw.String())
			}
			return out.String() + errw.String(), dest
		}

		// 1. Pristine older -> archived and replaced.
		out, dest := runApply(t, func(d string) { writeFile(t, d, older) })
		if !strings.Contains(out, "1 updated (archived to ") {
			t.Errorf("pristine older: want 1 updated (archived to ...), got:\n%s", out)
		}
		if got, _ := os.ReadFile(dest); string(got) != pin {
			t.Errorf("pristine older: dest = %q, want pin", got)
		}

		// 2. Newer marker -> left untouched.
		out, dest = runApply(t, func(d string) { writeFile(t, d, newer) })
		if !strings.Contains(out, "left in place: herdr's v12 is newer") {
			t.Errorf("newer marker: want left v12, got:\n%s", out)
		}
		if got, _ := os.ReadFile(dest); string(got) != newer {
			t.Errorf("newer marker was modified: %q", got)
		}

		// 3. User-edited -> refused with next step.
		edited := "// HERDR_INTEGRATION_VERSION=8\ncustom\n"
		out, dest = runApply(t, func(d string) { writeFile(t, d, edited) })
		if !strings.Contains(out, "refused: differs from every herdr release") {
			t.Errorf("user edit: want refused, got:\n%s", out)
		}
		if got, _ := os.ReadFile(dest); string(got) != edited {
			t.Errorf("user edit was modified: %q", got)
		}

		// 4. Symlink -> refused untouched.
		target := filepath.Join(t.TempDir(), "elsewhere.ts")
		writeFile(t, target, pin)
		out, dest = runApply(t, func(d string) {
			if err := os.MkdirAll(filepath.Dir(d), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, d); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(out, "refused: exists as a symlink") {
			t.Errorf("symlink: want refused symlink, got:\n%s", out)
		}
		if fi, err := os.Lstat(dest); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("symlink was altered: %v %v", fi, err)
		}
	})
}
