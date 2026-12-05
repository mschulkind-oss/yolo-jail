package packload

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestSurfacesForReportInheritsPackScopeAgent(t *testing.T) {
	m, problems := packdecl.DecodeTOML([]byte(`agent = "pi"

[[config]]
config = [
  { name = "settings", path = "~/.pi/agent/settings.json", readsHost = true, managed = { base = true } },
]

[[autonomy]]
[[autonomy.autonomous.config]]
name = "settings"
path = "~/.pi/agent/settings.json"
[autonomy.autonomous.config.managed]
yolo = true

[[autonomy.guarded.config]]
name = "settings"
path = "~/.pi/agent/settings.json"
[autonomy.guarded.config.managed]
yolo = false
`))
	if len(problems) > 0 {
		t.Fatalf("DecodeTOML problems: %v", problems)
	}

	p := &Pack{Name: "pi", Decl: m}

	autoSurfaces, probs, _ := p.SurfacesForReport(true)
	if len(probs) > 0 {
		t.Fatalf("SurfacesForReport(true) problems: %v", probs)
	}
	if len(autoSurfaces) != 1 || autoSurfaces[0].Agent != "pi" || autoSurfaces[0].Name != "settings" {
		t.Fatalf("autoSurfaces = %+v, want pi/settings", autoSurfaces)
	}
	if autoSurfaces[0].HostSource == "" {
		t.Fatalf("expected HostSource on pi/settings")
	}
	if got := autoSurfaces[0].ManagedMap()["yolo"]; got != true {
		t.Fatalf("autonomous posture managed[yolo] = %v, want true", got)
	}

	guardedSurfaces, probs, _ := p.SurfacesForReport(false)
	if len(probs) > 0 {
		t.Fatalf("SurfacesForReport(false) problems: %v", probs)
	}
	if got := guardedSurfaces[0].ManagedMap()["yolo"]; got != false {
		t.Fatalf("guarded posture managed[yolo] = %v, want false", got)
	}

	if !p.PosturePatchesOwnSurface(true) {
		t.Fatal("PosturePatchesOwnSurface(true) = false, want true")
	}
	if !p.PosturePatchesOwnSurface(false) {
		t.Fatal("PosturePatchesOwnSurface(false) = false, want true")
	}
}

func TestSurfacesForReportRefusesDisagreeingAgent(t *testing.T) {
	p := &Pack{
		Name: "pi",
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Contributes: []packdecl.Contribution{
				{
					Kind: packdecl.KindConfig,
					Raw:  json.RawMessage(`[{"agent":"claude","name":"settings","path":"~/.pi/settings.json","codec":"json"}]`),
				},
				{
					Kind: packdecl.KindAutonomy,
					Autonomous: &packdecl.AutonomyPosture{
						Config: json.RawMessage(`[{"agent":"codex","name":"settings","managed":{"k":true}}]`),
					},
				},
			},
		},
	}

	_, probs, _ := p.SurfacesForReport(true)
	joined := strings.Join(probs, "\n")
	if !strings.Contains(joined, `"claude"`) || !strings.Contains(joined, `"codex"`) || !strings.Contains(joined, "pack's agent") {
		t.Fatalf("SurfacesForReport problems = %v, want disagreement refusals for claude and codex", probs)
	}
}

func TestRetiredSurfaceHostGrantsUsesPackScopeAgent(t *testing.T) {
	m := &packdecl.Manifest{
		Agent: "pi",
		Contributes: []packdecl.Contribution{
			{
				Kind: packdecl.KindConfig,
				Raw:  json.RawMessage(`[{"name":"settings","path":"~/.pi/settings.json","codec":"json"}]`),
			},
			{
				Kind: packdecl.KindReadsHost,
				Host: ".pi/settings.json",
			},
		},
	}
	probs := retiredSurfaceHostGrants(m)
	if len(probs) != 1 || !strings.Contains(probs[0], "pi/settings") {
		t.Fatalf("retiredSurfaceHostGrants = %v, want pi/settings", probs)
	}
}

func TestBuiltinManifestRetainsExplicitOwners(t *testing.T) {
	if _, ok := agentcfg.BuiltinManifest().Lookup("mise", "config"); !ok {
		t.Fatal("BuiltinManifest lost mise/config")
	}
}
