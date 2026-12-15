package main

import (
	"testing"
)

func TestBuildRequestNeverIncludesTargetingFields(t *testing.T) {
	req := buildRequest("probe", 0, 5000, 499, 10)
	for _, forbidden := range []string{"cgroup", "cgroup_path", "cgroup_id", "container", "container_name", "pid"} {
		if _, ok := req[forbidden]; ok {
			t.Fatalf("buildRequest included forbidden targeting key %q", forbidden)
		}
	}
	if req["op"] != "probe" || req["duration_ms"] != 5000 || req["freq"] != 499 || req["top"] != 10 {
		t.Fatalf("unexpected request: %#v", req)
	}
}

func TestRejectsForgedCgroupFlags(t *testing.T) {
	for _, args := range [][]string{
		{"metrics", "--cgroup-path", "/user.slice/other.scope"},
		{"probe", "--cgroup-id", "12345"},
		{"metrics", "--container", "other-jail"},
	} {
		if rc := runArgs(args); rc != 2 {
			t.Errorf("runArgs(%v) = %d, want 2 (usage refusal for forged targeting flag)", args, rc)
		}
	}
}
