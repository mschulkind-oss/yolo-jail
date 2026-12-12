package luahook

// briefing.go is the narrow Lua evaluator for computed briefing producers
// (docs/design/computed-briefings.md §3.1–§3.2, §3.6). It is deliberately NOT a
// surface derive: its ctx is its own and holds only
//
//   - ctx.notch  — the notch the briefing's confinement header names,
//   - ctx.agent  — the destination's declared agent identity ("" for none),
//   - ctx.access — one entry per access source the producer's line DECLARED.
//
// One session serves one pack's derive.lua for one composition. The
// five-second budget (DefaultTimeout) covers the registration run AND every
// invocation: a producer cannot reset it per destination. A producer's return
// must be a Lua string of at most MaxBriefingBytes (empty is valid); a Lua
// error, a timeout, a non-string or an oversized return is an error the caller
// treats as fatal to its composition (OQ-CB3) — nothing partial is returned.
//
// The same derive.lua also carries yolo.derive / yolo.env / yolo.model_for
// registrations for the surface and env readers. This session runs the script
// to collect `yolo.briefing(name, fn)` registrations only; every other
// `yolo.<member>` is a tolerated no-op, so the three namespaces are
// independent (a briefing named "x" never collides with an env or derive
// registration). A duplicate `yolo.briefing(name, …)` is a Lua error: fatal.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// MaxBriefingBytes is the largest string a producer may return (OQ-CB3).
const MaxBriefingBytes = 64 * 1024

// BriefingRepo is what the broker will do on one repository identity.
type BriefingRepo struct {
	Read            bool
	PushNewBranches bool
	// PushBranches is the sorted working-set list: the branches a push may update.
	PushBranches []BriefingBranch
}

// BriefingBranch is one working-set branch; Why is "declared" or "created".
type BriefingBranch struct{ Name, Why string }

// BriefingAccess is one access source's table, mirroring the accepted
// ctx.access.<source> fields and nothing else.
type BriefingAccess struct {
	Running bool
	WhyNot  string
	Remotes map[string]string
	Repos   map[string]BriefingRepo
}

// BriefingCtx is the whole input of one producer invocation. Access holds exactly the
// sources the producer's line declared; reading any other name raises.
type BriefingCtx struct {
	Notch, Agent string
	Access       map[string]BriefingAccess
}

// BriefingSession is one pack's registered producers over one five-second budget.
type BriefingSession interface {
	// Registrations lists the producer names the script registered, sorted.
	Registrations() []string
	// Eval invokes one registered producer with a FRESH ctx and returns its string.
	Eval(name string, ctx BriefingCtx) (string, error)
	Close()
}

type briefingSession struct {
	L      *lua.LState
	cancel context.CancelFunc
	funcs  map[string]*lua.LFunction
}

// NewBriefingSession runs script's registrations in the sandbox and returns the
// session. It invokes no producer.
func (vm GopherLuaVM) NewBriefingSession(script string) (BriefingSession, error) {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	timeout := vm.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	goCtx, cancel := context.WithTimeout(context.Background(), timeout)
	L.SetContext(goCtx)
	s := &briefingSession{L: L, cancel: cancel, funcs: map[string]*lua.LFunction{}}

	if err := openSandboxLibs(L); err != nil {
		s.Close()
		return nil, err
	}
	yolo := L.NewTable()
	L.SetField(yolo, "briefing", L.NewFunction(func(L *lua.LState) int {
		name := L.CheckString(1)
		fn := L.CheckFunction(2)
		if _, dup := s.funcs[name]; dup {
			L.RaiseError("yolo.briefing(%q, …) is registered twice — a producer name registers once", name)
			return 0
		}
		s.funcs[name] = fn
		return 0
	}))
	// Every other yolo.<member> belongs to another reader of the same derive.lua:
	// tolerated as a no-op so a script written for the surface path still registers.
	guardUnknownAPI(L, yolo, func(string) {})
	L.SetGlobal("yolo", yolo)
	// The registration-time ctx is empty: destination and access exist only per call.
	L.SetGlobal("ctx", L.NewTable())

	if err := L.DoString(script); err != nil {
		s.Close()
		return nil, wrapBriefingErr(err)
	}
	return s, nil
}

func (s *briefingSession) Close() {
	s.cancel()
	s.L.Close()
}

func (s *briefingSession) Registrations() []string {
	out := make([]string, 0, len(s.funcs))
	for n := range s.funcs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (s *briefingSession) Eval(name string, ctx BriefingCtx) (string, error) {
	fn, ok := s.funcs[name]
	if !ok {
		return "", fmt.Errorf("briefing producer %q is not registered", name)
	}
	if err := s.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, s.buildCtx(ctx)); err != nil {
		return "", fmt.Errorf("briefing producer %q: %w", name, wrapBriefingErr(err))
	}
	ret := s.L.Get(-1)
	s.L.Pop(1)
	str, isStr := ret.(lua.LString)
	if !isStr {
		return "", fmt.Errorf("briefing producer %q returned %s, want a string", name, ret.Type())
	}
	if len(str) > MaxBriefingBytes {
		return "", fmt.Errorf("briefing producer %q returned %d bytes, over the %d-byte limit",
			name, len(str), MaxBriefingBytes)
	}
	return string(str), nil
}

func wrapBriefingErr(err error) error {
	if apiErr, ok := err.(*lua.ApiError); ok {
		return fmt.Errorf("lua error: %s", apiErr.Object.String())
	}
	return fmt.Errorf("lua error: %w", err)
}

// buildCtx makes a fresh table tree from Go values, so no invocation can see another's
// mutations: nothing in it is shared between calls.
func (s *briefingSession) buildCtx(c BriefingCtx) *lua.LTable {
	L := s.L
	t := L.NewTable()
	t.RawSetString("notch", lua.LString(c.Notch))
	t.RawSetString("agent", lua.LString(c.Agent))

	declared := make([]string, 0, len(c.Access))
	access := L.NewTable()
	for src, a := range c.Access {
		declared = append(declared, src)
		access.RawSetString(src, accessTable(L, a))
	}
	sort.Strings(declared)
	mt := L.NewTable()
	mt.RawSetString("__index", L.NewFunction(func(L *lua.LState) int {
		L.RaiseError("ctx.access.%s was not declared: add `access = %q` to this producer's `reads` in pack.toml "+
			"(declared: %s)", L.Get(2).String(), L.Get(2).String(), declaredList(declared))
		return 0
	}))
	mt.RawSetString("__metatable", lua.LString("locked"))
	L.SetMetatable(access, mt)
	t.RawSetString("access", access)
	return t
}

func declaredList(d []string) string {
	if len(d) == 0 {
		return "none"
	}
	return strings.Join(d, ", ")
}

func accessTable(L *lua.LState, a BriefingAccess) *lua.LTable {
	t := L.NewTable()
	t.RawSetString("running", lua.LBool(a.Running))
	t.RawSetString("why_not", lua.LString(a.WhyNot))
	remotes := L.NewTable()
	for k, v := range a.Remotes {
		remotes.RawSetString(k, lua.LString(v))
	}
	t.RawSetString("remotes", remotes)
	repos := L.NewTable()
	for id, r := range a.Repos {
		rt := L.NewTable()
		rt.RawSetString("read", lua.LBool(r.Read))
		rt.RawSetString("push_new_branches", lua.LBool(r.PushNewBranches))
		bl := L.NewTable()
		for _, b := range r.PushBranches {
			bt := L.NewTable()
			bt.RawSetString("name", lua.LString(b.Name))
			bt.RawSetString("why", lua.LString(b.Why))
			bl.Append(bt)
		}
		rt.RawSetString("push_branches", bl)
		repos.RawSetString(id, rt)
	}
	t.RawSetString("repos", repos)
	return t
}
