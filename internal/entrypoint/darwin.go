package entrypoint

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/nativehome"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// darwin.go is the native-macOS generation entry (J2 §2): the analog of the
// Linux boot loop's content-generation steps, run in-process by the sandbox
// user via `yolo internal darwin-bootstrap`, run in-process rather than via a
// generated bootstrap script.
//
// It runs the SAME pure generators the container boot runs — they are already
// pure functions of *Env (env.go), so pointing Env.Home/Workspace at the
// sandbox user's real macOS paths makes them correct natively. Which steps this
// boot runs is the boot step table's answer (bootsteps.go): every container-only
// step (LD cache, cgroup delegation, port forwarding, the daemon supervisor, the
// container bootstrap/venv scripts, …) is excluded there by name, with its reason.
//
// Behavioral verification of the Mac side (does the sandbox user actually get a
// working PATH, do the login-rc files win after path_helper) is a Track M / M1
// checklist item; in-jail this is covered by unit tests on the pure writers and
// a GOOS=darwin cross-build.

// DarwinBootstrapOptions carries the sandbox-specific inputs the darwin
// generation entry needs beyond what Env already holds.
type DarwinBootstrapOptions struct {
	// SessionID marks an ordinary native launch; capture/sealed bootstraps pass none.
	SessionID string

	// Version is this binary's own build stamp (version.Baked, "" when unstamped), for the
	// boot log's header. The container's header reads YOLO_VERSION instead, and this
	// bootstrap's environment must never carry that variable: it is the jail marker, so
	// config.InJail would answer true for this process and for every child it spawns.
	Version string
	// Sealed makes this boot a SEALED BUILD JAIL's (sealedbuild.go): the macos-user build act's
	// bootstrap of its throwaway staging home, which runs one build line and no agent, so it renders
	// no pack-declared surface, runs no pack hook and says nothing about an agent's config (PPX-D48).
	// Only the launcher's argv sets it (`yolo internal darwin-bootstrap --sealed-build`), never the
	// environment, which on this backend relays the user's own channel.
	Sealed bool
}

// DarwinEnvFrom builds the bootstrap Env from the launcher's env-var contract, and
// is the ONE place that translation lives.
//
// It exists because the translation is not mechanical — three of these are darwin
// rebindings the container boot does not make (the real workspace instead of the
// literal /workspace, /usr/bin instead of /bin for shim realbins, BSD stat instead of
// GNU) — and a caller that assembled an Env by hand would be a second implementation
// of that contract, free to drift. It was one, briefly: the first darwin harness
// built its own Env, left Workspace at the container default, and every generator
// writing a workspace sidecar failed on `mkdir /workspace: read-only file system`.
//
// `lookup` is the environment reader (os.Getenv in production), passed so a test can
// exercise the real translation on a synthetic environment rather than reimplementing
// it.
func DarwinEnvFrom(vars map[string]string, home string) *Env {
	e := NewEnv(vars)
	e.Home = home
	// Native platform values (J2 §1 seams): the real workspace, the macOS shim bin,
	// and BSD stat.
	if ws := vars["YOLO_DARWIN_WORKSPACE"]; ws != "" {
		e.Workspace = ws
	}
	e.ShimBinDir = "/usr/bin"
	e.GNUStat = false
	// Program readiness is rendered into the same bootstrap on macos-user; the host admits
	// the confined stage when it cannot prove every selected program is already present.
	return e
}

// RunDarwinBootstrap generates the sandbox user's jail config natively: the same
// shims/launchers/bashrc/mise/identity/per-agent writers the container runs, plus the
// macOS-only pieces (the home layout and overlay, the provisioning script, the yolo-log
// helper, the login-rc PATH re-prepend).
//
// It runs THE boot step table (bootsteps.go), the one the container entrypoint runs, and
// each step this boot does not run is an exclusion declared there with its reason. It was a
// second, hand-kept list, and a step the container gained was missing here unless someone
// remembered it (docs/plans/notch-convergence.md, row D10).
//
// A12: a generator failure is FATAL here too, and returning it is the whole point — its
// caller used to print "bootstrap ok" unconditionally. Every step still runs, so one
// invocation reports every problem (see genStep), except after a failed darwin_home_layout:
// every later step writes into the home it lays, so the bootstrap stops there (FS-D10, runSteps).
//
// IT KEEPS THE CONTAINER'S BOOT LOG, <workspace>/.yolo/logs/boot.log, rotated to boot.log.prev the
// same way (attachDarwinBootLog): a terminal line lands in both, a log-only note in the log
// alone, and the log's last line says whether the bootstrap refused. That is also what the
// orphan catalog's one line points at for the names.
func RunDarwinBootstrap(e *Env, opts DarwinBootstrapOptions) error {
	if opts.SessionID != "" {
		if opts.Sealed || !nativehome.ValidID(opts.SessionID) {
			return fmt.Errorf("invalid native session bootstrap identity; retry yolo with a generated session")
		}
		e.nativeSessionID = opts.SessionID
		setEnvBoth(e, SessionIDEnv, opts.SessionID)
	}
	stderr, logOnly := e.Stderr, e.LogOnly
	hadTrace := e.trace != nil
	defer func() {
		if !hadTrace && e.trace != nil {
			e.trace.Close()
			e.trace = nil
		}
	}()
	blog := attachDarwinBootLog(e, opts.Version)
	// THE STEPS ARE TIMED for the launcher (writeBootPerf), which records them as
	// macos_user.bootstrap.<step>; only for a workspace the launch named, like the boot log.
	var p *perfLog
	if e.Getenv("YOLO_DARWIN_WORKSPACE") != "" {
		p = newPerfLog()
	}
	b := &bootRun{e: e, target: bootDarwin, darwin: opts, perf: p, sessionPass: opts.SessionID != ""}
	runBootSteps(b)
	writeBootPerf(e, p)
	err := genFailuresError(e)
	if err == nil && e.nativeSessionID != "" {
		dir, derr := nativehome.Dir(e.Home, e.WorkspaceDir(), e.nativeSessionID)
		if derr == nil {
			vars := map[string]string{SessionIDEnv: e.nativeSessionID}
			packs, perr := b.jailPacks()
			if perr != nil {
				derr = perr
			} else {
				for _, d := range declaredSessionHomes(e, packs) {
					if v := e.Getenv(d.env); v != "" {
						vars[d.env] = v
					}
				}
				// The launchers' per-program bindings (SP-D36), restored with the variables
				// for every command native-session-exec starts.
				if v := e.Getenv(SessionHomesEnv); v != "" {
					vars[SessionHomesEnv] = v
				}
				if len(declaredSessionHomes(e, packs)) > 0 {
					derr = nativehome.Complete(dir, vars)
				}
			}
		}
		if derr != nil {
			err = fmt.Errorf("cannot publish native session environment: %w; repair the session directory and retry yolo", derr)
		}
	}
	if err != nil {
		writeBootSnapshot(e)
	}
	blog.finish(err)
	// The log is closed, so the writers it installed go back to the caller's: a MultiWriter
	// over a closed file stops at the file, and a later write through this Env would reach
	// neither sink.
	e.Stderr, e.LogOnly = stderr, logOnly
	return err
}

// attachDarwinBootLog is attachBootLog for the macos-user bootstrap: the same
// <workspace>/.yolo/logs/boot.log, written by the sandbox account through the workspace grant that
// already lets it create <workspace>/.yolo/prism, plus one header line naming this backend and
// the binary's version (the container's header reads YOLO_VERSION, which this env lacks).
//
// ONLY FOR A WORKSPACE THE LAUNCH NAMED. Every launch and every capture sets
// YOLO_DARWIN_WORKSPACE (macosuser.buildBootstrapEnv), and DarwinEnvFrom turns it into
// e.Workspace. An Env without it is a test or a hand-run, and its WorkspaceDir is the
// container's literal /workspace, which is not this backend's workspace: inside a jail it is
// the live jail's own, whose boot.log a test would rotate away. e.Workspace cannot answer
// this, because NewEnv never leaves it empty. Never fatal, like the container's: every
// failure returns nil, and e.Stderr still writes where it wrote.
func attachDarwinBootLog(e *Env, version string) *bootLog {
	if e.Getenv("YOLO_DARWIN_WORKSPACE") == "" {
		return nil
	}
	stderr := e.Stderr
	if stderr == nil {
		// io.MultiWriter cannot take a nil writer, and a nil Stderr discards (Env.Stderr).
		stderr = io.Discard
	}
	bl := attachBootLog(e, stderr)
	if bl == nil {
		e.Stderr = stderr
		return nil
	}
	if version == "" {
		version = "unstamped"
	}
	fmt.Fprintf(bl.f, "  macos-user bootstrap, yolo %s\n", version)
	return bl
}

// InstallHomeOverlay copies the staged CONTENT tree ($YOLO_DARWIN_HOME_OVERLAY) over
// the sandbox home. Unset or absent → no-op, which is the state of a launch whose packs
// declare no skills and no briefing.
//
// WHY A COPY RATHER THAN A MOUNT: this backend has none. The container path delivers
// each staged dir with a `-v …:ro` bind, which is also what makes its copy READ-ONLY to the
// agent. Here the read-only half is the session's Seatbelt profile (G14): every write,
// rename and unlink of what this copies is denied to the agent at the physical path it lands
// at (macosuser.ResolveHomeReadonly). That deny cannot get in THIS function's way: in account
// mode the bootstrap runs outside the sandbox (its argv carries no sandbox-exec), and in
// run-as-you mode it runs under the session profile started with -D
// YOLO_HOME_CONTENT_DELIVERY=1, which lifts the two home-content forms for it alone
// (macosuser.HomeContentDeliveryParam). Either way the next launch replaces the delivered
// trees exactly as it always has, and either way the bootstrap must never run a pack script
// (packbootchecks.go, P4), since it holds a write the agent does not. The files are the sandbox
// user's own, so the file mode protects nothing; the profile is the whole guarantee, and only
// a Mac run proves the kernel honors it.
//
// The host laid the tree out at the destinations the container would have mounted, and
// listed those destinations beside it (HomeOverlayManifestName). This installs each listed
// destination and nothing else — darwinoverlay.go says why the list has to exist (G36:
// inferring the granularity from the tree deleted pi's whole state dir on every launch).
// The list names roots the tree already spells, so there is still no mapping logic here to
// drift from the mount assembler's.
//
// OVERWRITE, NOT MERGE, per destination: the overlay is authoritative for the paths it
// lists, exactly as a bind mount is. A skill a pack stopped shipping must DISAPPEAR from
// the home, and a merge would keep serving it forever. The rest of the home — credentials,
// sessions, generated settings, anything the agent wrote beside or above a destination —
// is untouched, because no destination contains it.
//
// ⚠ IT LANDS AT THE PATH THE PROFILE PROTECTS, OR NOWHERE. The content rules are computed on
// the host before this runs, by joining each destination onto the resolved workspace and
// account home through the layout's links (macosuser.ResolveHomeReadonly). That is the path
// the kernel reports only if nothing below those two bases is a symbolic link the layout did
// not lay, and the sidecar is in the agent-writable workspace. So `packs` derives the SAME
// layout the layout step laid (darwinHomeLayoutFor): a link in the sidecar refuses the
// delivery, exactly as it refused the layout, and each destination's route from the home
// passes through no link but the layout's own (overlayLinks.route).
func InstallHomeOverlay(e *Env, packs []*packload.Pack) error {
	src := e.Vars["YOLO_DARWIN_HOME_OVERLAY"]
	layout, _ := darwinHomeLayoutFor(e, packs)
	if src == "" {
		// Nothing to deliver, but what an earlier launch delivered still has to leave (MMP-D11).
		// Never a boot failure: a linked sidecar is the layout step's to report, and a root
		// that will not open is a line.
		if e.DarwinSidecar() == "" || len(layout.linkedSidecarPaths()) > 0 {
			return nil
		}
		roots, err := openOverlayInstallRoots(e.Home, e.DarwinSidecar())
		if err != nil {
			e.warn("skills, briefings and pack files an earlier launch delivered were not checked " +
				"for removal: " + err.Error() + "; the next launch checks again")
			return nil
		}
		defer closeOverlayRoots(roots)
		retireUndeliveredOverlay(e.Home, roots, overlayLinksOf(layout), e.warn)
		return nil
	}
	if linked := layout.linkedSidecarPaths(); len(linked) > 0 {
		return fmt.Errorf("skills, briefings and pack files were not delivered: %w", &LinkedSidecarError{Links: linked})
	}
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			// Staged tree missing is not a boot failure: the launch may have raced a
			// teardown, and the agent is better off starting with no skills than not
			// starting. The warning is the record.
			e.warn("home overlay " + src + " is not present; skills, briefings and pack files were not delivered")
			return nil
		}
		return err
	}
	roots, err := openOverlayInstallRoots(e.Home, e.DarwinSidecar())
	if err != nil {
		return err
	}
	defer closeOverlayRoots(roots)
	links := overlayLinksOf(layout)
	links.yours = darwinHomeIsSidecar(e)
	return installHomeOverlayDestinations(src, e.Home, roots, links, e.Getenv(DarwinLiveFilesDirEnv), e.warn, e.note)
}

// RetireYoloLog removes the `yolo-log` wrapper an older bootstrap wrote to ~/.local/bin.
//
// That wrapper ran /usr/bin/log inside the sandbox, which reads nothing as the sandbox
// account, and `yolo-log` is now the macos-log loophole's client, staged into the guest
// prefix (macosuser.GuestClients). ~/.local/bin precedes that prefix on the sandbox PATH and
// lives in the workspace sidecar, which outlives a launch, so a leftover wrapper would
// shadow the client in every later session.
//
// Only a file yolo wrote is removed: the retired generator's header plus one of its bodies.
// Anything else at that path is the user's, kept, and named on e.Stderr with the fix.
func RetireYoloLog(e *Env) error {
	p := filepath.Join(e.Home, ".local", "bin", "yolo-log")
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	if retiredYoloLogWrapper(string(data)) {
		return os.Remove(p)
	}
	if e.Stderr == nil {
		return nil
	}
	fmt.Fprintf(e.Stderr, "yolo-jail: %s is not yolo's and shadows the macos-log bridge's "+
		"yolo-log client on PATH; rename or delete it to use the bridge.\n", p)
	return nil
}

// retiredYoloLogWrapper reports whether body is one the retired generator
// (macosuser.MacosLogWrapperScript, deleted 2026-10-09) wrote, in any of its three modes.
func retiredYoloLogWrapper(body string) bool {
	if !strings.HasPrefix(body, "#!/bin/bash\nset -euo pipefail\n") {
		return false
	}
	return strings.Contains(body, "yolo-log: macOS log access is disabled.") ||
		strings.Contains(body, "exec /usr/bin/log ")
}

// WriteLoginRC re-prepends the sandbox PATH in the login rc files (.zprofile, .zshrc,
// .bash_profile). macOS path_helper (/etc/zprofile, /etc/profile) reorders PATH to put
// /usr/local/bin first; these rc files run AFTER it, so the nix-store packages + agent
// shims win again. Bare binaries / plain `-c` shells don't read these and keep the baked
// env -i PATH. This carries the OQ-1 path_helper fix, measured on hardware 2026-09-10.
//
// ⚠ THE PATH IS READ FROM THE ENVIRONMENT, NOT BAKED, and that is the point. $HOME is
// shared by every workspace on this machine — the home-tier layout deliberately leaves it
// that way (macos-user-home-tiers.md, "What is still shared, and what that costs") — and this file sits at its
// root, below every symlink the layout lays. A literal PATH here is therefore ONE
// workspace's `packages:` store dirs written into a file the next workspace's login shell
// reads: the same cross-workspace race the sidecar closed for briefings, in three files
// nobody would think to look at.
//
// The launch exports the value (macosuser.sandboxEnvPairs, from the same SandboxPath call
// that builds PATH itself), so the indirection costs nothing and cannot disagree with the
// PATH it is restoring. Unset — a shell nothing yolo launched — leaves PATH alone, which is
// the honest answer: there is no workspace to re-prepend for.
func WriteLoginRC(e *Env) error {
	rc := "# yolo-jail: re-prepend the sandbox PATH AFTER macOS path_helper reorders it.\n" +
		"# The value is NOT baked here: this file is in a home every workspace shares.\n" +
		"if [ -n \"${" + DarwinLoginPathEnv + ":-}\" ]; then\n" +
		"  export PATH=\"$" + DarwinLoginPathEnv + ":$PATH\"\n" +
		"  if [ -n \"${ZSH_VERSION:-}\" ]; then\n" +
		"    eval \"$(mise env -s zsh)\" 2>/dev/null || true\n" +
		"  else\n" +
		"    eval \"$(mise env -s bash)\" 2>/dev/null || true\n" +
		"  fi\n" +
		"  for _yolo_d in \"$HOME/.yolo/bin/launch\" \"$HOME/.yolo/bin/block\"; do\n" +
		"    case \":$PATH:\" in\n" +
		"      *\":$_yolo_d:\"*) _yolo_p=\":$PATH:\"; _yolo_p=\"${_yolo_p//\":$_yolo_d:\"/:}\"; _yolo_p=\"${_yolo_p#:}\"; PATH=\"$_yolo_d:${_yolo_p%:}\" ;;\n" +
		"    esac\n" +
		"  done\n" +
		"  unset _yolo_d _yolo_p\n" +
		"  export PATH\n" +
		"fi\n"
	for _, name := range []string{".zprofile", ".zshrc", ".bash_profile"} {
		if err := os.WriteFile(filepath.Join(e.Home, name), []byte(rc), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// sessionEnvFileTraceparent reads YOLO_TRACEPARENT from the session env file named by
// DarwinSessionEnvFileEnv, never from ordinary process environment. Returns "" when the
// file is absent, unreadable, or carries no valid traceparent.
func sessionEnvFileTraceparent(e *Env) string {
	path := e.Getenv(DarwinSessionEnvFileEnv)
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var out string
	for _, line := range splitLines(string(data)) {
		key, val, _, ok := parseExportLine(line)
		if !ok || key != jailtrace.Env {
			continue
		}
		if _, valid := jailtrace.TraceID(val); valid {
			out = val
		} else {
			out = ""
		}
	}
	return out
}
