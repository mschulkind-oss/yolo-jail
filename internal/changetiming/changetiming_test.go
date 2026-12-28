package changetiming

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

func TestEveryConfigKeyHasAnExplicitTimingRow(t *testing.T) {
	for _, key := range config.TopLevelConfigKeys() {
		for _, backend := range []Backend{Podman, AppleContainer, MacOSUser, Host} {
			if _, err := Classify(key, Context{Backend: backend, PackageDelivery: BakedImage}); err != nil {
				t.Errorf("Classify(%q, %q): %v", key, backend, err)
			}
		}
	}
}

func TestTimingBackendAndAppliedPredicates(t *testing.T) {
	cases := []struct {
		key  string
		ctx  Context
		want Outcome
	}{
		{"mounts", Context{Backend: Podman, LiveMounts: true}, AppliedNow},
		{"mounts", Context{Backend: Podman}, AtNextRestart},
		{"mounts", Context{Backend: AppleContainer, LiveMounts: true}, AtNextRestart},
		{"mounts", Context{Backend: MacOSUser}, NextSession},
		{"brokered", Context{Backend: Podman, LiveScope: true}, AppliedNow},
		{"brokered", Context{Backend: AppleContainer, LiveScope: true}, AtNextRestart},
		{"brokered", Context{Backend: MacOSUser, LiveScope: true}, AppliedNow},
		{"brokered", Context{Backend: MacOSUser}, NextSession},
		{"call_roots", Context{Backend: Podman, LiveScope: true}, AppliedNow},
		{"scopes", Context{Backend: Podman, LiveScope: true}, AppliedNow},
		{"contexts", Context{Backend: Podman, LiveScope: true}, AppliedNow},
		{"call_roots", Context{Backend: Podman}, AtNextRestart},
		{"scopes", Context{Backend: AppleContainer, LiveScope: true}, AtNextRestart},
		{"contexts", Context{Backend: MacOSUser}, NextSession},
		{"agents_md_extra", Context{Backend: Podman}, NextSession},
		{"agents_md_extra", Context{Backend: AppleContainer}, NextSession},
		{"briefing_provenance", Context{Backend: AppleContainer}, NextSession},
		{"providers", Context{Backend: AppleContainer}, NextSession},
		{"resources", Context{Backend: Podman}, AtNextRestart},
		{"repos", Context{Backend: Podman}, AtNextRestart},
		{"repos", Context{Backend: Podman, LiveScope: true}, AppliedNow},
		{"repos", Context{Backend: AppleContainer, LiveScope: true}, AtNextRestart},
		{"repos", Context{Backend: MacOSUser, LiveScope: true}, AppliedNow},
		// contexts and aws_ec2_fences: the broker reads user config on every call, so Podman needs no proof.
		{"contexts", Context{Backend: Podman}, AppliedNow},
		{"aws_ec2_fences", Context{Backend: Podman}, AppliedNow},
		{"contexts", Context{Backend: AppleContainer, LiveScope: true}, AtNextRestart},
		{"aws_ec2_fences", Context{Backend: AppleContainer}, AtNextRestart},
		{"contexts", Context{Backend: MacOSUser, LiveScope: true}, AppliedNow},
		{"contexts", Context{Backend: MacOSUser}, NextSession},
		{"aws_ec2_fences", Context{Backend: MacOSUser}, NextSession},
		// on_request: a broker reads it per request only when its jail carries live-broker-asks.
		{"on_request", Context{Backend: Podman, LiveBrokerAsks: true}, AppliedNow},
		{"on_request", Context{Backend: Podman}, AtNextRestart},
		{"on_request", Context{Backend: AppleContainer, LiveBrokerAsks: true}, AtNextRestart},
		{"on_request", Context{Backend: MacOSUser, LiveBrokerAsks: true}, NextSession},
		{"resources", Context{Backend: Podman, LiveResources: true}, AppliedNow},
		{"resources", Context{Backend: AppleContainer, LiveResources: true}, AtNextRestart},
		{"resources", Context{Backend: MacOSUser, LiveResources: true}, NextSession},
		{"packages", Context{Backend: Podman, PackageDelivery: BakedImage, Rebuild: true}, RestartAndRebuild},
		{"packages", Context{Backend: Podman, PackageDelivery: StoreDelivered, Rebuild: true}, AtNextRestart},
		{"mounts", Context{Backend: Podman, UserScopeOnly: true}, UserScopeOnly},
		{"loopholes", Context{Backend: Podman, HostSwitch: true}, HostSwitch},
	}
	for _, tc := range cases {
		row, err := Classify(tc.key, tc.ctx)
		if err != nil {
			t.Errorf("Classify(%q): %v", tc.key, err)
			continue
		}
		if row.Outcome != tc.want {
			t.Errorf("Classify(%q, %+v).Outcome = %q, want %q", tc.key, tc.ctx, row.Outcome, tc.want)
		}
	}
}

func TestUnknownKeyFailsExplicitly(t *testing.T) {
	if _, err := Classify("future_key", Context{Backend: Podman}); err == nil || !strings.Contains(err.Error(), "future_key") {
		t.Fatalf("Classify unknown key error = %v, want key-specific error", err)
	}
}

func TestHostCommandNamesWorkspaceAndCommand(t *testing.T) {
	got := HostCommand("yolo config apply", "/home/ada/code/app", false)
	for _, want := range []string{"yolo config apply", "/home/ada/code/app", "host"} {
		if !strings.Contains(got, want) {
			t.Errorf("HostCommand() = %q, missing %q", got, want)
		}
	}
	if got := HostCommand("yolo stop", "/home/ada/code/app", true); !strings.Contains(got, "ends the jail's sessions") {
		t.Errorf("HostCommand ending sessions = %q, want session-ending disclosure", got)
	}
}

func TestHostRowsMatchTheHostInputs(t *testing.T) {
	for key, want := range map[string]Outcome{
		"providers": AppliedNow, "profiles": AppliedNow, "profile": AppliedNow,
		"model_facts": AppliedNow, "mcp_servers": AppliedNow, "lsp_servers": AppliedNow,
		"packs": AppliedNow, "agents_md_extra": AppliedNow,
		"mounts": NotApplicable, "packages": NotApplicable, "network": NotApplicable,
		"brokered": NotApplicable, "loopholes": NotApplicable,
		"env_sources": NextSession,
	} {
		row, err := Classify(key, Context{Backend: Host})
		if err != nil || row.Outcome != want {
			t.Errorf("Classify(%q, host) = %+v, %v; want %q", key, row, err, want)
		}
	}
}

func TestHostApplyConsumedKeysAreHonoredByHostMetadata(t *testing.T) {
	for key := range hostApplyConsumedKeys {
		if disposition, _ := render.HostFields().ConfigKey(key); disposition != render.KeyHonored {
			t.Errorf("host apply key %q has HostFields disposition %v, want honored", key, disposition)
		}
	}
}

func TestHostSwitchOnlyChangesLoopholeTiming(t *testing.T) {
	row, err := Classify("loopholes", Context{Backend: Podman, HostSwitch: true})
	if err != nil || row.Outcome != HostSwitch {
		t.Fatalf("loopholes = %+v, %v; want host switch", row, err)
	}
	row, err = Classify("prune", Context{Backend: Podman, HostSwitch: true})
	if err != nil || row.Outcome != AtNextRestart {
		t.Fatalf("prune = %+v, %v; HostSwitch must not alter planner timing", row, err)
	}
}

// A grant change reaches a running mediated loophole's daemon at its next request, since `yolo
// config apply` rewrites the grant file it reads; an unmediated loophole's grant is container
// argv, decided when the jail starts (docs/reference/loophole-grants.md §4.6, LG-D7).
func TestAMediatedGrantIsLiveAndAnUnmediatedOneWaitsForRestart(t *testing.T) {
	cases := []struct {
		name string
		ctx  Context
		want Outcome
	}{
		{"mediated, live file", Context{Backend: Podman, Grant: MediatedGrant, LiveGrants: true}, AppliedNow},
		{"mediated, no live file", Context{Backend: Podman, Grant: MediatedGrant}, AtNextRestart},
		{"unmediated", Context{Backend: Podman, Grant: UnmediatedGrant, LiveGrants: true}, AtNextRestart},
		{"mediated on Apple Container", Context{Backend: AppleContainer, Grant: MediatedGrant, LiveGrants: true}, AppliedNow},
		{"unmediated on Apple Container", Context{Backend: AppleContainer, Grant: UnmediatedGrant}, AtNextRestart},
		{"mediated in a native session", Context{Backend: MacOSUser, Grant: MediatedGrant, LiveGrants: true}, AppliedNow},
		{"unmediated in a native session", Context{Backend: MacOSUser, Grant: UnmediatedGrant}, NextSession},
		{"no grant: the requests key alone", Context{Backend: Podman}, AtNextRestart},
	}
	for _, tc := range cases {
		row, err := Classify("requests", tc.ctx)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if row.Outcome != tc.want {
			t.Errorf("%s: Classify(requests, %+v) = %q, want %q", tc.name, tc.ctx, row.Outcome, tc.want)
		}
		if row.Outcome == AtNextRestart && tc.ctx.Grant != NoGrant && row.Reason == "" {
			t.Errorf("%s: a grant waiting for a restart says no reason", tc.name)
		}
	}
}

// LA-S4a (docs/reference/live-config-apply.md): the MCP, LSP, blocked-tool and mise inputs ride the
// per-entry channel, so a jail that proves it reads them there takes a change at its next
// session; one launched before that froze them and waits for its restart, saying why.
func TestSessionInputsReachTheNextSessionOfAJailThatReadsThem(t *testing.T) {
	for _, key := range []string{"mcp_servers", "lsp_servers", "security", "mise_tools"} {
		for _, backend := range []Backend{Podman, AppleContainer} {
			row, err := Classify(key, Context{Backend: backend, SessionInputs: true})
			if err != nil || row.Outcome != NextSession {
				t.Errorf("Classify(%q, %s, session inputs) = %+v, %v; want next session", key, backend, row, err)
			}
			row, err = Classify(key, Context{Backend: backend})
			if err != nil || row.Outcome != AtNextRestart || row.Reason == "" {
				t.Errorf("Classify(%q, %s, older jail) = %+v, %v; want at next restart with a reason", key, backend, row, err)
			}
		}
		if row, err := Classify(key, Context{Backend: MacOSUser}); err != nil || row.Outcome != NextSession {
			t.Errorf("Classify(%q, macos-user) = %+v, %v; want next session", key, row, err)
		}
	}
	// The capability moves nothing else.
	if row, _ := Classify("network", Context{Backend: Podman, SessionInputs: true}); row.Outcome != AtNextRestart {
		t.Errorf("network with session inputs = %q, want at next restart", row.Outcome)
	}
}

// §2.3 / ZRL-D1: the audit census is compared with schemaRows as sets, in both directions, so a
// key added to one side without the other fails here. No literal total is asserted.
func TestEveryAuditedKeyIsInExactlyOneBucket(t *testing.T) {
	for key := range schemaRows {
		if _, ok := AuditBucketOf(key); !ok {
			t.Errorf("schemaRows key %q has no audit bucket", key)
		}
	}
	for key := range auditBuckets {
		if _, ok := schemaRows[key]; !ok {
			t.Errorf("audit bucket names %q, which is not in schemaRows", key)
		}
	}
}

// No key falls through to an unexplained "at next restart", or to an unexplained "not applicable":
// every such row on every setup names why.
func TestEveryRestartOrInapplicableRowNamesItsReason(t *testing.T) {
	contexts := []Context{
		{Backend: Podman, PackageDelivery: BakedImage, Rebuild: true},
		{Backend: Podman, PackageDelivery: StoreDelivered},
		{Backend: AppleContainer, PackageDelivery: BakedImage, Rebuild: true},
		{Backend: MacOSUser, PackageDelivery: StoreDelivered},
		{Backend: Host},
	}
	for key := range schemaRows {
		for _, ctx := range contexts {
			row, err := Classify(key, ctx)
			if err != nil {
				t.Fatalf("Classify(%q, %+v): %v", key, ctx, err)
			}
			switch row.Outcome {
			case AtNextRestart, NotApplicable, RestartAndRebuild, UserScopeOnly:
				if row.Reason == "" {
					t.Errorf("Classify(%q, %s) = %q with no reason", key, ctx.Backend, row.Outcome)
				}
			}
		}
	}
}

// §2.3 bucket 6 / ZRL-D1: mcp_sign_in_store's per-setup outcomes.
func TestMCPSignInStoreOutcomePerSetup(t *testing.T) {
	cases := []struct {
		name string
		ctx  Context
		want Outcome
	}{
		{"podman", Context{Backend: Podman}, NotApplicable},
		{"apple container", Context{Backend: AppleContainer}, NotApplicable},
		{"macos-user", Context{Backend: MacOSUser}, NextSession},
		{"host", Context{Backend: Host}, AppliedNow},
		{"workspace config", Context{Backend: Podman, UserScopeOnly: true}, UserScopeOnly},
	}
	for _, tc := range cases {
		row, err := Classify("mcp_sign_in_store", tc.ctx)
		if err != nil || row.Outcome != tc.want {
			t.Errorf("%s: Classify(mcp_sign_in_store) = %+v, %v; want %q", tc.name, row, err, tc.want)
		}
		if (tc.want == NotApplicable || tc.want == UserScopeOnly) && row.Reason == "" {
			t.Errorf("%s: %q says no reason", tc.name, tc.want)
		}
	}
}

// §2.3 bucket 4 / ZRL-D7: the three promotions settle as next session.
func TestSafePromotionsSettleAsNextSession(t *testing.T) {
	cases := []struct {
		key  string
		ctx  Context
		want Outcome
	}{
		{"perf_logging", Context{Backend: Podman}, NextSession},
		{"perf_logging", Context{Backend: AppleContainer}, NextSession},
		{"skill_imports", Context{Backend: Podman}, NextSession},
		{"skill_imports", Context{Backend: AppleContainer}, NextSession},
		{"repo_instructions", Context{Backend: Podman, SessionInputs: true}, NextSession},
		{"repo_instructions", Context{Backend: Host}, AppliedNow},
		{"repo_instructions", Context{Backend: Podman}, AtNextRestart},
	}
	for _, tc := range cases {
		row, err := Classify(tc.key, tc.ctx)
		if err != nil || row.Outcome != tc.want {
			t.Errorf("Classify(%q, %+v) = %+v, %v; want %q", tc.key, tc.ctx, row, err, tc.want)
		}
	}
}

// §2.3 bucket 5 / ZRL-D4: two-hop http_proxy activation stays restart-only on Podman, while
// mediated requests.http_proxy.* grants on an already-running proxy stay live.
func TestTwoHopHTTPProxyStaysRestartOnlyOnPodman(t *testing.T) {
	row, err := Classify("http_proxy", Context{Backend: Podman})
	if err != nil || row.Outcome != AtNextRestart || row.Reason == "" {
		t.Errorf("http_proxy on podman = %+v, %v; want at next restart with a reason", row, err)
	}
	row, err = Classify("requests", Context{Backend: Podman, Grant: MediatedGrant, LiveGrants: true})
	if err != nil || row.Outcome != AppliedNow {
		t.Errorf("mediated http_proxy grant on a running proxy = %+v, %v; want applied now", row, err)
	}
}

// The shared-artifact keys are live only where the launch's facts proved the broker and the folder.
func TestSharedArtifactKeysTimingMatrix(t *testing.T) {
	for _, key := range []string{"artifacts", "artifact_catalogs"} {
		for _, c := range []struct {
			backend Backend
			live    bool
			want    Outcome
		}{
			{Podman, true, AppliedNow}, {Podman, false, AtNextRestart},
			{AppleContainer, true, AppliedNow}, {AppleContainer, false, AtNextRestart},
			{MacOSUser, true, AppliedNow}, {MacOSUser, false, NextSession},
			{Host, true, NotApplicable}, {Host, false, NotApplicable},
		} {
			row, err := Classify(key, Context{Backend: c.backend, LiveArtifacts: c.live})
			if err != nil || row.Outcome != c.want {
				t.Errorf("%s on %s, live=%v = %q, %v; want %q", key, c.backend, c.live, row.Outcome, err, c.want)
			}
			if c.want == AtNextRestart && row.Reason != "live artifact broker was not proved for this launch" {
				t.Errorf("%s on %s waits because %q", key, c.backend, row.Reason)
			}
		}
	}
}

// [storage] tier roots are user-scope only (SDA-D5): a workspace cannot carry them, so the
// row is UserScopeOnly on every backend, and a user-scope storage change waits for the restart.
func TestStorageTierRootsTiming(t *testing.T) {
	row, err := Classify("storage", Context{Backend: Podman, UserScopeOnly: true})
	if err != nil || row.Outcome != UserScopeOnly {
		t.Errorf("storage with UserScopeOnly = %+v, %v; want UserScopeOnly", row, err)
	}
	row, err = Classify("storage", Context{Backend: Podman})
	if err != nil || row.Outcome != AtNextRestart {
		t.Errorf("storage on podman = %+v, %v; want at next restart", row, err)
	}
}
