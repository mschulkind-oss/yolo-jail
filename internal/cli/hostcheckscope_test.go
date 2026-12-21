package cli

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// hostCheckScopeFixture is three packs: cmdpack's program `tool` (the launched command), mcppack's
// program `mcpsrv` whose MCP server the composed packs project (a Local pack, so it is written at
// the host), and unrelated's program `other`, which nothing projects and no launch names.
func hostCheckScopeFixture(t *testing.T) ([]*packload.Pack, []hostfloor.Program) {
	t.Helper()
	decode := func(name, body string) *packload.Pack {
		m, problems := packdecl.Decode([]byte(body))
		if len(problems) != 0 {
			t.Fatalf("fixture %s: %v", name, problems)
		}
		return &packload.Pack{Name: name, Local: true, Decl: m}
	}
	packs := []*packload.Pack{
		decode("cmdpack", `{"name":"cmdpack","contributes":[{"kind":"program","bin":"tool","via":"npm","package":"tool-pkg"}]}`),
		decode("mcppack", `{"name":"mcppack","contributes":[`+
			`{"kind":"program","bin":"mcpsrv","via":"npm","package":"mcpsrv-pkg"},`+
			`{"kind":"mcp","name":"mcpsrv","bin":"mcpsrv","config":{"command":"mcpsrv","args":[]}}]}`),
		decode("unrelated", `{"name":"unrelated","contributes":[{"kind":"program","bin":"other","via":"npm","package":"other-pkg"}]}`),
	}
	return packs, floorPrograms(packs)
}

func scopeBins(scope []hostfloor.Program) map[string]bool {
	out := map[string]bool{}
	for _, p := range scope {
		out[p.Bin()] = true
	}
	return out
}

func settledReadiness(bins ...string) hostReadiness {
	r := hostReadiness{settled: map[string]bool{}}
	for _, b := range bins {
		r.settled[b] = true
	}
	return r
}

func TestHostCheckScopeIncludesUnsettledBareCmd0AndProjectedMCPServer(t *testing.T) {
	packs, progs := hostCheckScopeFixture(t)
	got := scopeBins(hostCheckScope(hostReadiness{settled: map[string]bool{}}, packs, progs, "tool", "tool"))
	for _, want := range []string{"tool", "mcpsrv"} {
		if !got[want] {
			t.Errorf("unsettled %s is missing from the check scope: %v", want, got)
		}
	}
	if got["other"] {
		t.Errorf("an unrelated selected pack's program is in the check scope: %v", got)
	}
}

func TestHostCheckScopeExcludesSettledCmd0AndSettledMCPServer(t *testing.T) {
	packs, progs := hostCheckScopeFixture(t)
	got := scopeBins(hostCheckScope(settledReadiness("tool", "mcpsrv"), packs, progs, "tool", "tool"))
	if len(got) != 0 {
		t.Errorf("settled programs are in the check scope: %v", got)
	}
}

func TestHostCheckScopeExcludesSettledMCPServerKeepsUnsettledCmd0(t *testing.T) {
	packs, progs := hostCheckScopeFixture(t)
	got := scopeBins(hostCheckScope(settledReadiness("mcpsrv"), packs, progs, "tool", "tool"))
	if !got["tool"] || got["mcpsrv"] {
		t.Errorf("want tool in scope and mcpsrv excluded, got %v", got)
	}
}

func TestHostCheckScopeExcludesCmd0GivenAsAPath(t *testing.T) {
	packs, progs := hostCheckScopeFixture(t)
	// The base name is the program's own; the raw cmd[0] is a path, a user's own copy (HP-DIR4),
	// so the bare floor program is not checked. The MCP server is still projected.
	got := scopeBins(hostCheckScope(hostReadiness{settled: map[string]bool{}}, packs, progs, "tool", "/opt/bin/tool"))
	if got["tool"] {
		t.Errorf("a path-form cmd[0] put its floor program in the check scope: %v", got)
	}
	if !got["mcpsrv"] {
		t.Errorf("the projected MCP server is missing for a path-form launch: %v", got)
	}
}
