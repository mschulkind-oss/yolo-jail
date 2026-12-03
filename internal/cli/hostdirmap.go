package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/dirmap"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// hostDirMapBudget is the time budget for the `yolo host -- <agent>` directory-map preflight
// (docs/reference/agent-directory-map.md, Each verb, AM-D11). On overrun, one line names the skip and
// the launch continues.
var hostDirMapBudget = 250 * time.Millisecond

// hostDirMapNow is the clock for hostDirMapPreflight, injectable in tests so deadline overrun
// is deterministic without sleeps.
var hostDirMapNow = time.Now

// reportHostApplyAgentDirectories evaluates selected packs' directory maps after the host apply
// verdict block (Each verb). It adds the "In your agent directories" group and populates
// survey.AgentDirectoryFindings for `--format json`, reading and updating the host seen record
// (Print-when-new). Map findings never change the verdict token or exit code (AM-D24).
func reportHostApplyAgentDirectories(pr richtext.Printer, home string, packs []*packload.Pack, survey *hostApplySurvey, write bool) {
	if home == "" || len(packs) == 0 {
		return
	}
	hostMgmt := string(config.HostManagementMode())
	decls := dirmap.FromPacks(packs, dirmap.NotchHost, hostMgmt)
	if len(decls.Roots) == 0 && len(decls.RootCollisions) == 0 {
		return
	}
	envMap := dirmapEnvFromOS(decls, packs)
	rep := dirmap.Evaluate(decls, dirmap.Options{
		Home: home,
		Env:  envMap,
	})
	sr := dirmap.LoadSeenRecord(dirmap.SeenRecordPath())
	visible := dirmap.FilterWithSeen(rep, sr)
	if write {
		_ = sr.Save()
	}

	if survey != nil {
		for _, vr := range visible {
			survey.AgentDirectoryFindings = append(survey.AgentDirectoryFindings, vr.Structural...)
			survey.AgentDirectoryFindings = append(survey.AgentDirectoryFindings, vr.NewUnexplained...)
		}
	}

	lines := dirmap.FormatVisibleLines(visible)
	if len(lines) == 0 && len(rep.RootCollisions) == 0 {
		return
	}
	pr.Printf("")
	pr.Printf("[bold]In your agent directories:[/bold]")
	for _, col := range rep.RootCollisions {
		pr.Printf("  [yellow]~/%s[/yellow] is claimed by multiple packs (%s) — skipped",
			col.Root, strings.Join(col.Packs, ", "))
	}
	for _, line := range lines {
		pr.Printf("  [yellow]%s[/yellow]", line)
	}
	pr.Printf("  [dim]Inspect with `yolo check` or `yolo pack map <pack>`.[/dim]")
}

// hostDirMapPreflight runs before the `yolo host -- <agent>` launch gate (Each verb, AM-D11).
// It evaluates only the roots owned by the pack whose program is bin (plus adds_to entries from
// other selected packs), prints structural findings and new unexplained entries to errw (which
// is teed to the launch log), updates the host seen record, and NEVER refuses or blocks.
func hostDirMapPreflight(errw io.Writer, bin string) {
	if bin == "" || config.InJail() {
		return
	}
	home := paths.Home()
	if home == "" {
		return
	}
	packs, err := loadSelectedPacksForDirMap(nil)
	if err != nil || len(packs) == 0 {
		return
	}
	filterPacks := map[string]bool{}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind == packdecl.KindProgram && c.Bin == bin {
				filterPacks[p.Name] = true
			}
		}
	}
	if len(filterPacks) == 0 {
		return
	}

	hostMgmt := string(config.HostManagementMode())
	decls := dirmap.FromPacks(packs, dirmap.NotchHost, hostMgmt)
	if len(decls.Roots) == 0 {
		return
	}

	now := hostDirMapNow
	if now == nil {
		now = time.Now
	}
	envMap := dirmapEnvFromOS(decls, packs)
	rep := dirmap.Evaluate(decls, dirmap.Options{
		Home:        home,
		Env:         envMap,
		Deadline:    now().Add(hostDirMapBudget),
		FilterPacks: filterPacks,
		Now:         now,
	})
	if rep.TimedOut {
		fmt.Fprintf(errw, "Note: agent directory check for %s skipped (exceeded %s budget) — run `yolo check` to inspect\n",
			bin, hostDirMapBudget)
		return
	}

	sr := dirmap.LoadSeenRecord(dirmap.SeenRecordPath())
	visible := dirmap.FilterWithSeen(rep, sr)
	_ = sr.Save()

	lines := dirmap.FormatVisibleLines(visible)
	for _, line := range lines {
		fmt.Fprintf(errw, "Note: %s\n", line)
	}
}

// writeConfigLSDirMapFooter prints the one-line-per-root footer for `yolo surface ls` /
// `yolo config ls` when any selected pack's directory map has findings (Each verb), plus a note
// naming any shadowed surface. Never reads or writes the host seen record (Print-when-new).
func writeConfigLSDirMapFooter(pr richtext.Printer, t configTarget) {
	home := paths.Home()
	if home == "" {
		return
	}
	packs, err := loadSelectedPacksForDirMap(nil)
	if err != nil || len(packs) == 0 {
		return
	}
	notch := dirmap.NotchHost
	hostMgmt := ""
	if os.Getenv("YOLO_VERSION") != "" {
		notch = dirmap.NotchJail
	} else {
		hostMgmt = string(config.HostManagementMode())
	}
	decls := dirmap.FromPacks(packs, notch, hostMgmt)
	if len(decls.Roots) == 0 {
		return
	}
	envMap := dirmapEnvFromOS(decls, packs)
	yoloSet := dirmapYoloSetVars(packs, envMap, notch == dirmap.NotchJail)
	rep := dirmap.Evaluate(decls, dirmap.Options{
		Home:       home,
		Env:        envMap,
		YoloSetEnv: yoloSet,
	})
	footer := dirmap.FormatConfigLSFooter(rep)
	shadowed := rep.ShadowedSurfaces()
	if len(footer) == 0 && len(shadowed) == 0 {
		return
	}
	pr.Printf("")
	for target, by := range shadowed {
		pr.Printf("[yellow]⚠ ~/%s is shadowed by ~/%s[/yellow]", target, by)
	}
	for _, line := range footer {
		pr.Printf("[dim]%s[/dim]", line)
	}
}
