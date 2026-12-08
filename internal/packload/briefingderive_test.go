package packload

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestBriefingProducerTreatedAsContentWithoutPhysicalFileRead(t *testing.T) {
	prod := packdecl.Contribution{
		Kind:   packdecl.KindBriefing,
		Derive: "finishing",
		Reads:  packdecl.ContributionReads{Access: []packdecl.BriefingRead{{Access: "git", Optional: true}}},
		Agents: []string{"pi"},
	}
	p := addressedPack(t, "house", nil, prod)

	if !p.carriesFor(prod) {
		t.Fatal("carriesFor(producer) = false, want true without any physical file")
	}
	sources, problems := p.GovernedSources(packdecl.KindBriefing)
	if len(problems) != 0 {
		t.Fatalf("GovernedSources problems = %v", problems)
	}
	if len(sources) != 1 {
		t.Fatalf("GovernedSources = %+v, want 1 virtual source", sources)
	}
	s := sources[0]
	if !s.Virtual || s.Rel != "briefing/finishing.md" || s.Abs != "" || s.Text != "" {
		t.Errorf("virtual source = %+v, want Virtual=true Rel=briefing/finishing.md Abs='' Text=''", s)
	}
	if !reflect.DeepEqual(s.By, prod) {
		t.Errorf("By = %+v, want %+v", s.By, prod)
	}

	forProd, forProbs := p.GovernedBriefingFor(prod)
	if len(forProbs) != 0 || !reflect.DeepEqual(forProd, sources) {
		t.Errorf("GovernedBriefingFor = (%+v, %v), want (%+v, nil)", forProd, forProbs, sources)
	}
}

func TestBriefingProducerRefusesPhysicalVirtualCollisions(t *testing.T) {
	for name, content := range map[string]string{
		"non-empty physical file": "Static prose.\n",
		"empty physical file":     "",
	} {
		t.Run(name, func(t *testing.T) {
			prod := packdecl.Contribution{
				Kind:   packdecl.KindBriefing,
				Derive: "finishing",
				Agents: []string{"pi"},
			}
			p := addressedPack(t, "house", map[string]string{
				"briefing/finishing.md": content,
				"briefing/other.md":     "Other prose.\n",
			}, prod)

			if p.carriesFor(prod) {
				t.Errorf("carriesFor(producer) = true on physical/virtual collision (%s), want false", name)
			}
			sources, problems := p.GovernedSources(packdecl.KindBriefing)
			if len(problems) != 1 || !strings.Contains(problems[0], "collides with physical") {
				t.Fatalf("GovernedSources problems = %v, want collision refusal", problems)
			}
			// Only the non-colliding remainder file should remain; the colliding file must not broadcast.
			if len(sources) != 1 || sources[0].Rel != "briefing/other.md" {
				t.Fatalf("GovernedSources = %+v, want only briefing/other.md", sources)
			}

			forProd, forProbs := p.GovernedBriefingFor(prod)
			if len(forProd) != 0 {
				t.Errorf("GovernedBriefingFor sources = %+v, want nil on collision", forProd)
			}
			if len(forProbs) != 1 || !strings.Contains(forProbs[0], "collides with physical") {
				t.Errorf("GovernedBriefingFor problems = %v, want collision refusal", forProbs)
			}
		})
	}
}

func TestBriefingProducerInterleavedPhysicalAndVirtualOrdering(t *testing.T) {
	p := addressedPack(t, "house", map[string]string{
		"briefing/a.md": "Alpha.\n",
		"briefing/z.md": "Zulu.\n",
	},
		packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: "middle", Agents: []string{"pi"}},
		packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: "finishing", Agents: []string{"claude"}},
		packdecl.Contribution{Kind: packdecl.KindBriefing, Agents: []string{"claude", "pi"}},
	)

	sources, problems := p.GovernedSources(packdecl.KindBriefing)
	if len(problems) != 0 {
		t.Fatalf("GovernedSources problems = %v", problems)
	}
	wantRels := []string{
		"briefing/a.md",
		"briefing/finishing.md",
		"briefing/middle.md",
		"briefing/z.md",
	}
	gotRels := make([]string, len(sources))
	gotVirtual := make([]bool, len(sources))
	for i, s := range sources {
		gotRels[i] = s.Rel
		gotVirtual[i] = s.Virtual
	}
	if !reflect.DeepEqual(gotRels, wantRels) {
		t.Fatalf("Rels = %v, want %v", gotRels, wantRels)
	}
	wantVirtual := []bool{false, true, true, false}
	if !reflect.DeepEqual(gotVirtual, wantVirtual) {
		t.Fatalf("Virtual = %v, want %v", gotVirtual, wantVirtual)
	}
	if sources[0].By.Derive != "" || sources[3].By.Derive != "" {
		t.Errorf("physical remainder sources got producer governor: %+v, %+v", sources[0].By, sources[3].By)
	}
	if sources[1].By.Derive != "finishing" || sources[2].By.Derive != "middle" {
		t.Errorf("virtual sources got wrong governors: %+v, %+v", sources[1].By, sources[2].By)
	}
}

func TestBriefingProducerSurvivesResolveDestinationsClones(t *testing.T) {
	claude := agentPack(t, "claude", packdecl.Contribution{
		Kind: packdecl.KindBriefing, Agent: "claude", Into: ".claude/CLAUDE.md",
	})
	pi := agentPack(t, "pi", packdecl.Contribution{
		Kind: packdecl.KindBriefing, Agent: "pi", Into: ".pi/agent/AGENTS.md",
	})
	prod := packdecl.Contribution{
		Kind:      packdecl.KindBriefing,
		Derive:    "finishing",
		Reads:     packdecl.ContributionReads{Access: []packdecl.BriefingRead{{Access: "git", Optional: true}}},
		Describes: []packdecl.Kind{packdecl.KindIntercept},
		Agents:    []string{"pi"},
	}
	rem := packdecl.Contribution{
		Kind:   packdecl.KindBriefing,
		Agents: []string{"claude", "pi"},
	}
	house := addressedPack(t, "house", map[string]string{
		"briefing/a.md": "Alpha.\n",
		"briefing/z.md": "Zulu.\n",
	},
		packdecl.Contribution{Kind: packdecl.KindIntercept, Bin: "gh", Forward: []string{"yolo", "gh-proxy"}},
		prod,
		rem,
	)

	wantSources, probs := house.GovernedSources(packdecl.KindBriefing)
	if len(probs) != 0 {
		t.Fatalf("original GovernedSources problems = %v", probs)
	}

	d := house.ResolveDestinations([]*Pack{claude, pi, house})
	if len(d.Orphaned) != 0 {
		t.Fatalf("Orphaned = %+v", d.Orphaned)
	}

	var inferredProd *packdecl.Contribution
	for i := range d.Inferred {
		if d.Inferred[i].Derive == "finishing" {
			inferredProd = &d.Inferred[i]
			break
		}
	}
	if inferredProd == nil {
		t.Fatalf("Inferred = %+v, missing cloned producer contribution", d.Inferred)
	}
	if inferredProd.Into != ".pi/agent/AGENTS.md" {
		t.Errorf("cloned producer Into = %q, want .pi/agent/AGENTS.md", inferredProd.Into)
	}
	if len(inferredProd.Agents) != 0 {
		t.Errorf("cloned producer Agents = %v, want cleared", inferredProd.Agents)
	}
	if !reflect.DeepEqual(inferredProd.Reads, prod.Reads) {
		t.Errorf("cloned producer Reads = %+v, want %+v", inferredProd.Reads, prod.Reads)
	}
	if !reflect.DeepEqual(inferredProd.Describes, prod.Describes) {
		t.Errorf("cloned producer Describes = %+v, want %+v", inferredProd.Describes, prod.Describes)
	}

	gotSources, gotProbs := d.Pack.GovernedSources(packdecl.KindBriefing)
	if len(gotProbs) != 0 || !reflect.DeepEqual(gotSources, wantSources) {
		t.Fatalf("clone GovernedSources = (%+v, %v), want (%+v, nil)", gotSources, gotProbs, wantSources)
	}

	matched, matchProbs := d.Pack.GovernedBriefingFor(*inferredProd)
	if len(matchProbs) != 0 || len(matched) != 1 || !matched[0].Virtual || !reflect.DeepEqual(matched[0].By, prod) {
		t.Fatalf("clone GovernedBriefingFor(inferredProd) = (%+v, %v), want virtual source with original governor %+v", matched, matchProbs, prod)
	}

	again := d.Pack.ResolveDestinations([]*Pack{claude, pi, d.Pack})
	gotSources2, _ := again.Pack.GovernedSources(packdecl.KindBriefing)
	if !reflect.DeepEqual(gotSources2, wantSources) {
		t.Errorf("second-clone GovernedSources = %+v, want %+v", gotSources2, wantSources)
	}
}

func TestBriefingProducerSelectedPackAudienceValidation(t *testing.T) {
	claude := agentPack(t, "claude", packdecl.Contribution{
		Kind: packdecl.KindBriefing, Agent: "claude", Into: ".claude/CLAUDE.md",
	})
	codex := agentPack(t, "codex", packdecl.Contribution{
		Kind: packdecl.KindBriefing, Agent: "codex", Into: ".codex/AGENTS.md",
	})
	house := addressedPack(t, "house", nil, packdecl.Contribution{
		Kind:   packdecl.KindBriefing,
		Derive: "finishing",
		Agents: []string{"claude", "codex"},
	})

	skips := AgentAudienceSkips([]*Pack{claude, house}, []*Pack{claude, codex, house})
	if len(skips) != 1 || skips[0].Agent != "codex" || skips[0].Kind != packdecl.KindBriefing {
		t.Fatalf("AgentAudienceSkips = %+v, want single skip for codex briefing", skips)
	}
	if none := AgentAudienceSkips([]*Pack{claude, codex, house}, []*Pack{claude, codex, house}); len(none) != 0 {
		t.Fatalf("AgentAudienceSkips with codex selected = %+v, want none", none)
	}

	// Also verify an empty directory on disk doesn't affect carriesFor when Root has no briefing/.
	if err := os.MkdirAll(filepath.Join(house.Root, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !house.carriesFor(house.Decl.Contributions()[0]) {
		t.Error("carriesFor(producer) = false with empty other/ dir, want true")
	}
}
