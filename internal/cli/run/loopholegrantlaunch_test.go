package run

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// loopholegrantlaunch_test.go drives the LAUNCH half of docs/reference/loophole-grants.md
// (§4.1, §4.4, §4.6, §5; plan T6) through the launch's own functions: its config-change gate
// (checkConfigChanges), its spawn (startLoopholesMatching), its argv (loopholesRuntimeArgs), its
// pack disclosure (notePackHostAccess) and its briefing list (briefingLoopholes). Each fixture is a
// grant-declaring pack the launch selects with no `loopholes.<name>.enabled` anywhere.

// grantLaunch is one fixture launch: its Options, its workspace and the stream it printed.
type grantLaunch struct {
	o   *Options
	ws  string
	out *bytes.Buffer
}

// newGrantLaunch selects one grant-declaring pack (name, its loophole.toml manifest) under a TOML
// user config holding userTOML and a workspace config holding wsTOML ("" writes none), and returns
// the launch, its gate not yet run.
func newGrantLaunch(t *testing.T, name, manifest, userTOML, wsTOML string) grantLaunch {
	t.Helper()
	redirectState(t)
	module := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(module, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "loophole.toml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "asound.conf"), []byte("# fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := loopholes.SnapshotPackModules()
	t.Cleanup(restore)
	loopholes.SetPackModules([]loopholes.PackModule{{Dir: module, Pack: name, HostExecApproved: true}})

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("YOLO_USER_LAYER", "")
	userDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, paths.UserConfigTOMLName), []byte(userTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if wsTOML != "" {
		if err := os.WriteFile(filepath.Join(ws, config.WorkspaceTOMLConfigName), []byte(wsTOML), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	o := &Options{Workspace: ws}
	fillDefaults(o)
	o.Stdout, o.Stderr = &out, &out
	o.IsTTYStdin = func() bool { return false }
	o.IsTTYStdout = func() bool { return false }
	o.IsTTYStderr = func() bool { return false }
	o.ServiceReadyTimeout = 2 * time.Second
	o.ServiceTermGrace = time.Second
	o.runtime = "podman"
	return grantLaunch{o: o, ws: ws, out: &out}
}

// gate runs the launch's config-change gate, answered as --accept-config-changes answers it.
func (g grantLaunch) gate(t *testing.T) {
	t.Helper()
	g.o.AcceptConfigChanges = true
	if !g.o.checkConfigChanges(jsonx.NewOrderedMap(), "podman") {
		t.Fatalf("the config-change gate stopped the fixture launch:\n%s", g.out.String())
	}
}

// journalShaped is a mediated grant-declaring manifest with no settings: a host daemon that records
// the grant file it was handed ($1) into marker ($2) and exits, as recordSettingsInput does.
func journalShaped(marker string) string {
	return fmt.Sprintf(`name = "journal"
description = "a journal-shaped fixture"
version = 1
transport = "loopback-tls"
access = "read the host's journal"

[host_daemon]
cmd = ["/bin/sh", "-c", %q, "daemon", "{settings}", %q, "{socket}"]
publishes = "socket"

[[grants]]
kind = "read"
text = "read your user journal"
requestable_by_default = true

[[grants]]
kind = "read_all"
text = "read the whole host journal"
`, recordSettingsInput+"; exit 3", marker)
}

// spawnAndReadGrantFile starts the launch's loopholes through the production spawn and returns the
// grant file the fixture daemon was handed, as loopholegrant.Read reads it, and its path.
func (g grantLaunch) spawnAndReadGrantFile(t *testing.T, marker string) (*loopholegrant.Block, map[string]any, string, string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host shell fixture and uses stat(1)")
	}
	cname := "yolo-grant-file-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	cfg := jsonx.NewOrderedMap()
	_ = g.o.startLoopholesMatching(loopholes.NewHostSet(nil), cname, "podman", cfg, g.o.loopholeAllow("podman", cfg))
	mode, path, body := readSnapshotMarker(t, marker)
	if mode != "600" {
		t.Errorf("grant file mode %s, want 600", mode)
	}
	copyPath := filepath.Join(t.TempDir(), "grant.json")
	if err := os.WriteFile(copyPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, block, err := loopholegrant.Read(copyPath)
	if err != nil {
		t.Fatalf("the file the daemon was handed is no grant file: %v\n%s", err, body)
	}
	if block == nil {
		t.Fatalf("the file the daemon was handed carries no grants: %s", body)
	}
	return block, settings, path, cname
}

// TestZeroGrantMediatedLoopholesSkipDaemonAndPublishNoEndpoint pins LG-D2's zero-grant
// optimization across journal, serial, and host-processes: when a mediated grant-declaring
// loophole has zero granted kinds for this launch, the launch does NOT plan or spawn its host
// daemon, does NOT publish its YOLO_SERVICE_<NAME>_ENDPOINT / endpoint file, and DOES pass
// YOLO_LOOPHOLE_NO_GRANT_<SLUG> so the in-jail client prints §5's refusal and exits 64 (PD-7).
func TestZeroGrantMediatedLoopholesSkipDaemonAndPublishNoEndpoint(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host shell fixture and checks linux host services dir")
	}
	cases := []struct {
		name         string
		access       string
		kind         string
		valueNoun    string
		valued       bool
		requestable  bool
		wantStanding loopholegrant.Standing
		wantEnv      string
		endpointEnv  string
	}{
		{
			name:         "journal",
			access:       "read the host's journal",
			kind:         "read",
			requestable:  true,
			wantStanding: loopholegrant.Requestable,
			wantEnv:      "YOLO_LOOPHOLE_NO_GRANT_JOURNAL",
			endpointEnv:  "YOLO_SERVICE_JOURNAL_ENDPOINT",
		},
		{
			name:         "serial",
			access:       "open host serial devices",
			kind:         "devices",
			valueNoun:    "device globs",
			valued:       true,
			wantStanding: loopholegrant.NotAllowed,
			wantEnv:      "YOLO_LOOPHOLE_NO_GRANT_SERIAL",
			endpointEnv:  "YOLO_SERVICE_SERIAL_ENDPOINT",
		},
		{
			name:         "host-processes",
			access:       "see host processes",
			kind:         "view",
			valueNoun:    "process names",
			valued:       true,
			wantStanding: loopholegrant.NotAllowed,
			wantEnv:      "YOLO_LOOPHOLE_NO_GRANT_HOST_PROCESSES",
			endpointEnv:  "YOLO_SERVICE_HOST_PROCESSES_ENDPOINT",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "daemon.marker")
			var grantExtra string
			if tc.valued {
				grantExtra = fmt.Sprintf("valued = true\nvalue_noun = %q\n", tc.valueNoun)
			}
			if tc.requestable {
				grantExtra += "requestable_by_default = true\n"
			}
			manifest := fmt.Sprintf(`name = %q
description = "zero-grant fixture"
version = 1
transport = "loopback-tls"
access = %q

[host_daemon]
cmd = ["/bin/sh", "-c", %q, "daemon", "{settings}", %q, "{socket}"]
publishes = "socket"

[[grants]]
kind = %q
text = "grant text"
%s`, tc.name, tc.access, recordSettingsInput+"; exit 3", marker, tc.kind, grantExtra)

			g := newGrantLaunch(t, tc.name, manifest, "", "")
			g.o.armLaunchRecord()
			g.gate(t)

			cfg := jsonx.NewOrderedMap()
			if planned := g.o.plannedLoopholeNames("podman", cfg); slicesHave(planned, tc.name) {
				t.Errorf("plannedLoopholeNames = %v, must not include zero-grant %s", planned, tc.name)
			}

			cname := "yolo-zero-grant-" + tc.name + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
			socketsDir := hostServiceSocketsDir(cname, false)
			t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

			handles := g.o.startLoopholesMatching(loopholes.NewHostSet(nil), cname, "podman", cfg, g.o.loopholeAllow("podman", cfg))
			if len(handles) != 0 {
				t.Errorf("startLoopholesMatching returned %d handles, want 0 for zero-grant %s", len(handles), tc.name)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Errorf("host daemon spawned despite zero grants (marker %s exists: %v)", marker, err)
			}
			epFile := filepath.Join(socketsDir, tc.name+paths.ServiceEndpointExt)
			if _, err := os.Stat(epFile); !os.IsNotExist(err) {
				t.Errorf("endpoint file %s published despite zero grants: %v", epFile, err)
			}

			// No private grant file written for a skipped daemon, so live apply sees no running daemon.
			if live, err := loopholegrant.LiveFiles(t.Context(), loopholes.StateDirFor(tc.name), cname, g.ws); err != nil || len(live) != 0 {
				t.Errorf("LiveFiles = %+v (err %v), want empty for zero-grant-skipped %s", live, err, tc.name)
			}

			// The in-jail access snapshot still carries the standing for `yolo access`.
			snap, err := loopholegrant.ReadSnapshot(g.ws, g.o.launchID(), g.ws)
			if err != nil {
				t.Fatalf("ReadSnapshot: %v", err)
			}
			if len(snap.Loopholes) != 1 || snap.Loopholes[0].Loophole != tc.name ||
				snap.Loopholes[0].Kinds[tc.kind].Standing != tc.wantStanding {
				t.Errorf("access snapshot = %+v, want %s %s=%q", snap.Loopholes, tc.name, tc.kind, tc.wantStanding)
			}

			// Container argv omits YOLO_SERVICE_<NAME>_ENDPOINT and carries YOLO_LOOPHOLE_NO_GRANT_<SLUG>.
			args := g.o.loopholesRuntimeArgs(cfg, "podman", nil)
			var noGrantVal string
			for i := 0; i+1 < len(args); i++ {
				if args[i] != "-e" {
					continue
				}
				if strings.HasPrefix(args[i+1], tc.endpointEnv+"=") {
					t.Errorf("argv published %s despite zero grants: %v", tc.endpointEnv, args)
				}
				if strings.HasPrefix(args[i+1], tc.wantEnv+"=") {
					noGrantVal = strings.TrimPrefix(args[i+1], tc.wantEnv+"=")
				}
			}
			if noGrantVal == "" {
				t.Fatalf("argv missing %s: %v", tc.wantEnv, args)
			}
			parsed := loopholegrant.ParseEnvRefusal(noGrantVal, loopholegrant.Refusal{Client: "test-client"})
			if parsed.Standing != tc.wantStanding || parsed.Pack != tc.name || parsed.Kind != tc.kind || parsed.Access != tc.access {
				t.Errorf("parsed %s = %+v, want standing=%q pack=%q kind=%q access=%q",
					tc.wantEnv, parsed, tc.wantStanding, tc.name, tc.kind, tc.access)
			}
		})
	}
}

func TestAGrantFileIsWrittenForAGrantDeclaringLoopholeWithNoSettings(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "daemon.marker")
	g := newGrantLaunch(t, "journal", journalShaped(marker), "", "[requests.journal]\nread = true\n")
	g.gate(t)
	block, settings, path, _ := g.spawnAndReadGrantFile(t, marker)
	if len(settings) != 0 {
		t.Errorf("a loophole declaring no settings was handed settings %v", settings)
	}
	if got := block.Kinds["read"].Standing; got != loopholegrant.Granted {
		t.Errorf("the requested, approved kind stands %q, want granted", got)
	}
	if path == loopholes.SettingsFileFor("journal") || filepath.Dir(path) != loopholes.StateDirFor("journal") {
		t.Errorf("grant file %q is the stable settings path or outside the loophole's state dir", path)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the grant file outlived the daemon it was written for: %v", err)
	}
}

// audioShapedManifest is an unmediated grant-declaring manifest: two socket binds, a shipped file
// and a device, one kind `use`, no daemon.
const audioShapedManifest = `name = "audio"
description = "an audio-shaped fixture"
version = 1
transport = "none"
lifecycle = "external"
access = "use the host's microphone and speakers"
host_devices = ["/dev/null"]

[[host_bind_mounts]]
host = "${XDG_RUNTIME_DIR}/pulse/native"
container = "/run/pulse/native"
readonly = true

[[host_bind_mounts]]
host = "{loophole_dir}/asound.conf"
container = "/etc/alsa/conf.d/50-yolo-audio-alsa.conf"
readonly = true

[[grants]]
kind = "use"
text = "use your microphone and speakers"
`

// audioLaunch is newGrantLaunch over audioShapedManifest, outside any jail, with its socket present.
func audioLaunch(t *testing.T, userTOML, wsTOML string) grantLaunch {
	t.Helper()
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	if err := os.MkdirAll(filepath.Join(rt, "pulse"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt, "pulse", "native"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return newGrantLaunch(t, "audio", audioShapedManifest, userTOML, wsTOML)
}

func TestTheLaunchDisclosesAnUngrantedUnmediatedLoophole(t *testing.T) {
	g := audioLaunch(t, "", "")
	g.gate(t)
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	want := "  audio: selected, grants nothing here (not allowed on request by your config).\n" +
		"    To let this project ask:  yolo allow audio on_request use   then  yolo request audio use\n"
	if !strings.Contains(g.out.String(), want) {
		t.Fatalf("the pack disclosure does not state the standing:\n%s\nwant:\n%s", g.out.String(), want)
	}
	// And the argv carries none of its crossing.
	args := strings.Join(g.o.loopholesRuntimeArgs(jsonx.NewOrderedMap(), "podman", nil), " ")
	if strings.Contains(args, "/run/pulse/native") || strings.Contains(args, "--device") {
		t.Errorf("an ungranted unmediated loophole crossed: %s", args)
	}
}

func TestTheLaunchBindsAGrantedUnmediatedLoopholeAndSaysSo(t *testing.T) {
	g := audioLaunch(t, "[allow.audio]\non_request = [\"use\"]\n", "[requests.audio]\nuse = true\n")
	g.gate(t)
	args := strings.Join(g.o.loopholesRuntimeArgs(jsonx.NewOrderedMap(), "podman", nil), " ")
	if !strings.Contains(args, "/run/pulse/native") || !strings.Contains(args, "--device /dev/null") {
		t.Errorf("a granted unmediated loophole did not cross: %s", args)
	}
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	if !strings.Contains(g.out.String(), "audio: grants for this workspace: use") {
		t.Errorf("the disclosure does not name the grant in force:\n%s", g.out.String())
	}
	if strings.Contains(g.out.String(), "grants nothing here") {
		t.Errorf("a granted loophole was disclosed as granting nothing:\n%s", g.out.String())
	}
}

// A project's `requests.<pack> = "off"` withholds the user's `always` grant here
// (docs/reference/config/rulings.md LC-D18): the loophole crosses nothing, and the disclosure
// and the briefing say the project turns it off and name the project's own line, not a
// `yolo allow` the user already ran.
func TestTheLaunchDisclosesAGrantTheProjectWithholds(t *testing.T) {
	g := audioLaunch(t, "[allow.audio]\nalways = [\"use\"]\n", "[requests]\naudio = \"off\"\n")
	g.gate(t)
	args := strings.Join(g.o.loopholesRuntimeArgs(jsonx.NewOrderedMap(), "podman", nil), " ")
	if strings.Contains(args, "/run/pulse/native") {
		t.Errorf("a withheld loophole crossed: %s", args)
	}
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	want := "  audio: selected, grants nothing here (this project turns it off).\n" +
		"    To take it here:  remove this project's `requests.audio = \"off\"`"
	if !strings.Contains(g.out.String(), want) {
		t.Fatalf("the pack disclosure does not say the project withholds it:\n%s\nwant:\n%s", g.out.String(), want)
	}
	loops := briefingLoopholes(nil, g.o.loopholeGrantStandings("podman", nil))
	if len(loops) != 1 || !strings.Contains(loops[0].Standing, "which turns it off") ||
		strings.Contains(loops[0].Standing, "yolo allow") {
		t.Errorf("briefing standing %+v does not say the project turns it off", loops)
	}
}

func TestTheBriefingStatesEachLoopholesStanding(t *testing.T) {
	g := audioLaunch(t, "", "")
	g.gate(t)
	loops := briefingLoopholes(nil, g.o.loopholeGrantStandings("podman", nil))
	if len(loops) != 1 || loops[0].Name != "audio" {
		t.Fatalf("briefing loopholes %+v, want the selected audio fixture", loops)
	}
	if !strings.Contains(loops[0].Standing, "grants nothing in this project") ||
		!strings.Contains(loops[0].Standing, "yolo request audio use") {
		t.Errorf("briefing standing %q does not state the standing and the step", loops[0].Standing)
	}
	// With the topics inline, as an entry that stages no topic files writes them.
	text := jailcontent.BriefingContent(jailcontent.BriefingInput{Loopholes: loops, InlineTopics: true})
	if !strings.Contains(text, loops[0].Standing) {
		t.Errorf("the rendered briefing drops the standing:\n%s", text)
	}
}

// PD-8: a selected grant-declaring loophole this setup runs not at all tells its client so through
// the jail's environment, with the inert note's reason.
func TestAnInertGrantDeclaringLoopholeIsNamedInTheJailEnv(t *testing.T) {
	g := audioLaunch(t, "", "")
	args := g.o.loopholesRuntimeArgs(jsonx.NewOrderedMap(), "container", nil)
	name := paths.LoopholeInertEnv("audio")
	found := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-e" && strings.HasPrefix(args[i+1], name+"=") {
			found = strings.TrimPrefix(args[i+1], name+"=")
		}
	}
	if found == "" || !strings.Contains(found, "Apple Container") {
		t.Errorf("the inert loophole's variable %s = %q, want the backend's reason; argv %v", name, found, args)
	}
	if env := g.o.loopholeInertEnv("podman", nil); len(env) != 0 {
		t.Errorf("a loophole that runs here was named inert: %v", env)
	}
}

// TestKeeperPlanCarriesLaunchIDToAccessSnapshotAndGrantFile pins the fresh-launch path across
// the keeper boundary: armLaunchRecord -> keeperPlanFor / macosUserKeeperPlanFor -> newKeeper ->
// startLoopholesMatching -> publishLoopholeSettings. Without keeperPlan.LaunchID and newKeeper
// copying it to Options.accessLaunchID, the keeper falls back to a random 16-hex-char ID and
// writes .yolo/access/<hex>.json while the jail receives YOLO_LAUNCH_ID=L-..., causing
// `yolo access loopholes` inside the jail to report `absent`.
func TestKeeperPlanCarriesLaunchIDToAccessSnapshotAndGrantFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host shell fixture and uses stat(1)")
	}
	marker := filepath.Join(t.TempDir(), "daemon.marker")
	g := newGrantLaunch(t, "journal", journalShaped(marker), "[allow.journal]\nalways = [\"read\"]\n", "")
	g.o.armLaunchRecord()
	wantID := g.o.launchID()
	if !strings.HasPrefix(wantID, "L-") {
		t.Fatalf("launchID() = %q, want unified L-... id", wantID)
	}
	g.gate(t)

	cname := "yolo-keeper-launch-id-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	cfg := jsonx.NewOrderedMap()

	plan, err := g.o.keeperPlanFor(cfg, "podman", cname, stagedPacks{}, nil, nil, nil, "", "", []string{"podman", "run"}, &assembleInput{})
	if err != nil {
		t.Fatalf("keeperPlanFor: %v", err)
	}
	if plan.LaunchID != wantID {
		t.Fatalf("keeperPlanFor.LaunchID = %q, want %q", plan.LaunchID, wantID)
	}
	g.o.macosUserKey = &macosUserKeying{}
	macPlan, err := g.o.macosUserKeeperPlanFor(cfg, "macos-user", cname, stagedPacks{}, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("macosUserKeeperPlanFor: %v", err)
	}
	if macPlan.LaunchID != wantID {
		t.Fatalf("macosUserKeeperPlanFor.LaunchID = %q, want %q", macPlan.LaunchID, wantID)
	}

	k := newKeeper(plan, KeeperSeams{}, nil, nil, nil, nil)
	_ = k.o.startLoopholesMatching(loopholes.NewHostSet(nil), cname, "podman", cfg, k.o.loopholeAllow("podman", cfg))

	_, _, body := readSnapshotMarker(t, marker)
	copyPath := filepath.Join(t.TempDir(), "grant.json")
	if err := os.WriteFile(copyPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_, block, err := loopholegrant.Read(copyPath)
	if err != nil || block == nil {
		t.Fatalf("grant file read: block=%v err=%v", block, err)
	}
	if block.LaunchID != wantID {
		t.Errorf("grant block LaunchID = %q, want %q", block.LaunchID, wantID)
	}

	snap, err := loopholegrant.ReadSnapshot(g.ws, wantID, g.ws)
	if err != nil {
		t.Fatalf("ReadSnapshot(%q, %q): %v", g.ws, wantID, err)
	}
	if snap.LaunchID != wantID {
		t.Errorf("snapshot LaunchID = %q, want %q", snap.LaunchID, wantID)
	}
	if len(snap.Loopholes) != 1 || snap.Loopholes[0].Loophole != "journal" {
		t.Fatalf("snapshot loopholes = %+v, want [journal]", snap.Loopholes)
	}
	if got := snap.Loopholes[0].Kinds["read"].Standing; got != loopholegrant.Granted {
		t.Errorf("journal read standing = %q, want %q", got, loopholegrant.Granted)
	}
}

func TestBriefingLoopholesPropagatesClientBinAndGatesCoreSummaryOnGrant(t *testing.T) {
	const manifest = `name = "journal"
description = "Read the host's systemd journal from inside the jail (yolo-journalctl)."
client_bin = "yolo-journalctl"
access = "read the host's journal"
transport = "none"

[[grants]]
kind = "read"
text = "read your user journal"
requestable_by_default = true
`
	// Ungranted: ClientBin is still propagated for metadata, Standing is non-empty,
	// so core omits the Loopholes line.
	ungranted := newGrantLaunch(t, "journal", manifest, "", "")
	ungranted.gate(t)
	loopsOff := briefingLoopholes(nil, ungranted.o.loopholeGrantStandings("podman", nil))
	if len(loopsOff) != 1 || loopsOff[0].ClientBin != "yolo-journalctl" || loopsOff[0].Standing == "" {
		t.Fatalf("ungranted briefingLoopholes = %+v, want ClientBin=yolo-journalctl and non-empty Standing", loopsOff)
	}
	if core := jailcontent.BriefingContent(jailcontent.BriefingInput{Workspace: ungranted.ws, Loopholes: loopsOff}); strings.Contains(core, "- **Loopholes**:") {
		t.Errorf("ungranted loophole should not appear in core Loopholes line:\n%s", core)
	}

	// Granted: Standing is empty, so core shows `journal` (`yolo-journalctl`).
	granted := newGrantLaunch(t, "journal", manifest,
		"[allow.journal]\nalways = [\"read\"]\n", "")
	granted.gate(t)
	loopsOn := briefingLoopholes(nil, granted.o.loopholeGrantStandings("podman", nil))
	if len(loopsOn) != 1 || loopsOn[0].ClientBin != "yolo-journalctl" || loopsOn[0].Standing != "" {
		t.Fatalf("granted briefingLoopholes = %+v, want ClientBin=yolo-journalctl and empty Standing", loopsOn)
	}
	want := "- **Loopholes**: `journal` (`yolo-journalctl`)."
	if core := jailcontent.BriefingContent(jailcontent.BriefingInput{Workspace: granted.ws, Loopholes: loopsOn}); !strings.Contains(core, want) {
		t.Errorf("granted loophole missing %q in core:\n%s", want, core)
	}
}

// A mediated grant-declaring host service (including an [http_proxy] loophole with zero grants)
// is never disclosed as "running" before it has passed readiness or when startup fails / exits 1.
func TestMediatedHostServiceDisclosureRespectsReadiness(t *testing.T) {
	const flapboardManifest = `name = "flapboard"
description = "Flapboard HTTP auth proxy"
access = "reach flapboard"
transport = "loopback-tls"

[settings.url]
type = "string"
scope = "user"

[settings.token_file]
type = "string"
scope = "user"

[http_proxy]
listen = "127.0.0.1:8311"
caller_token = true
strip_headers = ["X-Actor"]

[http_proxy.inject_headers]
"X-Actor" = "{actor}"

[[grants]]
kind = "use"
text = "use flapboard"
requestable_by_default = true
`
	const wantSelected = "  flapboard: selected, grants nothing here (not requested by this project).\n" +
		"    To ask for this project:  yolo request flapboard use\n"
	const wantRunning = "  flapboard: running, grants nothing here (not requested by this project).\n" +
		"    To ask for this project:  yolo request flapboard use\n"

	// 1. Pre-readiness (container launch path runs notePackHostAccess before keeper starts services).
	g := newGrantLaunch(t, "flapboard", flapboardManifest, "", "")
	g.gate(t)
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	if !strings.Contains(g.out.String(), wantSelected) || strings.Contains(g.out.String(), "flapboard: running") {
		t.Fatalf("pre-readiness disclosure claimed running or missed selected:\n%s", g.out.String())
	}

	// 2. An unconfigured [http_proxy] is not started at all: the launch names the unset settings
	// and the command that sets them, rather than spawning a daemon that exits 1.
	g.o.helperPin = testPin()
	g.out.Reset()
	handles, _ := g.o.startLoopholesDisclosed("flapboard-exit1-test", "podman", jsonx.NewOrderedMap(), nil, nil)
	defer g.o.endServicesSession(handles)
	if strings.Contains(g.out.String(), "exited at startup") ||
		!strings.Contains(g.out.String(), "required setting url, token_file is unset") ||
		!strings.Contains(g.out.String(), "yolo config set allow.flapboard.url <value> --user") {
		t.Fatalf("expected the unset-settings skip line, got:\n%s", g.out.String())
	}
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	if !strings.Contains(g.out.String(), wantSelected) || strings.Contains(g.out.String(), "flapboard: running") {
		t.Fatalf("post-exit-1 disclosure claimed running or missed selected:\n%s", g.out.String())
	}

	// 3. Readiness timed out / cooperative refusal also keeps the verb non-running.
	for _, kind := range []hostservice.StartupKind{
		hostservice.StartupKindReadinessTimedOut,
		hostservice.StartupKindCooperativeRefusal,
	} {
		g.o.startupOutcomes = []hostservice.StartupOutcome{{Service: "flapboard", Kind: kind}}
		g.out.Reset()
		g.o.notePackHostAccess(nil, nil, nil)
		if !strings.Contains(g.out.String(), wantSelected) || strings.Contains(g.out.String(), "flapboard: running") {
			t.Fatalf("kind %s disclosure claimed running or missed selected:\n%s", kind, g.out.String())
		}
	}

	// 4. Readiness passed: StartupKindReady discloses "running".
	g.o.startupOutcomes = []hostservice.StartupOutcome{{Service: "flapboard", Kind: hostservice.StartupKindReady}}
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	if !strings.Contains(g.out.String(), wantRunning) {
		t.Fatalf("ready disclosure did not say running:\n%s", g.out.String())
	}

	// 5. Keeper roster path (macos-user): endpoint present discloses "running", absent discloses "selected".
	g.o.startupOutcomes = nil
	g.o.rosterEndpoints = map[string]string{hostServiceEnvVar("flapboard"): filepath.Join(g.ws, "flapboard.endpoint")}
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	if !strings.Contains(g.out.String(), wantRunning) {
		t.Fatalf("roster-ready disclosure did not say running:\n%s", g.out.String())
	}
	g.o.rosterEndpoints = map[string]string{}
	g.out.Reset()
	g.o.notePackHostAccess(nil, nil, nil)
	if !strings.Contains(g.out.String(), wantSelected) || strings.Contains(g.out.String(), "flapboard: running") {
		t.Fatalf("roster-missing disclosure claimed running or missed selected:\n%s", g.out.String())
	}
}
