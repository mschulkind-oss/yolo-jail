package integration

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// THE DELTA ARCHIVE ON THE TWO MAC BACKENDS, THROUGH THE REAL LAUNCH PATH.
//
// deliverViaArchive (internal/image/autoload.go, deltaarchive.go) hands a Mac runtime an
// oci-archive that leaves out the layers the runtime already holds. Everything about it that a
// Linux machine can check is checked on Linux: archivedelta_test.go pins the placeholder
// behaviour against the real copier and the over-claim retry against a real REMOTE podman. What
// is left is what only a Mac can confirm (docs/reference/image-staging-vs-baking.md,
// "The delta archive"), and these tests run it as CI instead of by hand:
//
//   - TestMacArchiveDeliveryReusesLayers — both backends. Two throwaway workspaces, two real
//     `yolo run` launches: IMAGE A (the stock image, no `packages:`) first, then IMAGE B
//     (`packages: ["hello"]`). A must actually be delivered (the preloaded image must not
//     short-circuit it) and B must go out as a delta: the copy report line names exactly the
//     layers B has that A does not, the archive is small, nothing retries, `hello` runs.
//   - TestMacArchiveFailClosedOnAppleContainer — a MEASUREMENT, reported and never failed on
//     its answer: does `container image load` exit nonzero, leaving no image, when the archive's
//     manifest names a blob neither the archive nor the content store holds? yolo's one retry
//     fires only on a nonzero exit, so this is the premise the Apple Container half rests on.
//   - TestMacArchiveFirstLoadCompressionOnPodman — a MEASUREMENT for OQ-LR2: a cold `podman
//     load` of image A from the uncompressed oci-archive yolo writes, against the same image
//     as a gzip oci-archive. Numbers only; no delivery code changes on its account.
//
// Every timing lands in the job's step summary ($GITHUB_STEP_SUMMARY) as well as the log.
//
// # Terms
//
//   - IMAGE A / IMAGE B: coined by the research doc's Mac commands and kept. A is `.#ociImage`
//     with no extras; B is the same flake with YOLO_EXTRA_PACKAGES=macArchivePackagesJSON.
//   - PRESENT SET, DELTA ARCHIVE: as defined in internal/image/deltaarchive.go.
//
// # The gate
//
// Selected by the same computed `go test -list` + zero-selection refusal the macOS jobs already
// use for their own suites, under the prefix macArchiveTestPrefix, and declared by the step that
// scheduled them (macArchiveDeclareEnv names the backend). Undeclared — every developer machine,
// every nightly shard that lists these among `.*` — they skip. Declared, anything that stops
// them from running is a failure, because a skip here is indistinguishable from a pass.
//
// # Hermetic yolo state
//
// Each test gives its launches a PRIVATE ~/.local/share/yolo-jail (macArchivePrivateState),
// where every other container test links the machine's real one back in. That is the only way
// the present sets are knowable in advance: Apple Container's present set is yolo's own
// delivery records, and on the maintainer's self-hosted Mac the real state dir holds records
// for whatever images that machine delivered last week. Only `cache/` is re-linked, so the
// jail's npm and mise downloads stay warm; nothing in the delivery path lives there.

// macArchiveDeclareEnv is how a CI step says which backend it scheduled these tests on:
// "podman" or "container". See the gate.
const macArchiveDeclareEnv = "YOLO_TEST_MAC_ARCHIVE_DELIVERY"

// macArchiveTestPrefix is the required name prefix, so a job's `go test -list '^TestMacArchive…'`
// selects exactly these and cannot silently miss one.
const macArchiveTestPrefix = "TestMacArchive"

// macArchivePackagesJSON is image B's `packages:` list, exactly as YOLO_EXTRA_PACKAGES spells it.
//
// ⚠ TWO-LANGUAGE PIN: nightly-macos.yml's `build-image` (x86_64-linux) and `push-arm-image-cache`
// (aarch64-linux) realize `.#ociImage` with this value so B's Linux closure is in Cachix — a Mac
// can substitute a Linux derivation but cannot build one. TestArchiveDeliveryWorkflowsRealizeImageB
// fails if the workflow and this constant disagree.
const macArchivePackagesJSON = `["hello"]`

// macArchiveLaunchTimeout bounds one launch here. A first delivery on the Intel runner is a
// full 3.45 GB `podman load` (10–33 min measured, research doc) PLUS a cold container start,
// which is more than YOLO_TEST_JAIL_TIMEOUT is sized for elsewhere. The job's step cap is the
// outer bound.
func macArchiveLaunchTimeout() time.Duration {
	const floor = 45 * time.Minute
	if d := jailTimeout(); d > floor {
		return d
	}
	return floor
}

// requireMacArchiveDelivery gates a test on the job that declared it, and returns the declared
// runtime. only, when non-empty, restricts the test to one backend: a job that declared the
// OTHER one skips it, which is a legitimate skip (it is the other job's measurement).
func requireMacArchiveDelivery(t *testing.T, only string) string {
	t.Helper()
	if !strings.HasPrefix(t.Name(), macArchiveTestPrefix) {
		t.Fatalf("%s is behind requireMacArchiveDelivery and is not named %s… — the CI steps "+
			"select these with `go test -list '^%s…'`, so it would never run. Rename it.",
			t.Name(), macArchiveTestPrefix, macArchiveTestPrefix)
	}
	if testing.Short() {
		t.Skip("skipping Mac archive-delivery test (-short)")
	}
	declared := strings.TrimSpace(os.Getenv(macArchiveDeclareEnv))
	if declared == "" {
		t.Skipf("skipping Mac archive-delivery test: set %s=podman|container in the job that "+
			"schedules it", macArchiveDeclareEnv)
	}
	if declared != "podman" && declared != "container" {
		t.Fatalf("%s=%q: want podman or container", macArchiveDeclareEnv, declared)
	}
	if only != "" && declared != only {
		t.Skipf("%s is a %s-only check and this job declared %s=%s", t.Name(), only,
			macArchiveDeclareEnv, declared)
	}
	var why string
	switch {
	case goruntime.GOOS != "darwin":
		why = "these are the Mac half of the delta archive and this is " + goruntime.GOOS
	case declared == "container":
		if out, err := exec.Command("container", "system", "status").CombinedOutput(); err != nil {
			// Apple Container 1.8.0+ in an Aqua session: status fails while the API answers,
			// so image ls is the second opinion.
			if _, lsErr := exec.Command("container", "image", "ls").CombinedOutput(); lsErr != nil {
				why = "`container system status` failed: " + err.Error() + ": " + strings.TrimSpace(string(out))
			}
		}
	default:
		if out, err := exec.Command("podman", "info").CombinedOutput(); err != nil {
			why = "`podman info` failed (is the Podman Machine up?): " + err.Error() + ": " +
				lastLines(string(out), 5)
		}
	}
	if why != "" {
		t.Fatalf("%s=%s, so this run was SCHEDULED to exercise the delta archive on %s, and it "+
			"cannot: %s. A skip here would read as a pass.", macArchiveDeclareEnv, declared,
			declared, why)
	}
	// Past this point nothing legitimately skips: the job declared the backend and it is here.
	t.Cleanup(func() {
		if t.Skipped() {
			t.Errorf("%s SKIPPED after its gate confirmed %s on a run that declared %s — "+
				"something inside the test gave up, and on this job that is a defect, not a skip",
				t.Name(), declared, macArchiveDeclareEnv)
		}
	})
	return declared
}

// macArchivePrivateState replaces the isolated home's link to the machine's yolo state dir with
// a private directory, re-linking only `cache/`. See the file header for why.
//
// Call it AFTER requireJail (which made the isolated home it edits). Its cleanup is registered
// after t.TempDir's, so it runs first and can clear a tree the jail wrote with modes RemoveAll
// cannot unlink through (removeWorkspaceTree).
func macArchivePrivateState(t *testing.T) {
	t.Helper()
	home := os.Getenv("HOME")
	if hostHome == "" || home == "" || home == hostHome {
		t.Fatalf("macArchivePrivateState needs requireJail's isolated home first (HOME=%q, machine home=%q)",
			home, hostHome)
	}
	state := paths.GlobalStorageUnder(home)
	if fi, err := os.Lstat(state); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(state); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeWorkspaceTree(t, state) })
	realCache := filepath.Join(paths.GlobalStorageUnder(hostHome), "cache")
	if err := os.MkdirAll(realCache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := userSymlink(realCache, filepath.Join(state, "cache")); err != nil {
		t.Fatal(err)
	}
}

// macArchiveEnv is what every launch here adds to the launcher's environment.
//
// YOLO_NO_AUTO_IMAGE_REAP is not incidental: the reaper's retention set is one pointer per
// workspace in the state dir, and a PRIVATE state dir knows only this test's two workspaces — so
// on a machine with other jail images (the maintainer's Mac) a reap would take them. The hatch
// exists for "a launch against a store with images worth keeping" (autoreapimages.go).
func macArchiveEnv(rt string) runOption {
	return withEnv("YOLO_SETUP="+setupForRuntime(rt), paths.TimingEnv+"=1", "YOLO_NO_AUTO_IMAGE_REAP=1")
}

// macArchiveImages is what the realize phase produced.
type macArchiveImages struct {
	flake            string // the flake the launches build from
	a, b             string // image.json store paths
	copier           string // the skopeo binary
	layersA, layersB []image.LayerInfo
	realize          []string // summary rows: what each nix build did and how long it took
	// realizeAttr is the same timed, reported `nix build` for one more attribute — the Linux
	// copier TestMacArchiveFirstLoadInVMCopierOnPodman runs inside the VM. It closes over the
	// test that called macArchiveRealize, so it is only valid inside that test.
	realizeAttr func(label, attr, pkgs string) string
}

// macArchiveFlakeRoot is the immutable runtime flake paired with TestMain's matched launcher.
func macArchiveFlakeRoot() string { return bundleRoot }

// nix's own summary of a build plan: "these 12 paths will be fetched (…)" / "this path will be
// fetched (…)", and the same two shapes for derivations "will be built".
var (
	nixWillBuildRe = regexp.MustCompile(`(?:these (\d+) derivations|this derivation) will be built`)
	nixWillFetchRe = regexp.MustCompile(`(?:these (\d+) paths|this path) will be fetched(?: \(([^)]*)\))?`)
)

// nixPlanCount is the count a nixWill*Re match names: the number, or 1 for the singular form.
func nixPlanCount(m []string) string {
	if m == nil {
		return "0"
	}
	if m[1] == "" {
		return "1"
	}
	return m[1]
}

// macArchiveRealize realizes A, B and the copier, timing each and recording what nix says it
// FETCHED versus BUILT — the nightly's own comments say no run has been instrumented to show a
// Mac substituting the image rather than building it, and this is that instrument.
//
// A plain `nix build`, deliberately not through a launch: a darwin launch whose build fails
// tries the Linux-builder offload, which has never worked on the Intel runner, and the failure
// would then be a slow timeout naming the wrong thing. Here it is nix's own refusal, at once.
func macArchiveRealize(t *testing.T) macArchiveImages {
	t.Helper()
	m := macArchiveImages{flake: macArchiveFlakeRoot()}
	build := func(label, attr, pkgs string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
		defer cancel()
		argv := append(append([]string{}, image.NixFlakeFlags()...),
			"build", "--impure", "--no-link", "--print-out-paths", attr)
		cmd := exec.CommandContext(ctx, "nix", argv...)
		cmd.Dir = m.flake
		cmd.Env = append(envWithout("YOLO_EXTRA_PACKAGES"), "YOLO_EXTRA_PACKAGES="+pkgs)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		start := time.Now()
		err := cmd.Run()
		took := time.Since(start).Round(time.Second)
		se := stderr.String()
		fm := nixWillFetchRe.FindStringSubmatch(se)
		fetched := nixPlanCount(fm) + " paths"
		if fm != nil && fm[2] != "" {
			fetched += " (" + fm[2] + ")"
		}
		built := nixPlanCount(nixWillBuildRe.FindStringSubmatch(se)) + " derivations"
		row := fmt.Sprintf("| %s | `%s` | %s | %s | %s |", label, attr, took, fetched, built)
		m.realize = append(m.realize, row)
		if err != nil {
			t.Fatalf("realizing %s (%s, YOLO_EXTRA_PACKAGES=%q) failed after %s: %v\n\n"+
				"On the Intel nightly runner this means a Linux derivation was neither in a "+
				"substituter nor buildable here: the Mac has no Linux builder, so the closure "+
				"must come from Cachix, which nightly-macos.yml's `build-image` job fills — check "+
				"that it ran for this flake.nix/flake.lock and that CACHIX_AUTH_TOKEN is set. On "+
				"the Apple Container Mac it is the aarch64 closure (`push-arm-image-cache`) or the "+
				"Apple Container builder (NIX_CONFIG builders).\n\nnix said (last lines):\n%s",
				label, attr, pkgs, took, err, lastLines(se, 30))
		}
		var outs []string
		for _, l := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				outs = append(outs, l)
			}
		}
		if len(outs) == 0 {
			t.Fatalf("nix build %s printed no out path", attr)
		}
		// The copier has more than one output (bin and man); the image has one.
		for _, p := range outs {
			if _, err := os.Stat(image.ImageCopierBinary(p)); err == nil {
				return p
			}
		}
		return outs[0]
	}
	m.a = build("image A", image.ImageAttrDefault, "")
	m.b = build("image B", image.ImageAttrDefault, macArchivePackagesJSON)
	m.copier = image.ImageCopierBinary(build("copier", image.ImageCopierAttr, ""))
	if _, err := os.Stat(m.copier); err != nil {
		t.Fatalf("the realized copier has no %s: %v", m.copier, err)
	}
	var err error
	if m.layersA, err = image.ReadLayerInventory(m.a); err != nil || len(m.layersA) == 0 {
		t.Fatalf("image A's inventory: %d layers, %v", len(m.layersA), err)
	}
	if m.layersB, err = image.ReadLayerInventory(m.b); err != nil || len(m.layersB) == 0 {
		t.Fatalf("image B's inventory: %d layers, %v", len(m.layersB), err)
	}
	if m.a == m.b {
		t.Fatalf("image A and image B are the same store path (%s): YOLO_EXTRA_PACKAGES=%s did "+
			"not reach the flake, so there is no delta to measure", m.a, macArchivePackagesJSON)
	}
	m.realizeAttr = build
	return m
}

func envWithout(key string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, key+"=") {
			env = append(env, kv)
		}
	}
	return env
}

// macRun runs argv with a deadline and returns its combined output and exit code (-1 when it
// did not run or was killed).
func macRun(timeout time.Duration, argv ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		return string(out), ee.ExitCode()
	}
	return string(out) + "\n" + err.Error(), -1
}

// macStdout is macRun reading STDOUT only, for the probes whose output is parsed: a podman
// remote client can print connection warnings on stderr, and they must not read as image IDs.
func macStdout(timeout time.Duration, argv ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
	if err == nil {
		return string(out), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		return string(out), ee.ExitCode()
	}
	return string(out), -1
}

func macImagePresent(rt, ref string) bool {
	_, rc := macRun(2*time.Minute, rt, "image", "inspect", ref)
	return rc == 0
}

// macEvictImage makes ref's IMAGE absent from rt — every name it carries, not just ref, since on
// podman a second tag (the stock tag, :latest) keeps the layers and so the present set alive.
// Never forced: a force would also remove a container running on it, which on a developer's Mac
// is a live jail. Returns whether ref existed.
func macEvictImage(t *testing.T, rt, ref string) bool {
	t.Helper()
	if !macImagePresent(rt, ref) {
		return false
	}
	if rt == "container" {
		out, _ := macRun(5*time.Minute, "container", "image", "rm", ref)
		if macImagePresent(rt, ref) {
			t.Fatalf("could not remove %s from Apple Container — is a container using it? (stop "+
				"the jails running on it and re-dispatch)\n%s", ref, out)
		}
		return true
	}
	id, _ := macStdout(2*time.Minute, "podman", "image", "inspect", "--format", "{{.Id}}", ref)
	id = strings.TrimSpace(id)
	tags, _ := macStdout(2*time.Minute, "podman", "image", "inspect", "--format",
		"{{range .RepoTags}}{{println .}}{{end}}", ref)
	var log strings.Builder
	for _, tag := range strings.Fields(tags) {
		out, _ := macRun(5*time.Minute, "podman", "rmi", tag)
		log.WriteString(out)
	}
	if macImagePresent(rt, ref) || (id != "" && macImagePresent(rt, id)) {
		t.Fatalf("could not remove %s (image %s) from podman — is a container using it?\n%s",
			ref, id, log.String())
	}
	return true
}

// archiveReport is the copy report line an archive delivery prints
// (image.CopyReport.ArchiveString).
type archiveReport struct {
	sentLayers, reusedLayers int
	sent, reused, archive    string // as printed ("27 MB", "3.2 GB")
	runtime                  string
}

var archiveReportRe = regexp.MustCompile(`Copied image: (\d+) layer\(s\), ([0-9.]+ [MG]B) sent; ` +
	`(\d+) layer\(s\), ([0-9.]+ [MG]B) reused from ([A-Za-z0-9_-]+)'s store \(a ([0-9.]+ [MG]B) archive\)`)

// parseArchiveReports returns every archive copy-report line in out.
func parseArchiveReports(out string) []archiveReport {
	var rs []archiveReport
	for _, m := range archiveReportRe.FindAllStringSubmatch(out, -1) {
		s, _ := strconv.Atoi(m[1])
		r, _ := strconv.Atoi(m[3])
		rs = append(rs, archiveReport{sentLayers: s, sent: m[2], reusedLayers: r, reused: m[4],
			runtime: m[5], archive: m[6]})
	}
	return rs
}

// printedSizeBytes turns FormatImageSize's output back into bytes (to its rounding).
func printedSizeBytes(s string) int64 {
	f := strings.Fields(s)
	if len(f) != 2 {
		return -1
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return -1
	}
	switch f[1] {
	case "GB":
		return int64(v * (1 << 30))
	case "MB":
		return int64(v * (1 << 20))
	}
	return -1
}

var perfEndRe = regexp.MustCompile(`(?m) end +([a-z_]+\.[a-z_.]+) +dur=([0-9.]+)s`)

// launchSpans reads every span duration a YOLO_TIMING launch recorded in
// <workspace>/.yolo/logs/host-perf.log, by name: image.*, and the launch.* spans around them
// (launch.auto_load_image, launch.run_with_proxy), without which the delivery table cannot show
// what a skipped build saved of the whole launch.
func launchSpans(ws string) map[string]string {
	spans := map[string]string{}
	b, err := os.ReadFile(filepath.Join(ws, ".yolo", "logs", "host-perf.log"))
	if err != nil {
		return spans
	}
	for _, m := range perfEndRe.FindAllStringSubmatch(string(b), -1) {
		spans[m[1]] = m[2] + "s"
	}
	return spans
}

// TestLaunchSpansReadsEverySpanByName pins perfEndRe and launchSpans against the line shape
// perf.formatLine writes (a pure parse, so it runs under -short): the delivery table reads the
// launch.* spans beside image.*, and the concurrent-launch test reads image.copy_lock through the
// same expression.
func TestLaunchSpansReadsEverySpanByName(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".yolo", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	log := "2026-10-08T00:00:00.000Z start  launch.auto_load_image\n" +
		"2026-10-08T00:00:01.000Z end    image.nix_build  dur=3.250s\n" +
		"2026-10-08T00:00:02.000Z end    launch.auto_load_image  dur=4.100s\n" +
		"2026-10-08T00:00:03.000Z note   image.copy_lock  waited\n" +
		"2026-10-08T00:00:09.000Z end    launch.run_with_proxy  dur=6.900s\n"
	if err := os.WriteFile(filepath.Join(ws, ".yolo", "logs", "host-perf.log"), []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	got := launchSpans(ws)
	want := map[string]string{"image.nix_build": "3.250s", "launch.auto_load_image": "4.100s", "launch.run_with_proxy": "6.900s"}
	if len(got) != len(want) {
		t.Errorf("launchSpans = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("span %s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
}

func spanOr(spans map[string]string, name string) string {
	if v, ok := spans[name]; ok {
		return v
	}
	return "n/a"
}

// stepSummary writes lines to the log and, in CI, to the job's step summary.
func stepSummary(t *testing.T, lines ...string) {
	t.Helper()
	for _, l := range lines {
		t.Log(l)
	}
	p := os.Getenv("GITHUB_STEP_SUMMARY")
	if p == "" {
		return
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Logf("could not append to the step summary %s: %v", p, err)
		return
	}
	defer f.Close()
	_, _ = io.WriteString(f, strings.Join(lines, "\n")+"\n")
}

func lastLines(s string, n int) string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, "\n")
}

func digestSet(layers []image.LayerInfo) map[string]struct{} {
	s := map[string]struct{}{}
	for _, l := range layers {
		s[l.Digest] = struct{}{}
	}
	return s
}

// splitByPresence returns how many of layers are in present, and the bytes of those that are not.
func splitByPresence(layers []image.LayerInfo, present map[string]struct{}) (inPresent int, missingBytes int64) {
	for _, l := range layers {
		if _, ok := present[l.Digest]; ok {
			inPresent++
		} else {
			missingBytes += l.Size
		}
	}
	return inPresent, missingBytes
}

// macPresentNow is the present set the NEXT delivery on rt will compute, asked the way
// production asks it: podman's own store, or (Apple Container) the delivery records in this
// test's private state whose ref is still loaded.
func macPresentNow(t *testing.T, rt string) map[string]struct{} {
	t.Helper()
	if rt == "podman" {
		return image.PresentLayerDigests(rt, func(argv []string) (string, bool) {
			out, rc := macStdout(2*time.Minute, argv...)
			return out, rc == 0
		})
	}
	present := map[string]struct{}{}
	for ref, layers := range macDeliveryRecords(t) {
		if macImagePresent(rt, ref) {
			for _, d := range layers {
				present[d] = struct{}{}
			}
		}
	}
	return present
}

// macDeliveryRecords reads the Apple Container delivery records in this test's (private) state
// dir: ref → layer digests. deltaarchive.go's deliveryRecord is the format.
func macDeliveryRecords(t *testing.T) map[string][]string {
	t.Helper()
	dir := paths.ImageDeliveryDirUnder(os.Getenv("HOME"))
	matches, _ := filepath.Glob(filepath.Join(dir, "*.delivered.json"))
	recs := map[string][]string{}
	for _, p := range matches {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var r struct {
			Ref    string   `json:"ref"`
			Layers []string `json:"layers"`
		}
		if json.Unmarshal(b, &r) == nil && r.Ref != "" {
			recs[r.Ref] = r.Layers
		}
	}
	return recs
}

// macDelivery is one real launch and what it reported.
type macDelivery struct {
	res    result
	wall   time.Duration
	report archiveReport
	spans  map[string]string
}

// macDeliver launches ws with script and asserts what EVERY delivery here must show: the jail
// ran, a delivery happened (no stock-tag short-circuit, a load was needed), exactly one archive
// report line for this runtime, and no retry.
func macDeliver(t *testing.T, rt, label, ws, script, wantStdout string) macDelivery {
	t.Helper()
	start := time.Now()
	res := runYolo(t, ws, script, macArchiveEnv(rt), withTimeout(macArchiveLaunchTimeout()))
	d := macDelivery{res: res, wall: time.Since(start).Round(time.Second), spans: launchSpans(ws)}
	out := res.combined()
	if res.rc != 0 || !strings.Contains(res.stdout, wantStdout) {
		t.Fatalf("%s: the launch did not run its command (rc=%d, want %q on stdout)\nstdout:\n%s\nstderr:\n%s",
			label, res.rc, wantStdout, lastLines(res.stdout, 60), lastLines(res.stderr, 60))
	}
	if strings.Contains(out, "Image build skipped") {
		t.Fatalf("%s: the launch matched a STOCK TAG and delivered nothing — the preload "+
			"short-circuit this test exists to get past:\n%s", label, lastLines(out, 40))
	}
	if !strings.Contains(out, "Image load needed") {
		t.Fatalf("%s: the launch found its image already loaded, so nothing was delivered. The "+
			"eviction before it did not take.\n%s", label, lastLines(out, 40))
	}
	reps := parseArchiveReports(out)
	if len(reps) != 1 {
		t.Fatalf("%s: want exactly one archive copy report (`Copied image: … reused from %s's "+
			"store (a … archive)`), got %d. Without it this launch did not take the archive arm "+
			"(deliverViaArchive) at all.\n%s", label, rt, len(reps), lastLines(out, 60))
	}
	d.report = reps[0]
	if d.report.runtime != rt {
		t.Errorf("%s: the report names %q's store, want %q", label, d.report.runtime, rt)
	}
	if strings.Contains(out, "retrying once with the full archive") {
		t.Errorf("%s: the delta was REFUSED and retried with the full archive — the present set "+
			"over-claimed, or the loader will not import a layout with blobs left out:\n%s",
			label, lastLines(out, 60))
	}
	if strings.Contains(out, "the image copier wrote") {
		t.Errorf("%s: the copier ignored placeholders and wrote blobs the store already holds "+
			"(archivedelta_test.go's TestPlaceholderSeedingIsHonoredByTheRealCopier is the Linux "+
			"pin for this):\n%s", label, lastLines(out, 40))
	}
	return d
}

// TestMacArchiveDeliveryReusesLayers delivers image A and then image B through real launches in
// two throwaway workspaces, and asserts B went out as a delta over A.
//
// HOW THE PRELOAD IS KEPT FROM ANSWERING. Both jobs have a jail image around before this runs —
// apple-container.yml's `just load` plus its parity launches, and on a developer's podman a
// stock tag. Three things could make A's launch deliver nothing, and each is removed:
//
//   - A's CONTENT REF (`yolo-jail:<key of A's store path>`) — the name the launch inspects. It is
//     evicted first; on podman every other name on that image goes too, since a surviving tag
//     keeps the layers and so the present set.
//   - The STOCK TAG (`yolo-jail:stock-<identity>`, written by both runtimes) — the pre-build
//     short-circuit (stockimage.go). Evicted the same way. The launch would print "Image
//     build skipped", which macDeliver fails on.
//   - Stale DELIVERY RECORDS (Apple Container's present set) — the private state dir holds none.
//
// `yolo-jail:latest` from `just load` is left alone: a launch never resolves it, and Apple
// Container's present set does not read the store. On podman it IS in the present set if it
// shares layers with A, which is why the expected reuse for A is computed, not assumed zero.
func TestMacArchiveDeliveryReusesLayers(t *testing.T) {
	rt := requireMacArchiveDelivery(t, "")
	requireJail(t)
	macArchivePrivateState(t)
	imgs := macArchiveRealize(t)

	refA, refB := image.JailImageRef(rt, imgs.a), image.JailImageRef(rt, imgs.b)
	// Both runtimes write the stock tag (Apple Container since 2026-11-12, through
	// `container image tag`), so both evict it, or A's launch prints "Image build skipped".
	stockRef := ""
	if id, ok := image.EvalImageIdentity(imgs.flake); ok {
		stockRef = image.StockImageRef(rt, id)
	}
	hadA := macEvictImage(t, rt, refA)
	hadStock := stockRef != "" && macEvictImage(t, rt, stockRef)
	macEvictImage(t, rt, refB)
	t.Cleanup(func() {
		// B is this test's; A only if it was not here before (it is recreated either way).
		macEvictImage(t, rt, refB)
		if !hadA {
			macEvictImage(t, rt, refA)
		}
		if stockRef != "" && !hadStock && !hadA {
			macEvictImage(t, rt, stockRef)
		}
	})

	// ── Image A: the first delivery ──
	presentA := macPresentNow(t, rt)
	wantReusedA, _ := splitByPresence(imgs.layersA, presentA)
	wsA := writeProject(t, `{}`)
	a := macDeliver(t, rt, "image A", wsA, `echo MAC-ARCHIVE-A-OK`, "MAC-ARCHIVE-A-OK")
	if !macImagePresent(rt, refA) {
		t.Fatalf("image A's launch succeeded but %s is not in %s — the launch built a different "+
			"store path than %s (a different flake?), so nothing below describes it", refA, rt, imgs.a)
	}
	if a.report.sentLayers+a.report.reusedLayers != len(imgs.layersA) ||
		a.report.reusedLayers != wantReusedA {
		t.Errorf("image A: report says %d sent + %d reused; A has %d layers of which %d were "+
			"already in %s's store before the launch", a.report.sentLayers, a.report.reusedLayers,
			len(imgs.layersA), wantReusedA, rt)
	}
	if rt == "container" {
		if got := macDeliveryRecords(t)[refA]; len(got) != len(imgs.layersA) {
			t.Errorf("image A: no delivery record for %s with its %d layers under %s (got %d) — "+
				"the NEXT delivery's present set is built from this record (OQ-LR3)",
				refA, len(imgs.layersA), paths.ImageDeliveryDirUnder(os.Getenv("HOME")), len(got))
		}
	}

	// ── Image B: the delta ──
	presentB := macPresentNow(t, rt)
	wantReusedB, missingBytes := splitByPresence(imgs.layersB, presentB)
	if wantReusedB == 0 {
		t.Fatalf("before B's launch, %s's present set holds none of B's %d layers, so there is "+
			"no delta to observe — A's delivery did not leave its layers where the next "+
			"delivery looks for them", rt, len(imgs.layersB))
	}
	wsB := writeProject(t, `{"packages": `+macArchivePackagesJSON+`}`)
	b := macDeliver(t, rt, "image B", wsB, `hello`, "Hello, world!")
	if b.report.reusedLayers != wantReusedB || b.report.sentLayers != len(imgs.layersB)-wantReusedB {
		t.Errorf("image B: report says %d sent, %d reused; want %d sent (B's layers A lacks) and "+
			"%d reused", b.report.sentLayers, b.report.reusedLayers,
			len(imgs.layersB)-wantReusedB, wantReusedB)
	}
	// The archive is the layers it carries plus a manifest and a config: allow the printed
	// rounding and some metadata, nothing like a second copy of A.
	archB := printedSizeBytes(b.report.archive)
	if limit := missingBytes + 64<<20; archB < 0 || archB > limit {
		t.Errorf("image B: the delta archive is %s, want at most ~%s (B's layers A lacks, plus "+
			"metadata) — the left-out layers were written anyway", b.report.archive,
			image.FormatImageSize(limit))
	}
	if archA := printedSizeBytes(a.report.archive); a.report.reusedLayers == 0 && archA > 0 && archB*4 > archA {
		t.Errorf("image B's archive (%s) is not small beside image A's full archive (%s)",
			b.report.archive, a.report.archive)
	}
	if rt == "container" {
		if _, ok := macDeliveryRecords(t)[refB]; !ok {
			t.Errorf("image B: no delivery record for %s under %s", refB,
				paths.ImageDeliveryDirUnder(os.Getenv("HOME")))
		}
	}

	note := ""
	if rt == "container" && macImagePresent(rt, "yolo-jail:latest") {
		// Apple Container's present set is yolo's records, which the private state dir starts
		// without — so A's ARCHIVE was full. Its content store is another matter: `just load`
		// put this image there under :latest, so the import can skip every blob and A's time
		// is not a cold one.
		note = "_Note: `yolo-jail:latest` (from `just load`) was loaded, so Apple Container's " +
			"content store already held A's blobs; A's archive was full but its import was not cold._"
	}
	stepSummary(t,
		fmt.Sprintf("### Delta-archive delivery through a real launch — %s (%s)", rt, goruntime.GOARCH),
		"",
		"| realize | attr | took | substituted | built |",
		"| --- | --- | --- | --- | --- |",
		strings.Join(imgs.realize, "\n"),
		"",
		"| delivery | layers sent | layers reused | archive | `image.layer_copy` (copy+tar+load) | `image.nix_build` | `launch.auto_load_image` | `launch.run_with_proxy` | whole launch |",
		"| --- | --- | --- | --- | --- | --- | --- | --- | --- |",
		fmt.Sprintf("| A — stock, first | %d (%s) | %d (%s) | %s | %s | %s | %s | %s | %s |",
			a.report.sentLayers, a.report.sent, a.report.reusedLayers, a.report.reused,
			a.report.archive, spanOr(a.spans, "image.layer_copy"), spanOr(a.spans, "image.nix_build"),
			spanOr(a.spans, "launch.auto_load_image"), spanOr(a.spans, "launch.run_with_proxy"), a.wall),
		fmt.Sprintf("| B — `packages: %s` | %d (%s) | %d (%s) | %s | %s | %s | %s | %s | %s |",
			macArchivePackagesJSON, b.report.sentLayers, b.report.sent, b.report.reusedLayers,
			b.report.reused, b.report.archive, spanOr(b.spans, "image.layer_copy"),
			spanOr(b.spans, "image.nix_build"), spanOr(b.spans, "launch.auto_load_image"),
			spanOr(b.spans, "launch.run_with_proxy"), b.wall),
		"",
		note,
		"",
	)
}

// ─────────────────────────────────────────────────────────────────────────────────────────
// Apple Container: does a delta with a blob nobody holds FAIL CLOSED?
// ─────────────────────────────────────────────────────────────────────────────────────────

// TestMacArchiveFailClosedOnAppleContainer is the research doc's step 2b, and a MEASUREMENT:
// both answers pass, and only a run that failed to conduct the experiment is red (the rule
// TestAppleContainerReachesHostLoopback states at length).
//
// THE QUESTION. deliverViaArchive retries a failed delta once with the full archive, and it can
// only notice the failure as a NONZERO EXIT from `container image load`. If Apple Container
// instead exits 0 on a manifest naming a blob that neither the archive nor its content store
// holds, an over-claimed present set leaves an image that inspects as present and cannot run —
// and yolo would never retry. deltaarchive.go calls this premise SOURCED and unrun.
//
// THE ARCHIVE is yolo's own delta, made by the production path (AutoLoadImage with image B and a
// present set claiming every one of B's layers, so it carries a manifest and a config and no
// layer at all), with ONE CHANGE: a fabricated layer appended to the manifest and the config's
// diff_ids, under a random digest (failClosedProbeArchive). That is what makes the missing blob
// certain rather than likely. The research doc's version — the delta for B loaded into a store
// "without A" — depends on what the content store kept from earlier runs, and on a persistent
// Mac nobody here had verified that the store drops orphaned blobs. MEASURED 2026-12-19 on the
// Mac: `container image prune --all` and `container volume prune` reclaimed 17.65 GB and 2.15 GB
// (verified by `df`). Plain `container image rm` alone has not been checked separately. The image
// is renamed to a throwaway ref so nothing real is touched, and removed afterwards however it came
// out.
func TestMacArchiveFailClosedOnAppleContainer(t *testing.T) {
	rt := requireMacArchiveDelivery(t, "container")
	requireJail(t)
	macArchivePrivateState(t)
	imgs := macArchiveRealize(t)

	refB := image.JailImageRef(rt, imgs.b)
	macEvictImage(t, rt, refB) // or AutoLoadImage finds it and never builds an archive
	nonce := strconv.FormatInt(time.Now().UnixNano(), 36)
	probeRef := image.JailImageRepository(rt) + ":failclosed-" + nonce
	t.Cleanup(func() { _, _ = macRun(2*time.Minute, "container", "image", "rm", probeRef) })

	var (
		calls    int
		probe    failClosedProbe
		probeErr error
		loadOut  string
		loadRC   int
		left     bool
		listed   bool
	)
	var out bytes.Buffer
	o := image.AutoLoadOptions{
		Runtime:        rt,
		RepoRoot:       imgs.flake,
		IsMacOS:        true,
		Out:            &out,
		BuildStorePath: func(string, []any, string) (string, []string) { return imgs.b, nil },
		BuildOffload:   func(string, []any, string) (string, []string) { return "", nil },
		BuildCopier:    func(string) (string, []string) { return imgs.copier, nil },
		EvalIdentity:   func(string) (string, bool) { return "", false },
		PresentDigests: func() map[string]struct{} { return digestSet(imgs.layersB) },
		LoadArchive: func(path string) bool {
			calls++
			if calls > 1 {
				return false // never the full-archive retry: that is not what is measured
			}
			dst := filepath.Join(resolvedTempDir(t), "failclosed.oci-archive")
			probe, probeErr = failClosedProbeArchive(path, dst, probeRef)
			if probeErr != nil {
				return true
			}
			loadOut, loadRC = macRun(10*time.Minute, "container", "image", "load", "-i", dst)
			left = macImagePresent(rt, probeRef)
			ls, _ := macRun(2*time.Minute, "container", "image", "ls", "--quiet")
			listed = strings.Contains(ls, probeRef)
			// true, so AutoLoadImage stops here: the record it then writes is in the private
			// state dir and is discarded with it.
			return true
		},
	}
	image.AutoLoadImage(o)
	if calls == 0 {
		t.Fatalf("the delivery never reached the loader, so nothing was measured:\n%s", out.String())
	}
	if probeErr != nil {
		t.Fatalf("could not build the fail-closed probe archive from yolo's delta: %v\n%s", probeErr, out.String())
	}
	if probe.layerBlobs != 0 {
		t.Logf("NOTE: yolo's delta carried %d layer blob(s) although every layer was claimed "+
			"present; the probe drops them, so the over-claim still stands", probe.layerBlobs)
	}
	if loadRC == -1 {
		t.Fatalf("`container image load` did not complete (killed or not started), so nothing "+
			"was measured:\n%s", loadOut)
	}

	ver, _ := macRun(time.Minute, "container", "--version")
	var verdict string
	switch {
	case loadRC != 0 && !left:
		verdict = fmt.Sprintf("FAILS CLOSED — exit %d, no image left. The premise holds: an "+
			"over-claimed present set makes the load fail, and yolo's single retry with the full "+
			"archive fires.", loadRC)
	case loadRC == 0 && left:
		verdict = "⚠ LOADS AN IMAGE WITH A MISSING BLOB — exit 0 and the image inspects as " +
			"present. yolo's retry fires only on a nonzero exit, so an over-claim on this " +
			"release would leave an image that cannot run. The Apple Container present set " +
			"(delivery records, OQ-LR3) then needs a check after the load, or the registry route."
	case loadRC == 0:
		verdict = "exit 0 but NO image under the probe ref — the load silently did nothing. " +
			"yolo would report success for an image that is not there; its inspect-before-run " +
			"is then the only thing that notices."
	default:
		verdict = fmt.Sprintf("exit %d BUT an image was left under the probe ref — the retry "+
			"fires, and a half-written image remains beside the full one.", loadRC)
	}
	t.Logf("AC-FAIL-CLOSED (%s): %s\nload output:\n%s", strings.TrimSpace(ver), verdict, lastLines(loadOut, 20))
	stepSummary(t,
		"### Apple Container fail-closed check (a delta naming a blob no store holds)",
		"",
		fmt.Sprintf("- `container --version`: %s", strings.TrimSpace(ver)),
		fmt.Sprintf("- manifest names %d layers; the archive holds none of them; one (`%s…`) exists nowhere",
			probe.manifestLayers, probe.phantom[:19]),
		fmt.Sprintf("- `container image load` exit: **%d**; image left: **%v** (listed: %v)", loadRC, left, listed),
		"- verdict: "+verdict,
		"",
	)
}

// failClosedProbe describes the archive failClosedProbeArchive wrote.
type failClosedProbe struct {
	phantom        string // the fabricated layer digest
	manifestLayers int    // layers the rewritten manifest names
	layerBlobs     int    // layer blobs the INPUT archive carried (a delta claiming all: 0)
}

// failClosedProbeArchive rewrites the oci-archive at src into dst with one fabricated layer
// appended, renamed to ref. The result is a coherent image — every digest matches its content,
// the config's diff_ids list the manifest's layers — whose one blob exists nowhere.
//
// Only the metadata is carried over (oci-layout, index.json, the new manifest and config).
// Layer blobs in src are dropped: the probe's point is that the manifest names blobs the archive
// does not hold. Pure file work, so TestFailClosedProbeArchiveIsCoherent pins it on Linux.
func failClosedProbeArchive(src, dst, ref string) (failClosedProbe, error) {
	var p failClosedProbe
	files, blobs, layerBlobs, err := readSmallOCIArchive(src)
	if err != nil {
		return p, err
	}
	p.layerBlobs = layerBlobs
	idx, err := decodeJSONObject(files["index.json"])
	if err != nil {
		return p, fmt.Errorf("index.json: %w", err)
	}
	manifests, _ := idx["manifests"].([]any)
	if len(manifests) != 1 {
		return p, fmt.Errorf("index.json names %d manifests, want 1", len(manifests))
	}
	desc, _ := manifests[0].(map[string]any)
	mdig, _ := desc["digest"].(string)
	man, err := decodeJSONObject(blobs[mdig])
	if err != nil {
		return p, fmt.Errorf("manifest %s: %w", mdig, err)
	}
	cdesc, _ := man["config"].(map[string]any)
	cdig, _ := cdesc["digest"].(string)
	cfg, err := decodeJSONObject(blobs[cdig])
	if err != nil {
		return p, fmt.Errorf("config %s: %w", cdig, err)
	}

	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return p, err
	}
	sum := sha256.Sum256(random)
	p.phantom = "sha256:" + hex.EncodeToString(sum[:])

	layers, _ := man["layers"].([]any)
	layers = append(layers, map[string]any{
		"mediaType": "application/vnd.oci.image.layer.v1.tar",
		"digest":    p.phantom,
		"size":      json.Number("4096"),
	})
	man["layers"] = layers
	p.manifestLayers = len(layers)
	rootfs, _ := cfg["rootfs"].(map[string]any)
	if rootfs == nil {
		return p, fmt.Errorf("config %s has no rootfs", cdig)
	}
	diffs, _ := rootfs["diff_ids"].([]any)
	rootfs["diff_ids"] = append(diffs, p.phantom) // uncompressed: digest == diffID
	if hist, ok := cfg["history"].([]any); ok {
		cfg["history"] = append(hist, map[string]any{"created_by": "yolo fail-closed probe: a layer no store holds"})
	}

	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		return p, err
	}
	newC := sha256Digest(cfgBytes)
	cdesc["digest"], cdesc["size"] = newC, json.Number(strconv.Itoa(len(cfgBytes)))
	manBytes, err := json.Marshal(man)
	if err != nil {
		return p, err
	}
	newM := sha256Digest(manBytes)
	desc["digest"], desc["size"] = newM, json.Number(strconv.Itoa(len(manBytes)))
	ann, _ := desc["annotations"].(map[string]any)
	if ann == nil {
		ann = map[string]any{}
		desc["annotations"] = ann
	}
	ann["org.opencontainers.image.ref.name"] = ref
	idxBytes, err := json.Marshal(idx)
	if err != nil {
		return p, err
	}

	layout := files["oci-layout"]
	if layout == nil {
		layout = []byte(`{"imageLayoutVersion":"1.0.0"}`)
	}
	return p, writeOCIArchive(dst, []ociEntry{
		{"oci-layout", layout},
		{"index.json", idxBytes},
		{"blobs/sha256/" + strings.TrimPrefix(newC, "sha256:"), cfgBytes},
		{"blobs/sha256/" + strings.TrimPrefix(newM, "sha256:"), manBytes},
	})
}

type ociEntry struct {
	name string
	data []byte
}

func sha256Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func decodeJSONObject(b []byte) (map[string]any, error) {
	if b == nil {
		return nil, errors.New("missing")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // sizes stay integers through the round trip
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// readSmallOCIArchive reads an oci-archive's top-level files and every blob under 1 MiB
// (manifests, configs), counting the larger blobs without reading them.
func readSmallOCIArchive(path string) (files map[string][]byte, blobs map[string][]byte, large int, err error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, nil, 0, err
	}
	defer fh.Close()
	files, blobs = map[string][]byte{}, map[string][]byte{}
	tr := tar.NewReader(fh)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, 0, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := strings.TrimPrefix(h.Name, "./")
		if hexd, ok := strings.CutPrefix(name, "blobs/sha256/"); ok {
			if h.Size >= 1<<20 {
				large++
				continue
			}
			b, err := io.ReadAll(tr)
			if err != nil {
				return nil, nil, 0, err
			}
			blobs["sha256:"+hexd] = b
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, nil, 0, err
		}
		files[name] = b
	}
	return files, blobs, large, nil
}

func writeOCIArchive(dst string, entries []ociEntry) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(f)
	for _, d := range []string{"blobs/", "blobs/sha256/"} {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: d, Mode: 0o755}); err != nil {
			f.Close()
			return err
		}
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: e.name, Mode: 0o644,
			Size: int64(len(e.data))}); err != nil {
			f.Close()
			return err
		}
		if _, err := tw.Write(e.data); err != nil {
			f.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ─────────────────────────────────────────────────────────────────────────────────────────
// OQ-LR2: the first load, uncompressed (what yolo writes) against gzip.
// ─────────────────────────────────────────────────────────────────────────────────────────

// TestMacArchiveFirstLoadCompressionOnPodman times a COLD `podman load` of image A twice — from
// the uncompressed oci-archive yolo's own writer produces, and from a gzip oci-archive of the
// same image — and reports both. A MEASUREMENT for OQ-LR2 ("measure the candidates … then build
// what measurably wins"): nothing is asserted about which is faster, and no delivery code
// changes on it.
//
// The uncompressed archive comes from AutoLoadImage itself (empty present set, the real copier,
// yolo's tar), with the loader seam timing the real `podman load -i` — so the number is the load
// of exactly the file a first delivery hands podman. The gzip archive is skopeo's own
// `oci-archive:` destination, whose default for an OCI destination is gzip (deltaarchive.go's
// ociAcceptUncompressedFlag says why yolo overrides that); its layer media types are checked, so
// a copier that stopped compressing fails this as a broken instrument instead of reporting two
// uncompressed numbers.
//
// COLD means A's image is evicted before each load, and the report says how many of A's layers
// the store held anyway (other jail images). On the nightly's fresh machine that is zero. One
// sample each, uncompressed first; the summary says so.
func TestMacArchiveFirstLoadCompressionOnPodman(t *testing.T) {
	rt := requireMacArchiveDelivery(t, "podman")
	requireJail(t)
	macArchivePrivateState(t)
	imgs := macArchiveRealize(t)
	refA := image.JailImageRef(rt, imgs.a)
	loadTimeout := macArchiveLaunchTimeout()

	// ── uncompressed, through yolo's own writer ──
	hadA := macEvictImage(t, rt, refA)
	if hadA {
		t.Logf("%s was loaded before this measurement and has been evicted for it", refA)
	}
	// A failure between the load and the eviction below must not leave this test's copy behind.
	t.Cleanup(func() { macEvictImage(t, rt, refA) })
	warmU, _ := splitByPresence(imgs.layersA, macPresentNow(t, rt))
	var (
		writeU, loadU time.Duration
		sizeU         int64
		outU          string
		rcU           = -1
	)
	start := time.Now()
	var out bytes.Buffer
	res := image.AutoLoadImage(image.AutoLoadOptions{
		Runtime:        rt,
		RepoRoot:       imgs.flake,
		IsMacOS:        true,
		Out:            &out,
		BuildStorePath: func(string, []any, string) (string, []string) { return imgs.a, nil },
		BuildOffload:   func(string, []any, string) (string, []string) { return "", nil },
		BuildCopier:    func(string) (string, []string) { return imgs.copier, nil },
		EvalIdentity:   func(string) (string, bool) { return "", false },
		PresentDigests: func() map[string]struct{} { return map[string]struct{}{} },
		LoadArchive: func(path string) bool {
			writeU = time.Since(start)
			if st, err := os.Stat(path); err == nil {
				sizeU = st.Size()
			}
			t0 := time.Now()
			outU, rcU = macRun(loadTimeout, rt, "load", "-i", path)
			loadU = time.Since(t0)
			return rcU == 0
		},
	})
	if !res.OK || rcU != 0 || !macImagePresent(rt, refA) {
		t.Fatalf("the uncompressed load did not land %s (rc=%d):\n%s\n%s", refA, rcU,
			lastLines(outU, 20), lastLines(out.String(), 30))
	}
	macEvictImage(t, rt, refA)

	// ── gzip, through skopeo's oci-archive destination ──
	gz := filepath.Join(resolvedTempDir(t), "image-a.gzip.oci-archive")
	gzRef := image.JailImageRepository(rt) + ":lr2-gzip-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { macEvictImage(t, rt, gzRef) })
	t0 := time.Now()
	cout, crc := macRun(gzipArchiveWriteTimeout, imgs.copier, "--insecure-policy", "copy", "nix:"+imgs.a,
		"oci-archive:"+gz+":"+gzRef)
	writeG := time.Since(t0)
	if crc != 0 {
		t.Fatalf("writing the gzip oci-archive failed (rc=%d):\n%s", crc, lastLines(cout, 20))
	}
	gzipped, total, err := ociArchiveLayerCompression(gz)
	if err != nil || gzipped != total || total == 0 {
		t.Fatalf("the gzip variant is not gzip: %d of %d layers carry a +gzip media type (%v) — "+
			"two uncompressed numbers would be reported as a comparison", gzipped, total, err)
	}
	var sizeG int64
	if st, err := os.Stat(gz); err == nil {
		sizeG = st.Size()
	}
	warmG, _ := splitByPresence(imgs.layersA, macPresentNow(t, rt))
	t0 = time.Now()
	outG, rcG := macRun(loadTimeout, rt, "load", "-i", gz)
	loadG := time.Since(t0)
	if rcG != 0 || !macImagePresent(rt, gzRef) {
		t.Fatalf("the gzip load did not land %s (rc=%d):\n%s", gzRef, rcG, lastLines(outG, 20))
	}
	macEvictImage(t, rt, gzRef)
	_ = os.Remove(gz)
	// Kept for the in-VM copier measurement below, which runs next in the same step and prints
	// its number beside this one. Absent when this test did not run first; that one says so.
	oqLR2Uncompressed = lr2Sample{write: writeU, load: loadU}

	r := func(d time.Duration) string { return d.Round(100 * time.Millisecond).String() }
	stepSummary(t,
		"### OQ-LR2: first `podman load` of image A — uncompressed (yolo's archive) vs gzip",
		"",
		"| archive | size | write | `podman load` | write + load | A's layers already in the store |",
		"| --- | --- | --- | --- | --- | --- |",
		fmt.Sprintf("| uncompressed oci-archive (yolo: copy + tar) | %s | %s | **%s** | %s | %d of %d |",
			image.FormatImageSize(sizeU), r(writeU), r(loadU), r(writeU+loadU), warmU, len(imgs.layersA)),
		fmt.Sprintf("| gzip oci-archive (skopeo `oci-archive:`) | %s | %s | **%s** | %s | %d of %d |",
			image.FormatImageSize(sizeG), r(writeG), r(loadG), r(writeG+loadG), warmG, len(imgs.layersA)),
		"",
		"One sample each, uncompressed first, each into a store with A evicted. Measurement only (OQ-LR2); no delivery code depends on it.",
		"",
	)
}

// gzipArchiveWriteTimeout bounds the copier writing the gzip oci-archive above. It is one of the
// deadlines the OQ-LR2 step's cap has to outlast (TestTheOQLR2StepEndsOnItsOwnDeadlines).
const gzipArchiveWriteTimeout = 40 * time.Minute

// ociArchiveLayerCompression reports how many of an oci-archive's manifest layers carry a gzip
// media type, out of how many.
func ociArchiveLayerCompression(path string) (gzipped, total int, err error) {
	files, blobs, _, err := readSmallOCIArchive(path)
	if err != nil {
		return 0, 0, err
	}
	idx, err := decodeJSONObject(files["index.json"])
	if err != nil {
		return 0, 0, fmt.Errorf("index.json: %w", err)
	}
	manifests, _ := idx["manifests"].([]any)
	if len(manifests) != 1 {
		return 0, 0, fmt.Errorf("index.json names %d manifests", len(manifests))
	}
	desc, _ := manifests[0].(map[string]any)
	mdig, _ := desc["digest"].(string)
	man, err := decodeJSONObject(blobs[mdig])
	if err != nil {
		return 0, 0, fmt.Errorf("manifest: %w", err)
	}
	layers, _ := man["layers"].([]any)
	for _, l := range layers {
		total++
		if m, _ := l.(map[string]any); m != nil {
			if mt, _ := m["mediaType"].(string); strings.HasSuffix(mt, "+gzip") {
				gzipped++
			}
		}
	}
	return gzipped, total, nil
}

// ─────────────────────────────────────────────────────────────────────────────────────────
// OQ-LR2's second candidate: the Linux copier, run INSIDE the Podman Machine VM.
// ─────────────────────────────────────────────────────────────────────────────────────────

// lr2Sample is one first-delivery timing: the archive write and the `podman load` of it.
type lr2Sample struct{ write, load time.Duration }

// oqLR2Uncompressed is TestMacArchiveFirstLoadCompressionOnPodman's uncompressed sample, kept
// so the in-VM copier's number can be printed beside it. Zero when that test did not run first
// in this process — the nightly step selects both, in source order, so it normally has.
var oqLR2Uncompressed lr2Sample

// TestMacArchiveFirstLoadInVMCopierOnPodman is OQ-LR2's SECOND candidate
// (docs/reference/image-staging-vs-baking.md#the-first-load), measured: a cold first delivery
// of image A made by the LINUX copier running inside the Podman Machine VM, reading the image
// over the VM's /nix share and writing straight into the machine's own containers-storage.
//
// That is exactly the Linux delivery path — the same `[podman unshare --] <copier>
// --insecure-policy copy nix:<image.json> containers-storage:<ref>` argv a Linux launch runs
// (inVMCopyArgv states where each piece comes from) — so it removes the archive entirely: no
// tar is written on the Mac and nothing crosses the API socket. The candidate only exists
// where /nix is shared with the VM, which scripts/ci-macos-podman-machine.sh does and a default
// `podman machine init` does not; that is why it is a CI candidate first.
//
// A MEASUREMENT, like its sibling above. Every outcome of the copy is a result and passes: it
// works (with a time), it lands in a store the Mac's default connection does not read, it
// fails, or it overruns its own deadline. What FAILS is the experiment not happening: the VM's
// arch unreadable, the Linux copier not realizable here (it is substituted from Cachix, which
// `build-image` fills — this Mac cannot build x86_64-linux), or the VM unable to see image A
// or the copier through its /nix share.
//
// COLD like the sibling: A's content ref is evicted first, and the report says how many of A's
// layers the store held anyway.
func TestMacArchiveFirstLoadInVMCopierOnPodman(t *testing.T) {
	rt := requireMacArchiveDelivery(t, "podman")
	requireJail(t)
	macArchivePrivateState(t)
	imgs := macArchiveRealize(t)
	refA := image.JailImageRef(rt, imgs.a)

	// ── the VM, as the candidate sees it ──
	unameOut, rc := macStdout(2*time.Minute, "podman", "machine", "ssh", "--", "uname", "-m")
	linuxSystem, err := vmLinuxSystem(unameOut)
	if rc != 0 || err != nil {
		t.Fatalf("could not read the Podman Machine VM's architecture (`podman machine ssh -- "+
			"uname -m` rc=%d, %q, %v), so there is no Linux copier to pick and nothing was "+
			"measured", rc, strings.TrimSpace(unameOut), err)
	}
	linuxCopierAttr := ".#packages." + linuxSystem + "." + strings.TrimPrefix(image.ImageCopierAttr, ".#")
	linuxCopier := image.ImageCopierBinary(imgs.realizeAttr("Linux copier (for the VM)", linuxCopierAttr, ""))
	for _, p := range []string{imgs.a, linuxCopier} {
		if out, rc := macRun(2*time.Minute, "podman", "machine", "ssh", "--", "test", "-r", p); rc != 0 {
			t.Fatalf("the Podman Machine VM cannot read %s (rc=%d), so this candidate cannot run "+
				"here at all. It exists only where /nix is shared with the VM "+
				"(scripts/ci-macos-podman-machine.sh shares it; a default machine does not).\n%s",
				p, rc, lastLines(out, 10))
		}
	}

	// The same rootlessness question production asks before a copy, asked of the Mac's default
	// connection — which is the store the copy has to land in to count.
	// The same read names the store, which the remote client reports as the VM's.
	facts := image.ReadPodmanStoreFacts(rt, func(argv []string) (string, bool) {
		out, rc := macStdout(2*time.Minute, argv...)
		return out, rc == 0
	})
	storeWrite := "bare (rootful or unknown)"
	if prefix := image.StoreWritePrefix(rt, facts.Rootless); len(prefix) > 0 {
		storeWrite = "`" + strings.Join(prefix, " ") + "` (rootless)"
	}
	if facts.NamesStore() {
		storeWrite += ", store `" + facts.Store.Spec() + "`"
	}
	copyTimeout := macArchiveLaunchTimeout()
	inVMLimit := copyTimeout - inVMCopyMargin
	argv := inVMCopyArgv(facts, linuxCopier, imgs.a, refA, inVMLimit)

	hadA := macEvictImage(t, rt, refA)
	if hadA {
		t.Logf("%s was loaded before this measurement and has been evicted for it", refA)
	}
	t.Cleanup(func() { macEvictImage(t, rt, refA) })
	warm, _ := splitByPresence(imgs.layersA, macPresentNow(t, rt))

	t0 := time.Now()
	out, crc := macRun(copyTimeout, argv...)
	took := time.Since(t0)
	landed := crc == 0 && macImagePresent(rt, refA)
	inRC, exited := inVMCopierExit(out)

	var verdict string
	switch {
	case landed:
		verdict = fmt.Sprintf("**LANDED** in %s", took.Round(100*time.Millisecond))
	case crc == 0:
		verdict = "the copy exited 0 and the Mac's default connection does NOT see " + refA +
			": it wrote a store that connection does not read (the research doc's premise that " +
			"`podman machine ssh` reaches the default connection's store does not hold here)"
	case exited && timedOut(inRC):
		verdict = fmt.Sprintf("the COPIER ran past its in-VM deadline of %s and was sent SIGQUIT — "+
			"wedged, or slower than that; the goroutine dump below says where it was", inVMLimit)
	case exited && crc == -1:
		verdict = fmt.Sprintf("the copier EXITED in the VM (rc=%d) and `podman machine ssh` did not "+
			"return within %s — the SESSION hung, not the copy", inRC, copyTimeout)
	case crc == -1:
		verdict = fmt.Sprintf("did not finish within %s (killed), and the VM never reported the "+
			"copier's exit, though its in-VM deadline was %s", copyTimeout, inVMLimit)
	default:
		verdict = fmt.Sprintf("FAILED, rc=%d: %s", crc, strings.ReplaceAll(lastLines(out, 3), "\n", " ⏎ "))
	}
	t.Logf("OQ-LR2 IN-VM COPIER: %s\nargv: %s\noutput (last lines):\n%s",
		verdict, strings.Join(argv, " "), lastLines(out, 30))
	if dump := goroutineDump(out); dump != "" {
		t.Logf("OQ-LR2 IN-VM COPIER goroutine dump, from SIGQUIT:\n%s", dump)
	}

	baseline := "not measured in this process (run TestMacArchiveFirstLoadCompressionOnPodman first, as the nightly step does)"
	if oqLR2Uncompressed.load > 0 {
		b := oqLR2Uncompressed
		baseline = fmt.Sprintf("write %s + `podman load` %s = %s", b.write.Round(100*time.Millisecond),
			b.load.Round(100*time.Millisecond), (b.write + b.load).Round(100*time.Millisecond))
	}
	stepSummary(t,
		"### OQ-LR2: first delivery of image A by the Linux copier INSIDE the VM (no archive)",
		"",
		"| candidate | result | A's layers already in the store | VM | store write |",
		"| --- | --- | --- | --- | --- |",
		fmt.Sprintf("| `podman machine ssh -- … skopeo copy nix: containers-storage:` | %s | %d of %d | %s | %s |",
			verdict, warm, len(imgs.layersA), linuxSystem, storeWrite),
		"",
		"Against today's archive path, measured just above in the same job: "+baseline+".",
		"One sample, into a store with A evicted. Measurement only (OQ-LR2); no delivery code depends on it.",
		"",
	)
}

// vmLinuxSystem maps the VM's `uname -m` to the nix system whose copier runs there. PURE, and
// pinned under -short (TestVMLinuxSystem): a wrong mapping would realize a copier the VM cannot
// execute, and the candidate would read as "FAILED" for a reason that is this test's.
func vmLinuxSystem(unameM string) (string, error) {
	switch strings.TrimSpace(unameM) {
	case "x86_64", "amd64":
		return "x86_64-linux", nil
	case "aarch64", "arm64":
		return "aarch64-linux", nil
	}
	return "", fmt.Errorf("unrecognized VM architecture %q", strings.TrimSpace(unameM))
}

// inVMCopyArgv is the Linux delivery argv, run inside the VM through `podman machine ssh`.
//
// It IS the Linux launch's argv, not a copy of it: image.DeliveryCopyArgvFor composes the
// namespace prefix and the destination (on a rootless machine, podman's own store named
// explicitly) from one `podman info` read exactly as the launch does
// (internal/image/storespec.go, storeWrite). So a flag the Linux delivery gains reaches this
// candidate too, and the timing recorded here stays a timing of the Linux path.
//
// It crosses as ONE shell-quoted word (shquote.Join): `podman machine ssh` hands the command
// to ssh, which the VM's login shell parses, and a named store's `[driver@…]` is a bracket
// glob there.
//
// `podman machine ssh` names no machine, so it is the DEFAULT one, which is the machine the
// Mac's default connection talks to; it logs in as root on a rootful machine and as the
// machine user otherwise, which is the store that connection reads.
//
// TWO ADDITIONS, AND NEITHER CHANGES WHAT IS TIMED. Nightly run 36711874486 printed `Writing
// manifest to image destination` and was killed at the test's 45-minute deadline, which cannot
// tell a copier that never returned from a copier that returned into an ssh session that never
// did. So the copier runs under `timeout -s QUIT -k 60 <limit>`, between the namespace prefix
// and the copier, with the limit shorter than the test's own deadline: a Go program sent SIGQUIT prints
// every goroutine's stack and exits, and that dump says where it was. And the remote shell
// prints inVMCopierExitMarker with the copier's status once it returns, so a session that still
// hangs afterwards is the session's. On Linux the step after `Writing manifest` took about 0.1 s
// of a 51 s cold copy (docs/reference/image-staging-vs-baking.md, OQ-LR2).
func inVMCopyArgv(facts image.PodmanStoreFacts, copier, imageJSON, ref string, limit time.Duration) []string {
	inner := image.DeliveryCopyArgvFor("podman", facts, copier, imageJSON, ref)
	return []string{"podman", "machine", "ssh", "--",
		shquote.Join(withInVMDeadline(inner, copier, limit)) + `; echo "` + inVMCopierExitMarker + ` rc=$?"`}
}

// inVMCopyMargin is how much sooner than the test's own deadline the in-VM `timeout` fires,
// so the copier's SIGQUIT dump and the exit marker cross the session before macRun kills it.
const inVMCopyMargin = 5 * time.Minute

// inVMCopierExitMarker opens the line the VM's shell prints when the copier returns.
const inVMCopierExitMarker = "yolo in-VM copier exited"

// timedOut reports whether rc is coreutils `timeout`'s status for a deadline that fired: 124
// when the SIGQUIT ended the copier, 137 when it did not and the KILL a minute later did.
func timedOut(rc int) bool { return rc == 124 || rc == 128+9 }

// withInVMDeadline puts `timeout -s QUIT -k 60 <seconds>` immediately before the copier in a
// delivery argv, after any namespace prefix, so the signal reaches the copier itself and not
// `podman unshare`, and a copier the SIGQUIT does not end is killed a minute later. An argv
// without the copier is returned unchanged.
func withInVMDeadline(argv []string, copier string, limit time.Duration) []string {
	for i, a := range argv {
		if a != copier {
			continue
		}
		out := append([]string{}, argv[:i]...)
		out = append(out, "timeout", "-s", "QUIT", "-k", "60", strconv.Itoa(int(limit/time.Second)))
		return append(out, argv[i:]...)
	}
	return argv
}

// inVMCopierExit reads the copier's status off the VM's exit marker, and whether it printed.
func inVMCopierExit(out string) (int, bool) {
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), inVMCopierExitMarker+" rc=")
		if !ok {
			continue
		}
		if rc, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil {
			return rc, true
		}
	}
	return 0, false
}

// goroutineDump is the output from a Go runtime's `SIGQUIT: quit` line on, at most 600 lines,
// or "" when there is none.
func goroutineDump(out string) string {
	i := strings.Index(out, "SIGQUIT: quit")
	if i < 0 {
		return ""
	}
	ls := strings.Split(out[i:], "\n")
	if len(ls) > 600 {
		ls = ls[:600]
	}
	return strings.Join(ls, "\n")
}

// ─────────────────────────────────────────────────────────────────────────────────────────
// The Linux-checkable halves of the instruments above (no container; run under -short).
// Deliberately NOT named TestMacArchive…: the Mac jobs select that prefix as "facts only that
// hardware can produce", and these need none.
// ─────────────────────────────────────────────────────────────────────────────────────────

// TestArchiveReportParserReadsTheProductionLine pins the parser to the formatter it reads. If
// ArchiveString's wording moves, the Mac jobs would report "no archive copy report" — a failure
// naming the wrong cause — so the drift is caught here instead.
func TestArchiveReportParserReadsTheProductionLine(t *testing.T) {
	layers := []image.LayerInfo{{Digest: "sha256:a", Size: 3 << 30}, {Digest: "sha256:b", Size: 27 << 20}}
	for _, rt := range []string{"podman", "container"} {
		line := "  Copied image: " + image.ReportFor(layers, map[string]struct{}{"sha256:a": {}}).
			ArchiveString(28<<20, rt)
		got := parseArchiveReports("noise\n" + line + "\nDone: loaded image\n")
		if len(got) != 1 {
			t.Fatalf("%s: parsed %d report lines out of %q", rt, len(got), line)
		}
		r := got[0]
		if r.sentLayers != 1 || r.reusedLayers != 1 || r.runtime != rt {
			t.Errorf("%s: parsed %+v from %q", rt, r, line)
		}
		if b := printedSizeBytes(r.archive); b != 28<<20 {
			t.Errorf("%s: archive %q read back as %d bytes, want %d", rt, r.archive, b, 28<<20)
		}
		if b := printedSizeBytes(r.reused); b != 3<<30 {
			t.Errorf("%s: reused %q read back as %d bytes, want %d", rt, r.reused, b, 3<<30)
		}
	}
	// The COPY arm's line (Linux podman) is a different claim and must not be read as an
	// archive delivery.
	copyLine := "  Copied image: " + image.ReportFor(layers, nil).String()
	if got := parseArchiveReports(copyLine); len(got) != 0 {
		t.Errorf("the containers-storage copy line %q parsed as an archive report", copyLine)
	}
}

// TestFailClosedProbeArchiveIsCoherent runs failClosedProbeArchive on a small hand-built delta
// and checks the one thing the Mac measurement depends on: the result is a COHERENT image whose
// only defect is a blob that exists nowhere. A probe with a broken digest or a config that
// disagrees with its manifest would make `container image load` fail for a reason unrelated to
// the question, and the measurement would report "fails closed" having measured nothing.
func TestFailClosedProbeArchiveIsCoherent(t *testing.T) {
	dir := t.TempDir()
	layer := "sha256:" + strings.Repeat("ab", 32)
	cfg := []byte(`{"architecture":"arm64","os":"linux","rootfs":{"type":"layers","diff_ids":["` +
		layer + `"]},"history":[{"created_by":"nix"}]}`)
	cdig := sha256Digest(cfg)
	man := []byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"` + cdig +
		`","size":` + strconv.Itoa(len(cfg)) + `},"layers":[{"mediaType":` +
		`"application/vnd.oci.image.layer.v1.tar","digest":"` + layer + `","size":123456789}]}`)
	mdig := sha256Digest(man)
	idx := []byte(`{"schemaVersion":2,"manifests":[{"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
		`"digest":"` + mdig + `","size":` + strconv.Itoa(len(man)) +
		`,"annotations":{"org.opencontainers.image.ref.name":"yolo-jail:0123456789abcdef"}}]}`)
	src := filepath.Join(dir, "delta.oci-archive")
	if err := writeOCIArchive(src, []ociEntry{
		{"oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)},
		{"index.json", idx},
		{"blobs/sha256/" + strings.TrimPrefix(cdig, "sha256:"), cfg},
		{"blobs/sha256/" + strings.TrimPrefix(mdig, "sha256:"), man},
	}); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "probe.oci-archive")
	p, err := failClosedProbeArchive(src, dst, "yolo-jail:failclosed-x")
	if err != nil {
		t.Fatal(err)
	}
	files, blobs, large, err := readSmallOCIArchive(dst)
	if err != nil {
		t.Fatal(err)
	}
	for d, b := range blobs {
		if sha256Digest(b) != d {
			t.Errorf("blob %s does not hash to its name", d)
		}
	}
	if large != 0 || p.layerBlobs != 0 {
		t.Errorf("the probe carries layer blobs (large=%d, input=%d)", large, p.layerBlobs)
	}
	gotIdx, _ := decodeJSONObject(files["index.json"])
	desc := gotIdx["manifests"].([]any)[0].(map[string]any)
	if ann := desc["annotations"].(map[string]any)["org.opencontainers.image.ref.name"]; ann != "yolo-jail:failclosed-x" {
		t.Errorf("the probe is named %v, want the throwaway ref", ann)
	}
	gotMan, err := decodeJSONObject(blobs[desc["digest"].(string)])
	if err != nil {
		t.Fatalf("index.json names manifest %v, which is not in the archive: %v", desc["digest"], err)
	}
	if n, _ := desc["size"].(json.Number).Int64(); int(n) != len(blobs[desc["digest"].(string)]) {
		t.Errorf("index.json's manifest size %d disagrees with the blob", n)
	}
	layers := gotMan["layers"].([]any)
	if len(layers) != 2 || p.manifestLayers != 2 {
		t.Fatalf("manifest has %d layers, want the original plus the phantom", len(layers))
	}
	if d := layers[1].(map[string]any)["digest"]; d != p.phantom || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(p.phantom) {
		t.Errorf("the appended layer is %v, want a well-formed phantom %s", d, p.phantom)
	}
	if _, in := blobs[p.phantom]; in {
		t.Error("the phantom blob is IN the archive, so nothing is missing")
	}
	cdesc := gotMan["config"].(map[string]any)
	gotCfg, err := decodeJSONObject(blobs[cdesc["digest"].(string)])
	if err != nil {
		t.Fatalf("the manifest names config %v, which is not in the archive: %v", cdesc["digest"], err)
	}
	diffs := gotCfg["rootfs"].(map[string]any)["diff_ids"].([]any)
	if len(diffs) != 2 || diffs[0] != layer || diffs[1] != p.phantom {
		t.Errorf("config diff_ids = %v, want [%s %s] — out of step with the manifest", diffs, layer, p.phantom)
	}
	if h := gotCfg["history"].([]any); len(h) != 2 {
		t.Errorf("config history has %d entries for 2 layers", len(h))
	}
	// The original blobs are not carried: the old manifest and config would only be clutter.
	var names []string
	for d := range blobs {
		names = append(names, d)
	}
	sort.Strings(names)
	if len(names) != 2 {
		t.Errorf("the probe carries %d blobs %v, want exactly the new manifest and config", len(names), names)
	}
}

// TestVMLinuxSystem pins the one mapping the in-VM copier measurement cannot survive getting
// wrong: a copier built for the other arch does not execute in the VM, and the candidate would
// be reported as FAILED for a reason that is this test's rather than the candidate's.
func TestVMLinuxSystem(t *testing.T) {
	for in, want := range map[string]string{
		"x86_64\n": "x86_64-linux", "amd64": "x86_64-linux",
		"aarch64\n": "aarch64-linux", "arm64": "aarch64-linux",
	} {
		if got, err := vmLinuxSystem(in); err != nil || got != want {
			t.Errorf("vmLinuxSystem(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got, err := vmLinuxSystem("riscv64"); err == nil {
		t.Errorf("vmLinuxSystem(riscv64) = %q with no error; an unknown arch must stop the "+
			"measurement rather than pick a copier", got)
	}
}

// TestInVMCopyArgvIsTheLinuxDeliveryArgv: the argv run inside the VM is the Linux launch's copy
// — image.DeliveryCopyArgv, which internal/image's TestDeliveryCopyArgvIsTheLaunchsCopyArgv pins
// to the copyArgv a launch execs — behind nothing but `podman machine ssh --`. The expected
// value is taken from production, never spelled here: a hand-built literal would stay green when
// the Linux delivery gains a flag, and the OQ-LR2 row would then time a command no launch runs.
// The literal check underneath pins the one fact production cannot supply: that the
// destination is containers-storage, the transport a Linux launch writes. The rootless case is
// the one the nightly's machine takes (podman machine init is rootless by default).
func TestInVMCopyArgvIsTheLinuxDeliveryArgv(t *testing.T) {
	const copier, img, ref = "/nix/store/c-skopeo/bin/skopeo", "/nix/store/a-image.json", "localhost/yolo-jail:0123456789abcdef"
	for _, tc := range []struct {
		name, info, wantPrefix string
		wantNamed              bool
	}{
		{"rootless machine", `{"host":{"security":{"rootless":true}},"store":{"graphDriverName":"overlay",` +
			`"graphRoot":"/var/home/core/.local/share/containers/storage","runRoot":"/run/user/501/containers"}}`,
			"podman unshare --", true},
		{"rootful machine", `{"host":{"security":{"rootless":false}},"store":{"graphDriverName":"overlay",` +
			`"graphRoot":"/var/lib/containers/storage","runRoot":"/run/containers/storage"}}`, "", false},
		{"unknown", ``, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := image.ReadPodmanStoreFacts("podman", func([]string) (string, bool) {
				return tc.info, tc.info != ""
			})
			const limit = 40 * time.Minute
			got := inVMCopyArgv(facts, copier, img, ref, limit)
			inner := image.DeliveryCopyArgvFor("podman", facts, copier, img, ref)
			// The copy is the launch's, with `timeout` spliced in just before the copier:
			// after the namespace prefix, so the SIGQUIT reaches the copier and not
			// `podman unshare`.
			n := len(strings.Fields(tc.wantPrefix))
			timed := append(append(append([]string{}, inner[:n]...),
				"timeout", "-s", "QUIT", "-k", "60", "2400"), inner[n:]...)
			// ONE shell-quoted word after `--`: the VM's login shell parses what ssh
			// sends, and a named store's `[...]` is a bracket glob to it. Then the exit
			// marker, which that shell expands.
			want := []string{"podman", "machine", "ssh", "--",
				shquote.Join(timed) + `; echo "yolo in-VM copier exited rc=$?"`}
			if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
				t.Errorf("inVMCopyArgv =\n  %q\nwant\n  %q", got, want)
			}
			if lead := strings.Join(inner[:len(strings.Fields(tc.wantPrefix))], " "); lead != tc.wantPrefix {
				t.Errorf("inVMCopyArgv's namespace prefix = %q, want %q", lead, tc.wantPrefix)
			}
			last := inner[len(inner)-1]
			if !strings.HasPrefix(last, "containers-storage:") {
				t.Errorf("inVMCopyArgv's destination is %q, not a containers-storage ref: the "+
					"Linux launch writes the runtime's store, and this candidate must too", last)
			}
			// The VM's store is NAMED exactly when a launch would name it: rootless.
			if tc.wantNamed != strings.HasPrefix(last, "containers-storage:[") {
				t.Errorf("destination %q, want named = %v: the VM copy must name podman's "+
					"store exactly when the launch would", last, tc.wantNamed)
			}
			if tc.wantNamed && !strings.Contains(got[4], "'containers-storage:[") {
				t.Errorf("the named store is not quoted for the VM's shell: %q", got[4])
			}
		})
	}
}

// TestTheInVMCopierReportReadsWhatTheVMPrints pins the two readers the in-VM copier's verdict
// rests on, against the text the VM's shell and a Go runtime print. A marker the parser missed
// would report a session that hung after the copy as a copy that never ended, which is the
// very ambiguity the marker exists to remove.
func TestTheInVMCopierReportReadsWhatTheVMPrints(t *testing.T) {
	for _, tc := range []struct {
		out    string
		rc     int
		exited bool
	}{
		{"Writing manifest to image destination\n" + inVMCopierExitMarker + " rc=0\n", 0, true},
		{"SIGQUIT: quit\ngoroutine 1 [semacquire]:\n" + inVMCopierExitMarker + " rc=124\n", 124, true},
		{"Writing manifest to image destination\n\nsignal: killed", 0, false},
		{"  " + inVMCopierExitMarker + " rc=137  \n", 137, true},
	} {
		rc, exited := inVMCopierExit(tc.out)
		if rc != tc.rc || exited != tc.exited {
			t.Errorf("inVMCopierExit(%q) = %d, %v; want %d, %v", tc.out, rc, exited, tc.rc, tc.exited)
		}
	}
	if !timedOut(124) || !timedOut(137) || timedOut(0) || timedOut(1) {
		t.Error("timedOut must be true for coreutils timeout's 124 and 137 alone")
	}
	dump := goroutineDump("Copying blob x\nSIGQUIT: quit\nPC=0x0 m=0\n\ngoroutine 1 [syscall]:\n")
	if !strings.HasPrefix(dump, "SIGQUIT: quit") || !strings.Contains(dump, "goroutine 1 [syscall]") {
		t.Errorf("goroutineDump kept %q", dump)
	}
	if goroutineDump("Writing manifest to image destination\n") != "" {
		t.Error("goroutineDump found a dump in output that has none")
	}
	if got := withInVMDeadline([]string{"a", "b"}, "/nix/store/c", time.Minute); strings.Join(got, " ") != "a b" {
		t.Errorf("an argv without the copier must come back unchanged, got %q", got)
	}
}
