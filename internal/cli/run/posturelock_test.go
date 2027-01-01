package run

// THE POSTURE LOCK (docs/reference/confinement-mode-strategies.md#CMS-D1). One checked-in Go table per posture
// surface — a value set whose change alters what a setup enforces. A mismatch is a deliberate
// posture change or an accident; the test cannot tell which, so it fails either way and the
// author must update the code, the strategy doc, userguide/ and the locked row together, with a
// `// why:` comment on every row that changes (docs/reference/confinement-mode-strategies.md#posture-change-control-rule).
//
// Each surface has a `live...` function that reads the production value and renders it as
// key → string, and a `locked...` literal beside it. posturelockCompare reports every
// difference: the surface, the setup or key, the locked value, the live value, and the rule.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/setupcensus"
)

const postureRule = "docs/reference/confinement-mode-strategies.md#posture-change-control-rule " +
	"(a deliberate posture change updates the code, the strategy doc, userguide/ and this lock row together, " +
	"with a `// why:` comment on the row)"

// posturelockDiff returns one message per differing key, naming the surface, key, locked and
// live values and the control rule.
func posturelockDiff(surface string, locked, live map[string]string) []string {
	seen := map[string]bool{}
	var keys []string
	for k := range locked {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range live {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var msgs []string
	for _, k := range keys {
		l, lok := locked[k]
		v, vok := live[k]
		switch {
		case lok && !vok:
			msgs = append(msgs, fmt.Sprintf("posture lock, surface %q, %s: locked %q but the live tree has no such entry. See %s",
				surface, k, l, postureRule))
		case !lok && vok:
			msgs = append(msgs, fmt.Sprintf("posture lock, surface %q, %s: locked nothing, live %q is not locked. See %s",
				surface, k, v, postureRule))
		case l != v:
			msgs = append(msgs, fmt.Sprintf("posture lock, surface %q, %s: locked %q, live %q. See %s",
				surface, k, l, v, postureRule))
		}
	}
	return msgs
}

func posturelockCompare(t *testing.T, surface string, locked, live map[string]string) {
	t.Helper()
	for _, m := range posturelockDiff(surface, locked, live) {
		t.Error(m)
	}
}

// ---- surface 1: setup.Buildable ---------------------------------------------------------

func liveBuildable() map[string]string {
	out := map[string]string{}
	for _, s := range setup.BuiltIns() {
		for _, goos := range []string{"linux", "darwin"} {
			v := "built"
			if err := setup.Buildable(s, goos, nil); err != nil {
				v = "refused"
			}
			out[s.Name+"@"+goos] = v
		}
	}
	return out
}

// ---- surface 2: render profiles ---------------------------------------------------------

func profileString(p render.Profile) string {
	var prims []string
	for _, pr := range render.PrimitiveOrder() {
		if p.Has(pr) {
			prims = append(prims, fmt.Sprint(int(pr)))
		}
	}
	return fmt.Sprintf("prims=[%s] autonomy=%v sharedNetwork=%v", strings.Join(prims, ","), p.AgentAutonomy, p.SharesHostNetwork())
}

func liveProfiles() map[string]string {
	out := map[string]string{
		"JailProfile(true)":  profileString(render.JailProfile(true)),
		"JailProfile(false)": profileString(render.JailProfile(false)),
		"GuestProfileMacOS":  profileString(render.GuestProfileMacOS()),
		"GuestProfileLinux":  profileString(render.GuestProfileLinux()),
		"HostProfile":        profileString(render.HostProfile()),
	}
	for _, k := range []render.Kind{render.KindUnset, render.KindJail, render.KindGuest, render.KindHost, render.KindPreview} {
		out["ProfileFor("+k.String()+")"] = profileString(render.ProfileFor(k))
	}
	return out
}

// ---- surface 3: render field sets -------------------------------------------------------

func keyDispositionName(d render.KeyDisposition) string {
	switch d {
	case render.KeyHonored:
		return "KeyHonored"
	case render.KeyNotApplicable:
		return "KeyNotApplicable"
	case render.KeyUnbuilt:
		return "KeyUnbuilt"
	}
	return "KeyUnclassified"
}

func liveFieldSets() map[string]string {
	out := map[string]string{}
	for name, f := range map[string]render.FieldSet{"HostFields": render.HostFields(), "HostYoloAccountFields": render.HostYoloAccountFields()} {
		for _, k := range packdecl.KnownKinds() {
			out[name+" kind:"+string(k)] = fmt.Sprint("honors=", f.Honors(k))
		}
		for _, key := range config.TopLevelConfigKeys() {
			d, _ := f.ConfigKey(key)
			out[name+" key:"+key] = keyDispositionName(d)
		}
		out[name+" slots"] = fmt.Sprint("honors=", f.HonorsSlots())
	}
	return out
}

// ---- surface 4: setupcensus -------------------------------------------------------------

func liveCensus() map[string]string {
	out := map[string]string{}
	for _, p := range setupcensus.Paths() {
		e, ok := setupcensus.Find(p)
		if !ok {
			continue
		}
		var cells []string
		for _, s := range setupcensus.Setups() {
			cells = append(cells, e.Cell(s).Disposition.String())
		}
		out[p] = strings.Join(cells, " ")
	}
	// Every live key and kind must have a row even if the census lost it.
	for _, k := range config.TopLevelConfigKeys() {
		if _, ok := out[k]; !ok {
			out[k] = "MISSING"
		}
	}
	for _, k := range packdecl.KnownKinds() {
		p := setupcensus.KindPathPrefix + string(k)
		if _, ok := out[p]; !ok {
			out[p] = "MISSING"
		}
	}
	return out
}

// ---- surface 5: Seatbelt deny IDs -------------------------------------------------------

var postureSeatbeltID = regexp.MustCompile(`#seatbelt-test-id:([a-z0-9-]+)#`)

func postureProfileParams() macosuser.ProfileParams {
	pp := macosuser.ProfileParams{
		Workspace:         "/Users/you/code/alpha",
		Home:              "/Users/you/code/alpha/.yolo/home",
		HostHome:          "/Users/you",
		SandboxTmp:        "/private/var/folders/ab/xyz/T/yolo-alpha",
		DarwinUserTempDir: "/private/var/folders/ab/xyz/T",
		StagingRoot:       macosuser.StagingRoot(),
		MachineDirs:       []string{"/Users/you/.local/share/yolo-jail/macos-user/.cache"},
	}
	pp.Context = []macosuser.ContextLink{
		{Dest: "/ctx/lib", Source: "/opt/src/lib", Dir: true},
		{Dest: "/ctx/data", Source: "/Volumes/Data/set", RW: true, Dir: true},
	}
	pp.Relocations = []macosuser.CacheRelocation{{Subdir: "huggingface", Target: "/Volumes/Data/hf"}}
	pp.ReadonlyRels = []string{"vendored"}
	pp.ReadonlyTargets = []string{"/Users/you/dotfiles/yolo-jail.jsonc"}
	pp.HomeReadonly = macosuser.ResolveHomeReadonly(pp.Home, paths.LegacyHomeState(pp.Workspace), []string{".claude"},
		[]string{".claude/skills", ".claude/CLAUDE.md"})
	pp.Devices = []string{"/dev/cu.usbserial-1"}
	pp.CacheAliases = []macosuser.CacheAlias{{Tool: "pip", Link: pp.Home + "/Library/Caches/pip", Target: "/Users/you/Library/Caches/pip"}}
	pp.RunAsUser = "you"
	pp.ServicesDirs = []string{"/private/tmp/yolo-host-services-1a2b3c4d-987654"}
	return pp
}

func liveSeatbeltDenies() map[string]string {
	out := map[string]string{}
	for _, tmp := range []struct {
		name string
		v    macosuser.TmpPolicy
	}{{"TmpPrivate", macosuser.TmpPrivate}, {"TmpShared", macosuser.TmpShared}} {
		for _, hs := range []struct {
			name string
			v    []string
		}{{"HostSoftware", []string{"/opt/homebrew", "/usr/local", "/Applications"}}, {"NoHostSoftware", nil}} {
			pp := postureProfileParams()
			pp.Tmp, pp.HostSoftware = tmp.v, hs.v
			profile := macosuser.DenyDefaultProfile(pp)
			lines := strings.Split(profile, "\n")
			ids := map[string]bool{}
			for i, ln := range lines {
				if !strings.HasPrefix(strings.TrimSpace(ln), "(deny ") || i == 0 {
					continue
				}
				if m := postureSeatbeltID.FindStringSubmatch(lines[i-1]); m != nil {
					ids[m[1]] = true
				}
			}
			var list []string
			for id := range ids {
				list = append(list, id)
			}
			sort.Strings(list)
			out[tmp.name+"/"+hs.name] = strings.Join(list, ",")
		}
	}
	return out
}

// ---- surface 6: container security flags ------------------------------------------------

var postureSecurityFlags = map[string]bool{
	"--security-opt": true, "--userns": true, "--uidmap": true, "--gidmap": true,
	"--cap-add": true, "--device": true, "--runtime": true,
}

func securityFlagString(args []string) string {
	var out []string
	for i := 0; i+1 < len(args); i++ {
		if postureSecurityFlags[args[i]] {
			out = append(out, args[i]+" "+args[i+1])
			i++
		}
	}
	return strings.Join(out, " ; ")
}

func liveContainerFlags() map[string]string {
	o := &Options{PathExists: func(string) bool { return true }}
	out := map[string]string{
		"podmanNestingArgs/standard": securityFlagString(o.podmanNestingArgs(false, false, "")),
		"podmanNestingArgs/nvidia":   securityFlagString(o.podmanNestingArgs(false, true, "nvidia")),
		"podmanNestingArgs/nested":   securityFlagString(o.podmanNestingArgs(true, false, "")),
		"acROBindsFloor":             acROBindsFloor,
	}
	res := jsonx.NewOrderedMap()
	res.Set("memory", "2g")
	res.Set("cpus", "2")
	res.Set("pids_limit", 100)
	for _, rt := range []string{"podman", "container"} {
		var flags []string
		for _, l := range appliedResourceLimits(rt, res, func() string { return "1g" }) {
			flags = append(flags, l.flag)
		}
		out["appliedResourceLimits/"+rt] = strings.Join(flags, " ")
	}
	return out
}

// ---- surface 7: hostcas stores ----------------------------------------------------------

func liveHostCAS() map[string]string {
	env := hostcas.HostEnv{CacheRoot: "/H/.cache", Getenv: func(k string) string {
		if k == "HOME" {
			return "/H"
		}
		return ""
	}}
	out := map[string]string{}
	for _, s := range hostcas.Stores {
		linux, darwin := "", ""
		if s.Host != nil {
			linux = s.Host(env)
		}
		if s.DarwinHost != nil {
			darwin = s.DarwinHost(env)
		}
		out[s.Name] = fmt.Sprintf("host=%s jail=%s/%s darwinHost=%s darwinRel=%s", linux, s.Root, s.JailRel, darwin, s.DarwinRel)
	}
	return out
}

// ---- the tests --------------------------------------------------------------------------

func TestPostureLockBuildable(t *testing.T) {
	posturelockCompare(t, "setup.Buildable", lockedBuildable, liveBuildable())
}

func TestPostureLockProfiles(t *testing.T) {
	posturelockCompare(t, "render profiles", lockedProfiles, liveProfiles())
}

func TestPostureLockFieldSets(t *testing.T) {
	posturelockCompare(t, "render field sets", lockedFieldSets, liveFieldSets())
}

func TestPostureLockSetupCensus(t *testing.T) {
	posturelockCompare(t, "setupcensus dispositions (columns: "+setupColumns()+")", lockedCensus, liveCensus())
}

func setupColumns() string {
	var n []string
	for _, s := range setupcensus.Setups() {
		n = append(n, s.String())
	}
	return strings.Join(n, " | ")
}

func TestPostureLockSeatbeltDenies(t *testing.T) {
	posturelockCompare(t, "macosuser.DenyDefaultProfile deny ids", lockedSeatbeltDenies, liveSeatbeltDenies())
}

func TestPostureLockContainerFlags(t *testing.T) {
	posturelockCompare(t, "container security flags", lockedContainerFlags, liveContainerFlags())
}

func TestPostureLockHostCAS(t *testing.T) {
	posturelockCompare(t, "hostcas.Stores", lockedHostCAS, liveHostCAS())
}

// A lock that cannot fail is not a lock: flipping one locked value must turn the comparison red
// with a message carrying the surface, the key, both values and the rule.
func TestPostureLockMismatchNamesEverything(t *testing.T) {
	live := liveBuildable()
	flipped := map[string]string{}
	for k, v := range live {
		flipped[k] = v
	}
	const key = "podman-self@linux"
	flipped[key] = "refused"
	msgs := posturelockDiff("setup.Buildable", flipped, live)
	if len(msgs) != 1 {
		t.Fatalf("one flipped value should give one mismatch, got %d: %v", len(msgs), msgs)
	}
	for _, want := range []string{"setup.Buildable", key, `locked "refused"`, `live "built"`, "docs/reference/confinement-mode-strategies.md#posture-change-control-rule"} {
		if !strings.Contains(msgs[0], want) {
			t.Errorf("mismatch message lacks %q: %s", want, msgs[0])
		}
	}
}

// ---- the locked values ------------------------------------------------------------------
// Recorded from the tree as built (2026-12-05). Changing a row needs a `// why:` comment
// (docs/reference/confinement-mode-strategies.md#posture-change-control-rule).

var lockedBuildable = map[string]string{
	"apple-container-self@darwin":  "built",
	"apple-container-self@linux":   "refused",
	"host-self@darwin":             "built",
	"host-self@linux":              "built",
	"host-yolo-account@darwin":     "built",
	"host-yolo-account@linux":      "refused",
	"landlock-self@darwin":         "refused",
	"landlock-self@linux":          "refused",
	"landlock-yolo-account@darwin": "refused",
	"landlock-yolo-account@linux":  "refused",
	"podman-self@darwin":           "built",
	"podman-self@linux":            "built",
	"seatbelt-self@darwin":         "built",
	"seatbelt-self@linux":          "refused",
	"seatbelt-yolo-account@darwin": "built",
	"seatbelt-yolo-account@linux":  "refused",
}

var lockedProfiles = map[string]string{
	"GuestProfileLinux":   "prims=[0,3] autonomy=true sharedNetwork=false",
	"GuestProfileMacOS":   "prims=[2,4] autonomy=true sharedNetwork=true",
	"HostProfile":         "prims=[] autonomy=false sharedNetwork=true",
	"JailProfile(false)":  "prims=[0,5] autonomy=true sharedNetwork=false",
	"JailProfile(true)":   "prims=[1,5] autonomy=true sharedNetwork=false",
	"ProfileFor(guest)":   "prims=[0,3] autonomy=true sharedNetwork=false",
	"ProfileFor(host)":    "prims=[] autonomy=false sharedNetwork=true",
	"ProfileFor(jail)":    "prims=[0,5] autonomy=true sharedNetwork=false",
	"ProfileFor(preview)": "prims=[0,5] autonomy=true sharedNetwork=false",
	"ProfileFor(unset)":   "prims=[] autonomy=false sharedNetwork=true",
}

var lockedFieldSets = map[string]string{
	"HostFields key:adapters":        "KeyHonored",
	"HostFields key:agent_updates":   "KeyHonored",
	"HostFields key:agents_md_extra": "KeyHonored",
	// why: host-side artifact catalog declarations validated by internal/config/artifacts.go and read by `yolo artifacts`; no confinement boundary change
	"HostFields key:artifact_catalogs": "KeyHonored",
	// why: host-side shared artifact declarations served over loopback-TLS RO mounts; no confinement boundary change
	"HostFields key:artifacts": "KeyHonored",
	// why: user-scope artifact tier roots read by the host artifact store; never reach a jail
	"HostFields key:storage": "KeyHonored",
	// why: user-scope OAuth service registrations with host-only custody; no jail-side credential exposure
	"HostFields key:auth_services":       "KeyHonored",
	"HostFields key:briefing_provenance": "KeyHonored",
	"HostFields key:brokered":            "KeyNotApplicable",
	"HostFields key:cache_relocations":   "KeyNotApplicable",
	"HostFields key:devices":             "KeyNotApplicable",
	"HostFields key:env_sources":         "KeyHonored",
	// why: user-scope named execution environment bundles ([envs.<name>]) and shims; no confinement boundary change
	"HostFields key:envs":                   "KeyHonored",
	"HostFields key:ephemeral_storage_size": "KeyNotApplicable",
	"HostFields key:ephemeral_storage":      "KeyNotApplicable",
	"HostFields key:forbid_host":            "KeyHonored",
	"HostFields key:gpu":                    "KeyNotApplicable",
	"HostFields key:host_apply_on_launch":   "KeyHonored",
	// why: pack-free HTTP auth proxies front jail loopback adapters to host services; yolo host runs on the host
	"HostFields key:http_proxy": "KeyNotApplicable",
	// why: host-enforced aws-broker EC2/SSM fences govern brokered jail calls; yolo host runs on the host
	"HostFields key:aws_ec2_fences":          "KeyNotApplicable",
	"HostFields key:host_files":              "KeyHonored",
	"HostFields key:host_floor":              "KeyHonored",
	"HostFields key:host_import_exclusions":  "KeyNotApplicable",
	"HostFields key:host_management":         "KeyHonored",
	"HostFields key:host_path":               "KeyHonored",
	"HostFields key:host_shared_credentials": "KeyHonored",
	"HostFields key:host_wrappers":           "KeyHonored",
	"HostFields key:image_paste":             "KeyNotApplicable",
	"HostFields key:include_if_found":        "KeyHonored",
	"HostFields key:kvm":                     "KeyNotApplicable",
	"HostFields key:local_clones":            "KeyHonored",
	"HostFields key:loopholes":               "KeyHonored",
	"HostFields key:lsp_servers":             "KeyHonored",
	"HostFields key:macos_user_shared_tmp":   "KeyNotApplicable",
	"HostFields key:mcp_sign_in_store":       "KeyHonored", // why: user-only host opt-in (MA-D19) that renders Codex's file MCP credential store at yolo host; container jails always use the file store
	"HostFields key:mcp_servers":             "KeyHonored",
	"HostFields key:mise_store":              "KeyNotApplicable",
	// why: YOLO-JAIL-32 dedicated Tier-2 local scratch mount is container-only
	"HostFields key:scratch_dir":                "KeyNotApplicable",
	"HostFields key:mise_tools":                 "KeyNotApplicable",
	"HostFields key:model_facts":                "KeyHonored",
	"HostFields key:mounts":                     "KeyNotApplicable",
	"HostFields key:network":                    "KeyNotApplicable",
	"HostFields key:on_request":                 "KeyNotApplicable",
	"HostFields key:packages":                   "KeyNotApplicable",
	"HostFields key:packs":                      "KeyHonored",
	"HostFields key:per_side_paths":             "KeyNotApplicable",
	"HostFields key:perf_logging":               "KeyHonored",
	"HostFields key:profile":                    "KeyHonored",
	"HostFields key:profiles":                   "KeyHonored",
	"HostFields key:programs":                   "KeyNotApplicable",
	"HostFields key:promotion_target":           "KeyHonored",
	"HostFields key:providers":                  "KeyHonored",
	"HostFields key:provisioners":               "KeyHonored",
	"HostFields key:prune":                      "KeyHonored",
	"HostFields key:repo_instructions":          "KeyHonored",
	"HostFields key:required_capabilities":      "KeyHonored",
	"HostFields key:resource_groups":            "KeyHonored",
	"HostFields key:resources":                  "KeyNotApplicable",
	"HostFields key:security":                   "KeyHonored",
	"HostFields key:setup":                      "KeyNotApplicable",
	"HostFields key:setups":                     "KeyNotApplicable",
	"HostFields key:share_host_fonts":           "KeyNotApplicable",
	"HostFields key:shipped_skill_prefix":       "KeyHonored",
	"HostFields key:skill_imports":              "KeyNotApplicable",
	"HostFields key:store_maintenance":          "KeyHonored", // why: user-scope host store GC settings (1c2b14bab); host-side maintenance only, changes no confinement boundary
	"HostFields key:stores":                     "KeyHonored", // why: user-scope host store budgets and headroom floor (OQ-SB1); advisory, read by the host only, never deletes
	"HostFields key:update_check":               "KeyHonored",
	"HostFields key:workspace_packs":            "KeyHonored",
	"HostFields key:workspace_readonly":         "KeyNotApplicable",
	"HostFields key:workspace_sets":             "KeyNotApplicable",
	"HostFields key:workspace_skill_imports":    "KeyNotApplicable",
	"HostFields key:writable_home_dirs":         "KeyNotApplicable",
	"HostFields kind:adapter":                   "honors=true",
	"HostFields kind:autonomy":                  "honors=true",
	"HostFields kind:blocked-tool":              "honors=true",
	"HostFields kind:briefing":                  "honors=true",
	"HostFields kind:config":                    "honors=true",
	"HostFields kind:config-list":               "honors=true",
	"HostFields kind:config-overlay":            "honors=true",
	"HostFields kind:directory":                 "honors=true",
	"HostFields kind:env":                       "honors=true",
	"HostFields kind:files":                     "honors=true",
	"HostFields kind:hook":                      "honors=true",
	"HostFields kind:instructions":              "honors=true",
	"HostFields kind:intercept":                 "honors=false",
	"HostFields kind:loophole":                  "honors=false",
	"HostFields kind:mcp":                       "honors=true",
	"HostFields kind:mcp-auth":                  "honors=false",
	"HostFields kind:mcp-sign-in-bundle":        "honors=false",
	"HostFields kind:models":                    "honors=true",
	"HostFields kind:mount":                     "honors=false",
	"HostFields kind:profile":                   "honors=true",
	"HostFields kind:program":                   "honors=true",
	"HostFields kind:provider":                  "honors=true",
	"HostFields kind:reads-host":                "honors=false",
	"HostFields kind:service":                   "honors=false",
	"HostFields kind:skills":                    "honors=true",
	"HostFields kind:state":                     "honors=false",
	"HostFields slots":                          "honors=true",
	"HostYoloAccountFields key:adapters":        "KeyHonored",
	"HostYoloAccountFields key:agent_updates":   "KeyHonored",
	"HostYoloAccountFields key:agents_md_extra": "KeyHonored",
	// why: host-side artifact catalog declarations validated by internal/config/artifacts.go and read by `yolo artifacts`; no confinement boundary change
	"HostYoloAccountFields key:artifact_catalogs": "KeyHonored",
	// why: host-side shared artifact declarations served over loopback-TLS RO mounts; no confinement boundary change
	"HostYoloAccountFields key:artifacts": "KeyHonored",
	// why: user-scope artifact tier roots read by the host artifact store; never reach a jail
	"HostYoloAccountFields key:storage": "KeyHonored",
	// why: user-scope OAuth service registrations with host-only custody; no jail-side credential exposure
	"HostYoloAccountFields key:auth_services":       "KeyHonored",
	"HostYoloAccountFields key:briefing_provenance": "KeyHonored",
	"HostYoloAccountFields key:brokered":            "KeyHonored",
	"HostYoloAccountFields key:cache_relocations":   "KeyHonored",
	"HostYoloAccountFields key:devices":             "KeyNotApplicable",
	"HostYoloAccountFields key:env_sources":         "KeyHonored",
	// why: user-scope named execution environment bundles ([envs.<name>]) and shims; no confinement boundary change
	"HostYoloAccountFields key:envs":                    "KeyHonored",
	"HostYoloAccountFields key:ephemeral_storage_size":  "KeyNotApplicable",
	"HostYoloAccountFields key:ephemeral_storage":       "KeyNotApplicable",
	"HostYoloAccountFields key:forbid_host":             "KeyHonored",
	"HostYoloAccountFields key:gpu":                     "KeyNotApplicable",
	"HostYoloAccountFields key:host_apply_on_launch":    "KeyHonored",
	"HostYoloAccountFields key:host_files":              "KeyHonored",
	"HostYoloAccountFields key:host_floor":              "KeyHonored",
	"HostYoloAccountFields key:host_import_exclusions":  "KeyHonored",
	"HostYoloAccountFields key:host_management":         "KeyHonored",
	"HostYoloAccountFields key:host_path":               "KeyHonored",
	"HostYoloAccountFields key:host_shared_credentials": "KeyHonored",
	"HostYoloAccountFields key:host_wrappers":           "KeyHonored",
	// why: pack-free HTTP auth proxies run on the host and serve the sandboxed guest over loopback-TLS
	"HostYoloAccountFields key:http_proxy": "KeyHonored",
	// why: user-scope aws-broker EC2/SSM tag fences are enforced on the host for brokered guest calls over loopback-TLS
	"HostYoloAccountFields key:aws_ec2_fences":        "KeyHonored",
	"HostYoloAccountFields key:image_paste":           "KeyHonored",
	"HostYoloAccountFields key:include_if_found":      "KeyHonored",
	"HostYoloAccountFields key:kvm":                   "KeyNotApplicable",
	"HostYoloAccountFields key:local_clones":          "KeyHonored",
	"HostYoloAccountFields key:loopholes":             "KeyHonored",
	"HostYoloAccountFields key:lsp_servers":           "KeyHonored",
	"HostYoloAccountFields key:macos_user_shared_tmp": "KeyHonored",
	"HostYoloAccountFields key:mcp_sign_in_store":     "KeyHonored", // why: user-only host opt-in (MA-D19) that renders Codex's file MCP credential store at yolo host
	"HostYoloAccountFields key:mcp_servers":           "KeyHonored",
	"HostYoloAccountFields key:mise_store":            "KeyNotApplicable",
	// why: YOLO-JAIL-32 dedicated Tier-2 local scratch mount is container-only
	"HostYoloAccountFields key:scratch_dir":             "KeyNotApplicable",
	"HostYoloAccountFields key:mise_tools":              "KeyHonored",
	"HostYoloAccountFields key:model_facts":             "KeyHonored",
	"HostYoloAccountFields key:mounts":                  "KeyHonored",
	"HostYoloAccountFields key:network":                 "KeyNotApplicable",
	"HostYoloAccountFields key:on_request":              "KeyHonored",
	"HostYoloAccountFields key:packages":                "KeyHonored",
	"HostYoloAccountFields key:packs":                   "KeyHonored",
	"HostYoloAccountFields key:per_side_paths":          "KeyNotApplicable",
	"HostYoloAccountFields key:perf_logging":            "KeyHonored",
	"HostYoloAccountFields key:profile":                 "KeyHonored",
	"HostYoloAccountFields key:profiles":                "KeyHonored",
	"HostYoloAccountFields key:programs":                "KeyHonored",
	"HostYoloAccountFields key:promotion_target":        "KeyHonored",
	"HostYoloAccountFields key:providers":               "KeyHonored",
	"HostYoloAccountFields key:provisioners":            "KeyHonored",
	"HostYoloAccountFields key:prune":                   "KeyHonored",
	"HostYoloAccountFields key:repo_instructions":       "KeyHonored",
	"HostYoloAccountFields key:required_capabilities":   "KeyHonored",
	"HostYoloAccountFields key:resource_groups":         "KeyNotApplicable",
	"HostYoloAccountFields key:resources":               "KeyHonored",
	"HostYoloAccountFields key:security":                "KeyHonored",
	"HostYoloAccountFields key:setup":                   "KeyHonored",
	"HostYoloAccountFields key:setups":                  "KeyHonored",
	"HostYoloAccountFields key:share_host_fonts":        "KeyHonored",
	"HostYoloAccountFields key:shipped_skill_prefix":    "KeyHonored",
	"HostYoloAccountFields key:skill_imports":           "KeyHonored",
	"HostYoloAccountFields key:store_maintenance":       "KeyHonored", // why: user-scope host store GC settings (1c2b14bab); host-side maintenance only, changes no confinement boundary
	"HostYoloAccountFields key:stores":                  "KeyHonored", // why: user-scope host store budgets and headroom floor (OQ-SB1); advisory, read by the host only, never deletes
	"HostYoloAccountFields key:update_check":            "KeyHonored",
	"HostYoloAccountFields key:workspace_packs":         "KeyHonored",
	"HostYoloAccountFields key:workspace_readonly":      "KeyNotApplicable",
	"HostYoloAccountFields key:workspace_sets":          "KeyHonored",
	"HostYoloAccountFields key:workspace_skill_imports": "KeyHonored",
	"HostYoloAccountFields key:writable_home_dirs":      "KeyHonored",
	"HostYoloAccountFields kind:adapter":                "honors=true",
	"HostYoloAccountFields kind:autonomy":               "honors=true",
	"HostYoloAccountFields kind:blocked-tool":           "honors=true",
	"HostYoloAccountFields kind:briefing":               "honors=true",
	"HostYoloAccountFields kind:config":                 "honors=true",
	"HostYoloAccountFields kind:config-list":            "honors=true",
	"HostYoloAccountFields kind:config-overlay":         "honors=true",
	"HostYoloAccountFields kind:directory":              "honors=true",
	"HostYoloAccountFields kind:env":                    "honors=true",
	"HostYoloAccountFields kind:files":                  "honors=true",
	"HostYoloAccountFields kind:hook":                   "honors=true",
	"HostYoloAccountFields kind:instructions":           "honors=true",
	"HostYoloAccountFields kind:intercept":              "honors=false",
	"HostYoloAccountFields kind:loophole":               "honors=false",
	"HostYoloAccountFields kind:mcp":                    "honors=true",
	"HostYoloAccountFields kind:mcp-auth":               "honors=false",
	"HostYoloAccountFields kind:mcp-sign-in-bundle":     "honors=false",
	"HostYoloAccountFields kind:models":                 "honors=true",
	"HostYoloAccountFields kind:mount":                  "honors=false",
	"HostYoloAccountFields kind:profile":                "honors=true",
	"HostYoloAccountFields kind:program":                "honors=true",
	"HostYoloAccountFields kind:provider":               "honors=true",
	"HostYoloAccountFields kind:reads-host":             "honors=false",
	"HostYoloAccountFields kind:service":                "honors=false",
	"HostYoloAccountFields kind:skills":                 "honors=true",
	"HostYoloAccountFields kind:state":                  "honors=false",
	"HostYoloAccountFields slots":                       "honors=true",
}

var lockedCensus = map[string]string{
	"adapters":        "Honored Honored Honored Honored",
	"agent_updates":   "Honored Honored Honored Honored",
	"agents_md_extra": "Honored Honored HonoredBy HonoredBy",
	// why: artifact catalogs are validated on the host and served across all four setups
	"artifact_catalogs": "Honored Honored Honored Honored",
	// why: shared artifacts are delivered read-only across all four setups
	"artifacts": "Honored Honored Honored Honored",
	// why: user-scope artifact tier roots are read by the host artifact store on every setup
	"storage": "Honored Honored Honored Honored",
	// why: user-scope OAuth service registrations have host-only custody across all four setups
	"auth_services": "Honored Honored Honored Honored",
	// why: pack-free HTTP auth proxies (PFHP-D1..PFHP-D6) are validated and served across setups; Apple Container
	// declines them (HostServiceAdmittedOn) and says so at launch with the next step (PFHP-D8)
	"http_proxy": "Honored Honored Warned Honored",
	// why: user-scope aws-broker EC2/SSM tag fences (YOLO-JAIL-102) are validated and enforced on the host across setups
	"aws_ec2_fences":      "Honored Honored Honored Honored",
	"briefing_provenance": "Honored Honored Honored Honored",
	"brokered":            "Honored Honored Warned Honored",
	"cache_relocations":   "Honored Honored Warned HonoredBy",
	"devices":             "Honored Warned Warned Warned",
	"env_sources":         "Honored Honored HonoredBy HonoredBy",
	// why: user-scope named execution environment bundles ([envs.<name>]) honored across all setups
	"envs":                        "Honored Honored Honored Honored",
	"ephemeral_storage_size":      "Honored Honored Dropped NotApplicable",
	"ephemeral_storage":           "Honored Honored Dropped NotApplicable",
	"forbid_host":                 "Honored Honored Honored Honored",
	"gpu":                         "Honored Warned Warned Warned",
	"host_apply_on_launch":        "Honored Honored Honored Honored",
	"host_files":                  "Honored Honored HonoredBy HonoredBy",
	"host_files.directory_source": "Honored Honored Honored HonoredBy",
	"host_floor":                  "Honored Honored Honored Honored",
	"host_import_exclusions":      "HonoredBy HonoredBy HonoredBy HonoredBy",
	"host_management":             "Honored Honored Honored Honored",
	"host_path":                   "Honored Honored Honored Honored",
	"host_shared_credentials":     "Honored Honored Honored Honored",
	"host_wrappers":               "Honored Honored Honored Honored",
	"image_paste":                 "Honored Honored Honored Honored",
	"include_if_found":            "Honored Honored Honored Honored",
	"kind:adapter":                "Honored Honored Honored HonoredBy",
	"kind:autonomy":               "Honored Honored Honored Honored",
	"kind:blocked-tool":           "Honored Honored Honored Honored",
	"kind:briefing":               "Honored Honored HonoredBy HonoredBy",
	"kind:config":                 "Honored Honored Honored Honored",
	"kind:config-list":            "Honored Honored Honored Honored",
	"kind:config-overlay":         "Honored Honored Honored Honored",
	"kind:directory":              "Honored Honored Honored Honored",
	"kind:env":                    "Honored Honored Honored HonoredBy",
	"kind:files":                  "Honored Honored Honored HonoredBy",
	"kind:hook":                   "Honored Honored Honored Honored",
	"kind:instructions":           "Honored Honored Honored Honored",
	"kind:intercept":              "Honored Honored Honored Honored",
	"kind:loophole":               "Honored Honored Warned HonoredBy",
	"kind:mcp":                    "Honored Honored Honored HonoredBy",
	"kind:mcp-auth":               "Honored HonoredBy HonoredBy HonoredBy",
	"kind:mcp-sign-in-bundle":     "Honored Honored Honored Honored",
	"kind:models":                 "Honored Honored Honored Honored",
	"kind:mount":                  "Honored Honored Honored Refused",
	"kind:profile":                "Honored Honored Honored Honored",
	"kind:program":                "Honored Honored Honored Honored",
	"kind:provider":               "Honored Honored Honored Honored",
	"kind:reads-host":             "Honored Honored HonoredBy HonoredBy",
	"kind:service":                "Honored Honored Honored HonoredBy",
	"kind:skills":                 "Honored Honored Honored HonoredBy",
	"kind:state":                  "Honored Honored HonoredBy HonoredBy",
	"kvm":                         "Honored Warned Warned Warned",
	"local_clones":                "Honored Honored Honored Honored",
	"loopholes":                   "Honored Honored Warned HonoredBy",
	"lsp_servers":                 "Honored Honored Honored Honored",
	"macos_user_shared_tmp":       "NotApplicable NotApplicable NotApplicable Honored",
	"mcp_sign_in_store":           "NotApplicable NotApplicable NotApplicable Honored", // why: container jails always use the file store, so the key is read only by macos-user (Seatbelt) at this census
	"mcp_servers":                 "Honored Honored Honored Honored",
	"mise_store":                  "Honored Refused Refused Refused",
	// why: YOLO-JAIL-32 dedicated Tier-2 local scratch mount (honored on containers, warned on macos-user)
	"scratch_dir":                "Honored Honored Honored Warned",
	"mise_tools":                 "Honored Honored Honored HonoredBy",
	"model_facts":                "Honored Honored Honored Honored",
	"mounts":                     "Honored Honored Honored HonoredBy",
	"mounts.under_a_home":        "Honored Honored Honored Refused",
	"network":                    "Honored Honored HonoredBy Refused",
	"network.forward_host_ports": "Honored Honored Refused HonoredBy",
	"network.mode_host":          "Honored Warned Refused HonoredBy",
	"network.ports":              "Honored Honored Honored HonoredBy",
	"on_request":                 "Honored Honored Warned Honored",
	"packages":                   "Honored Honored Honored HonoredBy",
	"packages.unbuildable_entry": "Refused Refused Refused Refused",
	"packs":                      "Honored Honored HonoredBy HonoredBy",
	"per_side_paths":             "Honored Honored Honored Warned",
	"perf_logging":               "Honored Honored Honored Honored",
	"profile":                    "Honored Honored Honored Honored",
	"profiles":                   "Honored Honored Honored Honored",
	"programs":                   "Honored Honored Honored Honored",
	"programs.overrides":         "Honored Honored Honored HonoredBy",
	"promotion_target":           "Honored Honored Honored Honored",
	"providers":                  "Honored Honored Honored Honored",
	"provisioners":               "Honored Honored Honored Honored",
	"prune":                      "Honored Honored Honored Honored",
	"repo_instructions":          "Honored Honored Honored Honored",
	"required_capabilities":      "Honored Honored Honored Honored",
	"resource_groups":            "Honored Refused Refused Refused",
	"resources":                  "Honored Honored Honored HonoredBy",
	"resources.cpu_priority":     "Honored Warned Warned Warned", // why: background CPU scheduling class applies to Linux podman containers; macOS setups warn
	"resources.io":               "Honored Warned Warned HonoredBy",
	"resources.pids_limit":       "Honored Honored Dropped Warned",
	"security":                   "Honored Honored Honored Honored",
	"setup":                      "Honored Honored Honored Honored",
	"setups":                     "Honored Honored Honored Honored",
	"share_host_fonts":           "Honored Honored Honored HonoredBy",
	"shipped_skill_prefix":       "Honored Honored Honored Honored",
	"skill_imports":              "Honored Honored Honored Honored",
	"store_maintenance":          "Honored Honored Honored Honored", // why: user-scope host store GC settings (1c2b14bab); host-side maintenance only, changes no confinement boundary
	"stores":                     "Honored Honored Honored Honored",
	"update_check":               "Honored Honored Honored Honored",
	"workspace_packs":            "Honored Honored Honored Honored",
	"workspace_readonly":         "Honored Honored Honored HonoredBy",
	"workspace_sets":             "Honored Honored Honored Honored",
	"workspace_skill_imports":    "Honored Honored Honored Honored",
	"writable_home_dirs":         "Honored Honored HonoredBy HonoredBy",
}

var lockedSeatbeltDenies = map[string]string{
	"TmpPrivate/HostSoftware":   "appleevent-send-deny,container-socket-connect-deny,container-socket-deny,context-readonly-deny,cross-process-pidinfo-deny,cross-process-procargs-deny,deny-default,home-content-anchor-deny,home-content-write-deny,homebrew-etc-deny,homebrew-taps-deny,host-secrets-deny,launchd-listener-deny,library-keychains-deny,macos-log-deny,raw-device-deny,service-deny,services-lock-deny,ssh-agent-socket-deny,system-keychains-deny,workspace-readonly-deny",
	"TmpPrivate/NoHostSoftware": "appleevent-send-deny,container-socket-connect-deny,container-socket-deny,context-readonly-deny,cross-process-pidinfo-deny,cross-process-procargs-deny,deny-default,home-content-anchor-deny,home-content-write-deny,homebrew-etc-deny,homebrew-taps-deny,host-secrets-deny,host-software-hide-deny,launchd-listener-deny,library-keychains-deny,macos-log-deny,raw-device-deny,service-deny,services-lock-deny,ssh-agent-socket-deny,system-keychains-deny,workspace-readonly-deny",
	"TmpShared/HostSoftware":    "appleevent-send-deny,container-socket-connect-deny,container-socket-deny,context-readonly-deny,cross-process-pidinfo-deny,cross-process-procargs-deny,deny-default,home-content-anchor-deny,home-content-write-deny,homebrew-etc-deny,homebrew-taps-deny,host-secrets-deny,launchd-listener-deny,library-keychains-deny,macos-log-deny,raw-device-deny,service-deny,services-lock-deny,ssh-agent-socket-deny,system-keychains-deny,workspace-readonly-deny",
	"TmpShared/NoHostSoftware":  "appleevent-send-deny,container-socket-connect-deny,container-socket-deny,context-readonly-deny,cross-process-pidinfo-deny,cross-process-procargs-deny,deny-default,home-content-anchor-deny,home-content-write-deny,homebrew-etc-deny,homebrew-taps-deny,host-secrets-deny,host-software-hide-deny,launchd-listener-deny,library-keychains-deny,macos-log-deny,raw-device-deny,service-deny,services-lock-deny,ssh-agent-socket-deny,system-keychains-deny,workspace-readonly-deny",
}

var lockedContainerFlags = map[string]string{
	"acROBindsFloor":                  "1.1.0",
	"appliedResourceLimits/container": "--memory --cpus",
	"appliedResourceLimits/podman":    "--memory --cpus --pids-limit",
	// why: YOLO-JAIL-183 — Podman 6.2+ pidfs open_by_handle_at in default seccomp requires CAP_DAC_READ_SEARCH in private userns/pidns
	"podmanNestingArgs/nested":   "--security-opt label=disable ; --userns host ; --cap-add SYS_ADMIN ; --cap-add MKNOD ; --cap-add NET_ADMIN ; --cap-add NET_RAW ; --cap-add SYS_PTRACE ; --cap-add DAC_READ_SEARCH ; --device /dev/fuse ; --device /dev/net/tun",
	"podmanNestingArgs/nvidia":   "--security-opt label=disable ; --uidmap 0:0:1 ; --uidmap 1:1:65536 ; --gidmap 0:0:1 ; --gidmap 1:1:65536 ; --runtime runc ; --cap-add SYS_ADMIN ; --cap-add NET_ADMIN ; --cap-add NET_RAW ; --cap-add SYS_PTRACE ; --cap-add DAC_READ_SEARCH",
	"podmanNestingArgs/standard": "--security-opt label=disable ; --device /dev/fuse ; --uidmap 0:0:1 ; --uidmap 1:1:65536 ; --gidmap 0:0:1 ; --gidmap 1:1:65536 ; --cap-add SYS_ADMIN ; --cap-add MKNOD ; --cap-add NET_ADMIN ; --cap-add NET_RAW ; --cap-add SYS_PTRACE ; --cap-add DAC_READ_SEARCH ; --device /dev/net/tun",
}

var lockedHostCAS = map[string]string{
	"cargo-registry":   "host=/H/.cargo/registry jail=mise/cargo/registry darwinHost=/H/.cargo/registry darwinRel=.cargo/registry",
	"go-build-cache":   "host=/H/.cache/go-build jail=cache/go-build darwinHost=/H/Library/Caches/go-build darwinRel=Library/Caches/go-build",
	"go-mod-cache":     "host=/H/go/pkg/mod jail=gopath/pkg/mod darwinHost=/H/go/pkg/mod darwinRel=go/pkg/mod",
	"mise-downloads":   "host=/H/.local/share/mise/downloads jail=mise/downloads darwinHost=/H/.local/share/mise/downloads darwinRel=.yolo/mise/downloads",
	"npm-cacache":      "host=/H/.npm/_cacache jail=cache/npm/_cacache darwinHost=/H/.npm/_cacache darwinRel=.npm/_cacache",
	"pants-lmdb-store": "host=/H/.cache/pants/lmdb_store jail=cache/pants/lmdb_store darwinHost=/H/.cache/pants/lmdb_store darwinRel=.cache/pants/lmdb_store",
	"pip-cache":        "host=/H/.cache/pip jail=cache/pip darwinHost=/H/Library/Caches/pip darwinRel=Library/Caches/pip",
	"pnpm-cache":       "host=/H/.cache/pnpm jail=cache/pnpm darwinHost=/H/Library/Caches/pnpm darwinRel=Library/Caches/pnpm",
	"pnpm-store":       "host=/H/.local/share/pnpm/store jail=local/share/pnpm/store darwinHost=/H/Library/pnpm/store darwinRel=Library/pnpm/store",
	"sccache":          "host=/H/.cache/sccache jail=cache/sccache darwinHost=/H/Library/Caches/Mozilla.sccache darwinRel=Library/Caches/Mozilla.sccache",
	"uv-cache":         "host=/H/.cache/uv jail=cache/uv darwinHost=/H/.cache/uv darwinRel=.cache/uv",
	"yarn-cache":       "host=/H/.cache/yarn jail=cache/yarn darwinHost=/H/Library/Caches/Yarn darwinRel=Library/Caches/Yarn",
}
