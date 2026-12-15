package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestLaunchWritesCaptureBuildsRecordAndBriefingAlert(t *testing.T) {
	const (
		goodSHA  = "1111111111111111111111111111111111111111"
		newerSHA = "2222222222222222222222222222222222222222"
	)

	seedRecord := func(t *testing.T, packs []*packload.Pack, withFailure bool) {
		t.Helper()
		trees := packload.PatchedTrees(packs)
		if len(trees) != 1 {
			t.Fatalf("PatchedTrees len=%d, want 1", len(trees))
		}
		f := trees[0]
		patchPath := filepath.Join(f.Root, f.Patches, "0001-x.patch")
		patchBody := "From 0000000000000000000000000000000000000000 Mon Sep 17 00:00:00 2001\n" +
			"From: Test <t@example.com>\nSubject: [PATCH] x\n\n---\ndiff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1,2 @@\n x\n+y\n--\n2.45.0\n\nbase-commit: 0123456789abcdef0123456789abcdef01234567\n"
		if err := os.WriteFile(patchPath, []byte(patchBody), 0o644); err != nil {
			t.Fatalf("write patch: %v", err)
		}
		series, err := f.ReadSeries()
		if err != nil {
			t.Fatalf("ReadSeries: %v", err)
		}
		in, _, _, _ := f.CheckWant(series).Inputs()
		recipe := packdecl.TreeSourceRecipe(f.Source, f.Build, f.Produces, series.Digest)
		now := time.Now().Unix()
		err = patchedPacksStore().WithCheckRecord(f.Key(), nil, func(r *packsrc.CheckRecord, _ error, _ func() error) (bool, error) {
			r.CheckedAt = now
			r.Seq = 1
			r.Read = in
			r.Check = &packsrc.CheckFound{
				Seq: 1, At: now, RefKind: "branch", Tip: newerSHA,
				List: []packsrc.ListEntry{
					{Commit: newerSHA, Tag: "v2.0.0"},
					{Commit: goodSHA, Tag: "v1.0.0"},
				},
			}
			r.Good = &packsrc.GoodBuild{
				Commit: goodSHA, Tag: "v1.0.0", Entry: "good-entry",
				Series: series.Digest, Recipe: recipe, Patches: series.Len(), Seq: 1, At: now - 60,
			}
			if withFailure {
				r.Outcomes = []packsrc.EntryOutcome{{
					Commit: newerSHA, Kind: packsrc.OutcomeBuildFailed,
					Series: series.Digest, Recipe: recipe, Error: "npm run build exited 2", Count: 1, At: now,
				}}
			}
			return true, nil
		})
		if err != nil {
			t.Fatalf("WithCheckRecord: %v", err)
		}
	}

	readBriefingText := func(t *testing.T, ws string) string {
		t.Helper()
		wantName := briefingStagingName("AGENTS.md")
		var found string
		_ = filepath.WalkDir(paths.AgentsDir(), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && d.Name() == wantName {
				found = p
			}
			return nil
		})
		if found == "" {
			t.Fatalf("no staged %s found under %s", wantName, paths.AgentsDir())
		}
		data, err := os.ReadFile(found)
		if err != nil {
			t.Fatalf("read staged %s: %v", wantName, err)
		}
		return string(data)
	}

	loadPacksForTest := func(t *testing.T) []*packload.Pack {
		t.Helper()
		entries, err := config.LoadPacks(nil)
		if err != nil {
			t.Fatalf("LoadPacks: %v", err)
		}
		var out []*packload.Pack
		for _, e := range entries {
			if e.Name != "treepack" {
				continue
			}
			res, err := config.ResolvePack(e, config.ResolvePackSpec{})
			if err != nil {
				t.Fatalf("ResolvePack(%s): %v", e.Name, err)
			}
			if res.Pack == nil {
				t.Fatalf("ResolvePack(%s) returned nil Pack: %v", e.Name, res.Problems)
			}
			out = append(out, res.Pack)
		}
		return out
	}

	t.Run("skipped_extension_surfaces_in_record_and_briefing", func(t *testing.T) {
		treeLaunchHomeAt(t, true, treeInto, `,{"kind":"briefing","into":"AGENTS.md"}`)
		packs := loadPacksForTest(t)
		seedRecord(t, packs, true)
		t.Setenv("ANTHROPIC_API_KEY", "sk-ant-super-secret-host-token")

		var ws string
		argv, printed := fakePodmanLaunch(t, func(o *Options) {
			ws = o.Workspace
			withEnv(o, patchrecovery.SkipExtensionsEnv, "1")
			allowMissingPrograms(o)
			o.BuildTrees = func(TreeBuildRequest) map[string]TreeDelivery { return nil }
		})
		if argv == nil {
			t.Fatalf("launch failed:\n%s", printed)
		}

		builds, err := jailcontent.ReadCaptureBuilds(ws)
		if err != nil {
			t.Fatalf("ReadCaptureBuilds: %v", err)
		}
		if len(builds) != 1 {
			t.Fatalf("got %d capture builds, want 1: %+v", len(builds), builds)
		}
		b := builds[0]
		if b.Key != treeKey || b.Status != "skipped" || b.Hatch != patchrecovery.SkipExtensionsEnv || b.RequestedSHA != newerSHA {
			t.Errorf("unexpected skipped capture build: %+v", b)
		}
		raw, _ := os.ReadFile(jailcontent.CaptureBuildsPath(ws))
		if strings.Contains(string(raw), "sk-ant-super-secret-host-token") {
			t.Fatalf("capture-builds.json leaked host secret")
		}

		briefing := readBriefingText(t, ws)
		for _, want := range []string{"Fallback/skipped", treeKey, "skipped", newerSHA[:8]} {
			if !strings.Contains(briefing, want) {
				t.Errorf("briefing missing %q:\n%s", want, briefing)
			}
		}
		if strings.Contains(briefing, "sk-ant-super-secret-host-token") {
			t.Fatalf("briefing leaked host secret")
		}
	})

	t.Run("cached_good_surfaces_active_and_requested_shas", func(t *testing.T) {
		treeLaunchHomeAt(t, true, treeInto, `,{"kind":"briefing","into":"AGENTS.md"}`)
		packs := loadPacksForTest(t)
		seedRecord(t, packs, true)
		copyDir := t.TempDir()

		var ws string
		argv, printed := fakePodmanLaunch(t, func(o *Options) {
			ws = o.Workspace
			withEnv(o, patchrecovery.UseCachedGoodEnv, "1")
			withEnv(o, patchrecovery.AllowPatchFailuresEnv, "1")
			o.BuildTrees = func(r TreeBuildRequest) map[string]TreeDelivery {
				return map[string]TreeDelivery{
					treeKey: {
						Dir:    copyDir,
						Entry:  "good-entry",
						Commit: goodSHA,
						Tag:    "v1.0.0",
						PatchFailure: &packsrc.PatchFailure{
							Owner:  treeKey,
							Target: packsrc.ListEntry{Commit: newerSHA, Tag: "v2.0.0"},
							Kind:   packsrc.PatchFailureBuild,
							Detail: "npm run build exited 2",
						},
					},
				}
			}
		})
		if argv == nil {
			t.Fatalf("launch failed:\n%s", printed)
		}

		builds, err := jailcontent.ReadCaptureBuilds(ws)
		if err != nil {
			t.Fatalf("ReadCaptureBuilds: %v", err)
		}
		if len(builds) != 1 {
			t.Fatalf("got %d capture builds, want 1: %+v", len(builds), builds)
		}
		b := builds[0]
		if b.Status != "cached-good" || b.Hatch != patchrecovery.UseCachedGoodEnv ||
			b.ActiveSHA != goodSHA || b.RequestedSHA != newerSHA ||
			!strings.Contains(b.BuildLogSummary, "npm run build exited 2") {
			t.Errorf("unexpected cached-good capture build: %+v", b)
		}

		briefing := readBriefingText(t, ws)
		for _, want := range []string{"Fallback/skipped", treeKey, "cached-good", goodSHA[:8], newerSHA[:8]} {
			if !strings.Contains(briefing, want) {
				t.Errorf("briefing missing %q:\n%s", want, briefing)
			}
		}
	})

	t.Run("current_build_does_not_bloat_briefing", func(t *testing.T) {
		treeLaunchHomeAt(t, true, treeInto, `,{"kind":"briefing","into":"AGENTS.md"}`)
		packs := loadPacksForTest(t)
		seedRecord(t, packs, false)
		copyDir := t.TempDir()

		var ws string
		argv, printed := fakePodmanLaunch(t, func(o *Options) {
			ws = o.Workspace
			o.BuildTrees = func(r TreeBuildRequest) map[string]TreeDelivery {
				return map[string]TreeDelivery{
					treeKey: {
						Dir:    copyDir,
						Entry:  "good-entry",
						Commit: newerSHA,
						Tag:    "v2.0.0",
					},
				}
			}
		})
		if argv == nil {
			t.Fatalf("launch failed:\n%s", printed)
		}

		builds, err := jailcontent.ReadCaptureBuilds(ws)
		if err != nil {
			t.Fatalf("ReadCaptureBuilds: %v", err)
		}
		if len(builds) != 1 || builds[0].Status != "current" || builds[0].ActiveSHA != newerSHA {
			t.Errorf("unexpected current capture build: %+v", builds)
		}

		briefing := readBriefingText(t, ws)
		if strings.Contains(briefing, "Fallback/skipped") {
			t.Errorf("routine current build must not add fallback alert to briefing:\n%s", briefing)
		}
	})
}
