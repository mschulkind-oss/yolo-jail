package cli

import (
	"context"
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"io"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

func printPreparationStatus(out, errw io.Writer, color bool, key string, all bool) int {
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

	records := append([]preparationRecord(nil), state.Subscriptions...)
	sortPreparationRecords(records)
	found := false
	hiddenInactive := 0
	for _, r := range records {
		if key != "" && (r.Key != key || r.Runtime != captureRuntime() || r.Platform != capture.Platform()) {
			continue
		}
		if key == "" && !all && (!r.Active || r.Phase == "inactive") {
			hiddenInactive++
			continue
		}
		found = true
		phase := r.Phase
		if phase == "" {
			phase = "pending"
		}
		pr.Printf("%s [%s/%s] build %d: %s%s", r.Key, r.Runtime, r.Platform, r.Generation, phase,
			map[bool]string{true: " (inactive)", false: ""}[!r.Active && phase != "inactive"])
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
	if key == "" && hiddenInactive > 0 {
		noun := "entries"
		if hiddenInactive == 1 {
			noun = "entry"
		}
		pr.Printf("[dim]%d inactive %s hidden; run `yolo pack prepare status --all` to show them.[/dim]", hiddenInactive, noun)
	}
	if key != "" && !found {
		pr.Printf("[dim]No preparation subscription is recorded for %s.[/dim]", richtext.Escape(key))
	}
	return 0
}

func packPrepare(args []string, out, errw io.Writer, color bool) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "yolo pack prepare: use `yolo pack prepare start`, `stop` or `status`")
		return 2
	}
	switch args[0] {
	case "status":
		all := false
		for _, arg := range args[1:] {
			switch arg {
			case "--all":
				all = true
			default:
				fmt.Fprintf(errw, "yolo pack prepare status: unknown flag %q — use `yolo pack prepare status [--all]`\n", arg)
				return 2
			}
		}
		return printPreparationStatus(out, errw, color, "", all)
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
