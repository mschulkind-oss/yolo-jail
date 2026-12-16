package run

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// macosdefaultoffer.go implements the one-time macOS default-setup transition offer (OQ-SU4,
// owner ruling 2026-12-16): seatbelt-self is now the default setup on macOS.
//
// When a macOS user launches without an explicit setup choice (`choice.Source == setup.FromDefault`),
// has not yet recorded a launch on the new default (`paths.MacOSDefaultSeatbeltSelfAckPath()`), and
// has prior Podman state on this machine or workspace:
//   - With an interactive terminal (and not --dry-run): offer to launch with seatbelt-self as the
//     new default. Answering yes records the marker and continues on seatbelt-self. Answering no
//     offers to write `setup = "podman-self"` explicitly to their user config so they keep Podman
//     without being asked again, and switches this launch to podman-self.
//   - Without an interactive terminal (or under --dry-run): print a one-step notice naming
//     `yolo config set setup podman-self --user` and proceed with seatbelt-self.
//
// Fresh macOS users with no prior Podman state and users who launch seatbelt-self explicitly
// quietly record the marker (except under --dry-run) and are never prompted.

// offerMacOSDefaultSetup applies the one-time macOS default-setup transition offer when needed
// and returns the effective SetupChoice for this launch.
func (o *Options) offerMacOSDefaultSetup(choice config.SetupChoice) config.SetupChoice {
	if o.setupGOOS() != "darwin" || o.inJail() {
		return choice
	}
	if choice.Setup.Name != "seatbelt-self" {
		return choice
	}
	if choice.Source != setup.FromDefault {
		if !o.DryRun {
			_ = recordMacOSDefaultSeatbeltSelfAck()
		}
		return choice
	}
	if macOSDefaultSeatbeltSelfAcked() {
		return choice
	}
	if !hasPriorPodmanUsage(o.Workspace) {
		if !o.DryRun {
			_ = recordMacOSDefaultSeatbeltSelfAck()
		}
		return choice
	}
	if o.launchWillAttach() {
		return choice
	}

	pr := o.pr(o.Stderr)
	if o.DryRun || !o.IsTTYStdin() || !o.IsTTYStderr() {
		pr.print("[bold yellow]macOS default setup changed:[/bold yellow] yolo now defaults to [cyan]seatbelt-self[/cyan] (Seatbelt, as you).")
		pr.print("  To keep using Podman by default:  [green]yolo config set setup podman-self --user[/green]")
		return choice
	}

	reader := bufio.NewReader(o.Stdin)
	pr.print("[bold yellow]macOS default setup changed:[/bold yellow] yolo now defaults to [cyan]seatbelt-self[/cyan] (Seatbelt, as you — no VM, fast startup).")
	pr.print("This Mac has previous Podman jail state.")
	if askYesDefault(o.Stderr, reader, "Use seatbelt-self as your default and launch now? [Y/n] ") {
		_ = recordMacOSDefaultSeatbeltSelfAck()
		return choice
	}

	displayUserCfg := userConfigDisplayPath()
	if askYesDefault(o.Stderr, reader, fmt.Sprintf("Write setup = \"podman-self\" to %s so you keep Podman without being asked again? [Y/n] ", displayUserCfg)) {
		written, err := o.writeUserSetupPodmanSelf()
		if err != nil {
			pr.printf("[yellow]Could not update %s:[/yellow] %s", richtext.Escape(displayUserCfg), richtext.Escape(err.Error()))
			pr.print("  Set it later with:  [green]yolo config set setup podman-self --user[/green]")
		} else {
			pr.printf("Wrote [green]setup = \"podman-self\"[/green] to [cyan]%s[/cyan].", richtext.Escape(written))
			choice.Setup = setup.MustBuiltIn("podman-self")
			choice.Source = setup.FromUserConfig
			return choice
		}
	} else {
		pr.print("Keeping [cyan]podman-self[/cyan] for this launch. To make it permanent:  [green]yolo config set setup podman-self --user[/green]")
	}
	choice.Setup = setup.MustBuiltIn("podman-self")
	return choice
}

func askYesDefault(w io.Writer, reader *bufio.Reader, prompt string) bool {
	_, _ = fmt.Fprint(w, prompt)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "" || ans == "y" || ans == "yes"
}

func userConfigDisplayPath() string {
	p := paths.UserConfigDisplayPath()
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.Join("~", rel)
		}
	}
	return p
}

func (o *Options) writeUserSetupPodmanSelf() (string, error) {
	live := paths.UserConfigDisplayPath()
	if _, err := os.Lstat(live); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(live), 0o755); err != nil {
			return "", err
		}
		f, err := os.OpenFile(live, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil && !os.IsExist(err) {
			return "", err
		}
		if f != nil {
			_ = f.Close()
		}
	}
	mutation := configedit.Mutation{
		Action: configedit.Add,
		Path:   []configdoc.Step{{Key: "setup"}},
		Value:  "podman-self",
	}
	target, err := configedit.ResolveTarget(o.Workspace, mutation, config.EditTargetChoice{Kind: config.EditTargetUser})
	if err != nil {
		return "", err
	}
	if _, err := configedit.ApplyTargeted(o.Workspace, target, mutation, configedit.ApplyOptions{}); err != nil {
		return "", err
	}
	if target.LogicalPath != "" {
		return target.LogicalPath, nil
	}
	return target.PhysicalPath, nil
}

func macOSDefaultSeatbeltSelfAcked() bool {
	_, err := os.Stat(paths.MacOSDefaultSeatbeltSelfAckPath())
	return err == nil
}

func recordMacOSDefaultSeatbeltSelfAck() error {
	p := paths.MacOSDefaultSeatbeltSelfAckPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte("seatbelt-self\n"), 0o644)
}

// hasPriorPodmanUsage reports whether this workspace or host shows prior Podman jail state.
func hasPriorPodmanUsage(workspace string) bool {
	if workspace != "" {
		if info, err := os.Stat(paths.SetupStateDir(workspace, "podman-self")); err == nil && info.IsDir() {
			return true
		}
	}
	if _, err := os.Stat(filepath.Join(paths.BuildDir(), "last-load-podman")); err == nil {
		return true
	}
	if entries, err := os.ReadDir(paths.AgentsDir()); err == nil {
		for _, e := range entries {
			if e.IsDir() && strings.HasSuffix(e.Name(), "-podman-self") {
				return true
			}
		}
	}
	if entries, err := os.ReadDir(paths.LogsDir()); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), "jail-keeper-") && strings.HasSuffix(e.Name(), "-podman-self.log") {
				return true
			}
		}
	}
	return false
}
