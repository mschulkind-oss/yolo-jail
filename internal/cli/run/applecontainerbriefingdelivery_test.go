package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestAppleContainerBriefingDeliveryUsesFreshLaunchBytes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		previous string
	}{
		{name: "fresh home"},
		{name: "replacement launch", previous: "# prior launch briefing\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, workspace := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			emptyLoopholeDirs(t)
			o := goldenOptions(workspace, home)
			packs := claudePackFixture(t)
			const cname = "yolo-ws-briefingcopy"
			agentsPath := filepath.Join(paths.AgentsDir(), cname)
			wsState := filepath.Join(workspace, ".yolo", "home")
			if err := os.MkdirAll(agentsPath, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(wsState, 0o755); err != nil {
				t.Fatal(err)
			}
			stagedBriefing := filepath.Join(agentsPath, briefingStagingName(claudeBriefingDest))
			if tc.previous != "" {
				if err := os.WriteFile(stagedBriefing, []byte(tc.previous), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cfg := newConfig("agents", []any{"claude"}, "security", newConfig("blocked_tools", []any{}))
			in := &assembleInput{
				cfg: cfg, rt: "container", cname: cname, packs: packs,
				agentsPath: agentsPath, wsState: wsState,
				miseStore: "/mise-store", yoloVersion: "test", mountTargets: map[string]struct{}{},
			}
			o.assembleRunCmd(in)
			if in.assemblyErr != nil {
				t.Fatalf("assembleRunCmd: %v", in.assemblyErr)
			}

			staged := stagedPacks{packs: packs}
			facts := o.mechanicsFactSheet(cname, cfg, "container", staged, storePackagesPlan{}, nil)
			staging, err := o.refreshJailBriefings(cname, cfg, "container", staged,
				appliedIOPriority("container", o.IsMacOS, cfgMap(cfg, "resources")), facts)
			if err != nil {
				t.Fatalf("refreshJailBriefings: %v", err)
			}
			current, err := os.ReadFile(filepath.Join(staging, briefingStagingName(claudeBriefingDest)))
			if err != nil {
				t.Fatalf("read refreshed briefing: %v", err)
			}
			if err := materializeAppleContainerBriefings(staged.packs, staging, wsState); err != nil {
				t.Fatalf("materializeAppleContainerBriefings after refresh: %v", err)
			}
			delivered, err := os.ReadFile(filepath.Join(wsState, claudeBriefingDest))
			if err != nil {
				t.Fatalf("fresh Apple Container home has no briefing after refresh: %v", err)
			}
			if string(delivered) != string(current) {
				t.Fatalf("Apple Container home contains stale briefing bytes: got %q, want %q", delivered, current)
			}
			if strings.Contains(string(delivered), "prior launch") {
				t.Fatalf("replacement launch delivered prior briefing: %q", delivered)
			}
		})
	}
}

func TestAppleContainerBriefingMaterializationReturnsCopyErrors(t *testing.T) {
	packs := claudePackFixture(t)
	err := materializeAppleContainerBriefings(packs, t.TempDir(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), claudeBriefingDest) {
		t.Fatalf("materializeAppleContainerBriefings error = %v, want a copy error naming %q", err, claudeBriefingDest)
	}
}

func TestRunContainerRefreshesBeforeAppleContainerBriefingDelivery(t *testing.T) {
	src, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	launch := afterFunc(string(src), "func (o *Options) runContainer(")
	assemble := strings.Index(launch, "o.assembleRunCmd(in)")
	refresh := strings.Index(launch, "o.refreshJailBriefings(cname, cfg, rt, staged,")
	deliver := strings.Index(launch, "materializeAppleContainerBriefings(staged.packs, agentsPath, wsState)")
	if assemble < 0 || refresh < 0 || deliver < 0 || !(assemble < refresh && refresh < deliver) {
		t.Fatalf("runContainer must assemble argv, refresh the produced briefing, then deliver its Apple Container copy; positions assemble=%d refresh=%d deliver=%d", assemble, refresh, deliver)
	}
	if !strings.Contains(launch[deliver:], "check that the workspace's .yolo/home is writable, then rerun `yolo`") {
		t.Fatal("runContainer's Apple Container briefing-copy refusal lost its exact repair step")
	}
}

func TestAttachExistingReCopiesAppleContainerBriefings(t *testing.T) {
	const cname = "yolo-ws-abcd1234"
	const token = "ac-briefing-token"
	for _, tc := range []struct {
		name     string
		withLive bool
		wantText string
	}{
		{name: "refreshJailBriefings", withLive: true, wantText: "ATTACHED EXTRA BRIEFING"},
		{name: "refreshLegacyJailBriefings", withLive: false, wantText: "# YOLO Environment — setup apple-container-self"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := strings.ReplaceAll(currentJailEnv, setup.EnvVar+"=podman-self", setup.EnvVar+"=apple-container-self")
			if tc.withLive {
				env += ctxMountsTokenEnv + "=" + token + "\n"
			}
			packs := claudePackFixture(t)
			o, cfg, channel, stderr := attachFixture(t, env, packs, emptyEnv(), func(o *Options, cfg *jsonx.OrderedMap) {
				cfg.Set("agents_md_extra", "ATTACHED EXTRA BRIEFING")
			})
			o.Setup = setup.MustBuiltIn("apple-container-self")
			o.Exec = acRuntime(t, env)
			o.Stdout = &bytes.Buffer{}
			o.IsTTYStdin = func() bool { return false }
			o.IsTTYStdout = func() bool { return false }

			if tc.withLive {
				facts := o.mechanicsFactSheet(cname, cfg, "container", stagedPacks{packs: packs}, storePackagesPlan{}, nil)
				if err := writeMechanicsApplied(cname, token, facts); err != nil {
					t.Fatal(err)
				}
				if err := writeCtxMountRecord(cname, token, nil); err != nil {
					t.Fatal(err)
				}
			}

			if err := os.MkdirAll(filepath.Join(o.homeDir(), filepath.Dir(claudeBriefingDest)), 0o755); err != nil {
				t.Fatal(err)
			}
			homeBriefing := filepath.Join(o.homeDir(), claudeBriefingDest)
			if err := os.WriteFile(homeBriefing, []byte("# stale launch briefing\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			bin, marker := t.TempDir(), filepath.Join(t.TempDir(), "execed")
			if err := os.WriteFile(filepath.Join(bin, "container"), []byte("#!/bin/sh\n: > '"+marker+"'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			writeCurrentKeeperRecord(t, cname, keeperRecord{Started: time.Now(), Workspace: o.Workspace, Runtime: "container", MCPTeardownKnown: true})

			rc, restarted := o.attachExisting(cname, "container", "true", cfg,
				stagedPacks{root: "/ctx/packs", packs: packs}, channel, false, nil)
			if rc != 0 || restarted {
				t.Fatalf("attachExisting = (%d, %v), want (0, false)\n%s", rc, restarted, stderr.String())
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("attachExisting did not exec: %v\n%s", err, stderr.String())
			}

			delivered, err := os.ReadFile(homeBriefing)
			if err != nil {
				t.Fatalf("read Apple Container home briefing after attach: %v", err)
			}
			if !strings.Contains(string(delivered), tc.wantText) {
				t.Fatalf("Apple Container home briefing was not re-copied on attach (missing %q):\n%s", tc.wantText, delivered)
			}
			if strings.Contains(string(delivered), "stale launch briefing") {
				t.Fatalf("Apple Container home briefing still contains stale launch bytes:\n%s", delivered)
			}
		})
	}
}
