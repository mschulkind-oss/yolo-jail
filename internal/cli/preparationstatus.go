package cli

import (
	"context"
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"io"
	"os"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// printPreparationStatus renders the background builder's state and its registered entries. The
// default is one line per entry; verbose adds the input and ready-to-use identities, the retained
// previous build and each entry's build log. The log path is named once, in the header.
func printPreparationStatus(out, errw io.Writer, color bool, key string, all, verbose bool) int {
	state, err := loadPreparationState()
	if err != nil {
		fmt.Fprintf(errw, "preparation status: %v\n", err)
		return 1
	}
	pr := richtext.Printer{W: out, Color: color}
	if len(state.Subscriptions) == 0 {
		if key == "" {
			pr.Printf("[dim]No launch preparations are registered.[/dim]")
		}
		return 0
	}
	record, live, probeErr := probePreparationWorker(preparationRoot())
	switch live {
	case preparationAlive:
		pr.Printf("Background builder: running (pid %d).", record.PID)
	case preparationUnknown:
		pr.Printf("Background builder: yolo could not tell whether it is running (%v). Its records are kept. Run `yolo pack prepare status` again.", probeErr)
	default:
		// A new incarnation rewrites the worker record, so a recorded stop request is the last
		// worker's: it stopped because it was asked to, and stays stopped until resumed.
		if state.Worker.StopRequested && !state.Worker.StoppedAt.IsZero() {
			pr.Printf("Background builder: not running. It was stopped by yolo pack prepare stop at %s. Run `yolo pack prepare start` to resume it.", state.Worker.StoppedAt.Local().Format(time.RFC3339))
			break
		}
		pr.Printf("Background builder: not running. Run `yolo pack prepare start` to resume it.")
	}
	pr.Printf("Log: %s", backgroundAdvanceLog())

	records := append([]preparationRecord(nil), state.Subscriptions...)
	sortPreparationRecords(records)
	var shown, inactive []preparationRecord
	hiddenInactive := 0
	for _, r := range records {
		if key != "" && (r.Key != key || r.Runtime != captureRuntime() || r.Platform != capture.Platform()) {
			continue
		}
		isInactive := !r.Active || r.Phase == "inactive"
		if key == "" && !all && isInactive {
			hiddenInactive++
			continue
		}
		if isInactive {
			inactive = append(inactive, r)
		} else {
			shown = append(shown, r)
		}
	}
	if verbose {
		for _, r := range append(shown, inactive...) {
			printPreparationEntryVerbose(pr, r)
		}
	} else {
		printPreparationRows(pr, shown)
		if len(inactive) > 0 {
			pr.Printf("Inactive (removed from config):")
			printPreparationRows(pr, inactive)
		}
	}
	if key == "" && hiddenInactive > 0 {
		noun := "entries"
		if hiddenInactive == 1 {
			noun = "entry"
		}
		pr.Printf("[dim]%d inactive %s hidden; run `yolo pack prepare status --all` to show them.[/dim]", hiddenInactive, noun)
	}
	if key != "" && len(shown)+len(inactive) == 0 {
		pr.Printf("[dim]No preparation subscription is recorded for %s.[/dim]", richtext.Escape(key))
	}
	return 0
}

// printPreparationRows prints one aligned line per entry: key, runtime/platform, build, phase and
// the time it was last updated. Only failed, held and error entries add their reason, and the
// retry time when one is set.
func printPreparationRows(pr richtext.Printer, records []preparationRecord) {
	if len(records) == 0 {
		return
	}
	rows := make([][4]string, 0, len(records))
	for _, r := range records {
		updated := "-"
		if !r.At.IsZero() {
			updated = r.At.Format(time.RFC3339)
		}
		rows = append(rows, [4]string{r.Key, fmt.Sprintf("[%s/%s]", r.Runtime, r.Platform),
			fmt.Sprintf("build %d", r.Generation), preparationPhaseName(r) + "  " + updated})
	}
	var widths [3]int
	for _, row := range rows {
		for i := range widths {
			widths[i] = max(widths[i], len(row[i]))
		}
	}
	for i, row := range rows {
		r := records[i]
		line := fmt.Sprintf("  %-*s  %-*s  %-*s  %s", widths[0], row[0], widths[1], row[1], widths[2], row[2], row[3])
		pr.Printf("%s", richtext.Escape(line))
		if preparationPhaseNeedsReason(r.Phase) {
			if r.Reason != "" {
				pr.Printf("%s", richtext.Escape("      reason: "+r.Reason))
			}
			if !r.RetryAt.IsZero() {
				pr.Printf("%s", richtext.Escape("      retry after: "+r.RetryAt.Format(time.RFC3339)))
			}
		}
	}
}

// printPreparationEntryVerbose prints one entry with every identity and diagnostic the record holds.
func printPreparationEntryVerbose(pr richtext.Printer, r preparationRecord) {
	phase := preparationPhaseName(r)
	pr.Printf("%s [%s/%s] build %d: %s%s", r.Key, r.Runtime, r.Platform, r.Generation, phase,
		map[bool]string{true: " (inactive)", false: ""}[!r.Active && r.Phase != "inactive"])
	if r.Retained != nil && (r.Retained.Generation != r.Generation || r.Retained.InputIdentity != r.InputIdentity) {
		pr.Printf("  previous build %d (from your earlier config): %s", r.Retained.Generation, richtext.Escape(r.Retained.Phase))
		if r.Retained.Reason != "" {
			pr.Printf("  retained reason: %s", richtext.Escape(r.Retained.Reason))
		}
		if r.Retained.Log != "" {
			pr.Printf("  retained log: %s", r.Retained.Log)
		}
	}
	pr.Printf("  input: %s", r.InputIdentity)
	if r.ServingEntry != "" {
		pr.Printf("  ready to use: %s", r.ServingEntry)
	}
	if !r.At.IsZero() {
		pr.Printf("  updated: %s", r.At.Format(time.RFC3339))
	}
	if !r.RetryAt.IsZero() {
		pr.Printf("  retry after: %s", r.RetryAt.Format(time.RFC3339))
	}
	if r.Reason != "" {
		pr.Printf("  reason: %s", richtext.Escape(r.Reason))
	}
	if r.Log != "" {
		pr.Printf("  log: %s", r.Log)
	}
}

func preparationPhaseName(r preparationRecord) string {
	if r.Phase == "" {
		return "pending"
	}
	return r.Phase
}

// preparationPhaseNeedsReason reports the phases whose reason the compact status shows: the ones
// that need the user to act or wait.
func preparationPhaseNeedsReason(phase string) bool {
	return phase == "failed" || phase == "held" || phase == "error"
}

func packPrepare(args []string, out, errw io.Writer, color bool) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "yolo pack prepare: use `yolo pack prepare start`, `stop` or `status`")
		return 2
	}
	switch args[0] {
	case "status":
		all, verbose := false, explicitVerbose() || os.Getenv(paths.VerboseEnv) == "1"
		for _, arg := range args[1:] {
			switch arg {
			case "--all":
				all = true
			case "--verbose", "-v":
				verbose = true
			default:
				fmt.Fprintf(errw, "yolo pack prepare status: unknown flag %q — use `yolo pack prepare status [--all] [--verbose]`\n", arg)
				return 2
			}
		}
		writeVersionHeader(errw)
		return printPreparationStatus(out, errw, color, "", all, verbose)
	case "start":
		if len(args) != 1 {
			fmt.Fprintln(errw, "yolo pack prepare: use `yolo pack prepare start`, `stop` or `status`")
			return 2
		}
		state, err := preparationSubscriptions()
		if err != nil {
			fmt.Fprintf(errw, "yolo pack prepare start: %v\n", err)
			return 1
		}
		current, err := currentPreparationTrees(state)
		if err != nil {
			fmt.Fprintf(errw, "yolo pack prepare start: %v — repair %s, then run `yolo pack prepare start` again\n", err, paths.UserConfigDisplayPath())
			return 1
		}
		state = refreshPreparationSubscriptions(state, current)
		eligible := false
		for _, r := range state {
			eligible = eligible || r.Active
		}
		if !eligible {
			fmt.Fprintln(out, "No selected next-launch preparations are registered; nothing was started.")
			return 0
		}
		if err := ensurePreparationScheduler(); err != nil {
			fmt.Fprintf(errw, "yolo pack prepare start: yolo could not start the background builder (%v). Run `yolo pack prepare start` again.\n", err)
			return 1
		}
		fmt.Fprintln(out, "The background builder is running. Run `yolo pack prepare status` to see progress.")
		return 0
	case "stop":
		if len(args) != 1 {
			fmt.Fprintln(errw, "yolo pack prepare: use `yolo pack prepare start`, `stop` or `status`")
			return 2
		}
		record, live, err := probePreparationWorker(preparationRoot())
		if live == preparationGone {
			fmt.Fprintln(out, "The background builder is not running. Its records are kept.")
			return 0
		}
		if live == preparationUnknown {
			fmt.Fprintf(errw, "yolo pack prepare stop: yolo could not tell whether the background builder is running (%v), so it stopped nothing. Run `yolo pack prepare status`, then try again.\n", err)
			return 1
		}
		if err := controlPreparationWorker(context.Background(), preparationRoot(), record.Identity, "stop"); err != nil {
			fmt.Fprintf(errw, "yolo pack prepare stop: %v. Run `yolo pack prepare status` to check.\n", err)
			return 1
		}

		fmt.Fprintln(out, "Asked the background builder to stop. It finishes the builds it has started, then exits. Run `yolo pack prepare status` to check.")
		return 0
	default:
		fmt.Fprintf(errw, "yolo pack prepare: unknown action %q — use start, stop or status\n", args[0])
		return 2
	}
}
