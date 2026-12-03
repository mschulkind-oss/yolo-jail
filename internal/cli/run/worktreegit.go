package run

// worktreegit.go is the container-jail half of linked-worktree git support
// (docs/reference/herdr-integration.md#linked-git-worktrees, HR-D12).
//
// When the workspace is a linked git worktree whose common `.git` directory sits outside
// the workspace, the launcher mounts that common `.git` directory read-write at its host
// path and discloses it at launch. It also binds the worktree checkout read-write at its
// host path beside `/workspace` whenever that path does not collide with a reserved
// container path, which clears `prunable` against `git worktree prune` without mutating
// host git lock files or interfering with `herdr worktree remove`.
//
// If the common `.git` directory breaches the credential boundary
// (paths.WritableSourceScopeBreach), the extra mounts are refused and the launch emits
// Option B's actionable warning naming `yolo host` or `$YOLO_DURABLE_DIR`.

import (
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// worktreeGitPlan is the pure mount/warning decision for a linked-worktree workspace.
type worktreeGitPlan struct {
	commonDir        string
	checkoutBindSrc  string
	checkoutBindDest string
	refusedWarning   string
}

// planWorktreeGitMounts decides the container bind mounts (or credential-boundary warning)
// for a discovered linked-worktree git layout. Pure: touches no filesystem or stderr.
func planWorktreeGitMounts(workspace string, wt *paths.LinkedWorktreeGit) worktreeGitPlan {
	if wt == nil {
		return worktreeGitPlan{}
	}
	if wt.ScopeBreach != nil {
		return worktreeGitPlan{
			refusedWarning: worktreeGitScopeRefusalWarning(wt.CommonDir, wt.ScopeBreach),
		}
	}
	plan := worktreeGitPlan{
		commonDir: wt.CommonDir,
	}
	checkoutDest := wt.CheckoutHostPath
	if checkoutDest == "" {
		checkoutDest = workspace
	}
	if checkoutDest != "" && checkoutDest != wt.CommonDir && !paths.ContainerPathCollidesReserved(checkoutDest) {
		plan.checkoutBindSrc = workspace
		plan.checkoutBindDest = checkoutDest
	}
	return plan
}

// worktreeGitScopeRefusalWarning formats Option B's actionable warning when a linked
// worktree's common `.git` directory breaches the credential boundary.
func worktreeGitScopeRefusalWarning(commonDir string, breach *paths.ScopeBreach) string {
	return "git worktree: refusing to mount common .git directory " + commonDir +
		" because " + breach.WhatFor("the common .git directory") +
		"; git inside the jail will not find its repository. " +
		"Run with `yolo host` or create the worktree under $YOLO_DURABLE_DIR instead."
}

// worktreeGitMountArgs emits the `-v` flags for a linked worktree's outside common `.git`
// directory (and its non-colliding host-path checkout guard) and discloses the mount (or
// credential-boundary warning) on stderr. Sealed builds mount nothing outside the workspace.
func (o *Options) worktreeGitMountArgs(sealed bool) []string {
	if sealed || o.Workspace == "" {
		return nil
	}
	plan := planWorktreeGitMounts(o.Workspace, paths.DiscoverLinkedWorktreeGit(o.Workspace))
	if plan.refusedWarning != "" {
		o.pr(o.Stderr).print("[yellow]" + richtext.Escape(plan.refusedWarning) + "[/yellow]")
		return nil
	}
	if plan.commonDir == "" {
		return nil
	}
	args := []string{"-v", plan.commonDir + ":" + plan.commonDir}
	if plan.checkoutBindDest != "" {
		args = append(args, "-v", plan.checkoutBindSrc+":"+plan.checkoutBindDest)
		o.pr(o.Stderr).print("[dim]git worktree: mounted common .git directory " +
			richtext.Escape(plan.commonDir) + " read-write (checkout also bound at " +
			richtext.Escape(plan.checkoutBindDest) + ")[/dim]")
	} else {
		o.pr(o.Stderr).print("[dim]git worktree: mounted common .git directory " +
			richtext.Escape(plan.commonDir) + " read-write[/dim]")
	}
	return args
}
