package run

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
)

// LiveMiseStoreMismatch records a running yolo-* container whose live /mise
// bind source differs from the currently configured mise_store.
type LiveMiseStoreMismatch struct {
	Container string
	LivePath  string
}

type podmanMountEntry struct {
	Destination string `json:"Destination"`
	Source      string `json:"Source"`
	Type        string `json:"Type"`
}

// unsupportedMiseStoreMessage returns the STR-D4 refusal text for a named setup.
func unsupportedMiseStoreMessage(setupLabel string) string {
	return fmt.Sprintf("mise_store is supported only on Linux rootless Podman (active setup: %s) — "+
		"run `yolo config unset --user mise_store` to use this setup's default store, or switch to Linux rootless Podman",
		setupLabel)
}

// refuseUnsupportedMiseStore checks whether user config explicitly sets mise_store
// on an unsupported ordinary host setup (e.g. macos-user). Returns "" when unset,
// in-jail, or sealed; otherwise returns the refusal message.
func (o *Options) refuseUnsupportedMiseStore(setupLabel string) string {
	if o.inJail() || o.Sealed {
		return ""
	}
	_, present, err := config.HasExplicitMiseStore()
	if err != nil {
		return fmt.Sprintf("mise_store: %v", err)
	}
	if !present {
		return ""
	}
	return unsupportedMiseStoreMessage(setupLabel)
}

func (o *Options) activeMiseStore() string {
	if o.resolvedMiseStore != "" {
		return o.resolvedMiseStore
	}
	return jailMiseStoreDir(o.inJail())
}

// resolveLaunchMiseStoreWithLive resolves the single canonical host mise store
// for a container launch, enforcing STR-D4 (Linux rootless Podman only for
// explicit mise_store) and STR-D5 (refuse fresh launch on live-container /mise
// mismatch).
func (o *Options) resolveLaunchMiseStoreWithLive(rt string, out printer, live runtime.LiveSet, hasLive bool) (storage.MiseStoreResolution, error) {
	if o.inJail() {
		return storage.MiseStoreResolution{
			Path:      "/mise",
			External:  false,
			PinStatus: storage.MiseStorePinDefault,
		}, nil
	}

	_, explicit, err := config.HasExplicitMiseStore()
	if err != nil {
		return storage.MiseStoreResolution{}, err
	}
	if explicit {
		if o.IsMacOS {
			label := "podman-self (macOS Podman Machine)"
			if rt == "container" { // parity: Refused — mise_store is Linux rootless Podman only (STR-D1..STR-D6)
				label = "apple-container-self"
			}
			return storage.MiseStoreResolution{}, fmt.Errorf("%s", unsupportedMiseStoreMessage(label))
		}
		if rt != "podman" { // parity: Refused — mise_store is Linux rootless Podman only (STR-D1..STR-D6)
			return storage.MiseStoreResolution{}, fmt.Errorf("%s", unsupportedMiseStoreMessage(rt))
		}
		if o.hostCASOwnership(rt) != hostcas.OwnershipYours {
			label := "podman-self (rootful Linux Podman)"
			if o.hostCASOwnership(rt) == hostcas.OwnershipUnknown {
				label = "podman-self (rootless status unknown)"
			}
			return storage.MiseStoreResolution{}, fmt.Errorf("%s", unsupportedMiseStoreMessage(label))
		}
	}

	res, err := storage.ResolveMiseStore(storage.MiseStoreResolveOptions{
		InJail:        false,
		Workspace:     o.Workspace,
		Enroll:        !o.DryRun,
		EnsureDefault: !o.DryRun && rt == "podman" && !o.IsMacOS, // parity: NotApplicable — default mise store enrollment applies only to Linux Podman (STR-D1..STR-D6)
		Warn: func(msg string) {
			if out != (printer{}) {
				out.printf("[yellow]Warning: %s[/yellow]", msg)
			}
		},
		ProbeMount: o.MiseStoreMountProbe,
	})
	if err != nil {
		return storage.MiseStoreResolution{}, err
	}

	// STR-D5: live-container cutover check on Linux Podman.
	if rt == "podman" && !o.IsMacOS { // parity: NotApplicable — live-container /mise cutover check applies only to Linux Podman (STR-D5)
		externalOrPinned := res.External || storage.HasMiseStoreIdentityPin()
		var mismatches []LiveMiseStoreMismatch
		var cerr error
		if hasLive {
			mismatches, cerr = checkLiveMiseStoreCutoverWithLive(rt, res.Path, externalOrPinned, o.pruneRunFunc(), live)
			if live.Known && (cerr != nil || len(mismatches) > 0) {
				// live is the launch's shared listing, taken by the orphan sweep, so a jail in it may
				// have ended since: list again before refusing. An unanswered listing proves no jail
				// gone, so the refusal stands.
				if fresh := prune.LiveYoloContainers(rt, o.pruneRunFunc()); fresh.Known {
					mismatches, cerr = checkLiveMiseStoreCutoverWithLive(rt, res.Path, externalOrPinned, o.pruneRunFunc(), fresh)
				}
			}
		} else {
			mismatches, cerr = CheckLiveMiseStoreCutover(rt, res.Path, externalOrPinned, o.pruneRunFunc())
		}
		if cerr != nil {
			return storage.MiseStoreResolution{}, cerr
		}
		if len(mismatches) > 0 {
			return storage.MiseStoreResolution{}, formatLiveMiseStoreCutoverError(res.Path, mismatches)
		}
	}

	return res, nil
}

// CheckLiveMiseStoreCutover queries running yolo-* containers and returns any
// container whose /mise bind source differs from targetCanonical. When
// externalOrPinned is true and Podman cannot be queried, it fails closed with an error.
func CheckLiveMiseStoreCutover(rt, targetCanonical string, externalOrPinned bool, runFn prune.RunFunc) ([]LiveMiseStoreMismatch, error) {
	if rt != "podman" || runFn == nil { // parity: NotApplicable — live-container /mise cutover check applies only to Linux Podman (STR-D5)
		return nil, nil
	}
	return checkLiveMiseStoreCutoverWithLive(rt, targetCanonical, externalOrPinned, runFn, prune.LiveYoloContainers(rt, runFn))
}

func checkLiveMiseStoreCutoverWithLive(rt, targetCanonical string, externalOrPinned bool, runFn prune.RunFunc, live runtime.LiveSet) ([]LiveMiseStoreMismatch, error) {
	if rt != "podman" || runFn == nil { // parity: NotApplicable — live-container /mise cutover check applies only to Linux Podman (STR-D5)
		return nil, nil
	}
	if !live.Known {
		if externalOrPinned {
			return nil, fmt.Errorf("mise_store: cannot check running yolo containers for /mise cutover safety (%s query failed) — "+
				"ensure Podman is reachable and no jails are running against a different /mise store before launching", rt)
		}
		return nil, nil
	}
	if len(live.Names) == 0 {
		return nil, nil
	}
	want := canonicalizePathBestEffort(targetCanonical)
	names := make([]string, 0, len(live.Names))
	for name := range live.Names {
		names = append(names, name)
	}
	sort.Strings(names)

	var batched map[string]containerMiseInspectResult
	if len(names) > 1 {
		batched = inspectContainersMiseSourcesBatch(rt, names, runFn)
	}

	var mismatches []LiveMiseStoreMismatch
	for _, name := range names {
		var src string
		var ok bool
		var err error
		if r, found := batched[name]; found {
			src, ok, err = r.src, r.ok, r.err
		} else {
			src, ok, err = inspectContainerMiseSource(rt, name, runFn)
		}
		if err != nil {
			if externalOrPinned {
				return nil, fmt.Errorf("mise_store: cannot inspect /mise mount on running container %s: %w — "+
					"stop running jails before switching mise_store", name, err)
			}
			continue
		}
		if !ok {
			continue
		}
		// Sealed build jails mount their own private <ws>/.yolo/build-mise (seal.go),
		// never the host's shared /mise store, so they must not block a normal launch's cutover.
		if filepath.Base(src) == "build-mise" && filepath.Base(filepath.Dir(src)) == ".yolo" {
			continue
		}
		if canonicalizePathBestEffort(src) != want {
			mismatches = append(mismatches, LiveMiseStoreMismatch{
				Container: name,
				LivePath:  src,
			})
		}
	}
	return mismatches, nil
}

type containerMiseInspectResult struct {
	src string
	ok  bool
	err error
}

func inspectContainersMiseSourcesBatch(rt string, names []string, runFn prune.RunFunc) map[string]containerMiseInspectResult {
	if runFn == nil || len(names) == 0 {
		return nil
	}
	argv := make([]string, 0, 4+len(names))
	argv = append(argv, rt, "inspect", "--format", "{{.Name}}\t{{json .Mounts}}")
	argv = append(argv, names...)
	res := runFn(argv, 10*time.Second)
	if !res.Ran || res.RC != 0 {
		return nil
	}
	parsed, ok := parseBatchedContainerMiseSources(res.Stdout)
	if !ok {
		return nil
	}
	return parsed
}

func parseBatchedContainerMiseSources(raw string) (map[string]containerMiseInspectResult, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	out := make(map[string]containerMiseInspectResult)
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		namePart, mountsPart, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, false
		}
		cname := strings.TrimPrefix(strings.TrimSpace(namePart), "/")
		if cname == "" {
			return nil, false
		}
		src, hasMise, err := parseContainerMiseSourceFromMountsJSON(mountsPart)
		out[cname] = containerMiseInspectResult{src: src, ok: hasMise, err: err}
	}
	return out, len(out) > 0
}

func parseContainerMiseSourceFromMountsJSON(raw string) (string, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return "", false, nil
	}
	var mounts []podmanMountEntry
	if err := json.Unmarshal([]byte(trimmed), &mounts); err != nil {
		return "", false, fmt.Errorf("parse mounts json: %w", err)
	}
	for _, m := range mounts {
		if m.Destination == "/mise" && m.Source != "" {
			return m.Source, true, nil
		}
	}
	return "", false, nil
}

func inspectContainerMiseSource(rt, cname string, runFn prune.RunFunc) (string, bool, error) {
	if runFn == nil {
		return "", false, fmt.Errorf("no runtime command runner")
	}
	res := runFn([]string{rt, "inspect", "--format", "{{json .Mounts}}", cname}, 10*time.Second)
	if !res.Ran || res.RC != 0 {
		return "", false, fmt.Errorf("%s inspect failed (rc=%d)", rt, res.RC)
	}
	return parseContainerMiseSourceFromMountsJSON(res.Stdout)
}

func formatLiveMiseStoreCutoverError(target string, mismatches []LiveMiseStoreMismatch) error {
	var parts []string
	for _, m := range mismatches {
		parts = append(parts, fmt.Sprintf("%s (%s)", m.Container, m.LivePath))
	}
	return fmt.Errorf("mise_store cutover refused: running jail(s) still mount a different /mise store (%s) than configured (%s) — "+
		"stop those jails (`yolo stop`), complete any manual store transfer, then relaunch",
		strings.Join(parts, ", "), target)
}

// warnAttachMiseStoreMismatchWithMounts emits a disclosure warning on attach
// when the running container's /mise source differs from the currently
// configured mise_store, without switching mounts (STR-D5).
func (o *Options) warnAttachMiseStoreMismatchWithMounts(rt, cname, mountsJSON string, mountsKnown bool, out printer) {
	if o.inJail() || o.IsMacOS || rt != "podman" || out == (printer{}) { // parity: NotApplicable — live-container /mise attach mismatch warning applies only to Linux Podman (STR-D5)
		return
	}
	var liveSrc string
	var ok bool
	var err error
	if mountsKnown {
		liveSrc, ok, err = parseContainerMiseSourceFromMountsJSON(mountsJSON)
	} else {
		liveSrc, ok, err = inspectContainerMiseSource(rt, cname, o.pruneRunFunc())
	}
	if err != nil || !ok {
		return
	}
	res, err := storage.ResolveMiseStore(storage.MiseStoreResolveOptions{
		InJail:     false,
		Enroll:     false,
		ProbeMount: o.MiseStoreMountProbe,
	})
	if err != nil {
		return
	}
	if canonicalizePathBestEffort(liveSrc) != canonicalizePathBestEffort(res.Path) {
		out.printf("[yellow]Warning: running jail %s mounts /mise from %s, which differs from configured mise_store (%s) — "+
			"keeping the live mount for this attach; stop (`yolo stop`) and relaunch this workspace to pick up the new store.[/yellow]",
			cname, liveSrc, res.Path)
	}
}

func canonicalizePathBestEffort(p string) string {
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}
