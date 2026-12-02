package packdecl

import (
	"strings"
	"testing"
)

// advisoryminversion_test.go covers pack-wide `advisory_min_versions`
// (docs/reference/mcp-configuration.md MC-D1).

func TestAdvisoryMinVersionDecodesAndProjects(t *testing.T) {
	const tomlManifest = `
name = "pi"
advisory_min_versions = { pi = { version = "0.99.0", reason = "older pi releases have no built-in MCP client reading ~/.pi/agent/mcp.json" } }

[[program]]
bin = "pi"
via = "npm"
package = "@earendil-works/pi-coding-agent"
probe_args = ["--version", "-v"]
`
	m, probs := DecodeTOML([]byte(tomlManifest))
	if len(probs) > 0 {
		t.Fatalf("DecodeTOML problems: %v", probs)
	}
	installs := m.InstallContributions()
	if len(installs) != 1 {
		t.Fatalf("InstallContributions len = %d, want 1", len(installs))
	}
	got := installs[0].AdvisoryMinVersion
	if got == nil {
		t.Fatal("Install.AdvisoryMinVersion is nil")
	}
	if got.Version != "0.99.0" || !strings.Contains(got.Reason, "built-in MCP client") {
		t.Fatalf("AdvisoryMinVersion = %+v", *got)
	}
	// Mutating the projected Install must not alias the manifest's map entry.
	got.Version = "9.9.9"
	if m.InstallContributions()[0].AdvisoryMinVersion.Version != "0.99.0" {
		t.Fatal("InstallContributions aliased AdvisoryMinVersion")
	}
}

func TestAdvisoryMinVersionRefusals(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
		want     string
	}{
		{
			name:     "unknown bin",
			manifest: `{"name":"t","advisory_min_versions":{"other":{"version":"0.99.0","reason":"why"}},"contributes":[{"kind":"program","bin":"pi","via":"npm","package":"p"}]}`,
			want:     `must name a non-fork program declared by this pack`,
		},
		{
			name:     "program need without via",
			manifest: `{"name":"t","advisory_min_versions":{"pi":{"version":"0.99.0","reason":"why"}},"contributes":[{"kind":"program","bin":"pi"}]}`,
			want:     `must name a non-fork program declared by this pack`,
		},
		{
			name:     "fork via source",
			manifest: `{"name":"t","advisory_min_versions":{"pi":{"version":"0.99.0","reason":"why"}},"contributes":[{"kind":"program","bin":"pi","via":"source","fork_of":"pi","source":"https://example.test/pi.git","build":"true","produces":[".local/bin/pi"]}]}`,
			want:     `must name a non-fork program declared by this pack`,
		},
		{
			name:     "missing version",
			manifest: `{"name":"t","advisory_min_versions":{"pi":{"reason":"why"}},"contributes":[{"kind":"program","bin":"pi","via":"npm","package":"p"}]}`,
			want:     `advisory_min_versions["pi"].version: required`,
		},
		{
			name:     "malformed version",
			manifest: `{"name":"t","advisory_min_versions":{"pi":{"version":">=0.99.0","reason":"why"}},"contributes":[{"kind":"program","bin":"pi","via":"npm","package":"p"}]}`,
			want:     `is not a usable version`,
		},
		{
			name:     "prerelease version",
			manifest: `{"name":"t","advisory_min_versions":{"pi":{"version":"0.99.0-rc.1","reason":"why"}},"contributes":[{"kind":"program","bin":"pi","via":"npm","package":"p"}]}`,
			want:     `is not a usable version`,
		},
		{
			name:     "missing reason",
			manifest: `{"name":"t","advisory_min_versions":{"pi":{"version":"0.99.0","reason":"   "}},"contributes":[{"kind":"program","bin":"pi","via":"npm","package":"p"}]}`,
			want:     `advisory_min_versions["pi"].reason: required`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, probs := Decode([]byte(tc.manifest))
			joined := strings.Join(probs, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Errorf("problems = %q, want substring %q", joined, tc.want)
			}
		})
	}
}
