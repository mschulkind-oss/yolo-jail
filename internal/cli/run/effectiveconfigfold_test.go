package run

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// TestFoldAppliedFoldsTheEffectiveConfigRecordBeforeTheBaseline pins the apply call site (ZRL-D12):
// an applied key reaches the trusted record, and config-boot.json is still folded.
func TestFoldAppliedFoldsTheEffectiveConfigRecordBeforeTheBaseline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspace := t.TempDir()
	const cname = "jail-fold"
	const token = "tok-fold"
	boot := mapOf(t, `{"agents_md_extra":"old"}`)
	if _, err := config.WriteWorkspaceBootBaseline(workspace, "podman-self", boot); err != nil {
		t.Fatal(err)
	}
	launchMerged := mapOf(t, `{"agents_md_extra":"old","limits":{"memory":"2g"}}`)
	if err := config.WriteEffectiveConfigRecord(cname, token, boot, launchMerged); err != nil {
		t.Fatal(err)
	}
	current := mapOf(t, `{"agents_md_extra":"new"}`)
	gateMerged := mapOf(t, `{"agents_md_extra":"new","limits":{"memory":"2g"}}`)
	o := &Options{Workspace: workspace}
	folded := o.foldApplied(&applyRun{
		rt: "podman", cname: cname, mode: applyMode{running: true}, current: current, cfg: gateMerged,
		envLines: []string{config.EffectiveConfigTokenEnv + "=" + token},
	}, []applyChange{{kind: changeKey, key: "agents_md_extra", outcome: outcomeNextSession}})
	if len(folded) != 1 {
		t.Fatalf("foldApplied returned %d facts, want 1: %+v", len(folded), folded)
	}
	ws, mg, ok := config.ReadEffectiveConfigRecord(cname, token)
	if !ok {
		t.Fatal("the record must still be trusted after the fold")
	}
	if got, want := snapshotOf(t, ws), snapshotOf(t, current); got != want {
		t.Errorf("record workspace map = %s, want %s", got, want)
	}
	if got, want := snapshotOf(t, mg), snapshotOf(t, gateMerged); got != want {
		t.Errorf("record merged map = %s, want %s", got, want)
	}
	boot2, _, err := config.ReadWorkspaceBootBaseline(workspace, "podman-self")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := snapshotOf(t, boot2), snapshotOf(t, current); got != want {
		t.Errorf("config-boot.json = %s, want the applied workspace value %s", got, want)
	}
}

// TestFoldAppliedWithoutATrustedRecordFoldsOnlyTheBaseline keeps today's behavior for a jail with
// no record for this token: the apply folds config-boot.json and creates no record.
func TestFoldAppliedWithoutATrustedRecordFoldsOnlyTheBaseline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspace := t.TempDir()
	const cname = "jail-norecord"
	if _, err := config.WriteWorkspaceBootBaseline(workspace, "podman-self", mapOf(t, `{"agents_md_extra":"old"}`)); err != nil {
		t.Fatal(err)
	}
	current := mapOf(t, `{"agents_md_extra":"new"}`)
	o := &Options{Workspace: workspace}
	folded := o.foldApplied(&applyRun{
		rt: "podman", cname: cname, mode: applyMode{running: true}, current: current, cfg: current,
		envLines: []string{config.EffectiveConfigTokenEnv + "=tok-none"},
	}, []applyChange{{kind: changeKey, key: "agents_md_extra", outcome: outcomeNextSession}})
	if len(folded) != 1 {
		t.Fatalf("foldApplied returned %d facts, want 1 (the baseline still folds): %+v", len(folded), folded)
	}
	if _, _, ok := config.ReadEffectiveConfigRecord(cname, "tok-none"); ok {
		t.Error("a fold must not create a record for a jail with none")
	}
	boot2, _, err := config.ReadWorkspaceBootBaseline(workspace, "podman-self")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := snapshotOf(t, boot2), snapshotOf(t, current); got != want {
		t.Errorf("config-boot.json = %s, want %s", got, want)
	}
}

func snapshotOf(t *testing.T, m *jsonx.OrderedMap) string {
	t.Helper()
	s, err := config.SnapshotJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
