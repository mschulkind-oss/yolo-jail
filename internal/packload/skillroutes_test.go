package packload

// skillroutes_test.go pins the per-contribution skills route (SkillRoutes), the borrowed claims
// `yolo pack footprint` prints from it (BorrowedSkillClaims), and the declared label FootprintOf
// adds to a skills contribution that names its own destination (OQ-S4).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// routePack writes a pack directory holding its manifest and one skill tree per name in trees
// (<name>/<name>/SKILL.md, so a source directory named for its skill), loads it, and returns it.
func routePack(t *testing.T, name, manifest string, trees ...string) *Pack {
	t.Helper()
	dir := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "pack.json"), manifest)
	for _, tree := range trees {
		write(filepath.Join(dir, tree, tree, "SKILL.md"), "---\nname: "+tree+"\ndescription: d\n---\nbody\n")
	}
	p, problems := LoadDir(dir, name)
	if p == nil || len(problems) != 0 {
		t.Fatalf("loading pack %s: pack=%v problems=%v", name, p, problems)
	}
	return p
}

// agentRoutePack is a pack that is only an agent's destination: it declares `.<name>/skills` and
// the identity `name`, which is what an `agents` audience selects.
func agentRoutePack(t *testing.T, name string) *Pack {
	t.Helper()
	return routePack(t, name, `{"name":"`+name+`","contributes":[`+
		`{"kind":"skills","into":".`+name+`/skills","agent":"`+name+`"}]}`)
}

// TestSkillRoutesKeepEachContributionWithItsOwnDestination: a pack whose two contributions name
// two destinations routes each source to its own destination, and the pack-wide set is the union.
func TestSkillRoutesKeepEachContributionWithItsOwnDestination(t *testing.T) {
	multi := routePack(t, "multi", `{"name":"multi","contributes":[`+
		`{"kind":"skills","from":"a","into":".alpha/skills"},`+
		`{"kind":"skills","from":"b","into":".beta/skills"}]}`, "a", "b")
	r := SkillRoutes([]*Pack{multi})["multi"]

	if got := r.Rows; len(got) != 0 {
		t.Errorf("no registration rows expected, got %v", got)
	}
	if !equalDests(r.Dests, []string{".alpha/skills", ".beta/skills"}) {
		t.Errorf("pack-wide destinations = %v, want both", r.Dests)
	}
	for dir, want := range map[string][]string{"a": {".alpha/skills"}, "b": {".beta/skills"}} {
		found := false
		for key, dests := range r.Dirs {
			if filepath.Base(key) == dir {
				found = true
				if !equalDests(dests, want) {
					t.Errorf("source %s reaches %v, want %v", dir, dests, want)
				}
			}
		}
		if !found {
			t.Errorf("source %s has no route: %v", dir, r.Dirs)
		}
	}
	for _, d := range r.Deliveries {
		if !d.Declared {
			t.Errorf("explicit delivery %+v not marked declared", d)
		}
	}
}

// TestBorrowedSkillClaimsNameEveryBorrowedDestinationNotTheDeclaredOne: a contribution that
// omits `into` borrows every destination its audience admits, even one the same pack declares for
// its other contribution. The footprint must print that borrow, and must not print the declared one.
func TestBorrowedSkillClaimsNameEveryBorrowedDestinationNotTheDeclaredOne(t *testing.T) {
	multi := routePack(t, "multi", `{"name":"multi","contributes":[`+
		`{"kind":"skills","from":"a","into":".alpha/skills"},`+
		`{"kind":"skills","from":"b"}]}`, "a", "b")
	alpha := agentRoutePack(t, "alpha")
	beta := agentRoutePack(t, "beta")
	r := SkillRoutes([]*Pack{multi, alpha, beta})["multi"]

	claims := BorrowedSkillClaims("multi", r)
	var targets []string
	for _, c := range claims {
		targets = append(targets, c.Target)
	}
	if !equalDests(targets, []string{".alpha/skills", ".beta/skills"}) {
		t.Errorf("borrowed claims target %v, want the borrowed alpha and beta destinations", targets)
	}
	for _, c := range claims {
		if c.Pack != "multi" || c.Kind != packdecl.KindSkills {
			t.Errorf("claim %+v is not a multi skills claim", c)
		}
	}
}

// TestBorrowedSkillClaimsFollowTheAudienceNotBroadcast: an addressed contribution borrows only
// the destination its audience names.
func TestBorrowedSkillClaimsFollowTheAudienceNotBroadcast(t *testing.T) {
	content := routePack(t, "content", `{"name":"content","contributes":[`+
		`{"kind":"skills","from":"s","agents":["beta"]}]}`, "s")
	alpha := agentRoutePack(t, "alpha")
	beta := agentRoutePack(t, "beta")
	r := SkillRoutes([]*Pack{content, alpha, beta})["content"]

	claims := BorrowedSkillClaims("content", r)
	if len(claims) != 1 || claims[0].Target != ".beta/skills" {
		t.Fatalf("addressed-to-beta claims = %+v, want exactly .beta/skills", claims)
	}
}

// TestFootprintLabelsOnlyADeliveringDeclaration: a skills contribution that names its own `into`
// is labelled declared; an agent slot declares a destination and delivers nothing, so it is not.
func TestFootprintLabelsOnlyADeliveringDeclaration(t *testing.T) {
	declared := FootprintOf(pk("declared", &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindSkills, From: "skills", Into: ".x/skills"},
	}}))
	slot := FootprintOf(pk("slot", &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindSkills, Into: ".x/skills", Agent: "x"},
	}}))
	if !hasSkillDetail(declared, "declared: delivered only to this destination") {
		t.Errorf("an explicit `into` skills claim is not labelled declared: %+v", declared.Claims)
	}
	if hasSkillDetail(slot, "declared") {
		t.Errorf("an agent slot's skills claim is labelled declared, but it delivers nothing: %+v", slot.Claims)
	}
}

// equalDests reports whether two destination lists are identical, in order.
func equalDests(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// hasSkillDetail reports whether a footprint carries a skills claim whose detail contains want.
func hasSkillDetail(fp Footprint, want string) bool {
	for _, c := range fp.Claims {
		if c.Kind == packdecl.KindSkills && strings.Contains(c.Detail, want) {
			return true
		}
	}
	return false
}
