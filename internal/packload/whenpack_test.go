package packload

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestResolveDestinationsGatesFilesOnWhenPack(t *testing.T) {
	herdr := &Pack{
		Name: "herdr",
		Root: t.TempDir(),
		Decl: &packdecl.Manifest{
			Name: "herdr",
			Contributes: []packdecl.Contribution{
				{
					Kind:     packdecl.KindFiles,
					From:     "files/pi/herdr-agent-state.ts",
					Into:     ".pi/agent/extensions/herdr-agent-state.ts",
					WhenPack: "pi",
				},
			},
		},
	}
	pi := &Pack{
		Name: "pi",
		Root: t.TempDir(),
		Decl: &packdecl.Manifest{Name: "pi"},
	}

	// Without pi selected: contribution is gated out, and original Decl is untouched.
	withoutPi, _ := ResolveDestinations([]*Pack{herdr})
	if len(withoutPi) != 1 {
		t.Fatalf("got %d packs, want 1", len(withoutPi))
	}
	if got := withoutPi[0].Decl.Contributions(); len(got) != 0 {
		t.Fatalf("without pi selected, got %d contributions (%+v), want 0", len(got), got)
	}
	if orig := herdr.Decl.Contributions(); len(orig) != 1 {
		t.Fatalf("ResolveDestinations mutated original Decl: len=%d", len(orig))
	}

	// With pi selected: contribution is kept.
	withPi, _ := ResolveDestinations([]*Pack{pi, herdr})
	if got := withPi[1].Decl.Contributions(); len(got) != 1 || got[0].Into != ".pi/agent/extensions/herdr-agent-state.ts" {
		t.Fatalf("with pi selected, got %+v, want pi extension kept", got)
	}
}

func TestParseMarkerVersion(t *testing.T) {
	cases := []struct {
		name   string
		data   string
		want   int
		wantOK bool
	}{
		{"valid header", "// HERDR_INTEGRATION_ID=pi\n// HERDR_INTEGRATION_VERSION=9\n", 9, true},
		{"multi-digit", "# HERDR_INTEGRATION_VERSION=12\n", 12, true},
		{"absent", "// no marker here\n", 0, false},
		{"malformed", "// HERDR_INTEGRATION_VERSION=abc\n", 0, false},
		{"zero", "// HERDR_INTEGRATION_VERSION=0\n", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseMarkerVersion([]byte(tc.data), "HERDR_INTEGRATION_VERSION=")
			if ok != tc.wantOK || got != tc.want {
				t.Errorf("ParseMarkerVersion = (%d, %v), want (%d, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestLoadFileProvenance(t *testing.T) {
	p := filepath.Join(t.TempDir(), "provenance.json")
	content := `{
  "upstream": "herdr",
  "tag": "v0.9.5",
  "version": "0.9.5",
  "marker_key": "HERDR_INTEGRATION_VERSION=",
  "files": {
    "files/pi/herdr-agent-state.ts": {
      "agent": "pi",
      "into": ".pi/agent/extensions/herdr-agent-state.ts",
      "sha256": "2c5272d732b475bbf91a027203b1f98d25fe43d2c1402530a442b288aeaca1e4",
      "marker": 9,
      "pristine_older": {
        "deadbeef": "v0.9.0 (v8)"
      }
    }
  }
}`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	fp, err := LoadFileProvenance(p)
	if err != nil {
		t.Fatal(err)
	}
	if fp.Upstream != "herdr" || fp.Tag != "v0.9.5" || fp.Files["files/pi/herdr-agent-state.ts"].Marker != 9 {
		t.Fatalf("unexpected provenance: %+v", fp)
	}
}
