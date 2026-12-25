package entrypoint

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeEligibilityPack writes one pack directory holding manifest, under root.
func writeEligibilityPack(t *testing.T, root, name, manifest string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestEligibleSourceProgramsMatchesGeneratedSourceLaunchers pins c8: EligibleSourcePrograms names exactly
// the bins GenerateAgentLaunchers writes a source launcher for, on one fixture holding a fork, a pack-tree
// program, an npm program, an image-shadowed name, a bound private client, a name an npm program claims
// first, and a duplicate bin. It also pins that the answer does not change once generation has run.
func TestEligibleSourceProgramsMatchesGeneratedSourceLaunchers(t *testing.T) {
	root := t.TempDir()
	// Pack directories are read in name order, so each duplicate's winner is fixed by its name.
	writeEligibilityPack(t, root, "a-npm", `{"name":"a-npm","contributes":[`+
		`{"kind":"program","bin":"npm-tool","via":"npm","package":"npm-tool"},`+
		`{"kind":"program","bin":"claimed","via":"npm","package":"claimed"}]}`)
	writeEligibilityPack(t, root, "b-pi", `{"name":"b-pi","contributes":[{"kind":"program","bin":"pi","via":"npm","package":"pi-coding-agent"}]}`)
	writeEligibilityPack(t, root, "c-pi-fork", `{"name":"c-pi-fork","contributes":[{"kind":"program","bin":"pi","via":"source",`+
		`"fork_of":"b-pi","source":"git+https://example.invalid/pi-fork?ref=main","build":"make install","produces":[".local/bin/pi"]}]}`)
	writeEligibilityPack(t, root, "d-tree", `{"name":"d-tree","contributes":[{"kind":"program","bin":"tree-tool","via":"pack",`+
		`"from":"tools/tree-cli","build":"make","run":"dist/tree.js"}]}`)
	writeEligibilityPack(t, root, "e-dup-a", `{"name":"e-dup-a","contributes":[{"kind":"program","bin":"dup","via":"pack",`+
		`"from":"tools/dup-a","build":"make","run":"dist/dup.js"}]}`)
	writeEligibilityPack(t, root, "f-dup-b", `{"name":"f-dup-b","contributes":[{"kind":"program","bin":"dup","via":"pack",`+
		`"from":"tools/dup-b","build":"make","run":"dist/dup.js"}]}`)
	writeEligibilityPack(t, root, "g-shadowed", `{"name":"g-shadowed","contributes":[{"kind":"program","bin":"shadowed","via":"pack",`+
		`"from":"tools/shadowed","build":"make","run":"dist/shadowed.js"}]}`)
	writeEligibilityPack(t, root, "h-client", `{"name":"h-client","contributes":[{"kind":"program","bin":"semver","via":"pack",`+
		`"from":"tools/semver","build":"make","run":"dist/semver.js"}]}`)
	writeEligibilityPack(t, root, "i-claimed-src", `{"name":"i-claimed-src","contributes":[{"kind":"program","bin":"claimed","via":"pack",`+
		`"from":"tools/claimed","build":"make","run":"dist/claimed.js"}]}`)

	// The image provides "shadowed", so its launcher is refused.
	image := t.TempDir()
	if err := os.WriteFile(filepath.Join(image, "shadowed"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	origBase := imageProbeBase
	imageProbeBase = image
	t.Cleanup(func() { imageProbeBase = origBase })

	// "semver" is bound as a private HTTP client, so its launcher is the bootstrap, not a source build.
	value, err := MarshalPrivateClients([]PrivateClientBinding{fixturePrivateBinding()})
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	e := NewEnv(map[string]string{
		"JAIL_HOME": home, "YOLO_WORKSPACE": filepath.Join(home, "ws"),
		"YOLO_PACK_ROOT": root, CapturesDirEnv: t.TempDir(), PrivateHTTPClientsEnv: value,
	})
	e.Stderr = &strings.Builder{}

	before, err := EligibleSourcePrograms(e)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"pi": "c-pi-fork", "tree-tool": "d-tree", "dup": "e-dup-a"}
	if !reflect.DeepEqual(before, want) {
		t.Fatalf("EligibleSourcePrograms = %v, want %v", before, want)
	}

	if err := GenerateAgentLaunchers(e); err != nil {
		t.Fatal(err)
	}
	// Source launchers are the ones that read a dev-override record; no other generated launcher does.
	var generated []string
	for _, bin := range []string{"npm-tool", "claimed", "pi", "tree-tool", "dup", "shadowed", "semver"} {
		body, err := os.ReadFile(filepath.Join(e.LaunchDir(), bin))
		if err != nil {
			continue
		}
		if strings.Contains(string(body), "dev-overrides") {
			generated = append(generated, bin)
		}
	}
	gotBins := map[string]bool{}
	for _, bin := range generated {
		gotBins[bin] = true
	}
	for bin := range want {
		if !gotBins[bin] {
			t.Errorf("generation wrote no source launcher for %s, which EligibleSourcePrograms names", bin)
		}
	}
	if len(generated) != len(want) {
		t.Errorf("generation wrote source launchers for %v, want exactly the eligible %v", generated, want)
	}

	after, err := EligibleSourcePrograms(e)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("EligibleSourcePrograms changed after generation: before %v, after %v", before, after)
	}
}
