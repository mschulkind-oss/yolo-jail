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

	cases := []struct {
		name     string
		env      map[string]string
		packs    []*packload.Pack
		wantHint bool
	}{
		{
			name:     "HERDR_ENV=1 with pi and no herdr pack prints hint",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1"},
			packs:    []*packload.Pack{pi},
			wantHint: true,
		},
		{
			name:     "HERDR_ENV=1 with pi and herdr pack selected stays silent",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1"},
			packs:    []*packload.Pack{pi, herdr},
			wantHint: false,
		},
		{
			name:     "YOLO_NO_HERDR=1 silences hint",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1", herdrOptOutEnv: "1"},
			packs:    []*packload.Pack{pi},
			wantHint: false,
		},
		{
			name:     "outside herdr pane stays silent",
			env:      map[string]string{},
			packs:    []*packload.Pack{pi},
			wantHint: false,
		},
		{
			name:     "uncovered agent pack stays silent in slice 1",
			env:      map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1"},
			packs:    []*packload.Pack{claude},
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
			o.registerHerdrAgent(tc.packs, []string{"pi"})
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
}
