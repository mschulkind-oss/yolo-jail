package packload

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
)

// countEnvDerive swaps the Lua runner for one that counts calls and returns a fixed output, so a
// test observes exactly when the memo runs the producer.
func countEnvDerive(t *testing.T) *int {
	t.Helper()
	runs := 0
	prev := envDeriveRun
	envDeriveRun = func(script string, ctx *luahook.DeriveCtx) (map[string]any, error) {
		runs++
		return map[string]any{"script": script, "agent": ctx.Agent}, nil
	}
	t.Cleanup(func() { envDeriveRun = prev })
	return &runs
}

func TestMemoizedEnvDeriveHitsOnIdenticalInputs(t *testing.T) {
	runs := countEnvDerive(t)
	root := t.TempDir()
	ctx := &luahook.DeriveCtx{Agent: "claude", Env: true}

	first, err := memoizedEnvDerive(root, "return 1", ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := memoizedEnvDerive(root, "return 1", &luahook.DeriveCtx{Agent: "claude", Env: true})
	if err != nil {
		t.Fatal(err)
	}
	if *runs != 1 {
		t.Fatalf("identical inputs ran the producer %d times, want 1", *runs)
	}
	if first["script"] != second["script"] {
		t.Fatalf("hit returned %v, fresh run returned %v", second, first)
	}
}

func TestMemoizedEnvDeriveInvalidatesOnEachInput(t *testing.T) {
	runs := countEnvDerive(t)
	root := t.TempDir()
	base := &luahook.DeriveCtx{Agent: "claude", Env: true}
	if _, err := memoizedEnvDerive(root, "return 1", base); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		root, script string
		ctx          *luahook.DeriveCtx
	}{
		"script changed": {root, "return 2", base},
		"root changed":   {t.TempDir(), "return 1", base},
		"ctx changed":    {root, "return 1", &luahook.DeriveCtx{Agent: "codex", Env: true}},
	}
	for name, c := range cases {
		before := *runs
		if _, err := memoizedEnvDerive(c.root, c.script, c.ctx); err != nil {
			t.Fatal(err)
		}
		if *runs != before+1 {
			t.Errorf("%s: producer ran %d times after change, want one fresh run", name, *runs-before)
		}
	}
}

func TestMemoizedEnvDeriveRunsUncachedWithCallbacks(t *testing.T) {
	runs := countEnvDerive(t)
	root := t.TempDir()
	ctx := &luahook.DeriveCtx{Agent: "claude", Env: true, Warn: func(string) {}}
	for range 2 {
		if _, err := memoizedEnvDerive(root, "return 1", ctx); err != nil {
			t.Fatal(err)
		}
	}
	if *runs != 2 {
		t.Fatalf("a ctx with a callback ran the producer %d times, want 2 (never cached)", *runs)
	}
}

func TestMemoizedEnvDeriveHitsWithTablesAndInvalidatesOnTableChange(t *testing.T) {
	runs := countEnvDerive(t)
	root := t.TempDir()
	withTable := func(v string) *luahook.DeriveCtx {
		return &luahook.DeriveCtx{Agent: "claude", Env: true,
			Tables: map[string]map[string]any{"providers": {"anthropic": v}}}
	}
	if _, err := memoizedEnvDerive(root, "return 1", withTable("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := memoizedEnvDerive(root, "return 1", withTable("a")); err != nil {
		t.Fatal(err)
	}
	if *runs != 1 {
		t.Fatalf("equal tables ran the producer %d times, want 1", *runs)
	}
	if _, err := memoizedEnvDerive(root, "return 1", withTable("b")); err != nil {
		t.Fatal(err)
	}
	if *runs != 2 {
		t.Fatalf("changed table ran the producer %d times total, want 2", *runs)
	}
}
