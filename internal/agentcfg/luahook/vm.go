package luahook

import (
	"fmt"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// GopherLuaVM is the gopher-lua-backed VM every derive.lua runs on
// (docs/reference/pack-system.md §7). It is a pure-Go, cgo-free Lua 5.1 VM
// locked down to the sandbox contract in sandbox.go:
//
//   - a FRESH *lua.LState per run (no shared mutable state between scripts —
//     determinism);
//   - the sandbox is built by allowlist-subtraction: only the safe base subset
//   - string/table/math libs are opened, then every name in ForbiddenGlobals
//     (plus the fenv/module escape hatches) is deleted, so os/io/require/
//     package/load*/dofile/collectgarbage are simply absent;
//   - any Lua error — a compile error, a runtime error, a stripped-global call,
//     or the instruction-budget timeout that catches an infinite loop —
//     surfaces as a non-nil Go error carrying file/line/message (fail-closed).
//
// Its methods are Derive and DeriveRegistrations (derive.go). This file holds
// what they are built out of: the type, the timeout, the sandbox construction,
// and the error wrapper.
type GopherLuaVM struct {
	// Timeout bounds a single run so an infinite loop (`while true do end`)
	// surfaces as a Go error instead of hanging the render. Zero means
	// DefaultTimeout. gopher-lua checks the context between VM instructions
	// (mainLoopWithContext), so a tight pure-Lua loop is interrupted.
	Timeout time.Duration
}

// DefaultTimeout is the per-run wall-clock budget when GopherLuaVM.Timeout is
// zero. A derive is expected to finish in microseconds; a multi-second budget
// only exists to convert a runaway loop into a loud error.
const DefaultTimeout = 5 * time.Second

// extraStrippedGlobals are names not in ForbiddenGlobals that the opened
// libraries still install and that could weaken the sandbox (function-environment
// manipulation, the module loader, the debug-ish proxy, the random-number
// generator). Removed alongside ForbiddenGlobals, so the two lists together are
// the whole subtraction.
//
// A DOTTED name is a field of an opened library's table rather than a global, and
// stripGlobal clears it in that table: `math` is opened whole for its
// deterministic functions, and `math.random` / `math.randomseed` are the two
// members of it that make a script's output vary between boots
// (docs/reference/pack-system.md#derive-determinism).
var extraStrippedGlobals = []string{
	"require", "module", // loadlib entries planted in _G by OpenBase
	"getfenv", "setfenv", // reassign a function's environment → escape
	"newproxy",   // hidden proxy/userdata builder
	"_printregs", // gopher-lua debug hook
	"print",      // side-effecting I/O; a pure producer has no console
	"dostring",   // belt-and-suspenders (not a stock name, but listed forbidden)
	// A derive must be a pure function of its context; gopher-lua's generator is
	// Go's process-seeded math/rand, so either call differs run to run.
	"math.random", "math.randomseed",
}

// stripGlobal removes one name from the sandbox environment: a plain name is
// cleared in _G, and a dotted "lib.field" name is cleared in that library's table.
// A dotted name whose library is not a table (not opened) has nothing to clear.
func stripGlobal(L *lua.LState, name string) {
	lib, field, dotted := strings.Cut(name, ".")
	if !dotted {
		L.SetGlobal(name, lua.LNil)
		return
	}
	if tbl, ok := L.GetGlobal(lib).(*lua.LTable); ok {
		tbl.RawSetString(field, lua.LNil)
	}
}

// openSandboxLibs opens only the safe libraries (base, string, table, math) and
// then strips every forbidden global, so the surface a script sees is what is
// left by subtraction. Base must load before the others (gopher-lua requires
// base/load first) and is where the dangerous names live, so it is opened then
// pruned.
func openSandboxLibs(L *lua.LState) error {
	// Order matters: base first. package/os/io/debug/coroutine/channel are
	// intentionally NOT opened.
	safeLibs := []struct {
		name string
		open lua.LGFunction
	}{
		{lua.BaseLibName, lua.OpenBase},
		{lua.TabLibName, lua.OpenTable},
		{lua.StringLibName, lua.OpenString},
		{lua.MathLibName, lua.OpenMath},
	}
	for _, lib := range safeLibs {
		L.Push(L.NewFunction(lib.open))
		L.Push(lua.LString(lib.name))
		if err := L.PCall(1, 0, nil); err != nil {
			return fmt.Errorf("pack script: opening sandbox lib %q: %w", lib.name, err)
		}
	}
	for _, name := range ForbiddenGlobals {
		L.SetGlobal(name, lua.LNil)
	}
	for _, name := range extraStrippedGlobals {
		stripGlobal(L, name)
	}
	stripPointerAddresses(L)
	return nil
}

// sandboxToString renders v like Lua's tostring, except that a table, function,
// userdata, thread or channel without a __tostring metamethod renders as its Lua
// type name alone: gopher-lua's own rendering embeds a Go pointer address, which
// differs run to run and would make a derive's output nondeterministic.
func sandboxToString(L *lua.LState, v lua.LValue) lua.LValue {
	switch v.Type() {
	case lua.LTTable, lua.LTFunction, lua.LTUserData, lua.LTThread, lua.LTChannel:
		if L.GetMetaField(v, "__tostring") == lua.LNil {
			return lua.LString(v.Type().String())
		}
	}
	return L.ToStringMeta(v)
}

// stripPointerAddresses replaces the global tostring and string.format so no Go
// pointer address reaches a script. string.format is replaced inside the string
// table, which is also the string metatable's __index, so ("..."):format(...) is
// covered too.
func stripPointerAddresses(L *lua.LState) {
	L.SetGlobal("tostring", L.NewFunction(func(L *lua.LState) int {
		L.Push(sandboxToString(L, L.CheckAny(1)))
		return 1
	}))
	strTbl, ok := L.GetGlobal(lua.StringLibName).(*lua.LTable)
	if !ok {
		return
	}
	orig, ok := strTbl.RawGetString("format").(*lua.LFunction)
	if !ok {
		return
	}
	strTbl.RawSetString("format", L.NewFunction(func(L *lua.LState) int {
		n := L.GetTop()
		args := make([]lua.LValue, n)
		for i := 1; i <= n; i++ {
			v := L.Get(i)
			switch v.Type() {
			case lua.LTTable, lua.LTFunction, lua.LTUserData, lua.LTThread, lua.LTChannel:
				v = sandboxToString(L, v)
			}
			args[i-1] = v
		}
		L.Push(orig)
		for _, a := range args {
			L.Push(a)
		}
		L.Call(n, 1)
		return 1
	}))
}

// wrapLuaErr converts a gopher-lua error into a Go error. A *lua.ApiError
// already carries the "<source>:<line>: <message>" string in its Object, which
// is what §3.4 requires (file/line/message); we surface it as-is so callers see
// the location. Other errors (context timeout wrapped as ApiError, plain Go
// errors) pass through unchanged.
func wrapLuaErr(err error) error {
	if err == nil {
		return nil
	}
	if apiErr, ok := err.(*lua.ApiError); ok {
		return fmt.Errorf("lua transform error: %s", apiErr.Object.String())
	}
	return fmt.Errorf("lua transform error: %w", err)
}
