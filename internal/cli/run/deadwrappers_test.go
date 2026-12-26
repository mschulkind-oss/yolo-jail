package run

// Thin argument-defaulting wrappers over the live launch helpers. Production calls the
// fuller forms; the fixtures below keep the shorter spellings the tests use.

import (
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func agentEnvFileContent(channel *packChannel, agent string) string {
	return agentEnvFileContentWith(channel, agent, "")
}

func copyTree(src, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	return copyTreeLinksBeneath(src, root, ".", stagedFileMode)
}

func acMaterializeTree(src, targetRel, wsState string) error {
	return acMaterializeTreeWithCopy(src, targetRel, wsState, copyTreeBeneath, false)
}

func copyTreeBeneath(src string, r *os.Root, rel string) error {
	return copyTreeBeneathExcept(src, r, rel, "")
}

func inheritScopeFiles(effective *jsonx.OrderedMap, src *config.Sources, rt, launchedAt string) (files []inheritScopeFile, unknown []string, err error) {
	return inheritScopeFilesWithSelector(effective, src, rt, launchedAt, nil)
}

func (o *Options) userConfigMountArgs(rt, wsState string) []string {
	args, err := o.userConfigMountArgsForHome(rt, wsState, nil)
	if err != nil {
		o.pr(o.Stderr).print("[yellow]Warning: yolo could not copy your user config into this jail (" + err.Error() + "). The jail starts without your user-level settings.[/yellow]")
		return nil
	}
	return args
}

func renderApplyChanges(plan []applyChange) []string {
	out := make([]string, len(plan))
	for i, c := range plan {
		out[i] = c.line()
	}
	return out
}

func (o *Options) writeLoopholeSettings(discovered []*loopholes.Loophole, cfg *jsonx.OrderedMap) {
	plan := o.prepareLoopholeSettings(discovered, cfg)
	if o.startupRefusal != nil {
		return
	}
	o.publishLoopholeSettings(plan, "")
}

func (o *Options) waitServiceReady(reachable func() bool, exited <-chan struct{}, cmd *exec.Cmd) string {
	return o.waitServiceReadyUntil(time.Now().Add(o.serviceReadyTimeout()), reachable, exited, nil, cmd)
}

func buildMacosHomeOverlay(staging string, packs []*packload.Pack, warn func(string)) (macosuser.HomeOverlay, error) {
	return buildMacosHomeOverlayDelivering(staging, packs, nil, nil, nil, "", warn, nil)
}

func buildMacosHomeOverlayFor(staging string, skills []jailcontent.SkillTarget,
	briefings []briefingDest, files []packFilesTarget, warn func(string)) (string, []string, error) {
	return buildMacosHomeOverlayTreeIDs(staging, skills, briefings, files, nil, nil, warn)
}

func (r *portRelay) addr() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ln == nil {
		return ""
	}
	return r.ln.Addr().String()
}

func writeMCPTeardownOutcome(cname, id, result string) error {
	return writeMCPTeardownOutcomeFor(cname, id, result, "", "")
}

func preparePackFiles(packs []*packload.Pack, trees map[string]string, wsState, rt string) []string {
	archived, _ := preparePackFilesReporting(packs, trees, wsState, rt)
	return archived
}

func disclosedClaims(packs []*packload.Pack, class disclosureClass) []disclosureLine {
	return disclosedClaimsWhere(packs, class, packload.NothingServed(), nil)
}

func parseDieAndCleanup(out string) (dieAt time.Time, cleanupAt *time.Time, ok bool) {
	d, c, ok := dieAndCleanup(parsePodmanEvents(out))
	if c != nil {
		t := c.at
		cleanupAt = &t
	}
	return d, cleanupAt, ok
}

func briefingPortsFor(netMode string, netSec, providers *jsonx.OrderedMap) (publish, forward []any) {
	if netMode != "bridge" {
		return nil, nil
	}
	if netSec != nil {
		publish = asAnyList(mapGet(netSec, "ports"))
		forward = asAnyList(mapGet(netSec, "forward_host_ports"))
	}
	return publish, mergeHostForwards(forward, localProviderForwards(providers))
}

func claudeJSONInWsState(wsState, rt string) string {
	return filepath.Join(wsState, claudeJSONRelInWsState(rt))
}

func wsStateHomePath(wsState, rt, homeRel string) string {
	return filepath.Join(wsState, wsStateHomeRel(rt, homeRel))
}
