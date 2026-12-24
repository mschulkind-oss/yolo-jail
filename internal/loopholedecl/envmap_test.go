package loopholedecl

import "testing"

func TestNilEnvMapAccessorsAreSafe(t *testing.T) {
	var m *EnvMap
	if got := m.Keys(); got != nil {
		t.Fatalf("nil.Keys() = %v, want nil", got)
	}
	if got := m.Len(); got != 0 {
		t.Fatalf("nil.Len() = %d, want 0", got)
	}
	if v, ok := m.Get("K"); ok || v != "" {
		t.Fatalf("nil.Get(K) = (%q, %v), want (\"\", false)", v, ok)
	}
	cloned := m.Clone()
	if cloned == nil || cloned.Len() != 0 {
		t.Fatalf("nil.Clone() = %v, want empty non-nil EnvMap", cloned)
	}
	other := NewEnvMap()
	other.Set("A", "1")
	merged := m.MergedWith(other)
	if v, ok := merged.Get("A"); !ok || v != "1" {
		t.Fatalf("nil.MergedWith(other).Get(A) = (%q, %v), want (\"1\", true)", v, ok)
	}
}
