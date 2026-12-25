package packdecl

import (
	"testing"
)

// happyGroupedManifest is a grouped pack.toml with no unknown field, no skew, and no error. It
// exercises the decode paths a pack takes on every boot: a plain contribution, a grouped env
// table, a provider with a model table, and a managed MCP sign-in metadata row.
const happyGroupedManifest = `[[blocked_tool]]
bin = "blocked-tool"
message = "blocked"
replacement = "safe-tool"

[[env]]
vars = { CURRENT = "kept", OTHER = "also" }

[providers.meta]
alias = "muse"
model = "wire-main"

[providers.meta.endpoints.openai]
base_url = "https://api.example.test/v1"
wire_api = "openai-responses"

[providers.meta.models."wire-main"]
name = "Main"
wire_id = "wire-main"

[providers.meta.models."wire-fast"]
name = "Fast"
wire_id = "wire-fast"
`

func BenchmarkDecodeTOML(b *testing.B) {
	data := []byte(happyGroupedManifest)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if m, problems := DecodeTOML(data); m == nil || len(problems) != 0 {
			b.Fatalf("problems = %v", problems)
		}
	}
}

func BenchmarkDecodeTOMLForUse(b *testing.B) {
	data := []byte(happyGroupedManifest)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if m, problems, _ := DecodeTOMLForUse(data); m == nil || len(problems) != 0 {
			b.Fatalf("problems = %v", problems)
		}
	}
}

func BenchmarkDecodeTOMLTolerant(b *testing.B) {
	data := []byte(happyGroupedManifest)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if m, problems, _ := DecodeTOMLTolerant(data); m == nil || len(problems) != 0 {
			b.Fatalf("problems = %v", problems)
		}
	}
}

// TestDecodeTOMLHappyPathAllocations pins the happy path's allocation count. It is deterministic,
// with no timing bound: a return of the per-key unknownFields re-parse or the extra JSON round
// trips adds several hundred allocations to each read, far past these ceilings.
func TestDecodeTOMLHappyPathAllocations(t *testing.T) {
	data := []byte(happyGroupedManifest)
	cases := []struct {
		name    string
		decode  func() []string
		ceiling float64
	}{
		{"strict", func() []string { _, p := DecodeTOML(data); return p }, 1015},
		{"use", func() []string { _, p, _ := DecodeTOMLForUse(data); return p }, 1020},
		{"tolerant", func() []string { _, p, _ := DecodeTOMLTolerant(data); return p }, 1025},
	}
	for _, c := range cases {
		if problems := c.decode(); len(problems) != 0 {
			t.Fatalf("%s: happy fixture has problems: %v", c.name, problems)
		}
		got := testing.AllocsPerRun(50, func() { c.decode() })
		if got > c.ceiling {
			t.Errorf("%s: %v allocs per decode, want at most %v", c.name, got, c.ceiling)
		}
	}
}
