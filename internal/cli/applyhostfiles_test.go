package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostApplyFilesSummarizesByDefaultAndItemizesVerbose(t *testing.T) {
	local := t.TempDir()
	writeFile(t, filepath.Join(local, "files", "one.ts"), "export const one = 1\n")
	writeFile(t, filepath.Join(local, "files", "two.ts"), "export const two = 2\n")
	writeFile(t, filepath.Join(local, "files", "three.ts"), "export const three = 3\n")
	writeFile(t, filepath.Join(local, "files", "keep.ts"), "export const keep = 1\n")
	writeFile(t, filepath.Join(local, "files", "adopt.ts"), "export const adopt = 1\n")
	writeFile(t, filepath.Join(local, "files", "refuse.ts"), "export const refuse = 1\n")

	declare := func(contribs string) {
		writeFile(t, filepath.Join(local, "pack.json"), `{"name":"fp","contributes":[`+contribs+`]}`)
	}
	declare(`{"kind":"files","from":"files/one.ts","into":".scratch/fp/one.ts"},` +
		`{"kind":"files","from":"files/two.ts","into":".scratch/fp/two.ts"},` +
		`{"kind":"files","from":"files/keep.ts","into":".scratch/fp/keep.ts"}`)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_PACK_ROOT", "")
	t.Setenv("YOLO_VERSION", "")
	selectPacksWith(t, home, `{"source":"file://`+local+`","name":"fp"}`, `,"host_management":"own"`)
	t.Chdir(t.TempDir())
	defaultReport(t)

	apply := func(write bool) string {
		t.Helper()
		var out, errw bytes.Buffer
		if rc := applyHost(&out, &errw, false, write, strings.NewReader("")); rc != 0 {
			t.Fatalf("host apply write=%v rc=%d\n%s%s", write, rc, out.String(), errw.String())
		}
		return out.String() + errw.String()
	}

	// Dry run summarizes initial renders without listing individual paths.
	dry := apply(false)
	if !strings.Contains(dry, "fp/files") || !strings.Contains(dry, "3 would update") {
		t.Errorf("dry run must summarize renders per pack:\n%s", dry)
	}
	if strings.Contains(dry, "one.ts") || strings.Contains(dry, "two.ts") {
		t.Errorf("dry run default output must not list individual rendered paths:\n%s", dry)
	}

	// Assert writes all 3 files and summarizes them.
	first := apply(true)
	if !strings.Contains(first, "fp/files") || !strings.Contains(first, "3 updated") {
		t.Errorf("initial apply must summarize renders per pack:\n%s", first)
	}
	if strings.Contains(first, "one.ts") || strings.Contains(first, "two.ts") {
		t.Errorf("initial apply default output must not list individual rendered paths:\n%s", first)
	}

	// Re-applying with no changes prints no per-pack files line on default output.
	steady := apply(true)
	if strings.Contains(steady, "fp/files") {
		t.Errorf("steady state default output must omit unchanged files:\n%s", steady)
	}

	// Update keep.ts (triggers archive), add three.ts + adopt.ts + refuse.ts, drop one.ts & two.ts.
	// Pre-populate adopt.ts (identical -> adopted), refuse.ts (different -> refused).
	writeFile(t, filepath.Join(local, "files", "keep.ts"), "export const keep = 2\n")
	writeFile(t, filepath.Join(home, ".scratch", "fp", "adopt.ts"), "export const adopt = 1\n")
	writeFile(t, filepath.Join(home, ".scratch", "fp", "refuse.ts"), "user owned\n")
	// Modify one.ts on disk so retiring it leaves it in place as an orphan.
	// Delivered files are written read-only (0444), so make it writable before
	// simulating a user edit on non-root platforms.
	orphanPath := filepath.Join(home, ".scratch", "fp", "one.ts")
	if err := os.Chmod(orphanPath, 0o644); err != nil {
		t.Fatalf("chmod %s: %v", orphanPath, err)
	}
	writeFile(t, orphanPath, "user edited\n")

	declare(`{"kind":"files","from":"files/keep.ts","into":".scratch/fp/keep.ts"},` +
		`{"kind":"files","from":"files/three.ts","into":".scratch/fp/three.ts"},` +
		`{"kind":"files","from":"files/adopt.ts","into":".scratch/fp/adopt.ts"},` +
		`{"kind":"files","from":"files/refuse.ts","into":".scratch/fp/refuse.ts"}`)

	// Dry run first: 2 would update (keep, three), 1 would remove (two);
	// adoption, refusal, and left-in-place orphan stay visible by default.
	dryMix := apply(false)
	for _, want := range []string{
		"2 would update, 1 would remove",
		"would adopt:",
		"adopt.ts",
		"refused:",
		"refuse.ts",
		"left in place:",
		"one.ts",
	} {
		if !strings.Contains(dryMix, want) {
			t.Errorf("dry run mixed output missing %q:\n%s", want, dryMix)
		}
	}
	for _, unwanted := range []string{"keep.ts", "three.ts", "two.ts"} {
		if strings.Contains(dryMix, unwanted) {
			t.Errorf("dry run default output must not list %q:\n%s", unwanted, dryMix)
		}
	}

	// Assert: 2 updated (keep archived, three created), 1 removed (two);
	// archive dir, adoption, refusal, and left-in-place orphan stay visible.
	mixed := apply(true)
	for _, want := range []string{
		"2 updated, 1 removed (archived to ",
		filepath.Join("archive", "files"),
		"adopted:",
		"adopt.ts",
		"refused:",
		"refuse.ts",
		"left in place:",
		"one.ts",
	} {
		if !strings.Contains(mixed, want) {
			t.Errorf("mixed apply output missing %q:\n%s", want, mixed)
		}
	}
	for _, unwanted := range []string{"keep.ts", "three.ts", "two.ts"} {
		if strings.Contains(mixed, unwanted) {
			t.Errorf("mixed apply default output must not list %q:\n%s", unwanted, mixed)
		}
	}

	// Verbose mode itemizes every rendered/removed/unchanged file path and omits the summary line.
	verboseReport(t)
	writeFile(t, filepath.Join(local, "files", "keep.ts"), "export const keep = 3\n")
	declare(`{"kind":"files","from":"files/keep.ts","into":".scratch/fp/keep.ts"},` +
		`{"kind":"files","from":"files/adopt.ts","into":".scratch/fp/adopt.ts"}`)
	verb := apply(true)
	for _, want := range []string{
		"rendered (previous copy archived to ",
		"keep.ts",
		"unchanged",
		"adopt.ts",
		"removed (the pack no longer ships it)",
		"three.ts",
	} {
		if !strings.Contains(verb, want) {
			t.Errorf("verbose output missing %q:\n%s", want, verb)
		}
	}
	if strings.Contains(verb, "1 updated, 1 removed") {
		t.Errorf("verbose output must itemize instead of printing summary:\n%s", verb)
	}
}
