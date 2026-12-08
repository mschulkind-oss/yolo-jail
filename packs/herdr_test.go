package packs_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestHerdrPackProvenanceDigestTripwire is the offline gate from
// docs/reference/herdr-agent-integration.md#vendored-pin-and-refresh-script: every vendored file in packs/herdr must
// hash to the SHA-256 recorded in provenance.json, carry its recorded marker version,
// and be declared in pack.toml beside provenance.json and LICENSE.
func TestHerdrPackProvenanceDigestTripwire(t *testing.T) {
	packDir := filepath.Join("herdr")
	manifestBytes, err := os.ReadFile(filepath.Join(packDir, "pack.toml"))
	if err != nil {
		t.Fatalf("read packs/herdr/pack.toml: %v", err)
	}
	m, probs := packdecl.DecodeTOML(manifestBytes)
	if len(probs) > 0 {
		t.Fatalf("packs/herdr/pack.toml decode problems: %v", probs)
	}
	if _, err := os.Stat(filepath.Join(packDir, "LICENSE")); err != nil {
		t.Fatalf("packs/herdr/LICENSE missing: %v", err)
	}
	prov, err := packload.LoadFileProvenance(filepath.Join(packDir, "provenance.json"))
	if err != nil {
		t.Fatalf("load packs/herdr/provenance.json: %v", err)
	}
	if prov.Upstream != "herdr" || prov.Tag == "" || prov.Version == "" || prov.MarkerKey == "" {
		t.Fatalf("incomplete provenance metadata: %+v", prov)
	}
	if len(prov.Files) == 0 {
		t.Fatalf("provenance.json lists no files")
	}

	declared := map[string]packdecl.Contribution{}
	for _, c := range m.Contributes {
		if c.Kind == packdecl.KindFiles {
			declared[c.From] = c
		}
	}

	for rel, pf := range prov.Files {
		c, ok := declared[rel]
		if !ok {
			t.Errorf("provenance.json lists %q, which pack.toml does not declare in [[files]]", rel)
			continue
		}
		if c.Into != pf.Into {
			t.Errorf("%s: pack.toml into=%q != provenance.json into=%q", rel, c.Into, pf.Into)
		}
		if c.Provenance != "provenance.json" {
			t.Errorf("%s: pack.toml provenance=%q, want provenance.json", rel, c.Provenance)
		}
		if c.WhenPack == "" {
			t.Errorf("%s: pack.toml missing when_pack owner gate (G3)", rel)
		}
		data, err := os.ReadFile(filepath.Join(packDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("read vendored %s: %v", rel, err)
			continue
		}
		sum := sha256.Sum256(data)
		gotSHA := hex.EncodeToString(sum[:])
		if gotSHA != pf.SHA256 {
			t.Errorf("%s: SHA-256 = %s, provenance.json records %s (re-run scripts/refresh-herdr-pack.sh)",
				rel, gotSHA, pf.SHA256)
		}
		gotMarker, ok := packload.ParseMarkerVersion(data, prov.MarkerKey)
		if !ok || gotMarker != pf.Marker {
			t.Errorf("%s: marker = (%d, %v), provenance.json records %d", rel, gotMarker, ok, pf.Marker)
		}
	}
	for rel := range declared {
		if _, ok := prov.Files[rel]; !ok {
			t.Errorf("pack.toml declares [[files]] %q without an entry in provenance.json", rel)
		}
	}
}
