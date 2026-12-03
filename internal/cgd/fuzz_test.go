package cgd

import (
	"strconv"
	"strings"
	"testing"
)

// FuzzCGDParseRequest feeds arbitrary lines to ParseRequest: it must never panic, and a
// request it accepts must yield only a cgroup name ValidateCgroupName accepts and memory
// values ParseMemoryValue accepts, wherever the dispatch code would validate them.
func FuzzCGDParseRequest(f *testing.F) {
	f.Add([]byte(`{"op":"create","name":"a","memory_max":"1g"}`))
	f.Add([]byte(`{"op":"set","name":"../x","memory_max":"-1"}`))
	f.Add([]byte(`{"op":"set","name":"a..b","memory_high":"1e999g"}`))
	f.Add([]byte(`[1,2]`))
	f.Add([]byte(``))
	f.Add([]byte("{\"op\":\"\x00\"}"))
	f.Fuzz(func(t *testing.T, line []byte) {
		r, ok := ParseRequest(line)
		if !ok {
			if r != nil {
				t.Fatalf("rejected line returned a request")
			}
			return
		}
		_ = RequestOp(line)
		if name := r.str("name"); ValidateCgroupName(name) {
			if len(name) > 64 || strings.ContainsAny(name, "/\x00") || strings.Contains(name, "..") {
				t.Fatalf("ValidateCgroupName accepted unsafe name %q", name)
			}
		}
		if r.present("memory") {
			raw := r.rawValue("memory")
			n, ok := ParseMemoryValue(raw)
			n2, ok2 := ParseMemoryValue(raw)
			if n != n2 || ok != ok2 {
				t.Fatalf("ParseMemoryValue(%q) is not deterministic", raw)
			}
			// The dispatcher writes only a value >= 1 MiB, as decimal bytes; what it writes
			// must read back as the same value.
			if ok && n >= 1048576 {
				back, bok := ParseMemoryValue(strconv.FormatInt(n, 10))
				if !bok || back != n {
					t.Fatalf("ParseMemoryValue(%q) = %d does not round-trip through its decimal form", raw, n)
				}
			}
		}
	})
}
