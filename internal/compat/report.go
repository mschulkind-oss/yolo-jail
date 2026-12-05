package compat

import (
	"fmt"
	"strings"
)

// DisclosureKind represents one of the five disclosure classifications in yolo's report tiers.
type DisclosureKind string

const (
	// KindMirrored indicates yolo provides the same behavior.
	KindMirrored DisclosureKind = "mirrored"
	// KindNotNeeded indicates the input has no effect worth keeping in yolo (e.g. maintenance flags).
	KindNotNeeded DisclosureKind = "not needed"
	// KindApproximated indicates yolo provides a related behavior that never allows more.
	KindApproximated DisclosureKind = "approximated"
	// KindNotMirrored indicates yolo has no counterpart.
	KindNotMirrored DisclosureKind = "not mirrored"
	// KindDeclined indicates yolo deliberately does not do this (and names an alternative).
	KindDeclined DisclosureKind = "declined"
)

// ReportEntry is a single line in a translation disclosure report.
type ReportEntry struct {
	Kind     DisclosureKind
	Input    string
	Summary  string
	NextStep string
}

// RefusalError is a refusal stopping trial or import before anything runs or is written (P4, P5).
// It carries the refusal reason and the exact next step.
type RefusalError struct {
	Message  string
	NextStep string
}

func (e *RefusalError) Error() string {
	if e.NextStep != "" {
		return fmt.Sprintf("%s. Next step: %s", e.Message, e.NextStep)
	}
	return e.Message
}

// NewRefusal creates a RefusalError.
func NewRefusal(msg, nextStep string) *RefusalError {
	return &RefusalError{
		Message:  msg,
		NextStep: nextStep,
	}
}

// Report holds the translation report for a detected setup.
type Report struct {
	Tool         string
	Version      string
	Entries      []ReportEntry
	UnknownItems []string
}

// Add appends an entry to the report.
func (r *Report) Add(kind DisclosureKind, input, summary, nextStep string) {
	r.Entries = append(r.Entries, ReportEntry{
		Kind:     kind,
		Input:    input,
		Summary:  summary,
		NextStep: nextStep,
	})
}

// AddUnknown records an unknown flag, feature or agent, naming the stamped tool version (NB-D8).
func (r *Report) AddUnknown(category, item string) {
	var stampedVer string
	switch r.Tool {
	case "sandvault":
		stampedVer = SandVaultTableVersion
	case "safehouse":
		stampedVer = SafehouseTableVersion
	default:
		stampedVer = r.Version
	}
	desc := fmt.Sprintf("unknown %s %q (%s %s table)", category, item, r.Tool, stampedVer)
	r.UnknownItems = append(r.UnknownItems, desc)
	r.Add(KindNotMirrored, item, desc, fmt.Sprintf("check spelling or update yolo's %s mapping table", r.Tool))
}

// EntriesFor returns all entries of the given disclosure kind.
func (r *Report) EntriesFor(kind DisclosureKind) []ReportEntry {
	var res []ReportEntry
	for _, e := range r.Entries {
		if e.Kind == kind {
			res = append(res, e)
		}
	}
	return res
}

// RenderDisclosure renders the disclosure block matching Section 6.2 format.
func (r *Report) RenderDisclosure(backend string, newlyCreatedYoloDir bool, importFileTarget string) string {
	var b strings.Builder
	toolTitle := "SandVault"
	if r.Tool == "safehouse" {
		toolTitle = "Agent Safehouse"
	}
	verStr := r.Version
	if verStr == "" || verStr == "unknown" {
		verStr = "setup"
	} else {
		verStr = verStr + " setup"
	}

	fmt.Fprintf(&b, "Trying yolo on your %s %s — no configuration written.\n", toolTitle, verStr)
	if backend != "" {
		fmt.Fprintf(&b, "  backend:      %s\n", backend)
	}

	for _, kind := range []DisclosureKind{KindMirrored, KindApproximated, KindNotMirrored, KindDeclined, KindNotNeeded} {
		entries := r.EntriesFor(kind)
		if len(entries) == 0 {
			continue
		}
		prefix := fmt.Sprintf("  %-14s", string(kind)+":")
		for i, e := range entries {
			line := e.Input
			if e.Summary != "" && e.Summary != e.Input {
				line = fmt.Sprintf("%s → %s", e.Input, e.Summary)
			}
			if e.NextStep != "" {
				line = fmt.Sprintf("%s (next step: %s)", line, e.NextStep)
			}
			if i == 0 {
				fmt.Fprintf(&b, "%s%s\n", prefix, line)
			} else {
				fmt.Fprintf(&b, "                %s\n", line)
			}
		}
	}

	if newlyCreatedYoloDir {
		fmt.Fprintf(&b, "  state:        created .yolo/ in this project (untracked in git); undo with: rm -rf .yolo\n")
	}

	if importFileTarget != "" {
		fmt.Fprintf(&b, "  Keep it: yolo import %s   (writes %s)\n", r.Tool, importFileTarget)
	} else {
		fmt.Fprintf(&b, "  Keep it: yolo import %s\n", r.Tool)
	}

	return b.String()
}
