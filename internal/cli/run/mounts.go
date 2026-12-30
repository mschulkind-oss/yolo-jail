package run

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perside"
)

// workspaceReadonlyMountArgs builds the
// `-v …:ro` overlays for config.workspace_readonly. Each configured sub-path is
// overlaid onto the writable /workspace mount; when any entry is active the
// workspace config file itself is also locked (yolo-jail.jsonc, or the
// yolo-jail.json the loader reads in its place). Entries that escape the
// workspace or don't exist are skipped with a warning. On Apple Container the
// :ro suffix is silently ignored, so a loud warning is printed (the protection
// can't be enforced, and the paths can't be skipped since they're inside the
// writable /workspace).
func (o *Options) requiredSourceLocks() []string {
	if o.inContainer() {
		return nil
	}
	return config.RequiredSourceLocksForWorkspace(o.Workspace, o.TrialLayer)
}

// refuseImportedSeatbeltSetup refuses Seatbelt setups (`seatbelt-self` and
// `seatbelt-yolo-account`) when an imported layer or trial layer is active (NB-D21, §7).
func (o *Options) refuseImportedSeatbeltSetup() bool {
	if o.inContainer() {
		return false
	}
	if o.Setup.Name != "seatbelt-self" && o.Setup.Name != "seatbelt-yolo-account" {
		return false
	}
	active := o.TrialLayer != nil
	if !active && o.Workspace != "" {
		active = config.ReadImportedFile(o.Workspace).Applies
	}
	if !active {
		return false
	}
	out := o.pr(o.Stderr)
	out.printf("[bold red]Refusing launch: setup %q is not supported for imported or trial configurations.[/bold red]", o.Setup.Name)
	out.print("SandVault and Safehouse imports require a container setup (`podman-self` or `apple-container-self`). " +
		"Relaunch with `--setup podman-self` or `--setup apple-container-self`, or remove the import with `yolo import --remove`.")
	return true
}

// validateRequiredSourceLocks enforces translator/provenance required source locks before
// launching, refusing (never warning and skipping) when a target is missing, escapes the
// workspace, or cannot be bound read-only on rt (NB-D17, P7).
func (o *Options) validateRequiredSourceLocks(rt string) bool {
	locks := o.requiredSourceLocks()
	if len(locks) == 0 {
		return false
	}
	out := o.pr(o.Stderr)
	if reason := o.roBindsUnsupported(rt); reason != "" {
		out.printf("[bold red]Refusing launch: required source lock(s) (%s) cannot be enforced on this runtime.[/bold red]", strings.Join(locks, ", "))
		out.print(reason)
		return true
	}
	workspaceRoot := resolvePath(o.Workspace)
	for _, rel := range locks {
		if rel == "" || filepath.IsAbs(rel) {
			out.printf("[bold red]Refusing launch: required source lock %q is not a workspace-relative path.[/bold red]", rel)
			out.print("Restore the source file inside the workspace and re-run `yolo import`, or remove the import with `yolo import --remove`.")
			return true
		}
		hostSubpath := resolvePath(filepath.Join(o.Workspace, rel))
		if !isUnderOrEqual(hostSubpath, workspaceRoot) {
			out.printf("[bold red]Refusing launch: required source lock %q escapes workspace %s.[/bold red]", rel, o.Workspace)
			out.print("Restore the source file inside the workspace and re-run `yolo import`, or remove the import with `yolo import --remove`.")
			return true
		}
		if !fileExists(hostSubpath) {
			out.printf("[bold red]Refusing launch: required source lock %q does not exist in %s.[/bold red]", rel, o.Workspace)
			out.print("Restore the source file and re-run `yolo import`, or remove the import with `yolo import --remove`.")
			return true
		}
	}
	return false
}

func (o *Options) workspaceReadonlyMountArgs(cfg *jsonx.OrderedMap, rt string) []string {
	entries := cfgStrList(cfg, "workspace_readonly")
	if locks := o.requiredSourceLocks(); len(locks) > 0 {
		seen := make(map[string]bool, len(entries))
		for _, e := range entries {
			seen[e] = true
		}
		for _, l := range locks {
			if l != "" && !seen[l] {
				seen[l] = true
				entries = append(entries, l)
			}
		}
	}
	if len(entries) == 0 {
		return nil
	}
	out := o.pr(o.Stderr)
	// THE SAME ANSWER THE ARGV AND THE BRIEFING USE, not a second `rt == "container"`.
	// This branch was unconditional, so it warned on EVERY Apple Container launch that
	// these paths "stay writable" — which stopped being true at acROBindsFloor
	// (backendcaps.go: measured HONORED on 1.1.0, 2026-09-14). A warning that is false is
	// worse than none here, because the user's response to it is to stop relying on a
	// protection they actually have.
	if reason := o.roBindsUnsupported(rt); reason != "" {
		out.print("[bold yellow]Warning: workspace_readonly is NOT enforced on this " +
			"runtime[/bold yellow] — " + reason + " These paths stay writable inside the " +
			"jail: " + strings.Join(entries, ", "))
	}

	var args []string
	if wsConfigFile, wsConfigName, ok := o.workspaceConfigLockTarget(cfg); ok {
		args = append(args, "-v", wsConfigFile+":/workspace/"+wsConfigName+":ro")
	}
	workspaceRoot := resolvePath(o.Workspace)
	for _, rel := range entries {
		hostSubpath := resolvePath(filepath.Join(o.Workspace, rel))
		if !isUnderOrEqual(hostSubpath, workspaceRoot) {
			out.print("[yellow]Warning: workspace_readonly path escapes workspace, skipping: " + rel + "[/yellow]")
			continue
		}
		if !fileExists(hostSubpath) {
			out.print("[yellow]Warning: workspace_readonly path does not exist, skipping: " + rel + "[/yellow]")
			continue
		}
		args = append(args, "-v", hostSubpath+":/workspace/"+rel+":ro")
	}
	return args
}

// workspaceConfigLockTarget is the workspace config file a `workspace_readonly` launch locks: the
// config the loader READ, under the name it read it under — `yolo-jail.toml` first, then
// `yolo-jail.jsonc`, or `yolo-jail.json` where that is the file
// (config.ResolveReadableWorkspaceConfigPath). Joining the `.jsonc` name here left a workspace
// configured in `yolo-jail.json` with no lock at all, and the legacy-only resolver left one
// configured in `yolo-jail.toml` with none either. ok is false when no entry is declared or there is no file.
// macosuser.workspaceReadonlyRels applies the same trigger on that backend.
func (o *Options) workspaceConfigLockTarget(cfg *jsonx.OrderedMap) (file, name string, ok bool) {
	if len(cfgStrList(cfg, "workspace_readonly")) == 0 {
		return "", "", false
	}
	file, name = config.ResolveReadableWorkspaceConfigPath(o.Workspace, config.WorkspaceConfigName)
	return file, name, fileExists(file)
}

// workspaceConfigLocked reports whether the agent in this launch finds its workspace config
// read-only, which the briefing must say so it proposes an edit rather than attempting one
// (jailcontent.BriefingInput.ConfigLocked). The lock target exists AND the backend honors it: an
// Apple Container below acROBindsFloor binds it writable whatever the argv asks.
func (o *Options) workspaceConfigLocked(cfg *jsonx.OrderedMap, rt string) bool {
	_, _, ok := o.workspaceConfigLockTarget(cfg)
	return ok && o.roBindsUnsupported(rt) == ""
}

// venvShadowMountArgs builds per-side shadow mounts over
// /workspace so derived state (venvs) never crosses the host↔jail boundary. The
// shadow set is `.venv` ∪ `node_modules` ∪ the mise-config venv path ∪ config
// per_side_paths.
//
// `node_modules` joined the DEFAULT set on 2026-08-23, on the same correctness
// argument that put `.venv` there and not on a security one: a node_modules
// shared between a macOS host and a Linux jail is already broken for any package
// with a native build (node-gyp output, .node binaries, platform-gated optional
// deps), so the two sides were never able to share it safely. That it also closes
// a host-execution channel — host-side tooling `require()`ing what the jail wrote,
// invisibly, because node_modules is gitignored — is a side effect, and the
// weaker of the two reasons. See docs/reference/host-execution-from-the-workspace.md
// §5.4 and §5.6 item 2.
//
// Root-level only, exactly like `.venv`: a monorepo's `packages/*/node_modules`
// needs explicit per_side_paths entries. Cost of the default is one extra install
// per side on first launch after the change, which is the same cost `.venv`
// already imposes.
// Backing dirs live under wsState/venv-shadows/ ("/" → "__"). Entries must be
// relative, template-free workspace sub-paths (offenders skipped with a
// warning); a host path that is a file or symlink is also skipped (a dir mount
// over a non-dir aborts container creation). Directory mounts only.
func (o *Options) venvShadowMountArgs(cfg *jsonx.OrderedMap, wsState string) []string {
	sorted := perSideShadowCandidates(cfg, o.Workspace)

	out := o.pr(o.Stderr)
	var args []string
	for _, rel := range sorted {
		if !ValidPerSideRel(rel) {
			out.print("[yellow]Warning: invalid per-side path, skipping: " + pyReprStr(rel) + "[/yellow]")
			continue
		}
		hostPath := filepath.Join(o.Workspace, rel)
		if isSymlink(hostPath) || (fileExists(hostPath) && !isDir(hostPath)) {
			out.print("[yellow]Warning: workspace path " + pyReprStr(rel) + " is a file or symlink " +
				"— cannot shadow it per-side; the jail will see the host's " +
				"entry[/yellow]")
			continue
		}
		// EXPECT AN EMPTY DIRECTORY TO APPEAR IN THE WORKSPACE, and leave it there.
		// podman — not yolo — creates the mount point for `-v …:/workspace/<rel>`,
		// and because /workspace is a live bind of the user's own directory it
		// creates it THERE, root-owned, and leaves it behind when the container
		// goes. On a fresh repo that is an empty `node_modules` and `.venv` in a
		// tree the user never touched (reported 2026-09-08 against a bare
		// `git init` + one launch, reproduced with no agent in the jail at all).
		//
		// They are EMPTY, so git never shows them and nothing can be committed by
		// accident — the cost is untidiness, not leakage. yolo briefly removed them
		// at teardown and that was REVERTED the same day (maintainer's call): a
		// directory that disappears for no visible reason is a worse thing to
		// debug than one that sits there, and rmdir-on-exit would have to be right
		// about ownership, emptiness and concurrent jails every single time. This
		// comment is the fix: the next person to wonder where node_modules came
		// from finds the answer here instead of suspecting npm or an agent.
		//
		// The backing dir is a BIND SOURCE in the jail-writable wsState, and podman binds
		// whatever a link there points to, so it is made a real directory beneath wsState
		// (ensureBindSourceDir, wsstatebeneath.go), replacing a link the jail left at it.
		backingRel := filepath.Join("venv-shadows", strings.ReplaceAll(rel, "/", "__"))
		backing := filepath.Join(wsState, backingRel)
		printReplacedLinks(out, wsState, ensureBindSourceDir(wsState, backingRel))
		args = append(args, "-v", backing+":/workspace/"+rel)
	}
	if len(args) > 0 {
		if wsRoot, err := paths.OpenStateDirRoot(wsState); err == nil {
			ensureCacheDirTag(wsRoot, "venv-shadows")
			_ = wsRoot.Close()
		}
	}
	return args
}

// perSideShadowCandidates is the per-side shadow SET, sorted and unvalidated: `.venv` ∪
// `node_modules` ∪ the mise-config venv path ∪ config per_side_paths (perside.ShadowCandidates,
// which the macos-user backend's disclosure reads too). venvShadowMountArgs validates and
// mounts it, warning about each entry it cannot shadow; the workspace skills reader
// (perSideShadowRels) reads the same set, so the two cannot disagree about which host paths the
// jail never sees.
func perSideShadowCandidates(cfg *jsonx.OrderedMap, workspace string) []string {
	return perside.ShadowCandidates(cfg, workspace)
}

// --- fs helpers used by the mount builders ---

// resolveRunCmdBindSources resolves host-path bind sources in a container run argv
// (-v, --volume, --mount type=bind) in place so container runtimes whose VM cannot
// follow host symlinks (such as /tmp -> /private/tmp on macOS) receive the real
// host path, while preserving named volumes, anonymous volumes, tmpfs mounts, and
// mount options unchanged.
func resolveRunCmdBindSources(argv []string) {
	resolveVolumeSpec := func(spec string) string {
		parts := strings.Split(spec, ":")
		if len(parts) < 2 {
			// Anonymous volume (dest only); no source to resolve.
			return spec
		}
		if !filepath.IsAbs(parts[0]) {
			// Named volume (e.g. yolo-mise-store, yolo-scratch-*); preserve unchanged.
			return spec
		}
		parts[0] = resolveBindSource(parts[0])
		return strings.Join(parts, ":")
	}

	resolveMountSpec := func(spec string) string {
		kvs := strings.Split(spec, ",")
		isBind := false
		srcIdx := -1
		srcKey := ""
		srcVal := ""
		for i, kv := range kvs {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			switch k {
			case "type":
				if v == "bind" {
					isBind = true
				}
			case "source", "src":
				srcIdx = i
				srcKey = k
				srcVal = v
			}
		}
		if isBind && srcIdx >= 0 && filepath.IsAbs(srcVal) {
			kvs[srcIdx] = srcKey + "=" + resolveBindSource(srcVal)
			return strings.Join(kvs, ",")
		}
		return spec
	}

	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case (a == "-v" || a == "--volume") && i+1 < len(argv):
			i++
			argv[i] = resolveVolumeSpec(argv[i])
		case strings.HasPrefix(a, "--volume="):
			argv[i] = "--volume=" + resolveVolumeSpec(strings.TrimPrefix(a, "--volume="))
		case a == "--mount" && i+1 < len(argv):
			i++
			argv[i] = resolveMountSpec(argv[i])
		case strings.HasPrefix(a, "--mount="):
			argv[i] = "--mount=" + resolveMountSpec(strings.TrimPrefix(a, "--mount="))
		}
	}
}

// resolveBindSource resolves symlinks in an absolute host bind source path,
// walking up to the deepest existing ancestor when the leaf does not yet exist
// so a missing leaf beneath a symlinked parent (such as /tmp/ws/.yolo/home/local)
// still resolves through the symlinked ancestor.
func resolveBindSource(p string) string {
	if !filepath.IsAbs(p) {
		return p
	}
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	cur := clean
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
	}
}

func resolvePath(p string) string {
	if r, err := filepath.Abs(p); err == nil {
		if evaled, err := filepath.EvalSymlinks(r); err == nil {
			return evaled
		}
		return r
	}
	return p
}

// isUnderOrEqual reports whether child is base or a descendant of base.
func isUnderOrEqual(child, base string) bool {
	if child == base {
		return true
	}
	rel, err := filepath.Rel(base, child)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isSymlink(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// pyReprStr renders a string single-quoted with backslash escapes, matching the
// {rel!r} form used in the skip warnings.
func pyReprStr(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
