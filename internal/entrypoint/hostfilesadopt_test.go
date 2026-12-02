package entrypoint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func herdrTestPack(t *testing.T, pinContent string, pinMarker int, older map[string]string) *packload.Pack {
	t.Helper()
	root := t.TempDir()
	from := "files/pi/herdr-agent-state.ts"
	into := ".pi/agent/extensions/herdr-agent-state.ts"
	srcFull := filepath.Join(root, filepath.FromSlash(from))
	if err := os.MkdirAll(filepath.Dir(srcFull), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcFull, []byte(pinContent), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(pinContent))
	fp := packload.FileProvenance{
		Upstream:  "herdr",
		Tag:       "v0.9.5",
		Version:   "0.9.5",
		MarkerKey: "HERDR_INTEGRATION_VERSION=",
		Files: map[string]packload.ProvenanceFile{
			from: {
				Agent:         "pi",
				Into:          into,
				SHA256:        hex.EncodeToString(sum[:]),
				Marker:        pinMarker,
				PristineOlder: older,
			},
		},
	}
	raw, err := json.MarshalIndent(fp, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "provenance.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return &packload.Pack{
		Name: "herdr",
		Root: root,
		Decl: &packdecl.Manifest{
			Name: "herdr",
			Contributes: []packdecl.Contribution{{
				Kind:       packdecl.KindFiles,
				From:       from,
				Into:       into,
				WhenPack:   "pi",
				Provenance: "provenance.json",
			}},
		},
	}
}

func TestHostFilesG4EveryRow(t *testing.T) {
	pinBytes := "// HERDR_INTEGRATION_ID=pi\n// HERDR_INTEGRATION_VERSION=9\nconsole.log('v9');\n"
	olderBytes := "// HERDR_INTEGRATION_ID=pi\n// HERDR_INTEGRATION_VERSION=8\nconsole.log('v8');\n"
	newerBytes := "// HERDR_INTEGRATION_ID=pi\n// HERDR_INTEGRATION_VERSION=12\nconsole.log('v12');\n"
	olderSum := sha256.Sum256([]byte(olderBytes))
	olderHex := hex.EncodeToString(olderSum[:])

	t.Run("absent writes and records", func(t *testing.T) {
		home := t.TempDir()
		p := herdrTestPack(t, pinBytes, 9, map[string]string{olderHex: "v0.9.0 (v8)"})
		req := filesReq(t)

		res, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || res[0].Action != "rendered" || !res[0].WouldChange {
			t.Fatalf("got %+v, want rendered", res)
		}
		dest := filepath.Join(home, ".pi/agent/extensions/herdr-agent-state.ts")
		if got, err := os.ReadFile(dest); err != nil || string(got) != pinBytes {
			t.Fatalf("dest = %q (%v), want pinBytes", got, err)
		}
		if !req.Manifest.OwnedBy(dest, "herdr") {
			t.Errorf("expected manifest ownership for %s", dest)
		}
	})

	t.Run("byte-identical unowned file is adopted in place", func(t *testing.T) {
		home := t.TempDir()
		p := herdrTestPack(t, pinBytes, 9, nil)
		req := filesReq(t)
		dest := filepath.Join(home, ".pi/agent/extensions/herdr-agent-state.ts")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(pinBytes), 0o644); err != nil {
			t.Fatal(err)
		}

		res, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || !strings.HasPrefix(res[0].Action, "adopted") || !strings.Contains(res[0].Action, "v9") {
			t.Fatalf("got %+v, want adopted v9", res)
		}
		if !req.Manifest.OwnedBy(dest, "herdr") {
			t.Errorf("adoption must record ownership")
		}
		// Mode was left untouched (file was not rewritten).
		fi, _ := os.Stat(dest)
		if fi.Mode().Perm() != 0o644 {
			t.Errorf("adopted file mode = %o, want 0644 (untouched)", fi.Mode().Perm())
		}
		// Subsequent apply reports unchanged.
		res2, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res2) != 1 || res2[0].Action != "unchanged" {
			t.Fatalf("second apply got %+v, want unchanged", res2)
		}
	})

	t.Run("pristine older file is archived then replaced (HAI-D12)", func(t *testing.T) {
		home := t.TempDir()
		p := herdrTestPack(t, pinBytes, 9, map[string]string{olderHex: "v0.9.0 (v8)"})
		req := filesReq(t)
		dest := filepath.Join(home, ".pi/agent/extensions/herdr-agent-state.ts")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(olderBytes), 0o644); err != nil {
			t.Fatal(err)
		}

		res, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || !strings.HasPrefix(res[0].Action, "replaced (archived to ") {
			t.Fatalf("got %+v, want replaced (archived to ...)", res)
		}
		if got, err := os.ReadFile(dest); err != nil || string(got) != pinBytes {
			t.Fatalf("dest = %q (%v), want pinBytes", got, err)
		}
		if !req.Manifest.OwnedBy(dest, "herdr") {
			t.Errorf("expected ownership after pristine-older replace")
		}
		// Archive contains the older bytes.
		entries, err := os.ReadDir(string(req.ArchiveRoot))
		if err != nil || len(entries) == 0 {
			t.Fatalf("expected archived copy under %s, err=%v", req.ArchiveRoot, err)
		}
	})

	t.Run("newer marker is left untouched and never downgraded (HAI-D3)", func(t *testing.T) {
		home := t.TempDir()
		p := herdrTestPack(t, pinBytes, 9, map[string]string{olderHex: "v0.9.0 (v8)"})
		req := filesReq(t)
		dest := filepath.Join(home, ".pi/agent/extensions/herdr-agent-state.ts")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(newerBytes), 0o644); err != nil {
			t.Fatal(err)
		}

		// Case 1: unowned newer file.
		res, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || !strings.HasPrefix(res[0].Action, HostFilesLeftAction) || !strings.Contains(res[0].Action, "v12") || !strings.Contains(res[0].Action, "yolo update") {
			t.Fatalf("got %+v, want left v12 ... yolo update", res)
		}
		if got, _ := os.ReadFile(dest); string(got) != newerBytes {
			t.Fatalf("newer file was modified: %q", got)
		}
		if req.Manifest.OwnedBy(dest, "herdr") {
			t.Errorf("newer file must not be recorded as yolo-owned")
		}

		// Case 2: previously owned, then user ran `herdr update && herdr integration install`.
		req.Manifest.Record(dest, "herdr")
		res2, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res2) != 1 || !strings.HasPrefix(res2[0].Action, HostFilesLeftAction) {
			t.Fatalf("owned newer file got %+v, want left", res2)
		}
		if got, _ := os.ReadFile(dest); string(got) != newerBytes {
			t.Fatalf("owned newer file was downgraded: %q", got)
		}
		if req.Manifest.OwnedBy(dest, "herdr") {
			t.Errorf("ownership should be released when upstream upgraded past pin")
		}
	})

	t.Run("user-edited file is refused with next step", func(t *testing.T) {
		home := t.TempDir()
		p := herdrTestPack(t, pinBytes, 9, map[string]string{olderHex: "v0.9.0 (v8)"})
		req := filesReq(t)
		dest := filepath.Join(home, ".pi/agent/extensions/herdr-agent-state.ts")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		edited := "// HERDR_INTEGRATION_VERSION=8\n// my local edit\n"
		if err := os.WriteFile(dest, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}

		res, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || !strings.HasPrefix(res[0].Action, "refused:") || !strings.Contains(res[0].Action, "yolo host apply") {
			t.Fatalf("got %+v, want refused with next step", res)
		}
		if got, _ := os.ReadFile(dest); string(got) != edited {
			t.Fatalf("user-edited file was modified: %q", got)
		}
	})

	t.Run("symlink is refused untouched without following", func(t *testing.T) {
		home := t.TempDir()
		p := herdrTestPack(t, pinBytes, 9, nil)
		req := filesReq(t)
		target := filepath.Join(t.TempDir(), "real.ts")
		if err := os.WriteFile(target, []byte(pinBytes), 0o644); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(home, ".pi/agent/extensions/herdr-agent-state.ts")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, dest); err != nil {
			t.Fatal(err)
		}

		res, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || !strings.HasPrefix(res[0].Action, "refused:") || !strings.Contains(res[0].Action, "symlink") {
			t.Fatalf("got %+v, want refused symlink", res)
		}
		fi, err := os.Lstat(dest)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("symlink was altered: fi=%v err=%v", fi, err)
		}
	})

	t.Run("uninstalled while pack selected restores with pack remove hint", func(t *testing.T) {
		home := t.TempDir()
		p := herdrTestPack(t, pinBytes, 9, nil)
		req := filesReq(t)
		dest := filepath.Join(home, ".pi/agent/extensions/herdr-agent-state.ts")
		if _, err := RenderHostFiles(p, home, req, false); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(dest); err != nil {
			t.Fatal(err)
		}

		res, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || !strings.HasPrefix(res[0].Action, "restored") || !strings.Contains(res[0].Action, "yolo pack remove herdr") {
			t.Fatalf("got %+v, want restored with yolo pack remove herdr", res)
		}
		if got, err := os.ReadFile(dest); err != nil || string(got) != pinBytes {
			t.Fatalf("restored dest = %q (%v), want pinBytes", got, err)
		}
	})
}
