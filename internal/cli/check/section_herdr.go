package check

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

const herdrProbeTimeout = 10 * time.Second

// herdrOutdatedRe matches `herdr integration status` lines like:
//
//	pi: outdated (v9 < v10) (/path/to/file)
var herdrOutdatedRe = regexp.MustCompile(`(?m)^([a-z0-9-]+):\s+outdated\s+\(v(\d+)\s*<\s*v(\d+)\)`)

// herdrNeedsRepairRe matches `herdr integration status` lines reporting repair needed.
var herdrNeedsRepairRe = regexp.MustCompile(`(?m)^([a-z0-9-]+):\s+needs repair`)

// herdrProbeReport runs the install-over-ours probe for the `herdr` pack when selected
// (docs/reference/herdr-agent-integration.md#yolo-check-install-over-ours-probe, HAI-D4). It renders the pack's active
// files into a throwaway scratch HOME, runs `herdr integration status` and
// `herdr integration install <agent>` over it with a 10-second timeout per call, compares
// the tree before and after, and removes the scratch directory on every exit path.
func (o *Options) herdrProbeReport(r *reporter, resolved []*packload.Pack) {
	var herdrPack *packload.Pack
	for _, p := range resolved {
		if p != nil && p.Name == "herdr" {
			herdrPack = p
			break
		}
	}
	if herdrPack == nil {
		return
	}

	// Collect active files contributions (already filtered by G3 when_pack via ResolveDestinations).
	var provPath string
	activeFiles := map[string]bool{}
	for _, c := range herdrPack.Decl.Contributions() {
		if c.Kind == packdecl.KindFiles && c.From != "" && c.Into != "" {
			activeFiles[filepath.ToSlash(c.From)] = true
			if c.Provenance != "" && provPath == "" {
				provPath = filepath.Join(herdrPack.Root, filepath.FromSlash(c.Provenance))
			}
		}
	}
	if len(activeFiles) == 0 {
		r.ok("herdr pack: no covered agent pack is selected; nothing rendered")
		return
	}
	if provPath == "" {
		r.warn("herdr pack: installer probe inconclusive",
			"could not run herdr's installer probe (pack declares no provenance.json); your files were not touched.")
		return
	}
	prov, err := packload.LoadFileProvenance(provPath)
	if err != nil {
		r.warn("herdr pack: installer probe inconclusive",
			fmt.Sprintf("could not run herdr's installer probe (%v); your files were not touched.", err))
		return
	}

	if o.inJail() {
		r.warn("herdr pack: installer probe skipped inside a jail",
			"herdr is not on PATH inside a jail; run `yolo check` on the host to verify yolo's "+prov.Tag+" pin against your installed herdr.")
		return
	}

	herdrPath, ok := o.LookPath("herdr")
	if !ok {
		r.warn("herdr pack: installer probe inconclusive",
			"could not run herdr's installer probe (herdr not found on PATH); your files were not touched.")
		return
	}

	// Determine active agents in deterministic order.
	agentFiles := map[string]packload.ProvenanceFile{}
	var agents []string
	for rel, pf := range prov.Files {
		if !activeFiles[rel] || pf.Agent == "" {
			continue
		}
		if _, seen := agentFiles[pf.Agent]; !seen {
			agents = append(agents, pf.Agent)
		}
		agentFiles[pf.Agent] = pf
	}
	sort.Strings(agents)
	if len(agents) == 0 {
		r.ok("herdr pack: no covered agent pack is selected; nothing rendered")
		return
	}

	scratch, err := paths.MkdirTemp("yolo-herdr-probe-*")
	if err != nil {
		r.warn("herdr pack: installer probe inconclusive",
			fmt.Sprintf("could not run herdr's installer probe (create scratch home: %v); your files were not touched.", err))
		return
	}
	defer os.RemoveAll(scratch)

	// Render the pack's active files into scratch using the same host renderer.
	req := entrypoint.HostFilesRequest{
		Manifest:    &hostskills.Manifest{Entries: map[string]string{}},
		ArchiveRoot: hostskills.ArchiveRoot(filepath.Join(scratch, ".yolo-probe-archive")),
		Stamp:       "probe",
	}
	if _, err := entrypoint.RenderHostFiles(herdrPack, scratch, req, false); err != nil {
		r.warn("herdr pack: installer probe inconclusive",
			fmt.Sprintf("could not run herdr's installer probe (render into scratch home: %v); your files were not touched.", err))
		return
	}
	// Render every surface targeted by herdrPack's config-list / config-overlay contributions
	// into scratch via render.Host(...).Compose (pure, writes nothing outside scratch).
	if err := renderHerdrProbeSurfaces(resolved, herdrPack, scratch); err != nil {
		r.warn("herdr pack: installer probe inconclusive",
			fmt.Sprintf("could not run herdr's installer probe (rendering config files into a scratch home: %v); your files were not touched.", err))
		return
	}
	// Make rendered files writable in the scratch home so herdr's installer can overwrite
	// them if it wants to (host renderer sets 0444/0555 to mirror :ro mounts).
	_ = filepath.WalkDir(scratch, func(p string, d fs.DirEntry, werr error) error {
		if werr == nil && !d.IsDir() {
			if strings.HasSuffix(p, ".sh") {
				_ = os.Chmod(p, 0o755)
			} else {
				_ = os.Chmod(p, 0o644)
			}
		}
		return nil
	})

	before, err := snapshotTreeDigests(scratch)
	if err != nil {
		r.warn("herdr pack: installer probe inconclusive",
			fmt.Sprintf("could not run herdr's installer probe (snapshot scratch home: %v); your files were not touched.", err))
		return
	}

	probeEnv := []string{
		"HOME=" + scratch,
		"PI_CODING_AGENT_DIR=",
		"PI_CONFIG_DIR=" + filepath.Join(scratch, ".oh-omp"),
		"CLAUDE_CONFIG_DIR=",
		"CODEX_HOME=",
		"COPILOT_HOME=",
		"ANTIGRAVITY_CLI_CONFIG_DIR=",
	}

	herdrVer := "installed"
	if vres := o.Exec([]string{herdrPath, "--version"}, scratch, probeEnv, herdrProbeTimeout); vres.Ran && !vres.Timeout && vres.RC == 0 {
		fields := strings.Fields(vres.Stdout)
		if len(fields) >= 2 {
			herdrVer = fields[1]
		}
	}

	statusRes := o.Exec([]string{herdrPath, "integration", "status"}, scratch, probeEnv, herdrProbeTimeout)
	if !statusRes.Ran || statusRes.Timeout || statusRes.RC != 0 {
		r.warn("herdr pack: installer probe inconclusive",
			fmt.Sprintf("could not run herdr's installer probe (%s); your files were not touched.", herdrExecFailure("status", statusRes)))
		return
	}

	outdated := parseHerdrOutdated(statusRes.Stdout)
	needsRepair := parseHerdrNeedsRepair(statusRes.Stdout)

	for _, agent := range agents {
		installRes := o.Exec([]string{herdrPath, "integration", "install", agent}, scratch, probeEnv, herdrProbeTimeout)
		if !installRes.Ran || installRes.Timeout || installRes.RC != 0 {
			r.warn("herdr pack: installer probe inconclusive",
				fmt.Sprintf("could not run herdr's installer probe (%s); your files were not touched.", herdrExecFailure("install "+agent, installRes)))
			return
		}
	}

	after, err := snapshotTreeDigests(scratch)
	if err != nil {
		r.warn("herdr pack: installer probe inconclusive",
			fmt.Sprintf("could not run herdr's installer probe (snapshot after install: %v); your files were not touched.", err))
		return
	}

	changed := diffTreeSnapshots(before, after)

	for _, agent := range agents {
		pf := agentFiles[agent]
		if wantMarker, isOutdated := outdated[agent]; isOutdated {
			r.warn(fmt.Sprintf("herdr pack: %s integration is behind (runs `herdr integration install` in a throwaway home)", agent),
				fmt.Sprintf("herdr %s expects the %s integration at v%d; yolo's pin is v%d. yolo left the files herdr wrote. The pin refreshes with yolo's next release: run yolo update.",
					herdrVer, agent, wantMarker, pf.Marker))
			continue
		}
		if needsRepair[agent] || len(changed) > 0 {
			r.warn(fmt.Sprintf("herdr pack: %s integration differs from herdr's installer (runs `herdr integration install` in a throwaway home)", agent),
				fmt.Sprintf("herdr's installer changed %s in the scratch home, so yolo's copy differs from herdr's. Nothing was changed. This is a yolo bug: the pin and herdr %s disagree; run yolo update.",
					strings.Join(changed, ", "), herdrVer))
			continue
		}
		r.ok(fmt.Sprintf("herdr pack (%s): %s integration is current (v%d; runs `herdr integration install` in a throwaway home)",
			prov.Tag, agent, pf.Marker))
	}
}

func parseHerdrOutdated(out string) map[string]int {
	res := map[string]int{}
	for _, m := range herdrOutdatedRe.FindAllStringSubmatch(out, -1) {
		if want, err := strconv.Atoi(m[3]); err == nil {
			res[m[1]] = want
		}
	}
	return res
}

func parseHerdrNeedsRepair(out string) map[string]bool {
	res := map[string]bool{}
	for _, m := range herdrNeedsRepairRe.FindAllStringSubmatch(out, -1) {
		res[m[1]] = true
	}
	return res
}

func herdrExecFailure(verb string, res ExecResult) string {
	switch {
	case !res.Ran:
		return "herdr could not be started"
	case res.Timeout:
		return fmt.Sprintf("herdr integration %s timed out after %s", verb, herdrProbeTimeout)
	default:
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			return fmt.Sprintf("herdr integration %s exited %d", verb, res.RC)
		}
		if nl := strings.IndexByte(msg, '\n'); nl >= 0 {
			msg = msg[:nl]
		}
		return fmt.Sprintf("herdr integration %s exited %d: %s", verb, res.RC, msg)
	}
}

func snapshotTreeDigests(root string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	return out, err
}

func diffTreeSnapshots(before, after map[string]string) []string {
	seen := map[string]bool{}
	var diffs []string
	for k, v := range after {
		seen[k] = true
		if before[k] != v {
			diffs = append(diffs, k)
		}
	}
	for k := range before {
		if !seen[k] {
			diffs = append(diffs, k)
		}
	}
	sort.Strings(diffs)
	return diffs
}

// renderHerdrProbeSurfaces composes every config surface targeted by herdrPack's
// config-list or config-overlay contributions into scratch using the pure host Target.Compose
// path (writing nothing outside scratch).
func renderHerdrProbeSurfaces(resolved []*packload.Pack, herdrPack *packload.Pack, scratch string) error {
	targets := map[manifest.SurfaceKey]bool{}
	for _, cl := range herdrPack.Decl.ConfigListContributions() {
		if key, err := manifest.ParseSurfaceID(cl.Surface); err == nil {
			targets[key] = true
		}
	}
	for _, ov := range herdrPack.Decl.ConfigOverlayContributions() {
		if key, err := manifest.ParseSurfaceID(ov.Surface); err == nil {
			targets[key] = true
		}
	}
	if len(targets) == 0 {
		return nil
	}
	target := render.Host(scratch, nil, render.OwnershipOwn)
	autonomy := target.Profile().AgentAutonomy
	overlays := packoverlay.Collect(resolved, autonomy, nil)
	for _, p := range resolved {
		if p == nil || p.Decl == nil {
			continue
		}
		surfaces, _ := p.SurfacesFor(autonomy)
		for _, s := range surfaces {
			if !targets[s.Key()] {
				continue
			}
			ovs := overlays.For(s.Agent, s.Name)
			lists := overlays.ListsFor(s.Agent, s.Name)
			if len(ovs) == 0 && len(lists) == 0 {
				continue
			}
			s, res, err := target.Compose(s, render.Layers{
				Overlays: ovs,
				Lists:    lists,
			})
			if err != nil {
				return fmt.Errorf("%s/%s: %w", s.Agent, s.Name, err)
			}
			dest := target.SurfacePath(s)
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(dest, res.Encoded, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
