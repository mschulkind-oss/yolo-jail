package luahook

import (
	"strings"
	"testing"
	"time"
)

func newBriefing(t *testing.T, vm GopherLuaVM, script string) BriefingSession {
	t.Helper()
	s, err := vm.NewBriefingSession(script)
	if err != nil {
		t.Fatalf("NewBriefingSession: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

func evalErr(t *testing.T, script string, ctx BriefingCtx) error {
	t.Helper()
	s := newBriefing(t, GopherLuaVM{}, script)
	_, err := s.Eval("p", ctx)
	if err == nil {
		t.Fatal("Eval succeeded, want an error")
	}
	return err
}

func TestBriefingEvalSeesOnlyNotchAgentAndDeclaredAccess(t *testing.T) {
	s := newBriefing(t, GopherLuaVM{}, `yolo.briefing("p", function(ctx)
  local keys = {}
  for k in pairs(ctx) do keys[#keys+1] = k end
  table.sort(keys)
  return table.concat(keys, ",") .. "|" .. ctx.notch .. "|" .. ctx.agent .. "|" ..
    tostring(ctx.access.git.running) .. "|" .. tostring(ctx.access.git.repos["github.com/o/r"].push_branches[1].name) ..
    "|" .. tostring(ctx.access.git.future_field)
end)`)
	got, err := s.Eval("p", BriefingCtx{Notch: "jail", Agent: "pi", Access: map[string]BriefingAccess{
		"git": {Running: true, Repos: map[string]BriefingRepo{
			"github.com/o/r": {Read: true, PushBranches: []BriefingBranch{{Name: "main", Why: "declared"}}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "access,agent,notch|jail|pi|true|main|nil"; got != want {
		t.Errorf("got %q, want %q (absent additive field stays nil)", got, want)
	}
}

func TestBriefingUndeclaredAccessReadIsAnError(t *testing.T) {
	err := evalErr(t, `yolo.briefing("p", function(ctx) return tostring(ctx.access.github.running) end)`,
		BriefingCtx{Access: map[string]BriefingAccess{"git": {}}})
	if !strings.Contains(err.Error(), "ctx.access.github was not declared") || !strings.Contains(err.Error(), "git") {
		t.Errorf("err = %v, want it to name the undeclared source and the declared one", err)
	}
}

func TestBriefingSandboxStripsGlobalsAndRandomness(t *testing.T) {
	for _, body := range []string{`os.time()`, `io.open("/etc/passwd")`, `math.random()`, `require("x")`, `load("return 1")()`} {
		evalErr(t, `yolo.briefing("p", function(ctx) `+body+` return "" end)`, BriefingCtx{})
	}
}

func TestBriefingReturnMustBeStringUnder64KiB(t *testing.T) {
	for _, bad := range []string{"nil", "{}", "true", "7", `string.rep("a", 65537)`} {
		evalErr(t, `yolo.briefing("p", function(ctx) return `+bad+` end)`, BriefingCtx{})
	}
	for name, body := range map[string]string{"empty": `""`, "limit": `string.rep("a", 65536)`} {
		s := newBriefing(t, GopherLuaVM{}, `yolo.briefing("p", function(ctx) return `+body+` end)`)
		got, err := s.Eval("p", BriefingCtx{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name == "limit" && len(got) != MaxBriefingBytes {
			t.Errorf("limit: len = %d", len(got))
		}
	}
}

func TestBriefingDuplicateRegistrationIsFatal(t *testing.T) {
	_, err := GopherLuaVM{}.NewBriefingSession(`yolo.briefing("p", function() return "a" end)
yolo.briefing("p", function() return "b" end)`)
	if err == nil || !strings.Contains(err.Error(), "registered twice") {
		t.Fatalf("err = %v, want a duplicate-registration error", err)
	}
}

func TestBriefingNamespacesAreIndependentOfDeriveAndEnv(t *testing.T) {
	s := newBriefing(t, GopherLuaVM{}, `
yolo.derive("pi", "finishing", function(ctx) return {} end)
yolo.env("finishing", function(ctx) return {} end)
yolo.derive("pi", "finishing", function(ctx) return {} end)
yolo.briefing("finishing", function(ctx) return "x" end)`)
	if got := strings.Join(s.Registrations(), ","); got != "finishing" {
		t.Errorf("Registrations = %q", got)
	}
}

func TestDeriveReadersIgnoreBriefingRegistrations(t *testing.T) {
	script := `yolo.briefing("p", function() error("never run") end)
yolo.derive("pi", "settings", function(ctx) return {a = 1} end)`
	regs, err := GopherLuaVM{}.DeriveRegistrations(script)
	if err != nil || len(regs) != 1 {
		t.Fatalf("DeriveRegistrations = %v, %v", regs, err)
	}
	if _, err := runDerive(t, "pi", "settings", script, nil); err != nil {
		t.Errorf("strict derive refused a briefing registration: %v", err)
	}
}

func TestBriefingTimeoutAtRegistrationAndInvocation(t *testing.T) {
	// The budget is generous enough for a trivial registration to finish on a loaded machine.
	vm := GopherLuaVM{Timeout: 500 * time.Millisecond}
	if _, err := vm.NewBriefingSession(`while true do end`); err == nil {
		t.Error("registration loop did not time out")
	}
	s := newBriefing(t, vm, `yolo.briefing("p", function(ctx) while true do end end)`)
	if _, err := s.Eval("p", BriefingCtx{}); err == nil {
		t.Error("invocation loop did not time out")
	}
}

func TestBriefingBudgetIsSharedAcrossInvocations(t *testing.T) {
	// One session, one budget: once it is spent, a later (cheap) call fails too.
	vm := GopherLuaVM{Timeout: 100 * time.Millisecond}
	s := newBriefing(t, vm, `yolo.briefing("slow", function() while true do end end)
yolo.briefing("p", function() return "ok" end)`)
	if _, err := s.Eval("slow", BriefingCtx{}); err == nil {
		t.Fatal("slow producer did not time out")
	}
	if _, err := s.Eval("p", BriefingCtx{}); err == nil {
		t.Error("a later invocation reset the spent budget")
	}
}

func TestBriefingInputMutationDoesNotLeakAcrossDestinations(t *testing.T) {
	s := newBriefing(t, GopherLuaVM{}, `
local shared = {}
yolo.briefing("p", function(ctx)
  local seen = tostring(ctx.access.git.remotes.origin) .. tostring(ctx.mark) .. tostring(shared.n)
  ctx.access.git.remotes.origin = "mutated"
  ctx.mark = "dirty"
  ctx.access.git.repos.x = {}
  shared.n = "set"
  return seen .. "#" .. ctx.agent
end)`)
	in := func(agent string) BriefingCtx {
		return BriefingCtx{Agent: agent, Access: map[string]BriefingAccess{
			"git": {Remotes: map[string]string{"origin": "github.com/o/r"}},
		}}
	}
	first, err := s.Eval("p", in("claude"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Eval("p", in("pi"))
	if err != nil {
		t.Fatal(err)
	}
	// Input tables are fresh; only the script's OWN upvalue persists, which it declared itself.
	if first != "github.com/o/rnilnil#claude" || second != "github.com/o/rnilset#pi" {
		t.Errorf("first=%q second=%q: ctx mutations leaked between destinations", first, second)
	}
}

func TestBriefingEvalUnregisteredNameErrors(t *testing.T) {
	s := newBriefing(t, GopherLuaVM{}, ``)
	if _, err := s.Eval("nope", BriefingCtx{}); err == nil {
		t.Error("want an error for an unregistered producer")
	}
}

func TestBriefingLuaErrorIsFatal(t *testing.T) {
	err := evalErr(t, `yolo.briefing("p", function(ctx) error("boom") end)`, BriefingCtx{})
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}
}
