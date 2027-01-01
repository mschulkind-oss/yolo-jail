package cli

// `yolo programs override` sets, clears, and lists a dev override for a source-built program: a record
// that makes the program's launcher exec a binary the user built, instead of the materialized build
// (in-jail-source-program-dev-override.md). The record's reading side is the source launcher and
// `yolo internal dev-override-resolve`; this file only writes and reports records.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

const programsOverrideUsage = `Usage: yolo programs override <subcommand>

A dev override makes a source-built program run a binary you built yourself, in this jail,
instead of the build the pack made. Only a program a selected pack builds from source can take one.

  yolo programs override set <bin> <path>   point <bin> at the executable at <path>
  yolo programs override clear <bin>        remove <bin>'s override
  yolo programs override clear --all        remove every override
  yolo programs override ls                 list the overrides and whether each one still applies (also: list, status)

The target may not sit inside ~/.yolo/bin, and it must be an executable file.`

// programsOverrideMain dispatches `yolo programs override <subcommand>`. Bare `override` prints usage.
func programsOverrideMain(args []string, out, errw io.Writer, color bool) int {
	if len(args) == 0 || isHelpToken(args[0]) {
		fmt.Fprintln(out, programsOverrideUsage)
		return 0
	}
	pr := richtext.Printer{W: out, Color: color}
	e := programsEnv(pr)
	if e == nil {
		return 1
	}
	switch args[0] {
	case "set":
		return overrideSet(e, args[1:], out, errw)
	case "clear":
		return overrideClear(e, args[1:], out, errw)
	case "ls", "list", "status":
		return overrideLs(e, args[1:], out, errw, pr)
	default:
		fmt.Fprintf(errw, "yolo programs override: unknown subcommand %q\n\n%s\n", args[0], programsOverrideUsage)
		return 2
	}
}

// overrideSet writes bin's record after refusing what the launcher would not honor: a bin no selected
// pack builds from source, a bin a host live upgrade shadows, and a target that does not validate.
func overrideSet(e *entrypoint.Env, args []string, out, errw io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(errw, "yolo programs override set: usage: yolo programs override set <bin> <path>")
		return 2
	}
	bin, path := args[0], args[1]
	if !packdecl.ValidBinName(bin) {
		fmt.Fprintf(errw, "yolo programs override set: %q is not a valid binary name\n", bin)
		return 2
	}
	eligible, err := entrypoint.EligibleSourcePrograms(e)
	if err != nil {
		fmt.Fprintf(errw, "yolo programs override set: %v\n", err)
		return 1
	}
	owner, ok := eligible[bin]
	if !ok {
		fmt.Fprintln(errw, overrideRefusalReason(e, bin))
		return 1
	}
	if live := filepath.Join(e.LiveDir(), bin); pathExistsLink(live) {
		fmt.Fprintf(errw, "yolo programs override set: a host live upgrade of %s sits at %s and shadows the launcher, "+
			"so the override would never run. Stop the jail and relaunch it to drop the live upgrade: yolo stop && yolo\n", bin, live)
		return 1
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		fmt.Fprintf(errw, "yolo programs override set: %v\n", err)
		return 1
	}
	if err := entrypoint.CheckDevOverrideTarget(e, abs); err != nil {
		fmt.Fprintf(errw, "yolo programs override set: %v\n", err)
		return 1
	}
	if err := entrypoint.WriteDevOverrideAtomic(e.Home, entrypoint.NewDevOverrideRecord(bin, owner, abs, time.Now())); err != nil {
		fmt.Fprintf(errw, "yolo programs override set: %v\n", err)
		return 1
	}
	actionStep("set %s -> %s", bin, abs)
	fmt.Fprintf(out, "%s now runs %s (its next launch in this jail uses it)\n", bin, abs)
	fmt.Fprintf(out, "remove it with: yolo programs override clear %s\n", bin)
	return 0
}

// overrideClear removes the named override, or every one with --all. It is idempotent: a missing record
// is removed without complaint.
func overrideClear(e *entrypoint.Env, args []string, out, errw io.Writer) int {
	if len(args) == 1 && args[0] == "--all" {
		dir := entrypoint.DevOverrideDir(e.Home)
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(errw, "yolo programs override clear: %v\n", err)
			return 1
		}
		for _, entry := range entries {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				fmt.Fprintf(errw, "yolo programs override clear: %v\n", err)
				return 1
			}
			actionStep("cleared %s", entry.Name())
		}
		if len(entries) == 0 {
			actionNoChange("no dev override was set: nothing to clear")
		}
		fmt.Fprintln(out, "every dev override is cleared")
		return 0
	}
	if len(args) != 1 || !packdecl.ValidBinName(args[0]) {
		fmt.Fprintln(errw, "yolo programs override clear: usage: yolo programs override clear <bin> | --all")
		return 2
	}
	record := entrypoint.DevOverrideFile(e.Home, args[0])
	_, statErr := os.Lstat(record)
	if err := os.RemoveAll(record); err != nil {
		fmt.Fprintf(errw, "yolo programs override clear: %v\n", err)
		return 1
	}
	if os.IsNotExist(statErr) {
		actionNoChange("%s had no dev override: nothing to clear", args[0])
	} else {
		actionStep("cleared %s", args[0])
	}
	fmt.Fprintf(out, "%s no longer has a dev override\n", args[0])
	return 0
}

// overrideLs prints the status table. It reports a stale or corrupt record as a finding and exits 0, the
// same as `yolo programs ls`: a listing is a report, not a gate.
func overrideLs(e *entrypoint.Env, args []string, out, errw io.Writer, pr richtext.Printer) int {
	if len(args) > 0 {
		fmt.Fprintf(errw, "yolo programs override ls: unexpected argument %q\n", args[0])
		return 2
	}
	rows, err := entrypoint.DevOverrideStatusFor(e)
	if err != nil {
		fmt.Fprintf(errw, "yolo programs override ls: %v\n", err)
		return 1
	}
	if len(rows) == 0 {
		pr.Printf("[dim]no dev overrides in this jail[/dim]")
		return 0
	}
	printOverrideRows(pr, rows)
	return 0
}

// printOverrideRows renders the status rows. Both `yolo programs override ls` and the Dev overrides
// section of `yolo programs ls` call it, so the two listings never disagree.
func printOverrideRows(pr richtext.Printer, rows []entrypoint.DevOverrideStatus) {
	for _, r := range rows {
		owner := r.OwnerPack
		if owner == "" {
			owner = "-"
		}
		pr.Printf("  %s  owner %s  %s  %s", r.Bin, owner, r.Health, r.Target)
		if r.Detail != "" {
			pr.Printf("    [dim]%s[/dim]", r.Detail)
		}
	}
}

// printDevOverrides is the "Dev overrides" section of `yolo programs ls`.
func printDevOverrides(pr richtext.Printer, e *entrypoint.Env) {
	rows, err := entrypoint.DevOverrideStatusFor(e)
	pr.Printf("")
	pr.Printf("[bold]Dev overrides[/bold] — programs running a binary you built, instead of their pack's build")
	if err != nil {
		pr.Printf("  [yellow]could not read dev overrides:[/yellow] %v", err)
		return
	}
	if len(rows) == 0 {
		pr.Printf("  [dim]none[/dim]")
		return
	}
	printOverrideRows(pr, rows)
}

// pathExistsLink reports whether path exists as a file or a symlink, without following the link.
func pathExistsLink(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// overrideRefusalReason says why bin cannot take a dev override, naming the kind a selected pack
// declares for it. Only a source program can take one; an npm, native, or brew program is refused by
// the kind it actually has, and an undeclared name says so.
func overrideRefusalReason(e *entrypoint.Env, bin string) string {
	kind := ""
	if packs, err := entrypoint.LoadJailPacks(e); err == nil {
		for _, p := range packs {
			if p == nil {
				continue
			}
			installs, _ := p.HonoredInstalls()
			for i := range installs {
				if installs[i].Bin == bin && kind == "" {
					kind = installs[i].Kind
				}
			}
		}
	}
	switch kind {
	case "":
		return fmt.Sprintf("yolo programs override set: no selected pack builds %s from source, so it cannot take a dev override. "+
			"Select the pack that builds it (`yolo pack add`), or check the name with `yolo programs ls`.", bin)
	case packdecl.InstallKindSource:
		return fmt.Sprintf("yolo programs override set: %s is a source program, but this jail writes no launcher for it "+
			"(the image, a mise tool, a private client, or an earlier program claims the name), so it cannot take a dev override. "+
			"Check `yolo programs ls`.", bin)
	default:
		return fmt.Sprintf("yolo programs override set: %s is declared via %q, not from source, so it cannot take a dev override.", bin, kind)
	}
}
