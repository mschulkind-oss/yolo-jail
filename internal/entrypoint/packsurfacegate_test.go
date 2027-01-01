package entrypoint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

type surfaceGateFixture struct {
	home, workspace string
	packs           []*packload.Pack
	vars            map[string]string
	calls           int
	writerLines     bool
	current         *Env
	out, log        bytes.Buffer
}

func newSurfaceGateFixture(t *testing.T, mode string) *surfaceGateFixture {
	t.Helper()
	if _, err := os.ReadFile("/proc/self/mountinfo"); err != nil {
		t.Skip("gate requires readable mount topology")
	}
	f := &surfaceGateFixture{home: t.TempDir(), workspace: t.TempDir(), vars: map[string]string{}, packs: []*packload.Pack{overlayOwnerPack(t, mode)}}
	f.packs[0].Root = t.TempDir()
	f.packs[0].Landing = "acme"
	withCtxRoot(t, t.TempDir(), "acme")
	surfaceWriteHook = func() {
		f.calls++
		if f.writerLines {
			f.current.warn("surface writer warning")
			f.current.note("surface writer note")
		}
	}
	t.Cleanup(func() { surfaceWriteHook = nil })
	return f
}

func (f *surfaceGateFixture) boot(t *testing.T, change ...func(*Env)) *Env {
	t.Helper()
	f.calls = 0
	f.out.Reset()
	f.log.Reset()
	vars := map[string]string{}
	for k, v := range f.vars {
		vars[k] = v
	}
	e := &Env{Home: f.home, Workspace: f.workspace, Vars: vars, Stderr: &f.out, LogOnly: &f.log}
	f.current = e
	for _, fn := range change {
		fn(e)
	}
	ConfigurePackSurfaces(e, f.packs)
	return e
}

func (f *surfaceGateFixture) cleanBoot(t *testing.T, want int) *Env {
	t.Helper()
	e := f.boot(t)
	if len(e.GenFailures()) != 0 {
		t.Fatalf("render failed: %v\n%s", e.GenFailures(), f.out.String())
	}
	if f.calls != want {
		t.Fatalf("writeSurfaceThrough calls=%d, want %d\n%s", f.calls, want, f.log.String())
	}
	return e
}

func (f *surfaceGateFixture) warm(t *testing.T) *Env {
	t.Helper()
	f.cleanBoot(t, 1)
	e := f.cleanBoot(t, 1) // the first unchanged write is required to prove stability
	if _, ok := readBootCache(e).Surfaces["acme/settings"]; !ok {
		t.Fatal("unchanged write stored no record")
	}
	return f.cleanBoot(t, 0)
}

func (f *surfaceGateFixture) patch(t *testing.T, field string, value any) {
	t.Helper()
	c := &f.packs[0].Decl.Contributes[0]
	var surfaces []map[string]any
	if err := json.Unmarshal(c.Raw, &surfaces); err != nil {
		t.Fatal(err)
	}
	surfaces[0][field] = value
	raw, err := json.Marshal(surfaces)
	if err != nil {
		t.Fatal(err)
	}
	c.Raw = raw
}

// c5: a call-site assertion, through ConfigurePackSurfaces, for all three mechanisms.
// Bypassing the gate makes the final count 1 rather than 0; removing the dispatch call
// makes the preceding count 0 rather than 1. Neither mutation can leave this test green.
func TestSurfaceGateSkipsOnlyTheStableSurfaceWrite(t *testing.T) {
	for _, mode := range []string{manifest.ModeComputed, manifest.ModeRMW, manifest.ModeStateful} {
		t.Run(mode, func(t *testing.T) { f := newSurfaceGateFixture(t, mode); f.warm(t) })
	}
}

func TestSurfaceGateInputChangesRenderAgain(t *testing.T) {
	cases := map[string]func(*testing.T, *surfaceGateFixture, *Env){
		"declaration": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			f.patch(t, "managed", map[string]any{"telemetry": true})
		},
		"computed": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			writeHostFile(t, filepath.Join(f.packs[0].Root, "derive.lua"), `yolo.derive("acme", "settings", function(ctx) return { dynamic = { value = "new" } } end)`)
		},
		"other pack contribution": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			f.packs = append(f.packs, overlayContributorPack(t, "other", map[string]any{"extra": true}))
		},
		"build stamp": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			old := buildStamp()
			buildStampOnce.val = old + "-changed"
			t.Cleanup(func() { buildStampOnce.val = old })
		},
		"surface edit": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			setJSONKey(t, filepath.Join(f.home, ".acme/settings.json"), "telemetry", true)
		},
		"sidecar bytes": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			writeHostFile(t, prismLastRenderPath(e, "acme", "settings"), "{}\n")
		},
		"sidecar missing": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			if err := os.Remove(prismLastRenderPath(e, "acme", "settings")); err != nil {
				t.Fatal(err)
			}
		},
		"sidecar mode": func(t *testing.T, f *surfaceGateFixture, e *Env) {
			if err := os.Chmod(prismLastRenderPath(e, "acme", "settings"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"diagnostic wording": func(t *testing.T, f *surfaceGateFixture, e *Env) { f.vars["YOLO_JAIL_DIAG"] = "1" },
		"corrupt record":     func(t *testing.T, f *surfaceGateFixture, e *Env) { writeHostFile(t, e.bootCachePath(), "{broken") },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSurfaceGateFixture(t, manifest.ModeStateful)
			e := f.warm(t)
			change(t, f, e)
			f.cleanBoot(t, 1)
		})
	}
}

func TestSurfaceGateHostBytesRenderAgain(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeComputed)
	f.patch(t, "readsHost", true)
	root := t.TempDir()
	ctx := withCtxRoot(t, root, "acme")
	hf, ok := packload.SurfaceHostFile(surfaceNamed(t, f.packs[0], "acme/settings"))
	if !ok {
		t.Fatal("fixture has no host layer")
	}
	source := packload.CtxPath("acme", hf)
	report, _ := json.Marshal(map[string]any{"delivery": "supported", "delivered": []string{source}})
	f.vars[packload.HostLayerEnvVar] = string(report)
	host := filepath.Join(ctx, "settings.json")
	writeHostFile(t, host, `{"host":"before"}`)
	f.warm(t)
	writeHostFile(t, host, `{"host":"after"}`)
	f.cleanBoot(t, 1)
	if got := jsonKey(t, filepath.Join(f.home, ".acme/settings.json"), "host"); got != "after" {
		t.Fatalf("host layer=%v", got)
	}
}

func TestSurfaceGateNoRecordAfterChangedOrRefusedWrite(t *testing.T) {
	for _, mode := range []string{manifest.ModeComputed, manifest.ModeRMW, manifest.ModeStateful} {
		t.Run(mode, func(t *testing.T) {
			f := newSurfaceGateFixture(t, mode)
			e := f.cleanBoot(t, 1)
			if len(readBootCache(e).Surfaces) != 0 {
				t.Fatal("first write stored a record despite changing files")
			}
			if mode == manifest.ModeRMW {
				writeHostFile(t, filepath.Join(f.home, ".acme/settings.json"), "{broken")
				e = f.cleanBoot(t, 1)
				if len(readBootCache(e).Surfaces) != 0 {
					t.Fatal("refused write stored a record")
				}
				if !strings.Contains(f.out.String(), "NOT modified") {
					t.Fatalf("missing refusal: %s", f.out.String())
				}
			}
		})
	}
}

func TestSurfaceGateNoRecordAfterFailedWrite(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeComputed)
	e := f.warm(t)
	beginSurfaceCache(e)
	s := surfaceNamed(t, f.packs[0], "acme/settings")
	// Change an input without changing a file, then supply a write failure. This pins the
	// failure disposition independently of the filesystem fault which caused that failure.
	g := beginSurfaceWrite(e, manifest.ModeComputed, s, surfaceLayers{computed: map[string]any{"new": true}}, nil)
	if g.hit || g.capture == nil {
		t.Fatal("expected a recordable miss")
	}
	g.finish(e, surfaceWrite{}, errors.New("write failed"))
	endSurfaceCache(e)
	if len(readBootCache(e).Surfaces) != 0 {
		t.Fatal("failed write retained a record")
	}
}

func TestSurfaceGateRejectsUnsafeSideFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "unreadable"} {
		t.Run(kind, func(t *testing.T) {
			f := newSurfaceGateFixture(t, manifest.ModeComputed)
			e := f.warm(t)
			p := prismOverlayPath(e, "acme", "settings")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symlink":
				target := filepath.Join(t.TempDir(), "overlay")
				writeHostFile(t, target, "{}")
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(p, 0o755); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				writeHostFile(t, p, "{}")
				if err := os.Chmod(p, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
				if _, err := os.ReadFile(p); err == nil {
					t.Skip("account can read mode-000 files")
				}
			}
			e = f.cleanBoot(t, 1)
			if len(readBootCache(e).Surfaces) != 0 {
				t.Fatal("unsafe side file stored a record")
			}
		})
	}
	// A regular bind mount, unlike a directory, could otherwise prove a false steady state.
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Skip("no mount topology")
	}
	if !mountPointIn(string(mounts), "/etc/hosts") {
		t.Skip("no regular /etc/hosts mount")
	}
	if _, ok := surfaceSnapshot([]string{"/etc/hosts"}); ok {
		t.Fatal("regular mount point was recordable")
	}
}

func TestSurfaceGateReplaysWriterLinesAndStillRunsDerive(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeStateful)
	f.writerLines = true
	writeHostFile(t, filepath.Join(f.packs[0].Root, "derive.lua"), newerAPIDeriveLua)
	f.warm(t)
	for _, text := range []string{"surface writer warning", "api_from_a_newer_yolo"} {
		if !strings.Contains(f.out.String(), text) {
			t.Errorf("hit dropped %q: %s", text, f.out.String())
		}
	}
	if !strings.Contains(f.log.String(), "surface writer note") {
		t.Errorf("hit dropped note: %s", f.log.String())
	}
	// The derive's unknown-API notice is outside the captured write: replay alone cannot
	// produce it. A real derive still runs on the hit, as do the surrounding loop's reports.
	e := f.current
	rec := readBootCache(e).Surfaces["acme/settings"]
	for _, line := range rec.Lines {
		if strings.Contains(line.Text, "api_from_a_newer_yolo") {
			t.Fatal("derive notice leaked into writer record")
		}
	}
	path := filepath.Join(f.home, ".acme/settings.json")
	setJSONKey(t, path, "theme", "agent-theme")
	setJSONKey(t, path, "telemetry", true)
	f.cleanBoot(t, 1)
	if jsonKey(t, path, "theme") != "agent-theme" || jsonKey(t, path, "telemetry") != false {
		t.Fatalf("edit was not captured / managed key restored: %s", readBytes(t, path))
	}
	if !bytes.Contains(readBytes(t, prismOverlayPath(e, "acme", "settings")), []byte("agent-theme")) {
		t.Fatal("edit missing from overlay")
	}
	logPath := filepath.Join(prismSidecarDir(e), "capture.log")
	before := readBytes(t, logPath)
	f.cleanBoot(t, 1)
	f.cleanBoot(t, 0)
	if !bytes.Equal(before, readBytes(t, logPath)) {
		t.Fatal("unchanged render/hit appended a capture-log line")
	}
	if !strings.Contains(f.out.String(), "captured in-jail edits") {
		t.Fatal("hit dropped actual capture disclosure")
	}
}

func TestSurfaceGateSessionCaptureRunsBeforeAHit(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, "", "acme", false)
	e, _ := j.pass(t, "", "acme", false)
	if len(readBootCache(e).Surfaces) == 0 {
		t.Fatal("shared boot stored no records")
	}
	j.cleanPass(t, sessionA, "acme", true)
	aSettings := filepath.Join(j.sessionHome(t, sessionA), "settings.json")
	setJSONKey(t, aSettings, "theme", "captured-after-warm-boot")
	j.cleanPass(t, "", "acme", false)
	if got := jsonKey(t, j.shared("settings.json"), "theme"); got != "captured-after-warm-boot" {
		t.Fatalf("session capture skipped: %v", got)
	}
}

func TestSurfaceGateSessionHomesAndCaptureOnlyNeverRecord(t *testing.T) {
	for _, kind := range []string{"surface redirect", "baseline redirect", "capture only"} {
		t.Run(kind, func(t *testing.T) {
			f := newSurfaceGateFixture(t, manifest.ModeStateful)
			f.warm(t)
			for i := 0; i < 3; i++ {
				e := f.boot(t, func(e *Env) {
					switch kind {
					case "surface redirect":
						e.session = &render.Session{Redirects: []render.Redirect{{From: filepath.Join(f.home, ".acme"), To: filepath.Join(f.home, "session")}}}
					case "baseline redirect":
						e.session = &render.Session{SidecarDir: filepath.Join(f.workspace, "session-baselines"), Surfaces: map[manifest.SurfaceKey]bool{{Agent: "acme", Name: "settings"}: true}}
					case "capture only":
						e.captureOnly = true
					}
				})
				if f.calls != 1 {
					t.Fatalf("session/capture write skipped: %d", f.calls)
				}
				if len(readBootCache(e).Surfaces) != 0 {
					t.Fatal("session/capture pass stored a record")
				}
			}
		})
	}
}

func TestSurfaceGateDoesNotGateHostOrCheck(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeComputed)
	e := f.warm(t)
	f.calls = 0
	if err := configureOnePack(e, f.packs[0]); err != nil {
		t.Fatal(err)
	}
	if f.calls != 1 {
		t.Fatalf("single-pack probe gated: %d writes", f.calls)
	}
	home := t.TempDir()
	for i := 0; i < 3; i++ {
		f.calls = 0
		if _, err := RenderHostPack(f.packs[0], home, render.OwnershipOwn, false, nil, nil); err != nil {
			t.Fatal(err)
		}
		if f.calls != 1 {
			t.Fatalf("host render gated: %d writes", f.calls)
		}
	}
}

func TestSurfaceGateRecordsSurviveOtherFamiliesAndPruneOnlyUnplanned(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeStateful)
	e := f.warm(t)
	want := readBootCache(e).Surfaces
	storeBootCache(e, "example", bootCacheRecord{InputDigest: "example"})
	dropBootCacheFamily(e, "example")
	if !reflect.DeepEqual(want, readBootCache(e).Surfaces) {
		t.Fatal("other family dropped surface records")
	}
	// Session skips are planned but not written; retain their record.
	f.boot(t, func(e *Env) { e.session = &render.Session{Skips: []string{filepath.Join(f.home, ".acme")}} })
	if !reflect.DeepEqual(want, readBootCache(e).Surfaces) {
		t.Fatal("planned but unwritten surface lost record")
	}
	f.packs = nil
	e = f.boot(t)
	if len(readBootCache(e).Surfaces) != 0 {
		t.Fatal("unplanned surface retained record")
	}
}

func TestSurfaceGateTypedDigestIsFaithfulOrFailsClosed(t *testing.T) {
	digest := func(v any) (string, bool) {
		h := sha256.New()
		ok := surfaceDigestValue(surfaceDigester{digester{h}}, reflect.ValueOf(v), 0)
		return hex.EncodeToString(h.Sum(nil)), ok
	}
	a := jsonx.NewOrderedMap()
	a.Set("a", 1)
	a.Set("b", 2)
	b := jsonx.NewOrderedMap()
	b.Set("b", 2)
	b.Set("a", 1)
	for _, pair := range [][2]any{{1, float64(1)}, {nil, []byte{}}, {[]byte(nil), []byte{}}, {a, b}, {map[string]any{"a": 1}, map[string]any{"a": float64(1)}}} {
		x, ok := digest(pair[0])
		y, ok2 := digest(pair[1])
		if !ok || !ok2 || x == y {
			t.Fatalf("aliased distinct typed inputs: %#v", pair)
		}
	}
	cycle := map[string]any{}
	cycle["self"] = cycle
	for _, v := range []any{func() {}, make(chan int), math.NaN(), math.Inf(1), cycle, struct{ private string }{"hidden"}} {
		if _, ok := digest(v); ok {
			t.Fatalf("unsupported value accepted: %T", v)
		}
	}
}

func TestSurfaceGateFingerprintsEveryContributionAndRMWNoticeInput(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeRMW)
	e := f.warm(t)
	s := surfaceNamed(t, f.packs[0], "acme/settings")
	base := func() *surfaceContribs {
		return &surfaceContribs{overlays: []agentcfg.Overlay{{Pack: "one", Data: map[string]any{"x": 1}}}, lists: []agentcfg.ListContribution{{Pack: "two", Path: "/items", Add: []any{"a"}, Remove: []any{"b"}, RemoveMatching: []string{"c"}}}, providerKeys: []agentcfg.OwnedLeaf{{Pointer: "/key", Matches: regexp.MustCompile("old")}}}
	}
	checks := map[string]func(*surfaceContribs){
		"overlay pack": func(c *surfaceContribs) { c.overlays[0].Pack = "different" }, "overlay data": func(c *surfaceContribs) { c.overlays[0].Data = "different" }, "overlay append": func(c *surfaceContribs) { c.overlays[0].AppendArrays = true },
		"list pack": func(c *surfaceContribs) { c.lists[0].Pack = "different" }, "list path": func(c *surfaceContribs) { c.lists[0].Path = "/other" }, "list add": func(c *surfaceContribs) { c.lists[0].Add = []any{"different"} }, "list remove": func(c *surfaceContribs) { c.lists[0].Remove = []any{"different"} }, "list patterns": func(c *surfaceContribs) { c.lists[0].RemoveMatching = []string{"different"} },
		"provider pointer": func(c *surfaceContribs) { c.providerKeys[0].Pointer = "/different" }, "provider pattern": func(c *surfaceContribs) { c.providerKeys[0].Matches = regexp.MustCompile("different") },
	}
	fingerprint := func(c *surfaceContribs) string {
		v, ok := surfaceFingerprint(e, manifest.ModeRMW, s, surfaceLayers{}, c, nil, nil)
		if !ok {
			t.Fatal("unrecordable fixture")
		}
		return v
	}
	want := fingerprint(base())
	for name, change := range checks {
		t.Run(name, func(t *testing.T) {
			c := base()
			change(c)
			if fingerprint(c) == want {
				t.Fatal("input omitted from fingerprint")
			}
		})
	}
	notices := map[string]func(){
		"withheld source": func() { e.mcpWithheld = map[manifest.SurfaceKey]mcpWithholding{s.Key(): {source: "new"}} },
		"withheld servers": func() {
			e.mcpWithheld = map[manifest.SurfaceKey]mcpWithholding{s.Key(): {servers: map[string]string{"new": "cap"}}}
		},
		"gated reach":     func() { e.mcpGatedReach = map[string][]string{"new": {"acme"}} },
		"remote withheld": func() { e.remoteMCPWithheld = map[string]map[string]string{"acme": {"new": "reason"}} },
		"platform withheld": func() {
			e.mcpPlatformWithheld = map[manifest.SurfaceKey]map[string]string{s.Key(): {"new": "platform"}}
		},
		"superseded": func() { e.mcpSuperseded = map[string]map[string]string{"acme": {"new": "replacement"}} },
	}
	for name, change := range notices {
		t.Run(name, func(t *testing.T) {
			before := fingerprint(base())
			change()
			if fingerprint(base()) == before {
				t.Fatal("notice input omitted")
			}
		})
	}
}

func TestSurfaceGateRetiresMatchingCopyOnHitWithoutExtraComposeWhenAbsent(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeStateful)
	f.patch(t, "retireIfMatchesRender", []string{"old.json"})
	composed := 0
	composeAloneHook = func() { composed++ }
	t.Cleanup(func() { composeAloneHook = nil })
	f.warm(t)
	if composed != 0 {
		t.Fatalf("absent old copy caused %d extra composes", composed)
	}
	old := filepath.Join(f.home, ".acme/old.json")
	writeHostFile(t, old, string(readBytes(t, filepath.Join(f.home, ".acme/settings.json"))))
	f.cleanBoot(t, 0)
	if composed != 1 {
		t.Fatalf("present old copy caused %d composes, want 1", composed)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("matching old copy survived hit: %v", err)
	}
}

func TestSurfaceGateRejectsHostOnlyAndUnencodableInputs(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeStateful)
	e := f.warm(t)
	s := surfaceNamed(t, f.packs[0], "acme/settings")
	for _, c := range []*surfaceContribs{{hostLeaves: map[string]any{}}, {hostClears: []string{}}, {hostLeafClears: []string{}}} {
		beginSurfaceCache(e)
		g := beginSurfaceWrite(e, manifest.ModeStateful, s, surfaceLayers{}, c)
		if g.hit || g.capture != nil || g.digest != "" {
			t.Fatal("host-only inputs were recordable")
		}
		endSurfaceCache(e)
	}
	beginSurfaceCache(e)
	g := beginSurfaceWrite(e, manifest.ModeStateful, s, surfaceLayers{computed: map[string]any{"unsupported": func() {}}}, nil)
	if g.hit || g.capture != nil || g.digest != "" {
		t.Fatal("unencodable input was recordable")
	}
	endSurfaceCache(e)
	if len(readBootCache(e).Surfaces) != 0 {
		t.Fatal("unencodable input retained a record")
	}
}

func TestSurfaceGateFingerprintPathsLayersAndEverySideFile(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeStateful)
	e := f.warm(t)
	s := surfaceNamed(t, f.packs[0], "acme/settings")
	paths := surfaceGatePaths(e, s)
	before, ok := surfaceSnapshot(paths)
	if !ok {
		t.Fatal("snapshot failed")
	}
	fingerprint := func(l surfaceLayers, ps []string, state map[string]surfaceFileState) string {
		v, ok := surfaceFingerprint(e, manifest.ModeStateful, s, l, nil, ps, state)
		if !ok {
			t.Fatal("fingerprint failed")
		}
		return v
	}
	want := fingerprint(surfaceLayers{}, paths, before)
	for name, l := range map[string]surfaceLayers{
		"empty host distinct from absent": {hostBytes: []byte{}},
		"declared in-full":                {inFull: []string{"/dynamic"}},
		"reserved selection":              {computed: map[string]any{agentcfg.SelectionKey: map[string]any{"model": "new"}}},
	} {
		t.Run(name, func(t *testing.T) {
			if fingerprint(l, paths, before) == want {
				t.Fatal("layer input omitted")
			}
		})
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			for _, kind := range []string{"absent", "content", "special mode"} {
				state := map[string]surfaceFileState{}
				for k, v := range before {
					state[k] = v
				}
				changed := state[path]
				switch kind {
				case "absent":
					changed.Present = !changed.Present
				case "content":
					changed.Hash += "changed"
				case "special mode":
					changed.Mode ^= uint32(os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
				}
				state[path] = changed
				if fingerprint(surfaceLayers{}, paths, state) == want {
					t.Fatalf("omitted %s state", kind)
				}
			}
		})
	}
	moved := append([]string(nil), paths...)
	moved[0] += "-moved"
	if fingerprint(surfaceLayers{}, moved, before) == want {
		t.Fatal("resolved path omitted")
	}
	oldHome := e.Home
	e.Home += "-moved"
	if fingerprint(surfaceLayers{}, paths, before) == want {
		t.Fatal("home omitted")
	}
	e.Home = oldHome
	e.Workspace += "-moved"
	if fingerprint(surfaceLayers{}, paths, before) == want {
		t.Fatal("workspace omitted")
	}
}

func TestSurfaceGateNeverStoresAdoptionOrMigration(t *testing.T) {
	for name, w := range map[string]surfaceWrite{"adoption": {archived: "archive"}, "migration": {firstMigration: true}} {
		t.Run(name, func(t *testing.T) {
			f := newSurfaceGateFixture(t, manifest.ModeStateful)
			e := f.warm(t)
			beginSurfaceCache(e)
			s := surfaceNamed(t, f.packs[0], "acme/settings")
			g := beginSurfaceWrite(e, manifest.ModeStateful, s, surfaceLayers{computed: map[string]any{"new": true}}, nil)
			if g.hit || g.capture == nil {
				t.Fatal("expected recordable miss")
			}
			g.finish(e, w, nil)
			endSurfaceCache(e)
			if len(readBootCache(e).Surfaces) != 0 {
				t.Fatal("adopting/migrating write stored a record")
			}
		})
	}
}

func TestSurfaceGateDigestsTheGatedAnswerRatherThanOnlyItsMap(t *testing.T) {
	f := newSurfaceGateFixture(t, manifest.ModeRMW)
	e := f.warm(t)
	s := surfaceNamed(t, f.packs[0], "acme/settings")
	e.mcpGated = map[string]map[string][]string{"": {"server": {"TOKEN"}}}
	before, ok := surfaceFingerprint(e, manifest.ModeRMW, s, surfaceLayers{}, nil, nil, nil)
	if !ok {
		t.Fatal("unrecordable fixture")
	}
	writeHostFile(t, AgentEnvFile(e.Home, "acme"), "# own environment\n")
	after, ok := surfaceFingerprint(e, manifest.ModeRMW, s, surfaceLayers{}, nil, nil, nil)
	if !ok || before == after {
		t.Fatal("agent env file changed mcpGatedFor's answer without invalidating fingerprint")
	}
}

func TestSurfaceGateDigestFramesNULContainingStrings(t *testing.T) {
	digest := func(parts ...string) string {
		h := sha256.New()
		d := surfaceDigester{digester{h}}
		d.str(parts...)
		return hex.EncodeToString(h.Sum(nil))
	}
	if digest("a\x00b", "c") == digest("a", "b\x00c") {
		t.Fatal("NUL separator aliased distinct strings")
	}
}
