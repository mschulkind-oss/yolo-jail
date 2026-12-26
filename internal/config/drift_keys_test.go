package config

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func decodeOrdered(t *testing.T, src string) *jsonx.OrderedMap {
	t.Helper()
	v, err := jsonx.Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := v.(*jsonx.OrderedMap)
	if !ok {
		t.Fatalf("%s is not an object", src)
	}
	return m
}

// DriftedTopLevelKeys names each top-level key whose canonical value differs, or that only one side
// sets, sorted. Key order and whitespace inside a value are not drift.
func TestDriftedTopLevelKeysAreSortedAndCanonical(t *testing.T) {
	base := decodeOrdered(t, `{"packs":["claude"],"network":{"mode":"bridge","a":1,"b":2},"gone":true}`)
	live := decodeOrdered(t, `{"packs":["claude","codex"],"network":{"b":2,"a":1,"mode":"bridge"},"new":1}`)
	got, err := DriftedTopLevelKeys(base, live)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "gone,new,packs" {
		t.Errorf("drifted keys = %v, want gone,new,packs (network reordered is not drift)", got)
	}
	same, err := DriftedTopLevelKeys(base, base)
	if err != nil || len(same) != 0 {
		t.Errorf("identical configs drifted: %v, %v", same, err)
	}
}
