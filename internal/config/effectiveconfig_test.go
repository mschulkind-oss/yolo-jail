package config

import (
	"os"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// effectiveTestMap decodes a JSON object literal into the ordered map the record code takes.
func effectiveTestMap(t *testing.T, src string) *jsonx.OrderedMap {
	t.Helper()
	v, err := jsonx.Decode([]byte(src))
	if err != nil {
		t.Fatalf("decode %s: %v", src, err)
	}
	m, ok := v.(*jsonx.OrderedMap)
	if !ok {
		t.Fatalf("%s is not an object", src)
	}
	return m
}

func effectiveTestSnapshot(t *testing.T, m *jsonx.OrderedMap) string {
	t.Helper()
	s, err := SnapshotJSON(m)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return s
}

// isolateEffectiveStorage points the host's global storage at a fresh directory for one test.
func isolateEffectiveStorage(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
}

func TestEffectiveConfigRecordRoundTripsOnlyWithItsToken(t *testing.T) {
	isolateEffectiveStorage(t)
	ws := effectiveTestMap(t, `{"agents_md_extra":"workspace text"}`)
	mg := effectiveTestMap(t, `{"agents_md_extra":"workspace text","limits":{"memory":"2g"}}`)
	const cname = "jail-a"
	if err := WriteEffectiveConfigRecord(cname, "tok-1", ws, mg); err != nil {
		t.Fatalf("write: %v", err)
	}
	gotWS, gotMG, ok := ReadEffectiveConfigRecord(cname, "tok-1")
	if !ok {
		t.Fatal("the matching token must read the record")
	}
	if effectiveTestSnapshot(t, gotWS) != effectiveTestSnapshot(t, ws) {
		t.Errorf("workspace map did not round-trip: %s", effectiveTestSnapshot(t, gotWS))
	}
	if effectiveTestSnapshot(t, gotMG) != effectiveTestSnapshot(t, mg) {
		t.Errorf("merged map did not round-trip: %s", effectiveTestSnapshot(t, gotMG))
	}
	if _, _, ok := ReadEffectiveConfigRecord(cname, "tok-2"); ok {
		t.Error("another token must not read the record")
	}
	if _, _, ok := ReadEffectiveConfigRecord(cname, ""); ok {
		t.Error("an empty token must not read the record")
	}
	if _, _, ok := ReadEffectiveConfigRecord("jail-b", "tok-1"); ok {
		t.Error("a record of another jail must not be read")
	}
}

func TestEffectiveConfigRecordIsPrivate(t *testing.T) {
	isolateEffectiveStorage(t)
	if err := WriteEffectiveConfigRecord("jail-a", "tok", effectiveTestMap(t, `{}`), effectiveTestMap(t, `{}`)); err != nil {
		t.Fatalf("write: %v", err)
	}
	info, err := os.Stat(EffectiveConfigRecordPath("jail-a"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("record mode = %v, want 0600", info.Mode().Perm())
	}
	dir, err := os.Stat(strings.TrimSuffix(EffectiveConfigRecordPath("jail-a"), "/record.json"))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0o700 {
		t.Errorf("record directory mode = %v, want 0700", dir.Mode().Perm())
	}
}

func TestFoldEffectiveConfigKeyWithoutATrustedRecordWritesNothing(t *testing.T) {
	isolateEffectiveStorage(t)
	cur := effectiveTestMap(t, `{"agents_md_extra":"new"}`)
	folded, err := FoldEffectiveConfigKey("jail-a", "tok", "agents_md_extra", cur, cur)
	if err != nil {
		t.Fatalf("a jail with no record is not an error: %v", err)
	}
	if folded {
		t.Error("nothing is folded without a trusted record")
	}
	if _, err := os.Stat(EffectiveConfigRecordPath("jail-a")); !os.IsNotExist(err) {
		t.Errorf("a fold must not create a record, stat err = %v", err)
	}
}

func TestFoldEffectiveConfigKeyWithAnotherTokenLeavesTheRecordAlone(t *testing.T) {
	isolateEffectiveStorage(t)
	const cname = "jail-a"
	orig := effectiveTestMap(t, `{"agents_md_extra":"old"}`)
	if err := WriteEffectiveConfigRecord(cname, "tok-1", orig, orig); err != nil {
		t.Fatal(err)
	}
	cur := effectiveTestMap(t, `{"agents_md_extra":"new"}`)
	folded, err := FoldEffectiveConfigKey(cname, "tok-2", "agents_md_extra", cur, cur)
	if err != nil || folded {
		t.Fatalf("a wrong token must fold nothing: folded=%v err=%v", folded, err)
	}
	ws, mg, ok := ReadEffectiveConfigRecord(cname, "tok-1")
	if !ok || effectiveTestSnapshot(t, ws) != effectiveTestSnapshot(t, orig) || effectiveTestSnapshot(t, mg) != effectiveTestSnapshot(t, orig) {
		t.Error("the record changed under a wrong token")
	}
}

func TestFoldEffectiveConfigKeyTakesWorkspaceAndMergedValues(t *testing.T) {
	isolateEffectiveStorage(t)
	const cname = "jail-a"
	// The user config contributes limits; the workspace config contributes the briefing text.
	launchWS := effectiveTestMap(t, `{"agents_md_extra":"old"}`)
	launchMG := effectiveTestMap(t, `{"agents_md_extra":"old","limits":{"memory":"2g"}}`)
	if err := WriteEffectiveConfigRecord(cname, "tok", launchWS, launchMG); err != nil {
		t.Fatal(err)
	}
	// Applying agents_md_extra: the workspace value is the apply's current config; the merged value
	// is the gate's composed config, which still carries the user's limits.
	curWS := effectiveTestMap(t, `{"agents_md_extra":"new"}`)
	gateMG := effectiveTestMap(t, `{"agents_md_extra":"new","limits":{"memory":"2g"}}`)
	folded, err := FoldEffectiveConfigKey(cname, "tok", "agents_md_extra", curWS, gateMG)
	if err != nil || !folded {
		t.Fatalf("fold: folded=%v err=%v", folded, err)
	}
	ws, mg, ok := ReadEffectiveConfigRecord(cname, "tok")
	if !ok {
		t.Fatal("the record must still read after a fold")
	}
	if got := effectiveTestSnapshot(t, ws); got != effectiveTestSnapshot(t, curWS) {
		t.Errorf("workspace map = %s, want the applied workspace value", got)
	}
	if got, want := effectiveTestSnapshot(t, mg), effectiveTestSnapshot(t, gateMG); got != want {
		t.Errorf("merged map = %s, want the gate's merged value %s", got, want)
	}
}

func TestFoldEffectiveConfigKeyRemovesAPathTheConfigNoLongerHas(t *testing.T) {
	isolateEffectiveStorage(t)
	const cname = "jail-a"
	launch := effectiveTestMap(t, `{"agents_md_extra":"old","skill_imports":["x"]}`)
	if err := WriteEffectiveConfigRecord(cname, "tok", launch, launch); err != nil {
		t.Fatal(err)
	}
	cur := effectiveTestMap(t, `{}`)
	if folded, err := FoldEffectiveConfigKey(cname, "tok", "agents_md_extra", cur, cur); err != nil || !folded {
		t.Fatalf("fold: folded=%v err=%v", folded, err)
	}
	ws, mg, _ := ReadEffectiveConfigRecord(cname, "tok")
	for name, m := range map[string]*jsonx.OrderedMap{"workspace": ws, "merged": mg} {
		if _, present, _ := ConfigValueAtPath(m, "agents_md_extra"); present {
			t.Errorf("%s map still has agents_md_extra after removal: %s", name, effectiveTestSnapshot(t, m))
		}
		if _, present, _ := ConfigValueAtPath(m, "skill_imports"); !present {
			t.Errorf("%s map lost the sibling skill_imports", name)
		}
	}
}

func TestFoldEffectiveConfigKeyKeepsTheLaunchValueOfProviders(t *testing.T) {
	isolateEffectiveStorage(t)
	const cname = "jail-a"
	launchMG := effectiveTestMap(t, `{"providers":{"launch":true}}`)
	if err := WriteEffectiveConfigRecord(cname, "tok", effectiveTestMap(t, `{}`), launchMG); err != nil {
		t.Fatal(err)
	}
	cur := effectiveTestMap(t, `{"providers":{"changed":true}}`)
	if _, err := FoldEffectiveConfigKey(cname, "tok", "providers", cur, cur); err != nil {
		t.Fatal(err)
	}
	_, mg, _ := ReadEffectiveConfigRecord(cname, "tok")
	if got := effectiveTestSnapshot(t, mg); got != effectiveTestSnapshot(t, launchMG) {
		t.Errorf("merged providers = %s, want the launch value", got)
	}
}
