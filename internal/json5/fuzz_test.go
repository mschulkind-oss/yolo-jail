package json5

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// FuzzDecode checks that Decode never PANICS on arbitrary input (a crash is a
// bug; a returned error is fine) and that whatever it accepts survives a round trip:
// the value re-encodes to compact JSON that decodes back to the same value. Keep -fuzztime SMALL in CI (this is a
// robustness guard, not an exhaustive search) — the parity test is the real
// correctness gate. Run: `go test -run x -fuzz FuzzDecode -fuzztime=20s`.
func FuzzDecode(f *testing.F) {
	seeds := []string{
		`{}`, `[]`, `{"a":1}`, `// c\n{}`, `{a:1,}`, `{'s':'q'}`, `0xff`,
		`.5`, `5.`, `Infinity`, `NaN`, `"😀"`, `{`, `[1 2]`, ``,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Decode panicked on %q: %v", data, r)
			}
		}()
		v, err := Decode(data)
		if err != nil {
			return
		}
		enc, err := jsonx.DumpsCompact(v)
		if err != nil {
			return // a value JSON cannot spell (NaN, Infinity) has no round trip to check
		}
		v2, err := Decode([]byte(enc))
		if err != nil {
			t.Fatalf("Decode(%q) re-encoded to %q, which no longer decodes: %v", data, enc, err)
		}
		enc2, err := jsonx.DumpsCompact(v2)
		if err != nil || enc2 != enc {
			t.Fatalf("round trip of %q changed the value: %q then %q (err %v)", data, enc, enc2, err)
		}
	})
}
