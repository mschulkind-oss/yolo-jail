package entrypoint

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func devOverrideRecordJSON(t *testing.T, rec DevOverrideRecord) []byte {
	t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func validDevOverrideRecord() DevOverrideRecord {
	return DevOverrideRecord{
		Version:   1,
		Bin:       "pi-native-tui",
		OwnerPack: "matt-pi",
		Target:    "/workspace/target/release/pi-native-tui",
		SetAt:     "2026-12-24T17:00:00Z",
	}
}

func TestDevOverrideDirIsPerSetupStateNotCache(t *testing.T) {
	got := DevOverrideDir("/home/agent")
	want := "/home/agent/.local/state/yolo/dev-overrides"
	if got != want {
		t.Fatalf("DevOverrideDir = %q, want %q", got, want)
	}
	if strings.Contains(got, ".cache") {
		t.Fatalf("DevOverrideDir %q must never be under ~/.cache", got)
	}
}

func TestParseDevOverrideRecordAcceptsVersion1Record(t *testing.T) {
	got, err := ParseDevOverrideRecord(devOverrideRecordJSON(t, validDevOverrideRecord()), "pi-native-tui")
	if err != nil {
		t.Fatalf("valid record rejected: %v", err)
	}
	if !reflect.DeepEqual(got, validDevOverrideRecord()) {
		t.Fatalf("parsed record = %+v, want %+v", got, validDevOverrideRecord())
	}
}

func TestParseDevOverrideRecordRejectsSchemaViolations(t *testing.T) {
	mutate := func(f func(*DevOverrideRecord)) []byte {
		rec := validDevOverrideRecord()
		f(&rec)
		return devOverrideRecordJSON(t, rec)
	}
	cases := []struct {
		name    string
		data    []byte
		bin     string
		errText string
	}{
		{"oversized", []byte(`{"version":1,"pad":"` + strings.Repeat("x", devOverrideMaxRecordBytes) + `"}`), "pi-native-tui", "over the"},
		{"invalid json", []byte(`{"version":`), "pi-native-tui", "invalid JSON"},
		{"trailing data", append(devOverrideRecordJSON(t, validDevOverrideRecord()), []byte(` {}`)...), "pi-native-tui", "trailing data"},
		{"unknown field", []byte(`{"version":1,"bin":"pi-native-tui","owner_pack":"matt-pi","target":"/x/y","set_at":"t","extra":1}`), "pi-native-tui", "invalid JSON"},
		{"missing version", []byte(`{"bin":"pi-native-tui","owner_pack":"matt-pi","target":"/x/y","set_at":"t"}`), "pi-native-tui", "version must be 1"},
		{"version 2", mutate(func(r *DevOverrideRecord) { r.Version = 2 }), "pi-native-tui", "version must be 1"},
		{"invalid bin", mutate(func(r *DevOverrideRecord) { r.Bin = "a/b" }), "a/b", "not a valid binary name"},
		{"bin mismatch", mutate(func(r *DevOverrideRecord) { r.Bin = "other" }), "pi-native-tui", "does not match"},
		{"empty owner pack", mutate(func(r *DevOverrideRecord) { r.OwnerPack = "" }), "pi-native-tui", "owner_pack is empty"},
		{"relative target", mutate(func(r *DevOverrideRecord) { r.Target = "target/release/pi-native-tui" }), "pi-native-tui", "clean absolute path"},
		{"unclean target", mutate(func(r *DevOverrideRecord) { r.Target = "/workspace/../etc/pi" }), "pi-native-tui", "clean absolute path"},
		{"empty set_at", mutate(func(r *DevOverrideRecord) { r.SetAt = "" }), "pi-native-tui", "set_at is empty"},
		{"null document", []byte(`null`), "pi-native-tui", "version must be 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDevOverrideRecord(tc.data, tc.bin)
			if err == nil {
				t.Fatal("record accepted, want rejection")
			}
			if !strings.Contains(err.Error(), tc.errText) {
				t.Fatalf("error %q does not mention %q", err, tc.errText)
			}
		})
	}
}

func TestValidateDevOverrideTarget(t *testing.T) {
	dir := t.TempDir()
	exec := filepath.Join(dir, "pi-native-tui")
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(exec, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	statOf := func(p string) (fs.FileInfo, error) { return os.Stat(p) }
	execInfo, execErr := statOf(exec)
	plainInfo, plainErr := statOf(plain)
	dirInfo, dirErr := statOf(dir)
	missingInfo, missingErr := statOf(filepath.Join(dir, "gone"))
	generated := "/home/agent/.yolo/bin"

	cases := []struct {
		name     string
		target   string
		resolved string
		info     fs.FileInfo
		statErr  error
		wantErr  string
	}{
		{"workspace build artifact", exec, "", execInfo, execErr, ""},
		{"home install path under PRODUCES", "/home/agent/.local/bin/pi-native-tui", "", execInfo, execErr, ""},
		{"inside generated bin dir", generated + "/launch/pi-native-tui", "", execInfo, execErr, "inside"},
		{"generated bin dir itself", generated, "", dirInfo, dirErr, "inside"},
		{"sibling with shared prefix is not inside", "/home/agent/.yolo/bin-other/pi", "", execInfo, execErr, ""},
		{"symlink resolving into generated bin dir", "/home/agent/.local/bin/pi", generated + "/launch/pi", execInfo, execErr, "resolves to"},
		{"missing target", filepath.Join(dir, "gone"), "", missingInfo, missingErr, "gone"},
		{"directory", dir, "", dirInfo, dirErr, "is a directory"},
		{"not executable", plain, "", plainInfo, plainErr, "not executable"},
		{"nil info without error", exec, "", nil, nil, "no file information"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateDevOverrideTarget(tc.target, generated, tc.resolved, tc.info, tc.statErr)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("valid target rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want one mentioning %q", err, tc.wantErr)
			}
		})
	}
	if err := ValidateDevOverrideTarget(exec, "", "", execInfo, execErr); err == nil {
		t.Fatal("empty generated bin dir accepted, want refusal")
	}
}

func devOverrideEntry(t *testing.T, file string, rec DevOverrideRecord) DevOverrideDiskEntry {
	t.Helper()
	return DevOverrideDiskEntry{File: file, Data: devOverrideRecordJSON(t, rec)}
}

func TestPlanDevOverrideReconcileKeepsPrunesAndFlagsCorrupt(t *testing.T) {
	keep := validDevOverrideRecord()
	pruneGone := DevOverrideRecord{Version: 1, Bin: "gone-tool", OwnerPack: "old-pack", Target: "/w/gone", SetAt: "t"}
	swapped := DevOverrideRecord{Version: 1, Bin: "swap-tool", OwnerPack: "pack-a", Target: "/w/swap", SetAt: "t"}
	entries := []DevOverrideDiskEntry{
		devOverrideEntry(t, "swap-tool.json", swapped),
		devOverrideEntry(t, "pi-native-tui.json", keep),
		devOverrideEntry(t, "gone-tool.json", pruneGone),
		{File: "linked.json", ReadErr: errors.New("linked.json is a symlink")},
		{File: "garbage.json", Data: []byte("{not json")},
		{File: "stray.txt", Data: []byte("x")},
	}
	eligible := map[string]string{"pi-native-tui": "matt-pi", "swap-tool": "pack-b"}

	plan := PlanDevOverrideReconcile(entries, eligible)

	if len(plan.Keep) != 1 || plan.Keep[0].Bin != "pi-native-tui" {
		t.Fatalf("Keep = %+v, want only pi-native-tui", plan.Keep)
	}
	wantPrune := []DevOverridePrune{
		{Bin: "gone-tool", OwnerPack: "old-pack", Reason: DevOverridePruneNotEligible},
		{Bin: "swap-tool", OwnerPack: "pack-a", NewOwnerPack: "pack-b", Reason: DevOverridePruneOwnerChanged},
	}
	if !reflect.DeepEqual(plan.Prune, wantPrune) {
		t.Fatalf("Prune = %+v, want %+v", plan.Prune, wantPrune)
	}
	gotCorrupt := []string{}
	for _, c := range plan.Corrupt {
		gotCorrupt = append(gotCorrupt, c.File)
	}
	if want := []string{"garbage.json", "linked.json", "stray.txt"}; !reflect.DeepEqual(gotCorrupt, want) {
		t.Fatalf("Corrupt files = %v, want %v (sorted, never scheduled for deletion)", gotCorrupt, want)
	}
}

func TestPlanDevOverrideReconcileIsOrderIndependent(t *testing.T) {
	a := devOverrideEntry(t, "a-tool.json", DevOverrideRecord{Version: 1, Bin: "a-tool", OwnerPack: "p", Target: "/w/a", SetAt: "t"})
	b := devOverrideEntry(t, "b-tool.json", DevOverrideRecord{Version: 1, Bin: "b-tool", OwnerPack: "p", Target: "/w/b", SetAt: "t"})
	eligible := map[string]string{"a-tool": "p", "b-tool": "p"}
	first := PlanDevOverrideReconcile([]DevOverrideDiskEntry{a, b}, eligible)
	second := PlanDevOverrideReconcile([]DevOverrideDiskEntry{b, a}, eligible)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("plan depends on input order:\n%+v\n%+v", first, second)
	}
}

func TestPlanDevOverrideStatusClassifiesHealth(t *testing.T) {
	rec := func(bin, owner, target string) DevOverrideRecord {
		return DevOverrideRecord{Version: 1, Bin: bin, OwnerPack: owner, Target: target, SetAt: "t"}
	}
	entries := []DevOverrideDiskEntry{
		{File: "a-corrupt.json", Data: []byte("{")},
		{File: "b-mismatch.json", Data: devOverrideRecordJSON(t, rec("b-mismatch", "old", "/w/b"))},
		{File: "c-live.json", Data: devOverrideRecordJSON(t, rec("c-live", "p", "/w/c"))},
		{File: "d-stale.json", Data: devOverrideRecordJSON(t, rec("d-stale", "p", "/w/d"))},
		{File: "e-ok.json", Data: devOverrideRecordJSON(t, rec("e-ok", "p", "/w/e"))},
	}
	eligible := map[string]string{"b-mismatch": "new", "c-live": "p", "d-stale": "p", "e-ok": "p"}
	live := map[string]bool{"c-live": true}
	checks := map[string]TargetCheck{
		"c-live":  {},
		"d-stale": {Err: errors.New("target /w/d: no such file")},
		"e-ok":    {},
	}

	rows := PlanDevOverrideStatus(entries, eligible, live, checks)

	want := []struct {
		file   string
		health DevOverrideHealth
	}{
		{"a-corrupt.json", DevOverrideHealthCorrupt},
		{"b-mismatch.json", DevOverrideHealthOwnerMismatch},
		{"c-live.json", DevOverrideHealthShadowedByLive},
		{"d-stale.json", DevOverrideHealthStale},
		{"e-ok.json", DevOverrideHealthOK},
	}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d: %+v", len(rows), len(want), rows)
	}
	for i, w := range want {
		if rows[i].File != w.file || rows[i].Health != w.health {
			t.Fatalf("row %d = {%s %s}, want {%s %s}", i, rows[i].File, rows[i].Health, w.file, w.health)
		}
	}
	if rows[0].Bin != "a-corrupt" {
		t.Fatalf("corrupt row bin = %q, want the file stem", rows[0].Bin)
	}
	if rows[3].Detail != "target /w/d: no such file" {
		t.Fatalf("stale detail = %q", rows[3].Detail)
	}
}

func TestPlanDevOverrideStatusReportsRemovedProgramAsOwnerMismatch(t *testing.T) {
	entries := []DevOverrideDiskEntry{
		{File: "gone.json", Data: devOverrideRecordJSON(t, DevOverrideRecord{Version: 1, Bin: "gone", OwnerPack: "p", Target: "/w/g", SetAt: "t"})},
	}
	rows := PlanDevOverrideStatus(entries, map[string]string{}, nil, nil)
	if len(rows) != 1 || rows[0].Health != DevOverrideHealthOwnerMismatch {
		t.Fatalf("rows = %+v, want one owner-mismatch row", rows)
	}
}

// FuzzParseDevOverrideRecord checks that an accepted record always satisfies the schema, so a
// later caller never has to recheck it.
func FuzzParseDevOverrideRecord(f *testing.F) {
	valid := []byte(`{"version":1,"bin":"pi-native-tui","owner_pack":"matt-pi","target":"/workspace/target/release/pi-native-tui","set_at":"2026-12-24T17:00:00Z"}`)
	f.Add(valid, "pi-native-tui")
	f.Add([]byte(`{"version":2,"bin":"pi-native-tui","owner_pack":"matt-pi","target":"/x/y","set_at":"t"}`), "pi-native-tui")
	f.Add(valid, "other")
	f.Add([]byte(`{"version":1,"bin":"pi-native-tui","target":"/x/y","set_at":"t"}`), "pi-native-tui")
	f.Add([]byte(`{"version":1,"bin":"pi-native-tui","owner_pack":"matt-pi","target":"relative/pi","set_at":"t"}`), "pi-native-tui")
	f.Add([]byte("{\x00garbage"), "pi-native-tui")
	f.Fuzz(func(t *testing.T, data []byte, bin string) {
		rec, err := ParseDevOverrideRecord(data, bin)
		if err != nil {
			return
		}
		if len(data) > devOverrideMaxRecordBytes {
			t.Fatalf("accepted %d-byte record over the cap", len(data))
		}
		if rec.Version != 1 || rec.Bin != bin || rec.OwnerPack == "" || rec.SetAt == "" {
			t.Fatalf("accepted record violates schema: %+v", rec)
		}
		if !filepath.IsAbs(rec.Target) || rec.Target != filepath.Clean(rec.Target) {
			t.Fatalf("accepted non-clean target %q", rec.Target)
		}
	})
}
