package packload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func producerLine(name string, reads ...packdecl.BriefingRead) packdecl.Contribution {
	return packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: name, Agents: []string{"pi"},
		Reads: packdecl.ContributionReads{Access: reads}}
}

func TestNewBriefingSessionPairing(t *testing.T) {
	decl := producerLine("finishing")

	t.Run("paired", func(t *testing.T) {
		p := addressedPack(t, "house", map[string]string{
			"derive.lua": `yolo.briefing("finishing", function(ctx) return "x" end)`}, decl)
		s, err := NewBriefingSession(p)
		if err != nil || s == nil {
			t.Fatalf("NewBriefingSession = %v, %v", s, err)
		}
		defer s.Close()
		if w := BriefingPairingWarnings(p, s); len(w) != 0 {
			t.Errorf("warnings = %v", w)
		}
		if got, err := s.Eval("finishing", luahook.BriefingCtx{}); err != nil || got != "x" {
			t.Errorf("Eval = %q, %v", got, err)
		}
	})
	t.Run("missing registration warns", func(t *testing.T) {
		for name, files := range map[string]map[string]string{
			"no derive.lua": nil, "empty derive.lua": {"derive.lua": "-- nothing\n"}} {
			p := addressedPack(t, "house", files, decl)
			s, err := NewBriefingSession(p)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			w := BriefingPairingWarnings(p, s)
			if s != nil {
				s.Close()
			}
			if len(w) != 1 || !strings.Contains(w[0], `"finishing" is declared`) {
				t.Errorf("%s: warnings = %v", name, w)
			}
		}
	})
	t.Run("surplus registration refuses, even with no declaration", func(t *testing.T) {
		p := addressedPack(t, "house", map[string]string{
			"derive.lua": `yolo.briefing("extra", function() return "" end)`}, decl)
		if _, err := NewBriefingSession(p); err == nil || !strings.Contains(err.Error(), `"extra"`) {
			t.Errorf("err = %v, want a surplus refusal naming extra", err)
		}
		bare := addressedPack(t, "house", map[string]string{
			"derive.lua": `yolo.briefing("extra", function() return "" end)`})
		if _, err := NewBriefingSession(bare); err == nil {
			t.Error("a registration in a pack declaring no producer was accepted")
		}
	})
	t.Run("duplicate registration is fatal", func(t *testing.T) {
		p := addressedPack(t, "house", map[string]string{
			"derive.lua": "yolo.briefing(\"finishing\", function() return \"\" end)\n" +
				"yolo.briefing(\"finishing\", function() return \"\" end)"}, decl)
		if _, err := NewBriefingSession(p); err == nil {
			t.Error("duplicate registration accepted")
		}
	})
	t.Run("unreadable script is an error, not a missing registration", func(t *testing.T) {
		p := addressedPack(t, "house", nil, decl)
		if err := os.Mkdir(filepath.Join(p.Root, "derive.lua"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := NewBriefingSession(p); err == nil || !strings.Contains(err.Error(), "reading derive.lua") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestBriefingCtxForExposesOnlyDeclaredReads(t *testing.T) {
	facts := map[string]luahook.BriefingAccess{
		"git": {Running: true}, "github": {Running: true}}
	c := producerLine("finishing", packdecl.BriefingRead{Access: "git"},
		packdecl.BriefingRead{Access: "gitlab", Optional: true})
	ctx, err := BriefingCtxFor(c, "jail", "pi", facts)
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := ctx.Access["github"]; leaked {
		t.Error("an undeclared source reached the producer ctx")
	}
	if !ctx.Access["git"].Running || ctx.Access["gitlab"].Running || ctx.Access["gitlab"].WhyNot == "" {
		t.Errorf("Access = %+v", ctx.Access)
	}
	if _, err := BriefingCtxFor(producerLine("x", packdecl.BriefingRead{Access: "nope"}), "jail", "", facts); err == nil {
		t.Error("a required read with no facts was accepted")
	}
}
