package prune

import (
	"fmt"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// renderBuildStateLinks is `yolo prune`'s section for the build-state classes the
// launch's housekeeping slot also runs (buildstate.go): retired prefix out-links, aged
// image-copier links and aged package-profile roots. Orphaned prefix roots keep their own
// section. Counts only: removing a link frees nothing until a later store-output pass or
// nix GC, so nothing here joins the reclaimed-bytes summary.
func renderBuildStateLinks(p *printer, rt string, live runtime.LiveSet, buildDir string, apply bool, opts Options) {
	p.line("")
	p.line("[bold]Old build links[/bold]  [dim](they keep build output that nothing uses any more)[/dim]")
	report := func(what string, links []string) {
		if len(links) > 0 {
			p.line(fmt.Sprintf("  %s: %s %s", verb(apply, "would remove", "removed"), fmtComma(len(links)), what))
		}
	}
	removed := 0
	copiers := PruneImageCopierLinks(buildDir, BuildLinkRetention, apply, opts.Now(), nil)
	report("link(s) to image copy tools, unused for "+retentionDays(), copiers)
	removed += len(copiers)

	for _, d := range []string{paths.PackSnapshotsDir(), paths.LaunchCacheDir()} {
		aged := PruneAgedEntries(d, LaunchFastPathRetention, apply, opts.Now(), nil)
		report("cached launch entr(ies) under "+filepath.Base(d)+", unused for "+retentionDays(), aged)
		removed += len(aged)
	}

	sources, srcKnown, why := LivePrefixSources(rt, live, prefixBinMountDest, opts.Exec)
	if srcKnown {
		outLinks := PruneRetiredPrefixOutLinks(buildDir, sources, srcKnown, apply, opts.Now(), nil)
		report("old link(s) to jail binaries", outLinks)
		removed += len(outLinks)
	} else {
		p.line(fmt.Sprintf("  [dim]skipped old links to jail binaries: %s, so yolo cannot tell which are unused[/dim]", why))
	}
	profiles, profKnown, profWhy := LiveStoreProfiles(rt, live, opts.Exec)
	if profKnown {
		roots := PrunePackageRoots(joinPath(buildDir, "package-roots"), profiles, profKnown,
			BuildLinkRetention, apply, opts.Now(), nil)
		report("old package link(s) no running jail uses, unused for "+retentionDays(), roots)
		removed += len(roots)
	} else {
		p.line(fmt.Sprintf("  [dim]skipped old package links: %s, so yolo cannot tell which are unused[/dim]", profWhy))
	}
	if removed == 0 && srcKnown && profKnown {
		p.line("  [dim]none[/dim]")
	}
}

// retentionDays is BuildLinkRetention in whole days, the way a person reads it.
func retentionDays() string {
	days := int(BuildLinkRetention.Hours() / 24)
	if days == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", days)
}
