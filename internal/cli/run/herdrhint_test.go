package run

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestHerdrCoveredPacksMatchesManifest(t *testing.T) {
	herdr := officialPack(t, "herdr")
	manifestCovered := map[string]bool{}
	for _, c := range herdr.Decl.Contributions() {
		if c.Kind == packdecl.KindFiles && c.WhenPack != "" {
			manifestCovered[c.WhenPack] = true
		}
	}
	if len(manifestCovered) == 0 {
		t.Fatal("packs/herdr/pack.toml declares no when_pack files")
	}
	for name := range manifestCovered {
		if !herdrCoveredPacks[name] {
			t.Errorf("packs/herdr covers %q, missing from herdrCoveredPacks", name)
		}
	}
	for name := range herdrCoveredPacks {
		if !manifestCovered[name] {
			t.Errorf("herdrCoveredPacks lists %q, not declared in packs/herdr/pack.toml", name)
		}
	}
}

func TestHerdrActivationHint(t *testing.T) {
	pi := officialPack(t, "pi")
	herdr := officialPack(t, "herdr")
	claude := officialPack(t, "claude")
	muse := officialPack(t, "muse-code")

	cases := []struct {
		name     string
		env      map[string]string
		packs    []*packload.Pack
		argv     []string
		wantHint bool
	}{
		{
			name:     "HERDR_ENV=1 with pi and no herdr pack prints hint",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1"},
			packs:    []*packload.Pack{pi},
			argv:     []string{"pi"},
			wantHint: true,
		},
		{
			name:     "HERDR_ENV=1 with claude and no herdr pack prints hint",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1"},
			packs:    []*packload.Pack{claude},
			argv:     []string{"claude"},
			wantHint: true,
		},
		{
			name:     "HERDR_ENV=1 with pi and herdr pack selected stays silent",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1"},
			packs:    []*packload.Pack{pi, herdr},
			argv:     []string{"pi"},
			wantHint: false,
		},
		{
			name:     "YOLO_NO_HERDR=1 silences hint",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1", herdrOptOutEnv: "1"},
			packs:    []*packload.Pack{pi},
			argv:     []string{"pi"},
			wantHint: false,
		},
		{
			name:     "outside herdr pane stays silent",
			env:      map[string]string{},
			packs:    []*packload.Pack{pi},
			argv:     []string{"pi"},
			wantHint: false,
		},
		{
			name:     "uncovered agent pack stays silent",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1"},
			packs:    []*packload.Pack{muse},
			argv:     []string{"muse-code"},
			wantHint: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			o := &Options{
				Workspace: t.TempDir(),
				Stderr:    &stderr,
				herdr:     &herdrPane{},
				Getenv:    func(k string) string { return tc.env[k] },
				Exec: func(_ []string, _ string, _ []string, _ time.Duration) ExecResult {
					return ExecResult{Ran: true, RC: 0}
				},
			}
			o.registerHerdrAgent(tc.packs, tc.argv)
			got := strings.Contains(stderr.String(), herdrPackHintLine)
			if got != tc.wantHint {
				t.Errorf("hint printed = %v, want %v\nstderr:\n%s", got, tc.wantHint, stderr.String())
			}
		})
	}
}

func TestHerdrPackFilesTargetsGatedByWhenPack(t *testing.T) {
	herdr := officialPack(t, "herdr")
	pi := officialPack(t, "pi")

	// Without pi selected: no jail mount target for herdr.
	withoutPi := packFilesTargets([]*packload.Pack{herdr}, nil)
	for _, tgt := range withoutPi {
		if tgt.Pack == "herdr" {
			t.Fatalf("expected no herdr files target without pi selected, got %+v", tgt)
		}
	}

	// With pi selected: exact home path mount target for pi's herdr extension.
	withPi := packFilesTargets([]*packload.Pack{pi, herdr}, nil)
	found := false
	for _, tgt := range withPi {
		if tgt.Pack == "herdr" && tgt.Dest == ".pi/agent/extensions/herdr-agent-state.ts" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected herdr files target for pi extension when pi is selected, got %+v", withPi)
	}

	// G6 (HAI-D11): with all 7 covered agent packs selected, state-authority extensions
	// (pi, omp, opencode's 3 files) mount in jails while hook-only scripts (claude, codex,
	// copilot, agy) are withheld from jails via host_only = true.
	all := []*packload.Pack{
		pi,
		officialPack(t, "omp"),
		officialPack(t, "opencode"),
		officialPack(t, "claude"),
		officialPack(t, "codex"),
		officialPack(t, "copilot"),
		officialPack(t, "agy"),
		herdr,
	}
	gotDests := map[string]bool{}
	for _, tgt := range packFilesTargets(all, nil) {
		if tgt.Pack == "herdr" {
			gotDests[tgt.Dest] = true
		}
	}
	for _, want := range []string{
		".pi/agent/extensions/herdr-agent-state.ts",
		".oh-omp/agent/extensions/herdr-omp-agent-state.ts",
		".config/opencode/plugins/herdr-agent-state.js",
		".config/opencode/herdr-tui-session.js",
		".config/opencode/herdr-opencode/tui.js",
	} {
		if !gotDests[want] {
			t.Errorf("jail mounts missing state-authority file %s (got %v)", want, gotDests)
		}
	}
	for _, forbidden := range []string{
		".claude/hooks/herdr-agent-state.sh",
		".codex/herdr-agent-state.sh",
		".copilot/hooks/herdr-agent-state.sh",
		".gemini/config/hooks/herdr-agent-state.sh",
	} {
		if gotDests[forbidden] {
			t.Errorf("jail mounts must withhold host_only hook script %s", forbidden)
		}
	}
}
