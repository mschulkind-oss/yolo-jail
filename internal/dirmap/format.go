package dirmap

import (
	"fmt"
	"strings"
)

// WipeSummary is the computed "can I wipe this root?" answer for one root at this notch (§4.4).
type WipeSummary struct {
	LosesState    []string
	LosesYours    []string
	Unknown       []string
	Regenerates   []string
	LaidWarnings  []string
	HasTransient  bool
	JailPrismNote bool
}

func computeWipe(d Decls, rr RootReport) WipeSummary {
	var ws WipeSummary
	for _, e := range rr.Entries {
		if e.Transient {
			ws.HasTransient = true
			continue
		}
		label := e.RelPath
		if e.Credential {
			label += " [credential: logout]"
		}
		switch e.Class {
		case ClassState:
			ws.LosesState = append(ws.LosesState, label)
		case ClassYours:
			ws.LosesYours = append(ws.LosesYours, label)
		case ClassCache:
			ws.Regenerates = append(ws.Regenerates, e.RelPath)
		case ClassUnexplained:
			ws.Unknown = append(ws.Unknown, e.RelPath+" — nothing explains it; look before deleting")
		case ClassRetired:
			// yolo deletes it anyway; wiping loses nothing.
		case ClassLaid:
			ws.Regenerates = append(ws.Regenerates, e.RelPath+" (re-linked on next launch)")
			if e.LaidOutside {
				ws.LaidWarnings = append(ws.LaidWarnings,
					fmt.Sprintf("never follow %s -> %s (deleting through it removes shared machine state)", e.RelPath, e.LinkTarget))
			}
		case ClassComposed:
			switch e.SurfaceMode {
			case "rmw":
				// rmw regenerates only yolo's keys; the rest is the declared class's loss (§3.2).
				note := label + " (yolo's keys come back, yours do not)"
				if e.DeclaredClass == ClassState {
					ws.LosesState = append(ws.LosesState, note)
				} else {
					ws.LosesYours = append(ws.LosesYours, note)
				}
			case "stateful":
				if d.Notch != NotchHost {
					ws.JailPrismNote = true
					ws.Regenerates = append(ws.Regenerates, e.RelPath+" (captured edits re-apply from .yolo/prism)")
				} else {
					ws.Regenerates = append(ws.Regenerates, e.RelPath)
				}
			default:
				ws.Regenerates = append(ws.Regenerates, e.RelPath)
			}
		}
	}
	return ws
}

// FormatRootHeader returns the class-count summary header line for a root.
func FormatRootHeader(rr RootReport) string {
	rootDisp := displayRoot(rr)
	if rr.Absent {
		return fmt.Sprintf("%s (pack %s): absent", rootDisp, rr.Pack)
	}
	var parts []string
	for _, c := range []Class{ClassComposed, ClassLaid, ClassRetired, ClassState, ClassCache, ClassYours, ClassUnexplained} {
		if n := rr.Counts[c]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, c))
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%s (pack %s): empty", rootDisp, rr.Pack)
	}
	return fmt.Sprintf("%s (pack %s): %s", rootDisp, rr.Pack, strings.Join(parts, ", "))
}

// FormatPackMap renders the full `yolo pack map <pack>` output (§4.2, §4.4).
func FormatPackMap(rep Report) string {
	var b strings.Builder
	notchDesc := string(rep.Notch)
	if rep.Notch == NotchHost && rep.HostManagement != "" {
		notchDesc += ", host_management: " + rep.HostManagement
	}
	fmt.Fprintf(&b, "Notch: %s (%s)\n", notchDesc, rep.Home)
	for _, c := range rep.RootCollisions {
		fmt.Fprintf(&b, "Warning: root ~/%s is claimed by multiple packs (%s) — not evaluated\n", c.Root, strings.Join(c.Packs, ", "))
	}
	for _, o := range rep.OrphanAdditions {
		fmt.Fprintf(&b, "Note: pack %s adds entries to ~/%s, which has no selected owner\n", o.Pack, o.AddsTo)
	}

	for _, rr := range rep.Roots {
		rootDisp := displayRoot(rr)
		b.WriteString("\n")
		header := fmt.Sprintf("%s (pack %s", rootDisp, rr.Pack)
		if rr.MeasuredAgainst != "" {
			header += ", measured against " + rr.MeasuredAgainst
		}
		if rr.DerivedRoot {
			header += ", derived root"
		}
		header += ")\n"
		b.WriteString(header)

		if rr.Absent {
			b.WriteString("  (absent)\n")
			continue
		}

		// List unexplained entries first (§4.3), then the rest.
		var unexplained, others []EntryReport
		for _, e := range rr.Entries {
			if e.Class == ClassUnexplained {
				unexplained = append(unexplained, e)
			} else {
				others = append(others, e)
			}
		}
		ordered := append(unexplained, others...)
		for _, e := range ordered {
			fmt.Fprintf(&b, "  %-12s %-38s %s\n", e.Class, e.RelPath, entryDetail(e))
		}

		if len(rr.Findings) > 0 {
			b.WriteString("  Findings:\n")
			for _, f := range rr.Findings {
				fmt.Fprintf(&b, "    [%s] %s\n", f.Kind, f.Message)
			}
		}

		// Wipe answer (§4.4).
		fmt.Fprintf(&b, "\nWiping %s (%s) loses:\n", rootDisp, notchDesc)
		if len(rr.Wipe.LosesState) == 0 && len(rr.Wipe.LosesYours) == 0 && len(rr.Wipe.Unknown) == 0 {
			b.WriteString("  (nothing — everything regenerates)\n")
		} else {
			if len(rr.Wipe.LosesState) > 0 {
				fmt.Fprintf(&b, "  state      %s\n", strings.Join(rr.Wipe.LosesState, ", "))
			}
			if len(rr.Wipe.LosesYours) > 0 {
				fmt.Fprintf(&b, "  yours      %s\n", strings.Join(rr.Wipe.LosesYours, ", "))
			}
			for _, u := range rr.Wipe.Unknown {
				fmt.Fprintf(&b, "  unknown    %s\n", u)
			}
		}
		if len(rr.Wipe.Regenerates) > 0 {
			fmt.Fprintf(&b, "Regenerates: %s\n", strings.Join(rr.Wipe.Regenerates, ", "))
		}
		for _, w := range rr.Wipe.LaidWarnings {
			fmt.Fprintf(&b, "Warning: %s\n", w)
		}
		if rr.Wipe.JailPrismNote {
			b.WriteString("Note: captured edits in <workspace>/.yolo/prism apply again at next boot (`yolo surface reset` clears them).\n")
		}
		if rr.Wipe.HasTransient {
			fmt.Fprintf(&b, "Stop %s first: lock directories and temp files are live while it runs.\n", rr.Pack)
		}
	}
	return b.String()
}

func entryDetail(e EntryReport) string {
	var parts []string
	if e.IsSymlink {
		parts = append(parts, "-> "+e.LinkTarget)
	}
	if e.DerivedSource != "" {
		src := e.DerivedSource
		if e.SurfaceMode != "" {
			src += " (" + e.SurfaceMode + ")"
		}
		parts = append(parts, src)
	}
	if e.DeclaredClass != "" && e.Class != e.DeclaredClass {
		parts = append(parts, "declared: "+string(e.DeclaredClass))
	}
	if e.Credential {
		parts = append(parts, "[credential]")
	}
	if e.Transient {
		parts = append(parts, "[transient]")
	}
	if e.Executes {
		parts = append(parts, "[executes]")
	}
	if e.LaidOutside {
		parts = append(parts, "never follow")
	}
	if e.MergedNote != "" {
		parts = append(parts, "merged: "+e.MergedNote)
	}
	if e.Note != "" {
		parts = append(parts, e.Note)
	}
	if !e.IsDir && !e.IsSymlink {
		parts = append(parts, fmt.Sprintf("%d B", e.Size))
	}
	return strings.Join(parts, "; ")
}

// FormatConfigLSFooter returns the one-line-per-root footer for `yolo config ls` when a root
// has findings (§4.2).
func FormatConfigLSFooter(rep Report) []string {
	var lines []string
	for _, rr := range rep.Roots {
		if len(rr.Findings) == 0 {
			continue
		}
		counts := map[FindingKind]int{}
		for _, f := range rr.Findings {
			counts[f.Kind]++
		}
		var parts []string
		for _, k := range []FindingKind{FindingDanglingLink, FindingWrongType, FindingShadow, FindingRelocated, FindingUnexplained, FindingRetired, FindingUnreadable} {
			n := counts[k]
			if n == 0 {
				continue
			}
			parts = append(parts, pluralFinding(k, n))
		}
		lines = append(lines, fmt.Sprintf("%s: %s — `yolo pack map %s`", displayRoot(rr), strings.Join(parts, ", "), rr.Pack))
	}
	return lines
}

func pluralFinding(k FindingKind, n int) string {
	label := ""
	switch k {
	case FindingDanglingLink:
		label = "dangling link"
	case FindingWrongType:
		label = "wrong type"
	case FindingShadow:
		label = "shadow"
	case FindingRelocated:
		label = "relocated"
	case FindingUnexplained:
		return fmt.Sprintf("%d unexplained", n)
	case FindingRetired:
		return fmt.Sprintf("%d retired", n)
	case FindingUnreadable:
		return fmt.Sprintf("%d unreadable", n)
	default:
		label = string(k)
	}
	if n == 1 {
		return fmt.Sprintf("1 %s", label)
	}
	return fmt.Sprintf("%d %ss", n, label)
}

func displayRoot(rr RootReport) string {
	if rr.DerivedRoot {
		return rr.At
	}
	return "~/" + rr.At
}
