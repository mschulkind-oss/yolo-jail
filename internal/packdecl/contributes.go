package packdecl

// Provider/profile manifest schema: docs/reference/providers.md

// contributes.go is the manifest shape: one `contributes` list of typed
// contributions, each with an explicit `kind` from the closed core-owned set
// (kinds.go). See docs/reference/pack-system.md §2-§3.
//
// The accessors below (Contributions and the per-kind projections) are the one
// way core reads a pack's effects; nothing outside this package looks at the
// Contribution fields directly.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonptr"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// Contribution is one typed effect a pack declares. Exactly one kind per entry;
// which fields are meaningful depends on the kind (see the per-kind validation in
// validateContribution). It is deliberately a flat superset struct rather than a
// per-kind union — the same shape the legacy sub-types (Install/Mount/HostFile/
// Hook) already used, so synthesis from them is a field copy, and JSON decoding
// stays a plain struct with DisallowUnknownFields.
type Contribution struct {
	// Origin and Location retain the authoring source for diagnostics and downstream
	// composition decisions. Replace is TOML's explicit opt-in to replacement semantics;
	// legacy manifests are distinguished by Origin instead.
	Origin   ManifestOrigin   `json:"-"`
	Location ManifestLocation `json:"-"`
	Replace  bool             `json:"-"`
	// SkillRow retains a sourced row's original declaration index plus one through
	// destination routing. It is internal metadata, never a manifest field.
	SkillRow int `json:"-"`

	// Kind selects from the closed set (KindProgram, KindSkills, …). Required.
	Kind Kind `json:"kind"`

	// --- program: a recipe (installed) or a need (asserted) ---
	// A `program` WITH a `via` carries a recipe and yolo installs it; one WITHOUT is a NEED,
	// satisfied by another selected pack's recipe for the same bin or else asserted present on
	// PATH (KindProgram's doc, Provides, IsNeed; provisioner-sets.md OQ-PS11, OQ-PS5). A need
	// takes `bin` and `install_hints` and nothing else (needFieldProblems).
	Bin     string   `json:"bin,omitempty"`     // program: binary name; mcp: server program; private env: selected client bin
	Via     string   `json:"via,omitempty"`     // program: "npm" | "installer" | "source" | "pack", or absent for a need; profile: a service pack name (OQ-WG6)
	Package string   `json:"package,omitempty"` // program via npm: the npm package
	URL     string   `json:"url,omitempty"`     // program via installer: the curl-to-shell URL
	Flags   []string `json:"flags,omitempty"`   // program: extra install flags; hook boot_check: the check's arguments
	// `platforms` is a program field too — WHERE THE VENDOR PUBLISHES A BUILD. It is
	// declared once, in the service block below, because the two kinds ask one question
	// of one grammar; read its doc there rather than adding a second spelling here.

	// --- program via source: a FORK (docs/reference/forked-programs-as-packs.md) ---
	// A FORK is a `program` delivered `via: "source"`: a pinned source address and one build
	// command, built once per platform in a sealed capture jail and delivered from the capture
	// store (FP-D5). IT CLAIMS NO NAME. The pack ForkOf names keeps the bin, and with it the
	// program's launch flags, autonomy posture, profiles, briefing and skills; the fork supplies
	// the bytes (§4.1, FP-D2). The selection rewrites a copy of the base's program with the
	// fork's delivery (packload.ApplyForks), so every reader of a pack's programs sees one
	// program per bin, and InstallContributions skips this contribution itself.
	//
	// Beside these four a fork may declare `platforms` (where it builds) and `node_floor`, and
	// every other program field is refused on it: the rest of the program is the base's
	// (FP-D6, forkProblems).

	// ForkOf is the BASE PACK's name, as the selection names it: a bare name for a pack yolo
	// ships, the entry's name for a configured one. Required on `via: "source"`, refused
	// everywhere else. A base yolo ships joins the launch the way an unconditional `needs`
	// entry does; a base yolo does not ship must be in `packs` itself, because a need may name
	// only a pack yolo ships (WB-D9).
	ForkOf string `json:"fork_of,omitempty"`
	// Source is where the fork's code is: a pack source address, git transports only
	// (`git+https://host/org/fork?ref=main`, optionally with a `//subdir`). A `file://`
	// directory is refused, because a directory has no revision to key a build on (§6). The
	// ref is resolved once, by the first launch that carries the fork (or `yolo pack install`),
	// and moved only by `yolo pack update`; the fork lock (forks.lock.json) records the commit,
	// and the commit, never the ref, is what a build checks out and what a launch names (FP-D7,
	// FP-D18, OQ-FP6).
	// On skills, Source selects one non-root skill directory at an explicit Git ref.
	// The whole repository is supporting data, never a pack; As and License describe
	// only this row's private registration.
	Source string `json:"source,omitempty"`
	// As is a sourced skill's normalized base name, before the selecting namespace.
	As string `json:"as,omitempty"`
	// License is a sourced skill's optional repository-root-relative license file.
	License string `json:"license,omitempty"`
	// Build is ONE command line, run by bash with the checked-out source as its working
	// directory and the capture jail's home as HOME. A command line rather than a script file,
	// so it is readable in the manifest (§4 step 1). What it leaves in the program surfaces
	// (~/.npm-global, ~/.local, ~/go) is the artifact.
	Build string `json:"build,omitempty"`
	// Produces lists the home-relative paths the build must leave, each inside a program
	// surface, and one of them the program itself at `<surface>/bin/<bin>` on PATH
	// (`.local/bin/<bin>`, `.npm-global/bin/<bin>` or `go/bin/<bin>`). A build whose result
	// misses one stores nothing: an exit status of 0 with no program is a failed build (§9).
	Produces []string `json:"produces,omitempty"`
	// Inputs lists the source paths a fork's build reads, relative to the source root (`inputs`,
	// fork.go inputPathProblems). A fork's recipe folds them in, so editing one rebuilds the fork.
	Inputs []string `json:"inputs,omitempty"`
	// BuildCaches declares host-side CircleCI-style keyed directory snapshots for buildable
	// `program` and `files` contributions (`CBC-D2`). Excluded from SourceRecipe and PackTreeRecipe.
	BuildCaches []BuildCache `json:"build_caches,omitempty"`
	// ON `files`, `source`, `patches`, `follow`, `build` and `produces` make a PATCHED EXTENSION
	// (docs/reference/pi-extensions.md, PPX-D1; patchedext.go): `source` and `patches` in place of
	// `from`, `build` optional, and `produces` paths relative to the built tree rather than the
	// home. Beside `patches` only: without a series they are refused there as everywhere else.
	//
	// Patches makes the fork a PATCHED FORK (docs/reference/patched-forks.md, PF-D1): a clean
	// pack-relative directory holding a `git format-patch --base` series, which yolo replays
	// onto the upstream `source` names instead of building a fork repository. Its presence is
	// the opt-in: `source` then names the UPSTREAM, with `?ref=` a branch to follow or a tag or
	// a full commit to hold at, and what runs follows that upstream for as long as the series
	// applies and builds. Refused on every contribution but a fork's and a `files` one's.
	//
	// THE SERIES is the regular files in the directory whose names end in `.patch`, in
	// byte-wise lexical order, each one mail-format (`git format-patch` output), at least one,
	// the first naming its base commit (`base-commit:`, which `--base` writes). No link may sit
	// anywhere on the way from the pack root to a member (PF-D2). The contents are read at
	// each check, never at validation, so a broken series is the fork's reason, not a refused
	// pack. Export one from a fork's checkout with
	// `git format-patch --base=$(git merge-base <upstream>/main HEAD) -o patches <upstream>/main..HEAD`.
	Patches string `json:"patches,omitempty"`
	// Follow says which commit of a BRANCH `?ref=` a patched fork takes (PF-D3, PF-D24):
	// "release", the default, takes the newest tag merged into the branch whose name is a
	// semantic version, optionally `v`-led; "release:<prefix>" takes the same among tags named
	// <prefix> followed by a semantic version (a monorepo's per-package tags); "head" takes the
	// branch's newest commit. A tag or full-commit ref holds the fork there whatever this says.
	// Refused without `patches`: a plain fork's pin moves only by `yolo pack update` (FP-D18),
	// and following an upstream is the patched mode's opt-in, not a dial on a plain fork.
	Follow string `json:"follow,omitempty"`
	// PatchBranch is a PATCH BRANCH (docs/reference/patched-forks.md §3.5, OQ-PFK6): a git repository and a branch,
	// written as a source address with `?ref=` (`git+https://github.com/you/pi?ref=patches`,
	// `git+file:///abs/path?ref=patches` for a local repository, or a path relative to the pack's own
	// directory, `../..?ref=patches`, bounded by the pack's git repository: packsrc.ParseFrom), whose commit graph is merged against
	// the upstream candidate instead of replaying a `patches` series. It opts in to the patched
	// mode exactly as `patches` does, on a fork's program and on a `files` extension, and `follow`
	// reads beside it as beside a series.
	//
	// THE BRANCH'S ANCESTRY MUST INCLUDE THE UPSTREAM'S: the patch branch is a branch of the upstream (or
	// of a fork of it) that merges the upstream in, never a rebased copy, so its merge base with the
	// upstream is a real commit. Each check fetches it with the upstream and resolves the branch to
	// a commit; the advance asks `git merge-tree --write-tree` (git 2.40 or newer, the replay's
	// floor) whether that commit merges cleanly into each candidate, builds the merged tree of the
	// newest that does, and keys the build on the upstream commit and the patch branch's commit, so a moved
	// branch is a new build. A conflict is refused, naming the conflicting paths and the merge that
	// repairs it in the patch branch repository; yolo never writes the patch branch.
	//
	// NEVER BESIDE `patches` (PF-D87): one contribution names one of them, and a manifest naming
	// both is refused at its decode. Keep `patch_branch` for a branch merged against upstream, or `patches`
	// for a `git format-patch` series. Two contributions of one pack may each use a different one.
	PatchBranch string `json:"patch_branch,omitempty"`
	// Fallback is an UNMODIFIED EXTENSION's raw list entry (docs/reference/pi-extension-store-builds.md
	// §4.3, XB-D7): the string the agent installs itself, in its own grammar (`npm:pi-web-access`,
	// `git:github.com/o/r@<commit>`), which takes the place of the tree's list entry in this pack's
	// own list contributions wherever a launch hands no tree — a notch that builds none, a build
	// that failed with nothing serving. Optional, on a `files` contribution with `source` and no
	// `patches` alone: the upstream unpatched is not what a series asks for.
	Fallback string `json:"fallback,omitempty"`

	// --- program via pack: BUILT FROM THE PACK'S OWN TREE (packtree.go, docs/design/pack-buildable-programs.md) ---
	// A program delivered `via: "pack"` ships its source in the pack. `from` is the pack-relative
	// directory holding that source (`"."` is the pack root), REQUIRED on it and refused on every
	// other program; `from` is also the field the content kinds read, which is why the refusal is
	// per program and not per field. `build` is the ONE command line that runs in that directory
	// before the program exists, optional: absent means the tree runs as shipped. `run` is the file
	// the program is, relative to `from`, after the build, REQUIRED on it and refused elsewhere.
	// `prebuilt`, optional, maps a `<goos>/<goarch>` key to a {url, sha256} download used only when
	// `from` is absent; it is refused in an official pack, by census (officialpacks_test.go).
	// Beside these, `platforms` and `node_floor` and every behavior field are allowed.
	// (`run` and `prebuilt` are read by nothing but a pack-tree program; packTreeFieldPlacementProblems.)
	Run      string                   `json:"run,omitempty"`
	Prebuilt map[string]PrebuiltBuild `json:"prebuilt,omitempty"`
	// Formula is the fully-qualified Homebrew tap formula (`owner/tap/name`) for a `program`
	// delivered `via: "brew"` (brew.go, docs/reference/private-tap-programs.md PT-D13). Required on
	// `via: "brew"` and refused everywhere else.
	Formula string `json:"formula,omitempty"`
	// ForkedBy is NOT a manifest field, and no manifest can set it: the fork rewrite
	// (packload.ApplyForks) sets it on the copy of the BASE's program it rewrites, naming the
	// fork pack, so a reader of the base's program can say whose bytes it runs.
	ForkedBy string `json:"-"`
	// ForkRoot is NOT a manifest field either: the fork rewrite sets it beside ForkedBy, naming
	// the fork pack's root directory, so a reader of the base's program can read a PATCHED fork's
	// series (Patches is relative to it) with no pack loader of its own — the host floor, which is
	// handed programs and not packs (docs/reference/patched-forks.md §9). Never serialized: it is a
	// host path, and a jail repeats the rewrite against its own tree.
	ForkRoot string `json:"-"`
	// ForkPatchBranchDir is set beside ForkRoot, and not a manifest field either: the directory the fork pack
	// was read from (its source, where ForkRoot is a staged copy), which a relative `patch_branch` is
	// resolved against (packsrc.ParseFrom). Never serialized, for ForkRoot's reason.
	ForkPatchBranchDir string `json:"-"`
	// ForkPatchBranchRepoIdentity is the host-established repository identity carried through a jail's
	// selected pack-tree record. Never serialized into a manifest.
	ForkPatchBranchRepoIdentity string `json:"-"`

	// Update is the argv that makes the program update ITSELF, with the bin omitted:
	// `"update": ["install"]` for claude, `["update", "--self"]` for pi. Read only on
	// `program`, and refused on every other kind.
	//
	// The vendors disagree about the verb, so core cannot hardcode one — that is exactly
	// how `yolo pack update` came to skip the installer class entirely (OQ-PD14). An
	// ABSENT verb is not an error and not a hole: the launcher falls back per `via`, by
	// re-running the declared installer or `npm install -g <package>`.
	//
	// NOT a closed enum, and deliberately no twin of `unknownViaSkip`. `via` names a
	// MECHANISM this build either implements or does not, which is why a value it does
	// not know has to be skipped rather than refused (§6.2). These words are a vendor's
	// argv: there is nothing here for a later build to learn, so nothing can be skew.
	Update []string `json:"update,omitempty"`
	// Refresh is the program's PRE-LAUNCH REFRESH (a coined term — see the Refresh type):
	// `"refresh": {"argv": ["update", "--extensions"], "lock": ".pi/.yolo-update.lock"}`
	// for pi. Read only on `program`, and refused on every other kind for `update`'s reason.
	//
	// DECLARED BY THE PACK, never keyed on a bin name in core: the launcher templates are
	// shared by every program, and a `pi`-shaped branch in them is how core learns what an
	// agent is (AGENTS.md, "Core does not know what an agent is"). The argv is the vendor's
	// and the lock's location is the pack's store, so both facts are the pack's to state.
	Refresh *Refresh `json:"refresh,omitempty"`
	// ProbeArgs are the first arguments that make an invocation of the program a VERSION PROBE
	// (docs/reference/pi-extension-store-builds.md XB-D24, which coined the term for an invocation
	// the program answers before it does any of its own work): `"probe_args": ["--version", "-v"]`
	// for pi. Read only on `program`, and refused on every other kind for `update`'s reason.
	//
	// An invocation whose FIRST argument is one of them runs none of the launcher's steps before
	// the exec that the answer never reads: no hourly update of the program and no reinstall for
	// a moved pin, no MCP server refresh, no pre-launch refresh and no wait for its lock, no
	// authentication step, no model menu and no tree gate. A cold install still runs, since
	// without it nothing answers, and so does a fork's materialize, since an older build in the
	// home is not this launch's program.
	//
	// DECLARED BY THE PACK, never keyed on a flag in core, for `refresh`'s reason: which words a
	// vendor answers at once is the vendor's fact, and not every vendor's help is one. pi answers
	// `--help` only after resolving every package and installing a missing one with no lock, so
	// it declares `--version` and `-v` alone.
	ProbeArgs []string `json:"probe_args,omitempty"`
	// HerdrAgent is the name herdr (https://herdr.dev, the terminal multiplexer for coding
	// agents) knows this program by, when that differs from its `bin`: `herdr_agent = "omp"` on
	// the `oh-omp` program. Read only on `program`, and refused on every other kind for
	// `update`'s reason: the launcher's herdr registration is its one reader.
	//
	// When a launch runs inside a herdr pane the launcher reports the launched program to herdr
	// (`herdr pane report-agent --agent <name>`, and HERDR_AGENT on the runtime client). It
	// reports the program's base name unless this is declared, and herdr identifies only the
	// names its own detector lists: it recognizes `omp` and not `oh-omp`, so without this an
	// oh-omp pane is not identified (docs/reference/herdr-integration.md#host-side-pane-registration-and-labeling).
	//
	// DECLARED BY THE PACK, never a name table in core, for `refresh`'s reason: which name a
	// third-party multiplexer knows a program by is a fact about that program. Omit the key when
	// the base name is already one herdr recognizes. A POINTER so that a present-but-empty
	// value is refused rather than read as absent. The value is a lower-case word of letters,
	// digits, `.`, `_` and `-`, which is what herdr accepts for an agent name.
	HerdrAgent *string `json:"herdr_agent,omitempty"`
	// ResumeArgs is the argument template a host-built herdr resume command passes to this
	// program after substituting `{id}` with a validated session id
	// (docs/reference/herdr-integration.md#host-built-per-pane-resume, HR-D11, HR-D7): e.g. `["--resume", "{id}"]`
	// for claude, `["resume", "{id}"]` for codex, `["--session", "{id}"]` for pi.
	// Read only on `program`; refused elsewhere.
	ResumeArgs []string `json:"resume_args,omitempty"`
	// TempCaches names directories the program keeps COMPILED CODE in under its temporary
	// directory, Node's os.tmpdir() (`$TMPDIR`, else `$TMP`, `$TEMP`, `/tmp`): `"temp_caches":
	// ["jiti"]` for pi, whose extension loader writes each extension it compiles to
	// `<tmpdir>/jiti` and reads no setting that moves it (jiti 2.7's JITI_FS_CACHE takes only
	// true or false). Read only on `program`, and refused elsewhere for `update`'s reason.
	//
	// The launcher keeps each one per workspace across jail restarts (XB-D52): right before the
	// exec, when `<tmpdir>/<name>` does not exist, it links it to
	// `~/.local/state/yolo/compile-cache/tmp/<name>`, in the workspace's own home state. A
	// container's /tmp is its jail's own and a restart empties it, which is what made pi's first
	// start after every restart compile all its extensions again. The link names the home by
	// path, so it resolves to this workspace's directory wherever it sits; anything already at
	// `<tmpdir>/<name>` is left as it is. Never a machine-wide directory: compiled code one jail
	// wrote must never run in another (XB-P4).
	TempCaches []string `json:"temp_caches,omitempty"`
	// SandboxTmpdirEnv names program environment variables that follow the final native
	// sandbox TMPDIR, nil when none. Read by the macos-user final-env composer and refused
	// on non-program contributions; the program owns its temp-variable spellings.
	SandboxTmpdirEnv []string `json:"sandbox_tmpdir_env,omitempty"`
	// VersionsDir is the home-relative directory where the program's own installer keeps ONE
	// ENTRY PER INSTALLED VERSION: `".codex/packages/standalone/releases"` for codex. Read only
	// on a `program` delivered `via: "installer"`, and refused everywhere else, because the
	// native launcher is the only reader: its version prune (A7, docs/reference/agent-cli-copies.md,
	// the V-axis prune) keeps the newest two entries there plus the one `~/.local/bin/<bin>`
	// resolves into, and removes the rest after every successful install or update.
	//
	// ABSENT MEANS `.local/share/<bin>/versions`, the layout the prune was written against
	// (claude's), so a pack whose vendor uses that layout declares nothing.
	//
	// DECLARED BY THE PACK, never keyed on a bin name in core, for `refresh`'s reason: the
	// launcher template is shared by every program, and where a vendor keeps its releases is a
	// fact about that vendor. Codex keeps them under its own home, and before this field
	// existed the prune looked in `.local/share/codex/versions`, found nothing, and every
	// superseded codex release stayed on disk (docs/reference/agent-directory-map.md, Survey defects).
	//
	// The prune stays a no-op unless `~/.local/bin/<bin>` is a symlink that RESOLVES, through
	// every link on the way (codex's goes through the vendor's `current` selector), to an entry
	// of this directory — so a wrong declaration deletes nothing; it just prunes nothing.
	VersionsDir string `json:"versions_dir,omitempty"`
	// InstallerEnv is the environment the jail's launcher gives the program's VENDOR INSTALLER,
	// and nothing else it runs: `{"PREFIX": "~/.local"}` for copilot. Read only on a `program`
	// delivered `via: "installer"`, and refused everywhere else, because the native launcher is
	// its one reader. Each key is a variable name; each value is a literal string, except that a
	// value of `~` or one starting `~/` names a path in the home the installer runs with, which
	// the launcher expands at run time from the same $HOME its `~/.local/bin/<bin>` is built from.
	//
	// IT EXISTS FOR AN INSTALLER WHOSE DEFAULT LANDING PATH IS NOT THE LAUNCHER'S, and copilot's
	// is the case that needed it (docs/reference/provisioner-sets.md PS-D1, which adds such a
	// variable to the recipe of the flip that needs one): GitHub's script installs into
	// `$PREFIX/bin`, and takes `PREFIX=/usr/local` when it runs as root, as it does in a
	// container jail, whose read-only rootfs has no /usr/local to create. A pack's `env`
	// contribution cannot carry it,
	// because that sets the variable for every process in the jail, and every build tool there
	// reads `PREFIX` too.
	//
	// The host's dependency remedy (InstallerRemedy) does NOT read it: on the host the vendor's
	// default is the one the user asked for, and only the launcher looks for the program at a
	// path of its own choosing. installerEnvProblems refuses a name that is not an environment
	// variable name, the launcher's own names (HOME, which says where the program lands, and
	// PATH, which is how the installer finds its tools) and yolo's (YOLO_* and _YOLO_*).
	InstallerEnv map[string]string `json:"installer_env,omitempty"`
	// InstallHints maps a host package manager ("brew"|"apt"|"dnf"|"pacman"|"nix") to
	// the package name that provides Bin on that manager (env-manager plan Phase 6). Read
	// from a `program` AND from a `requires` contribution — a pack that only ASSERTS a
	// binary is exactly the case with the most use for a remedy, since yolo will never
	// install it. A pack author knows this better than a built-in attr→pkg table that
	// goes stale; it
	// is what `check`/`apply` below jail use to probe for the binary and, if missing,
	// emit a runnable manifest (a Brewfile and kin). Optional: absent means yolo can
	// name the binary as missing but not the remedy. Declared by the pack that
	// INTRODUCES the dep, never re-declaring one another tool owns.
	//
	// One key names an installer FLAVOR rather than a manager: "brew-cask", for a
	// Homebrew cask (`brew install --cask`, and `cask "<token>"` in a Brewfile) as
	// opposed to a formula. Use it whenever the token is a cask —
	// https://formulae.brew.sh/api/cask/<token>.json exists and .../formula/... 404s —
	// because a Brewfile `brew` line naming a cask token fails, and bare
	// `brew install <token>` silently prefers a same-named formula (brew's `copilot`
	// formula is AWS's deprecated ECS CLI). "brew-cask" wins over "brew" when a pack
	// declares both; internal/depcheck holds the lookup order.
	//
	// # The value is a convention, and the decoder enforces it
	//
	// A value is `<package> [<package>…]`, optionally followed by ONE ` && <command>` step —
	// a CONVENTION on this field rather than a second declared field, by the maintainer's
	// ruling of 2026-10-01. The step is for a package that does not put Bin on PATH by
	// itself: Debian's fd-find installs `fd` as /usr/lib/cargo/bin/fd, so the guardrails
	// pack's apt hint is `fd-find && sudo ln -sf /usr/lib/cargo/bin/fd /usr/local/bin/fd`.
	// The printed remedy is the whole command; a bundle file cannot hold the step, so the
	// dep is left out of it and printed beside it (internal/depcheck's bundleToken).
	//
	// The rule, same ruling, checked when the HOST reads a manifest (installHintProblem, from
	// Decode; the jail's DecodeTolerant skips it, since the jail neither prints nor runs a
	// hint, and a widened rule must not stop an older jail booting): the value
	// splits at its FIRST ` && `. The PACKAGE PART before it is one or more space-separated
	// package NAMES spelled only from ASCII letters, digits and `. _ + - @ / : =` — enough
	// for `owner/tap/name`, `python@3.12`, `pkg:amd64` and `pkg=1.2` — and no token may start
	// with "-" (an option), "." or "/" (a path), or contain "://" (a URL: dnf installs either
	// as given, as root), or end with "-" (apt's suffix for REMOVE).
	//
	// Why the slot is that narrow: the value reaches a shell or a manager's own file
	// verbatim. `yolo check-deps` and `yolo host apply` print it as a remedy for the user to
	// run, and a one-package hint is written into the bundle file — a package list the
	// printed command expands with `$(cat …)`, or a Brewfile, which `brew bundle` evaluates as
	// Ruby (internal/depcheck's Manifest), so a brew hint `x";system("id");"` would be a
	// Brewfile line that runs `id`. The only way to chain a step is the visible ` && `. The
	// STEP after it is free shell, because the remedy is printed whole for the user to read,
	// but it must be non-empty, on one line and in printable ASCII (so a terminal shows
	// exactly what the hint holds); it may chain further, as any shell can.
	//
	// On nix every package is an installable, so internal/depcheck spells each one
	// `nixpkgs#<package>`.
	//
	// A pack yolo ships, or an example pack under docs/examples, records where each name came
	// from: one `// <key>: <https URL>` line per manager key, whose URL names the package
	// (for `brew` a formula page, for `brew-cask` a cask page), in the comment directly above
	// the contribution (the happy path principle's rule 3,
	// TestEveryShippedAndExampleInstallHintNamesItsSource). A user's own pack is not checked.
	//
	InstallHints map[string]string `json:"install_hints,omitempty"`

	// --- skills / briefing / files (staged trees) ---
	// From is the pack-relative source path. OPTIONAL for `skills` and `briefing`,
	// which each have a conventional source, and REQUIRED for `files`, which does not
	// (see validateContribution). Read it through SourceKey() (or SkillsSource()) rather
	// than off the struct: an absent `from` means the convention, and a call site that
	// resolves that by hand is a call site that can quietly stop honoring the declared
	// value (which is exactly what all three skills readers did).
	//
	// A DECLARED `from` NAMES EXACTLY ONE SOURCE, and a destination (`agent` set) names none
	// (docs/reference/pack-system.md#briefing-p4, #briefing-p5). On `briefing` it names one file, never one whose
	// basename is a repository instruction file (RepositoryInstructionFile); omitted, it names
	// every *.md directly inside DefaultBriefingDir that no sibling contribution names.
	From string `json:"from,omitempty"` // pack-relative source path
	Into string `json:"into,omitempty"` // home-relative jail destination
	// WhenPack gates a `files` contribution with `into` on another pack being selected
	// (docs/reference/herdr-agent-integration.md#core-pack-primitives-g1g6, G3). When non-empty, packload.ResolveDestinations
	// drops this contribution unless a pack with that name is in the selected set, so selecting
	// e.g. `herdr` without `pi` writes nothing and creates no `~/.pi/` directory. `files` with
	// `into` only; refused on destinations (`agent` set) and every other kind.
	WhenPack string `json:"when_pack,omitempty"`
	// Provenance names a pack-relative JSON provenance file (e.g. `provenance.json`) for a
	// vendored `files` contribution (docs/reference/herdr-agent-integration.md#host-notch-ownership-and-existing-files, G4, HAI-D12).
	// On the host notch it lets `yolo host apply` adopt byte-identical files, leave newer
	// upstream markers untouched (HAI-D3), and archive-then-replace provably pristine older
	// releases. `files` with `from` and `into` only; refused elsewhere.
	Provenance string `json:"provenance,omitempty"`
	// Reserved names CHILDREN of `into` that yolo must not touch — neither adopt nor compose
	// over. `skills` only.
	//
	// # Why a pack declares this and core does not know the names
	//
	// `~/.claude/skills/synced/` is a SYNC ROOT: a bucket Claude Code fills from a registration
	// that lives outside it, so nothing yolo does inside it survives the next sync. Adoption
	// moved it into the local pack and composed a byte-identical copy back, which looks like
	// success and loses the user's edits on the next upstream sync
	// (docs/reference/pack-system.md, ST-P1: the measured data loss).
	//
	// The name belongs to the agent that owns the tree, not to core. Hardcoding "synced" here
	// is how core learns what an agent is, one vendor string at a time — the coupling this
	// package's tier comment already refuses by name, and the ruling on OQ-ST2.
	Reserved []string `json:"reserved,omitempty"`
	// ReservedNotes says, per reserved child, WHAT that tree is, in the owning tool's own terms —
	// one short phrase, such as claude's "skills Claude Code syncs from your claude.ai account".
	// `yolo host apply` prints it in the one line naming a non-empty reserved child, so the line
	// can say what the tree is without core learning any vendor's vocabulary (the same reason
	// `reserved` is pack-declared). Keys must be names in `reserved`; a child with no note is
	// described generically. `skills` only.
	ReservedNotes map[string]string `json:"reserved_notes,omitempty"`
	// ProjectDirs names the WORKSPACE-RELATIVE directories this destination's agent reads
	// skills from at PROJECT scope, in the agent's own precedence order: `.claude/skills` for
	// claude, `.github/skills`, `.agents/skills` and `.claude/skills` for copilot. `skills`
	// DESTINATIONS only (`agent` set) — refused anywhere else.
	//
	// # What it drives (docs/reference/agent-briefings.md, the workspace layer)
	//
	// Two things, and both are facts about the agent rather than choices of the user's:
	//
	//   - THE SOURCE SET. The union of every declaration here, across every pack yolo SHIPS
	//     whether or not a jail selects it, plus the selected packs' own (OQ-WS3), is the set of
	//     workspace directories a launch mirrors into every skills destination as the LOWEST
	//     layer. A repo that committed `.claude/skills/` reaches `pi` because the claude pack
	//     declares that path, not because core knows it.
	//   - THE SKIP RULE. A destination whose own list names a source directory reads it
	//     natively, so it gets no copy of that directory: `pi` deduplicates skills by real path,
	//     so a copy beside the original would load as two.
	//
	// # Why a pack declares this and core does not know the paths
	//
	// Where an agent reads at project scope changes when the agent changes, and only its pack
	// can keep that current — the rule `into` already follows for the home-scope half (P2 of
	// the design, docs/reference/extension-point-principle.md). IGNORED BY `yolo host apply`, by
	// ruling (OQ-WS5): it never writes a workspace's skills into a real home. Nor does `yolo host --
	// <agent>` read it: the host has no workspace skills layer at all, by the owner's ruling of
	// 2026-11-07 (docs/reference/agent-briefings.md WS-D24).
	ProjectDirs []string `json:"project_dirs,omitempty"`
	// Register makes a `files` SLOT a REGISTERING one: core appends one entry per tree that lands
	// in the slot to an array in a surface the slot's own pack declares, attributed to the pack
	// whose tree it is, and drops the entry when that pack is no longer selected. Expects names
	// the top-level entries a well-formed tree holds, and a tree holding none of them is warned
	// about, never refused. Both are a slot's alone (`agent` + `into`) and refused on every other
	// contribution; the shape, the rules and why core knows no agent here are filesregister.go's
	// (docs/reference/pack-system.md, pi packages).
	Register *FilesRegister `json:"register,omitempty"`
	Expects  []string       `json:"expects,omitempty"`
	// NodeFloor is the MINIMUM Node version this program's entrypoint requires. `program` only.
	//
	// # Why a program declares it and core does not derive it
	//
	// Which Node runs an npm-delivered agent CLI is decided today by whichever `mise.toml` the
	// WORKSPACE ships, because the launcher execs a `#!/usr/bin/env node` script and mise's
	// shims precede /bin on the jail PATH. That is the project's interpreter doing the agent's
	// job: a repo pinning Node 20 makes an agent whose bundle needs 22.19 unrunnable, and the
	// error names a missing module export rather than a version.
	//
	// DECLARED rather than read from the installed package's `engines` (OQ-AR4): core does not
	// guess, and the package is not installed when `yolo check` runs, so a derived floor could
	// never be validated. A program that declares nothing keeps today's behaviour exactly —
	// which is load-bearing, since `opencode-ai` ships a native ELF through the same `via: npm`
	// route and must never be wrapped in an interpreter.
	//
	// See nodefloor.go for the comparison, and why a mise selector cannot express this.
	NodeFloor string `json:"node_floor,omitempty"`
	// ProviderSets declares that this program holds SEVERAL PROVIDERS IN ONE SESSION: its
	// pack's derives read the whole active set (ctx.active_set), so a list in the config `profile`
	// key, or a `-p <bin>=a,b` list, of more than one profile may select for its bin. `program` only.
	//
	// An ACTIVE SET is a term docs/reference/providers.md coins: the ordered list of
	// profiles one agent runs on for one launch, the first of which is where a fresh session
	// starts. A program that declares nothing is SINGLE-PROVIDER, and a list named at its bin is
	// refused before anything starts (OQ-AP2), because a derive written before sets reads only
	// ctx.selected_provider and would run the first entry in silence. The declaration fails
	// closed where that derive would fail open (AP-D2), which is why it sits on the pack rather
	// than being inferred: core does not know what an agent can hold.
	ProviderSets bool `json:"provider_sets,omitempty"`
	// ModelCatalog names the files, inside the package an npm PROGRAM installs, that hold its
	// agent's own MODEL CATALOG: the model ids the agent knows with no network. `program` with
	// `via: "npm"` only. Each entry is a slash-separated glob relative to the installed package's
	// directory (`<npm prefix>/lib/node_modules/<package name>`), matched one path segment at a
	// time with path.Match's syntax; every file it matches is read as JSON, and every string an
	// object holds under an `id` key, at any depth, is an id that catalog knows. packs/pi declares
	// pi-ai's per-provider data files.
	//
	// # What reads it
	//
	// `yolo check` alone (docs/design/model-lists-and-pickers.md MM-D16, MM-D19): it warns about a
	// model id a composed provider list names that no installed agent's catalog knows, and says it
	// could not ask when no catalog could be read. No launch reads it, and nothing RUNS the program
	// to learn its catalog: the files are read where the agent was installed (a jail's npm prefix,
	// the host floor's copy), so an agent not installed yet is one the check could not ask.
	//
	// # Why a pack declares it and core does not know it
	//
	// Where an agent keeps its catalog is a fact about a release of that agent, and only its pack
	// can keep it current (P2, docs/reference/extension-point-principle.md). A release that moved
	// it matches nothing, and the check says it could not read that catalog rather than guessing.
	// Only a JSON file can be declared: an agent whose catalog lives inside its binary (codex,
	// opencode, oh-omp) declares none, and a check that ran the binary to print it would start an
	// agent program, which `yolo check` never does.
	ModelCatalog []string `json:"model_catalog,omitempty"`
	// ModelMenu is how the generated launcher writes this PROGRAM's model menu from the
	// program's own catalog, before exec'ing it, and hands it to the program with a flag
	// (a coined term — see the ModelMenu type, which carries the grammar;
	// docs/design/model-lists-and-pickers.md MM-D9, MM-D22). `program` only, any `via`.
	//
	// DECLARED BY THE PACK, never keyed on a bin name in core, for Refresh's reason: the
	// launcher templates are shared by every program, and the argv, the catalog's shape and the
	// flag that names a catalog file are facts about a release of one program.
	ModelMenu *ModelMenu `json:"model_menu,omitempty"`
	// LaunchSelection is how one `yolo host -p` launch hands this PROGRAM the selection its config
	// surface's derive composes, as argv words or a variable instead of a file (a coined term —
	// see the LaunchSelection type, in packdecl.go, which carries the grammar;
	// docs/design/model-lists-and-pickers.md MM-D30). `program` only, any `via`.
	LaunchSelection *LaunchSelection `json:"launch_selection,omitempty"`
	// HostWrapper sets the pack-declared default for whether `yolo host apply` generates a host
	// PATH wrapper shim for this program (`program` only).
	HostWrapper *bool `json:"host_wrapper,omitempty"`
	// After, as `"host:<path>"` on a `briefing`, prepends the user's own host file to the
	// destination's composed briefing — in a jail (run.briefingHostOverlay →
	// jailcontent.PrependHostBriefing) and at `yolo host apply` (entrypoint.hostBriefingOverlay,
	// the same bytes) — so a personal AGENTS.md outranks anything a pack ships.
	//
	// AT THE HOST IT IS READ ONLY WHEN THE FILE IS THE USER'S (DP-B26). Every shipped agent pack's
	// After names its own `into`, which at the host notch is the DESTINATION yolo generates
	// wholesale, so that file is skipped and the user's own prose reaches every destination
	// through the local pack instead; so is another pack's destination, and a file the briefing
	// record lists as yolo's, by path or as the same file through a link. An After naming a file
	// of the user's own (`host:mine.md`) opens the destination at both notches.
	//
	// "DOES NOT OWN" IS NOW CHECKED, not assumed. Once §6a made the host destination yolo's own
	// output, this field named that output on every machine where `yolo host apply` had run: the
	// jail prepended a file already holding every pack's prose and then composed the same packs
	// again, so each pack arrived TWICE (measured 2026-08-31). The run pipeline asks
	// entrypoint.GeneratedHostBriefings before prepending — the briefing half of S3.
	//
	// It is still a HOST CROSSING either way — declaring it means reading the host home, so
	// FootprintOf marks it ReviewWorthy and the launch banner discloses it, whether or not
	// this launch is in a jail. (It was also an approval claim until OQ-TP9 deleted the
	// fetched-pack prompt — docs/reference/trust-paths.md, 2026-09-04.)
	After string `json:"after,omitempty"`
	// WarnsAboveChars is the length, in characters, above which the agent reading this briefing
	// DESTINATION warns that the file is too long. `briefing` destinations only (an entry with
	// `into`), a positive count, refused anywhere else (warnsAboveCharsProblems).
	//
	// # What it drives (docs/reference/agent-briefings.md BD-D9)
	//
	// One launch line. When the composed file at this destination is longer than the count, the
	// launch prints a warning naming the file, its length, the count, its largest parts, and the
	// next step: move a section of the largest pack's prose into a skill in that pack. It never
	// refuses a launch and never trims the file; a launch has no quiet mode, so the line is
	// never suppressed either. A destination without the field gets no line.
	//
	// # Characters, as the agent counts them
	//
	// The count is compared against UTF-16 code units, which is what JavaScript's string
	// `length` counts and so what a Node-based agent measures; for ASCII prose it is the byte
	// count (jailcontent.BriefingChars).
	//
	// # Only a measured value (BD-D10)
	//
	// A pack declares the value its agent was MEASURED to warn at, and nothing else: a guessed
	// limit is a warning the agent never gives. The claude pack declares 40,000, read from
	// Claude Code 2.1.323's binary on 2026-11-13: it warns when one instruction file is longer
	// than max(40,000, a share of the context window), and at a 200,000-token window the floor
	// applies. No other shipped pack declares one, because no other agent's limit was measured.
	WarnsAboveChars *int `json:"warns_above_chars,omitempty"`

	// --- audiences (docs/reference/agent-briefings.md#audiences-what-varies-per-destination) ---
	// Agent is the IDENTITY a destination declares for itself: "this `into` is where the
	// agent launched as `claude` reads". It is the same field name, holding the same
	// string, that a config surface already uses to name its owner (`"agent": "pi"` in
	// agentcfg/manifest) — and the value is a BIN, the launcher command `-p <name> -- <bin>`
	// and `profile.<cli>` key on, never the pack slug (OQ-BA1/BA5). Declared by the
	// AGENT pack, beside its `into`, because where an agent reads is a fact about that
	// agent and changes when it changes.
	//
	// Nothing is DERIVED from the pack's `program`/`requires` bins (OQ-BA2): nothing in the
	// `-p` chain derives an identity — the name is typed, carried as a map key, and compared
	// literally, down to packs/claude/derive.lua hardcoding its own name — and there is no
	// bin→pack index to derive through. A destination that declares no identity is simply
	// never named by any selector.
	Agent string `json:"agent,omitempty"`
	// Agents is the AUDIENCE a contribution names: deliver this content only to the
	// destinations whose owner declared a matching Agent.
	//
	// ABSENT MEANS BROADCAST, on `briefing` and `skills`, with or without a manifest
	// (docs/reference/pack-system.md#briefing-p2). A content contribution naming neither `agents` nor
	// `into` reaches every destination of its kind that the selected pack set declares —
	// the same thing core's synthetic zero-ceremony borrower does for a pack with no
	// manifest, so the two spellings of "every agent" are one behavior. It names no agent,
	// so docs/reference/agent-briefings.md#ba-p3's fatal unmatched-audience rule cannot fire, and an agent
	// pack selected later receives it with no edit. `files` does NOT broadcast: it has no
	// conventional source and its destinations are agent-specific slot types, so a `files`
	// contribution still names `into` or `agents` (validateContribution says why).
	//
	// A contribution that names its audience must NOT name a path: `agents` and `into` are
	// two answers to one question and an entry gives at most one (validateContribution).
	// That is the whole point of the field — a house-rules pack hardcoding
	// ".claude/CLAUDE.md" would be coupled to a fact only the claude pack can keep current.
	//
	// It routes only the sources its contribution GOVERNS (docs/reference/pack-system.md#briefing-governance):
	// the file its `from` names, or — `from` omitted — the convention's files no sibling
	// names. Nothing declared about one file changes where a different file goes (P3), so
	// an addressed `{"from": "files/pi.md", "agents": ["pi"]}` beside a briefing/ directory
	// ADDS pi's file and leaves the directory broadcasting.
	//
	// Taken by `briefing`, `skills` and `files` to deliver content into destinations AGENT
	// packs name (`files` joined them with the slot mechanism; the first two have a conventional
	// source). `models` also accepts an audience, but only on `only`, where it scopes a model-menu
	// view rather than routing content; models.go owns those constraints.
	Agents []string `json:"agents,omitempty"`
	// To addresses one or more named slots (`"<agent>/<slot>"`), replacing `agents`
	// (docs/reference/pack-system.md#SC-D5). Scalar string or non-empty list.
	To SlotTargets `json:"to,omitempty"`
	// Describes names the KINDS OF THIS PACK'S OWN CONTRIBUTIONS that a `briefing` content
	// contribution's prose is about, and delivers that prose at the host only where, for every
	// one of them, some contribution of that kind the pack declares applies there
	// (docs/design/boundary-broker.md BB-D69). `{"kind": "briefing", "from": "briefing/gh.md",
	// "describes": ["intercept"]}` is the github pack's: the file explains the `gh` forwarder its
	// `intercept` puts first on a jail's PATH, so it reaches every agent in a jail and none at the
	// host, where that forwarder does not exist and `gh` is the user's own. Absent means the prose
	// holds wherever the contribution delivers, as before.
	//
	// The answer is the pack's CONTRIBUTION's, not the kind's: a kind delivered at `yolo host --`
	// may have a shape the host delivers nowhere (a loophole with no doorway, an env var a
	// jail-only daemon serves), and prose about the pack's own loophole is withheld when that
	// loophole is the undelivered shape, as the apply's notch line says it is.
	//
	// `skills` CONTENT takes it with the same meaning (docs/reference/agent-briefings.md BD-D3): a
	// skills tree whose governor describes a kind the host notch does not deliver for the pack is
	// left out of every host skills destination (hostskills.ComposeHostSkillsFor), so the git
	// pack's `yolo-git` skill, about its jail-only forwarder, reaches every agent in a jail and
	// none in a real home. The jail skills stager does not read it either.
	//
	// `briefing` AND `skills` CONTENT ONLY. Refused on every other kind, and on a DESTINATION
	// (`agent` set), which sources nothing to gate (P5). Every entry must be a kind, never
	// `briefing` itself (prose gated on prose would describe nothing), and one the manifest
	// itself declares: the field is about the pack's own contributions, so naming a kind the
	// pack does not declare is a gate on nothing (validateDescribes, strict path only). An
	// unknown kind is refused on the strict path alone, so a jail reading a newer pack's
	// manifest still boots (DecodeTolerant).
	//
	// # Why a kind and not a notch
	//
	// Core knows notch NAMES only at render's two edges (docs/reference/pack-system.md#batch-6c),
	// so a manifest spelling `"host"` or a notch-named sub-convention such as `briefing/jail/`
	// is ruled out; the predicate has to be a capability
	// (docs/reference/pack-system.md, notch-scoped OQ-5). A kind the pack
	// declares is that capability, and whether it applies at a notch is already the census's
	// answer (internal/render), so the pack states what its prose is about and core decides
	// where that holds.
	//
	// # What reads it
	//
	// The HOST briefing composer (entrypoint.ComposeHostBriefings) withholds a source whose
	// governor describes a kind the host notch does not deliver for the pack, by the census `yolo
	// host apply` builds per contribution from its notch line (entrypoint.HostDelivery), and that
	// apply names each withheld file once in its notch line. `yolo pack lint`, which has no pack
	// set, names the gate beside the delivery and settles only a kind no host verb delivers in any
	// shape (render.HostDelivers). The jail composer does not read it.
	Describes []Kind `json:"describes,omitempty"`

	// Derive names a Lua briefing producer registered via `yolo.briefing(name, fn)` in
	// `derive.lua`, and Reads declares the core-owned access sources it may read
	// (docs/design/computed-briefings.md). Only valid on `briefing` content (`agent` unset),
	// mutually exclusive with `from` and `into`.
	Derive string            `json:"derive,omitempty"`
	Reads  ContributionReads `json:"reads,omitzero"`

	// Tier is a TOMBSTONE for the per-contribution tier S2 removed: it declared a GLOBAL
	// property (what a skill is called) at a PER-DESTINATION site, so it could not express a
	// consistent name — and mergedest inherited it per destination, which is how a pack that
	// declared nothing ended up namespaced in one home and flat in another. It is now
	// Manifest.SkillsTier: one positive choice, per pack, honored everywhere.
	//
	// It stays DECODABLE, and refused by name (validateContribution), rather than being
	// deleted outright. Deleting it would make an existing pack fail on the strict decoder's
	// `json: unknown field "tier"` — loud, but naming neither the replacement nor the reason,
	// which is the one thing a pack author cannot act on. Nothing reads the value.
	Tier string `json:"tier,omitempty"`

	// --- config / config-overlay / config-list ---
	Surface string `json:"surface,omitempty"` // config-overlay, config-list: the target surface "agent/name"
	// Profile gates a whole contribution on a profile being ACTIVE. Absent means
	// UNCONDITIONAL, the pre-field behavior every existing contribution keeps; an
	// explicitly empty string decodes to the same fact, so there is no emptiness to
	// validate — "" and undeclared are one declaration.
	//
	// It is a SKIP, not an error: a name nothing selected is inert exactly like an
	// unselected owner is. Three kinds take it, and they key it differently, because they
	// answer to different holders of the name:
	//
	//   - `config-overlay` keys it on the TARGET SURFACE'S OWNING agent — the name the
	//     active-profile table holds at the target's agent segment, a CLI name
	//     (packoverlay.go's gate). The surface is what names an agent, so the surface is
	//     what the gate asks.
	//   - `env` keys it on a bin: the profile active for a bin the pack installs, else
	//     active for ANY bin (packload.EnvFold — the second pass is what makes a CLI-less
	//     pack's gated env reachable, packs/zai being the shipped case). Env has no
	//     surface to name an agent, so it asks the table itself.
	//
	//   - `config-list` keys it as config-overlay does, on the TARGET SURFACE'S OWNING
	//     agent (packoverlay.go's list pass), for the same reason: the surface names the
	//     agent. A gated list's `add` and `remove` apply only while that profile is active.
	//
	// REFUSED ON EVERY OTHER KIND (validateContribution): a field silently doing nothing on
	// the kinds it does not gate is the accepted-and-ignored defect this schema refuses
	// everywhere else.
	Profile string `json:"profile,omitempty"`

	// --- config-list (docs/reference/pack-system.md#adding-entries-to-an-array-config-list) ---
	// Path is the ARRAY the entries are appended to, inside the target `surface`, as an
	// RFC 6901 JSON Pointer: "/packages", or "/models/glm-5.3/tags" for a nested one. A
	// pointer and not a dotted path because real keys contain dots (model ids, server
	// names), so "a.b" cannot say whether it names one key or two; "~1" spells a "/" inside
	// a key and "~0" a "~". Every step is an OBJECT KEY — a numeric step is the key "0",
	// never an array index, since the fold creates missing parents as objects and refuses a
	// non-object one. The root ("") and an EMPTY step ("/", "/packages/") are refused: the
	// root is the whole surface, which is not an array, and an empty key is the trailing- or
	// doubled-slash typo far more often than it is a real key.
	//
	// Add is the entries to append, a JSON array of any JSON values. A config-list carries
	// `add`, `remove`, or both, and must carry at least one; `[]` is legal for either — a
	// declared no-op — so omitempty on a RawMessage is what keeps "absent" apart from "empty"
	// all the way to the engine. A null is refused anywhere inside either: TOML cannot encode
	// one, and in the merge patches beside this kind null means DELETE, which neither verb can
	// ask for.
	//
	// Remove is the entries to DELETE from the array, a JSON array of any JSON values: every
	// top-level element equal to one of them — the same whole-JSON-value identity `add`
	// de-duplicates by (pack-system.md#config-list-equality) — leaves the array the layers
	// below produced, owner defaults, host file, workspace and config-overlays included. It
	// never restates the array, and removing an entry the array does not hold is a silent
	// no-op that creates nothing.
	//
	// ORDER (pack-system.md#config-list-order): contributions fold in pack order, then
	// declaration order, and WITHIN one contribution `remove` applies BEFORE `add` — the order
	// the per-entry capture applies its own record in — so an entry named in both ends up
	// present, a later contribution's `add` re-adds what an earlier one removed, and a later
	// `remove` removes what an earlier one added.
	//
	// `config-list` only; all three are refused on every other kind (validateContribution),
	// and a `config` body is refused on this one — the entries ARE the body, and a config
	// body is a config-overlay, which replaces arrays rather than editing them.
	Path   string          `json:"path,omitempty"`
	Add    json.RawMessage `json:"add,omitempty"`
	Remove json.RawMessage `json:"remove,omitempty"`
	// RemoveMatching deletes every array element that contains any of these non-empty
	// substrings in a string value (G2, docs/reference/herdr-agent-integration.md#core-pack-primitives-g1g6).
	// Applied before `add` alongside `remove`; an element equal to one of `add` is kept
	// in place so an already-canonical entry does not reorder. `config-list` only.
	RemoveMatching []string `json:"remove_matching,omitempty"`

	// --- models (docs/design/model-lists-and-pickers.md §7, OQ-BR12; models.go) ---
	// A `models` contribution shapes the model list of the provider its `provider` field
	// names, with ONE verb: `add`, the same field config-list appends with, here an array of
	// model entries (ModelEntry); or Only, the ids to keep. Only is this kind's alone, refused
	// everywhere else (modelsProblems).
	Only []string `json:"only,omitempty"`

	// --- state ---
	At    string `json:"at,omitempty"`    // state: the home-relative subtree
	Scope string `json:"scope,omitempty"` // state: "workspace" (default) | "machine"
	Why   string `json:"because,omitempty"`

	// --- reads-host / mount ---
	Host string `json:"host,omitempty"` // reads-host: the host-home-relative file; mount: the host-home-relative dir/file
	// Optional (`mount` only) makes a missing host source a silent skip rather than a warning:
	// the mount is delivered when the host path exists and is absent otherwise. A declaration
	// names what it may skip, so a seed that is usually not there costs the launch nothing.
	Optional bool `json:"optional,omitempty"`
	// SamePlatform (`mount` only) delivers the mount only where the jail runs the host's own OS
	// and architecture (hostcas.HostPlatform() == hostcas.JailPlatform() on a container
	// backend). It is skipped silently elsewhere: on cross-OS container VMs and on macos-user,
	// where the mount's contents are not measured to mean the same thing.
	SamePlatform bool `json:"same_platform,omitempty"`

	// --- env ---
	// JailOnly withholds this contribution from unconfined `yolo host` launches.
	// Allowed on `env`, `directory`, and `config-list`.
	// On `env`, use it for variables adapting a program to confinement, such as
	// terminal-mediated clipboard copying when the jail cannot access the host's native
	// clipboard. It applies to both unconditional and profile/platform-gated env
	// contributions, and is refused on a private program env (`bin`), which only a jail
	// launch delivers anyway.
	JailOnly bool `json:"jail_only,omitempty"`
	// WhenMount (`env` only) exports Vars only when this launch delivered a pack `mount` whose
	// `into` equals this value exactly. It is a relative path in the mount's `into` namespace,
	// never a host path, and it is withheld on unconfined `yolo host` like `jail_only`.
	WhenMount string `json:"when_mount,omitempty"`
	// HostOnly withholds this contribution from confined notches (container jails and
	// macos-user), rendering it only on the host (`yolo host apply` / host render).
	// Allowed on `files`, `config-list`, and `config-overlay` (G6,
	// docs/reference/herdr-agent-integration.md#core-pack-primitives-g1g6, HAI-D11).
	HostOnly bool `json:"host_only,omitempty"`
	// Vars is a static map of environment variables the pack sets in the jail. Values
	// are literal strings only — no secrets, no host references — so an env contribution
	// never reads the host and is honored regardless of origin. The one interpolation is
	// `{listen}` (loopholedecl.TokenListen) in a contribution `served_by` a jail daemon that
	// declares `jail_daemon.listen`: core composes it to where that daemon serves at this
	// launch, which is what makes the port a fact of the daemon rather than a second copy
	// here (docs/plans/notch-convergence.md §2.4, NC-D41). It is refused without
	// `served_by`.
	Vars map[string]string `json:"vars,omitempty"`
	// OverriddenBy names what, delivered into the same jail, makes a consumer IGNORE these
	// vars: a launch that would carry both is refused, because the agent would silently use
	// the other thing (docs/reference/agent-credentials.md OQ-SSO8). `env` only. The shape,
	// its rules and why the pack declares it rather than core are EnvOverride's doc
	// (envoverride.go).
	OverriddenBy []EnvOverride `json:"overridden_by,omitempty"`
	// ServedBy names what these vars point a client at: a jail daemon — a loophole's
	// `jail_daemon` by the loophole's name, or a pack service's by the service's — or a BOUND
	// LOOPHOLE, one that runs no jail daemon but binds host sockets or devices into the jail,
	// by its name (docs/reference/loophole-system.md LP-D1). `env` only. Core then delivers them
	// only where that name is SERVED AT THIS NOTCH (packload.ServedDaemons: a daemon the notch
	// runs, or a bound loophole its container argv binds, which the host and macos-user never
	// do), and names them where it drops them, because an address nothing serves is a dead
	// pointer at best and, on a shared loopback, a credential handed to whoever binds the port
	// first (docs/plans/notch-convergence.md §2.4). Absent means the vars point at nothing yolo
	// serves and are delivered everywhere, as before.
	ServedBy string `json:"served_by,omitempty"`
	// RegionProfileSetting names the setting of the `served_by` loophole that holds the profile
	// the credential these vars point at is minted for — aws-auth's `profile`. An agent this
	// contribution reaches takes its region, when nothing else gives it one, from that profile's
	// section of its platform's `region_file`, since that is the profile its credential comes
	// from (docs/reference/providers.md BR-DIR1, BR-D21). `env` only, beside `served_by` and a
	// `platform` gate (regionProfileSettingProblems).
	RegionProfileSetting string `json:"region_profile_setting,omitempty"`

	// --- hook ---
	Hook     string        `json:"hook,omitempty"`      // hook: the named capability from KnownHooks
	HostView *HostViewDecl `json:"host_view,omitempty"` // hook (shared_credentials): host-view redirection (ULS-D1)

	// blocked-tool: the refusal text, the alternative to print, and the binary that
	// alternative NAMES. `bin` carries the tool being blocked and `flags` the argv
	// patterns that trigger it, both reusing the fields `program` already uses for the
	// same shapes — a blocked tool is a bin plus flags, which is why it needs no
	// spelling of its own.
	//
	// Replacement is the one that does work at render time rather than being text: a
	// blocker is generated ONLY when that binary is on the PATH the agent will have,
	// because a block whose alternative is absent removes the capability instead of
	// redirecting it. Empty means "always block", which is right for a tool being
	// forbidden outright rather than steered.
	// AllowFlags exempt an invocation from the block even when block_flags match, or
	// when the entry blocks unconditionally. Wired and unused — see ShimContent.
	AllowFlags  []string `json:"allow_flags,omitempty"`
	Message     string   `json:"message,omitempty"`
	Suggestion  string   `json:"suggestion,omitempty"`
	Replacement string   `json:"replacement,omitempty"`
	// Guard turns a blocked-tool entry into a GUARD (a term coined in
	// docs/design/workspace-state-safety.md §3.3): a shim that runs the real program unless an
	// argument names a protected path set, and refuses only then, instead of refusing the tool
	// or one of its modes outright. The value names the path set, from a closed list
	// (KnownGuards, guard.go), and the shim parses the guarded tool's own arguments, so a guard
	// takes only the tools whose grammar the shim knows (GuardBins). With a guard, `message` is
	// the one line the briefing lists the tool under; the refusal itself is core's, because it
	// names paths a manifest cannot know (the workspace's, on each setup). `flags`,
	// `allow_flags` and `replacement` are refused beside it: a guard matches paths, not flags,
	// and steers to no other tool.
	Guard string `json:"guard,omitempty"`

	// intercept: the argv the shim at ~/.yolo/bin/block/<bin> execs, with the caller's
	// arguments appended (kinds.go, KindIntercept). Its first word is a bare program name
	// resolved on the jail's PATH, and never `bin` itself. `bin` names the command
	// intercepted, the field `program` and `blocked-tool` use for the same shape.
	Forward []string `json:"forward,omitempty"`

	// --- autonomy (§4.2 / env-manager plan Phase 9) ---
	// The confinement notch's AgentAutonomy policy selects which posture renders
	// (autonomous at jail/guest, guarded at host). Each posture folds config-managed keys
	// into the pack's OWN surfaces and merges launch flags — it is not a second config
	// writer, it is a notch-gated patch of the managed layer. Two halves of a posture reach
	// beyond the pack's own surfaces, only while the notch selects that posture: POSTURE LISTS
	// (AutonomyPosture.Lists), config-list bodies appended to any selected pack's surface, and
	// POSTURE OVERLAYS, the `config` entries that name another pack's surface and contribute
	// keys there as a config-overlay does (AutonomyPosture.Config, OQ-3).
	//
	// EITHER POSTURE MAY BE ABSENT, and both directions ship. pi is permissive by default,
	// so its autonomous is empty and only guarded tightens it. copilot is the mirror: its
	// autonomy is a LAUNCH FLAG alone (`--yolo`), and a flag has no persistence — it is
	// composed per launch from LaunchFlagsFor — so not selecting it IS the tightening, and
	// the pack declares no guarded posture at all. The rule behind both: a guarded posture
	// is needed when the autonomous one writes something that OUTLIVES the render, which is
	// a config key and never a flag.
	//
	// A POSTURE IS THE ONLY PLACE A LAUNCH FLAG CAN BE DECLARED. There was a top-level
	// `kind: "launch"` until it was retired (kinds.go's retiredKinds), and its whole problem
	// was that a flag declared there was one NO notch could withhold — the case this policy
	// exists for. With it gone, "the flags this binary gets" is answered entirely by which
	// posture the notch selects, and an ABSENT posture entry is how a posture spells "none":
	// there is no longer an ungated list underneath for an empty entry to subtract from.
	Autonomous *AutonomyPosture `json:"autonomous,omitempty"`
	Guarded    *AutonomyPosture `json:"guarded,omitempty"`

	// --- provider (docs/reference/providers.md#how-the-table-composes, #pv-oq-12) ---
	// Name is REQUIRED and is the provider's whole identity: the key the entry lands
	// under in the composed `providers` table, what a profile's `provider` field names,
	// and what the derives emit as the provider/model id. Sole-owned across packs
	// (kinds.go), so two packs shipping one name is a collision — while one pack shipping
	// two names is two contributions, which is the ordinary multi-provider pack.
	//
	// A pack.toml writes it as the TABLE KEY, `[providers.<id>]`, the same shape as a user's
	// config (docs/reference/config/rulings.md#RC-D69); a `name` key in that table is refused,
	// since there `name` is the user's selection name (RC-D68). `[[provider]] name = "<id>"`
	// is the legacy spelling, read for a few releases (Manifest.LegacySpellings, noted by
	// `yolo check`); one id declared both ways is refused naming `yolo pack migrate <path>`,
	// which writes it once. In the keyed table, `alias` is a string or a list of names for
	// exactly the provider's own configuration, and a variant may carry a `name`, its one
	// top-level spelling, and an `alias` (ProviderVariant). No written name contains `/`.
	Name string `json:"name,omitempty"`
	// ProviderAliases, ProviderModel, ProviderVariants, EveryProviderModel, ProviderModels,
	// and the order slices are populated only by the grouped TOML codec. They are
	// normalized provider facts, not legacy pack.json fields.
	ProviderAliases []string `json:"-"`
	// ProviderSelectName is a user's `name` for the provider (RC-D68), read only from a
	// config's providers table (DecodeProviderTable); a pack may not write one.
	ProviderSelectName   string                     `json:"-"`
	ProviderModel        string                     `json:"-"`
	ProviderVariants     map[string]ProviderVariant `json:"-"`
	ProviderVariantOrder []string                   `json:"-"`
	EveryProviderModel   *ProviderModel             `json:"-"`
	ProviderModels       map[string]ProviderModel   `json:"-"`
	ProviderModelOrder   []string                   `json:"-"`
	// Endpoints carries the SERVICE FACTS by protocol: which URL speaks which wire
	// protocol. An endpoint is {base_url, wire_api}, and the keys are protocol names —
	// "anthropic" (Claude's native wire) and "openai" (the OpenAI-client shape) are the
	// two anything consumes today.
	//
	// The KEY set is deliberately left open, unlike the kinds themselves: a protocol core
	// does not know resolves to nothing (no agent speaks it), which is inert rather than
	// dangerous, and closing it here would make a third protocol the `tier` incident a
	// fifth time — a manifest a newer host staged would refuse an older baked entrypoint's
	// boot, because DecodeTolerant validates per entry and cannot skip a value it cannot
	// see (knownVias records the measurement). The VALUES are not free: each base_url is
	// checked below.
	//
	// Top-level `base_url` is NOT part of this kind, on purpose: that spelling is the
	// single-protocol shorthand the user's `providers` entry has, and a pack that ships
	// one protocol still names which one, so the composed entry has exactly one shape for
	// "where does this protocol point".
	Endpoints map[string]ProviderEndpoint `json:"endpoints,omitempty"`
	// APIKeyEnvName is the NAME of the environment variable holding the credential —
	// never the credential. It is the one key-shaped field on the kind, which is what
	// makes a literal key unrepresentable: the user hydrates the variable through
	// env_sources or the invoking environment, and the pack ships only where to look.
	// The `_name` is the value's type read out loud (providers.md#pv-oq-6), the same distinction
	// the `providers` config key draws with `api_key_env`.
	//
	// A LIST when the provider's credential arrives in several variables (OQ-CN1,
	// docs/reference/providers.md): every name is one the credential gate
	// delivers only to an agent that selected this provider. See EnvNames for why one name
	// stays a string and why several point an agent at none of them.
	APIKeyEnvName EnvNames `json:"api_key_env_name,omitempty"`
	// ProviderInherits is the provider whose composed settings this one starts from
	// (`inherits`, docs/reference/providers.md#a-provider-may-inherit-anothers-settings): models, default model, region, options,
	// platform and the rest, never the credential, the names or the variants (PI-D2). Empty
	// inherits nothing. packload.composeProviderTable resolves it; a declaration reader that
	// looks a provider up by name follows it where the fact it reads is a declaration fact.
	ProviderInherits string `json:"inherits,omitempty"`
	// Platform is WHAT SERVICE this provider is — "aws-bedrock" for Amazon Bedrock — so a
	// derive can recognize the service without matching the provider's NAME
	// (docs/reference/providers.md OQ-BR2, ruled 2026-09-29). It is the
	// one fact a provider with no endpoint can offer about itself: Bedrock's clients compose
	// their own URL from a region, so there is no URL to recognize it by either.
	//
	// OPEN VOCABULARY, UNKNOWN VALUES INERT. Core keeps no list of platforms and interprets
	// none: a value is a string a derive compares against, exposed to it as
	// ctx.selected_platform, and a value no derive asks about changes nothing. That is the
	// version-skew rule the open `endpoints` key set already follows — a newer pack naming a
	// platform an older consumer has never heard of must not refuse its boot. Only the SHAPE
	// is checked: one token, no whitespace.
	//
	// It is spelled for what the service IS, not how an agent reaches it: not `service`,
	// which is already a contribution kind, and not `native`, which would be a transport. The
	// user's own `providers.<name>.platform` sets it for a provider only the user declares,
	// and overrides a pack's (config.knownProviderKeys), so a provider a user defines gets
	// the behavior the shipped one does. That includes the CREDENTIAL CLAIMS: a provider that
	// declares a platform and no api_key_env_name co-claims every name a same-platform
	// provider lists (packload.credentialClaims; docs/reference/providers.md PP-D9).
	//
	// ⚠ NOT `platforms` (plural, on `program` and `service`), which lists the host OS/arch
	// pairs a build exists for. The two share a word and nothing else.
	//
	// On an `env` contribution the same field is a GATE rather than a declaration: the
	// contribution reaches each agent whose selected provider declares this platform (the
	// `profile` modifier's provider-keyed counterpart; see EnvContribution.Platform).
	Platform string `json:"platform,omitempty"`
	// Region is the region a regional provider is reached through — Bedrock's address
	// half, where "where is this service" is a region plus a well-known host rather than
	// a base URL. It is a service fact for the same reason an endpoint is: it says where
	// the provider lives, never who is calling, and the user's own `providers` entry
	// overrides it like any other field.
	Region string `json:"region,omitempty"`
	// PinnedEndpoint pins the provider's address (docs/reference/providers.md PE-D4): a
	// user's `providers` entry over it may not add or change an `endpoints` entry or a
	// `base_url`, and a launch that tries is refused naming the fix, because the agent sends a
	// subscription's bearer token to whatever address it is given. A PACK FIELD ONLY: a user
	// provider entry has no key that sets or clears it, so the pin cannot be lifted from the
	// layer it guards against. Provider kind only.
	PinnedEndpoint bool `json:"pinned_endpoint,omitempty"`
	// RegionEnvName makes a region a LAUNCH REQUIREMENT for every provider of this one's
	// PLATFORM, and names the variables an agent on that platform reads its region from when
	// the entry carries no `region` — for Bedrock, AWS_REGION and AWS_DEFAULT_REGION. The
	// `_name` suffix is the value's type read out loud, as on api_key_env_name: these are
	// variable NAMES, and the pack never ships a value. A launch in which an agent's profile
	// selects a provider of that platform refuses when the composed entry has no `region` and
	// none of these variables reaches that agent (packload.ProviderRegionGaps;
	// docs/reference/providers.md, OQ-BR6).
	//
	// A FACT ABOUT THE PLATFORM, declared on a provider of it, so it REQUIRES `platform` beside
	// it. The ruling refuses a launch of "the selected Bedrock provider" with no region, and
	// OQ-BR2 (ruled 2026-09-29) says how core recognizes one: by the provider's `platform`,
	// never by its name, so that a provider a user defines gets the same behavior as the
	// shipped one. So the requirement keys on the platform: packs/bedrock's `bedrock` declares
	// these variables for "aws-bedrock", and a user's own `providers.bedrock-eu` with
	// "platform": "aws-bedrock" is required a region from the same variables without
	// restating them. Core names no AWS variable (the OQ-SSO8 rule envoverride.go states), which
	// is why the variables are the pack's to declare at all.
	//
	// A PACK FIELD ONLY. A user's own `providers` entry declares its platform, not the
	// platform's variables (config.knownProviderKeys), so a user provider whose platform no
	// selected pack declares variables for carries no region requirement.
	RegionEnvName []string `json:"region_env_name,omitempty"`
	// RegionFile says where an agent on this provider's PLATFORM keeps a region when neither the
	// composed entry nor any of the `region_env_name` variables gives it one: a key in one
	// profile's section of a configuration file on the machine yolo launches on. yolo reads it,
	// delivers the region in the first variable the agent reads, and the region pre-flight then
	// counts it, at every notch (packload's regionfill.go; docs/reference/providers.md
	// BR-DIR1). packs/bedrock declares ~/.aws/config's for "aws-bedrock". A FACT ABOUT THE
	// PLATFORM like `region_env_name`, which it needs beside it, and a PACK FIELD ONLY. See
	// RegionFile.
	RegionFile *RegionFile `json:"region_file,omitempty"`
	// Models maps a model ALIAS an agent asks for to the provider's model ID —
	// "default"/"fast" → "glm-5.3[1m]". Alias names are open vocabulary: which aliases a
	// provider's consumers read is the consumer's business, not core's.
	Models map[string]string `json:"models,omitempty"`
	// ModelOptions records per-alias facts in the same flat string vocabulary as
	// the provider-wide Options fallback. A model's input modalities can differ
	// from its siblings (GLM-5.3-Flash accepts images while GLM-5.3 does not).
	// Consumers decide which facts they understand; a user may override an
	// individual alias after the pack's facts are composed under their config.
	// One fact does not outlive a user pointing the alias at a different id:
	// `vendor`, the maker of the id declared here, which the wire bridge routes on;
	// only a vendor the user's own entry declares describes the user's id
	// (packload.dropRepointedVendors).
	//
	// A fact written as JSON null is a TOMBSTONE (docs/design/model-lists-and-pickers.md
	// ML-D10): the model has no such fact, whatever a layer below says, pi's own catalog
	// included, where leaving the fact out inherits it. It is carried through the composed
	// table as a null under `model_options.<alias>`, and each derive reads it as ctx.tombstone.
	// `extends` names the user's `model_facts` entry this model's routes share (OQ-ML5); the
	// composition lays those shared facts under this alias's own.
	ModelOptions ModelFacts `json:"model_options,omitempty"`
	// Options is the profile surface the provider DECLARES (docs/reference/providers.md,
	// OQ-CS4): a FLAT map of option name to default value, read exactly like its neighbour
	// Models — no `kind`, no `values`, no wrapper object. The flat form is the ruling (that
	// doc's §"Why it's this way", the OQ-CS4/CS7 row): core checks the option-name census
	// and nothing else, so the nested form's one remaining field — `default` — had nothing
	// left to wrap.
	//
	// A profile is an instance of this declaration: it states a provider and only the
	// options it changes, and core merges the declared defaults under those values while
	// refusing a profile key this map does not hold — naming what it accepts. Core learns
	// no option name and validates no VALUE: what `model` or `thinking` means is the
	// derive's business, so an option no derive consumes is inert rather than invalid.
	//
	// The value is an OptionDefault and not a string for one reason: null is LEGAL here
	// and means something no other null in this config means (see that type).
	Options map[string]OptionDefault `json:"options,omitempty"`

	// Capabilities are the NAMED JOBS an AUTHENTICATION SOURCE performs for itself —
	// mcp-configuration.md's capability-driven MCP delivery; first designed as "Agents / Modes declare native capabilities in
	// pack.json or provider blocks". An authentication source is the credential-and-
	// endpoint mode an agent runs under for a launch (docs/reference/
	// mcp-configuration.md#authentication-source), and this is the field it says
	// `web_search` with.
	//
	// READ BY TWO KINDS, declared once, for the reason Platforms is: it is ONE question
	// asked of two sources, not two fields that happen to share a spelling.
	//   - on `provider`, it is that provider's own capability set, and it composes into
	//     the launch's providers table as `providers.<name>.capabilities` — the SAME key
	//     a user's config already declares and validates, so a pack default and a user
	//     override are one vocabulary with one reader, not two.
	//   - on `program`, it is the capability set of the agent's BUILT-IN source: the
	//     first-party login the CLI uses when no profile selects a provider for it. That
	//     half has no provider row to hang anything on — a default claude launch and
	//     every agy launch resolve to no provider at all — so the pack that installs the
	//     CLI is what can speak for it, which is the same bin-ownership rule
	//     packload.AgentEnv already answers "whose derive is this" with.
	//
	// The vocabulary is OPEN, like `serves` and unlike the kinds: a capability core does
	// not know is one nothing declares a `provides` for, which is inert. What is NOT
	// inert is the field on a kind that has no source to speak for, so validateContribution
	// refuses it there rather than accepting-and-ignoring.
	Capabilities []string `json:"capabilities,omitempty"`

	// Protocols are the WIRE PROTOCOLS THE INSTALLED PROGRAM SPEAKS, in preference order
	// — the agent's half of the pairing every other party already declares
	// (docs/reference/protocol-resolution.md#the-three-declarations). A provider says which
	// protocol each of its endpoints speaks; an adapter says which protocol it turns into
	// which other one; this is the agent saying which ones it can be pointed at at all.
	//
	// THE NAMES ARE `endpoints` KEYS, not `wire_api` VALUES, and the difference is load
	// bearing: `endpoints.anthropic` is the map key a provider declares its URL under and
	// the key every derive reads, while `wire_api` is the closed canonical vocabulary
	// (KnownWireAPIs) naming the dialect that URL speaks. The resolver pairs an agent with
	// a provider by ADDRESS, so it compares the things addresses are filed under.
	// Consequently the vocabulary is OPEN, exactly as the endpoint key set is: a protocol
	// nothing declares an endpoint for resolves to nothing, which is inert — and closing it
	// here would make a third protocol the `tier` incident again, since DecodeTolerant
	// validates per entry and cannot skip a value it cannot see.
	//
	// ON `program` ALONE. The declaration is a fact about a PROGRAM — which wires that
	// binary's process can be pointed at — so only the kind that installs a binary has an
	// answer; on any other kind it would be a list no consumer reads
	// (protocolsProblems refuses it there, in capabilitiesProblems' position and for its
	// reason).
	//
	// ABSENT MEANS UNCONSTRAINED, and that is the compatibility shape rather than an
	// oversight (the degenerate-inputs table): an agent that states nothing constrains
	// nothing, so a pack that has not been updated resolves DIRECT for every provider,
	// exactly as it did before the field existed. An agent that DOES declare is the one
	// whose broken pairings become refusals.
	//
	// ORDER IS PREFERENCE (the same table): resolution walks the list and the first
	// protocol that resolves wins, so a pack that speaks two wires says which one it would
	// rather be given. `copilot` is the shipped case — it prefers `anthropic` and falls
	// back to `openai`, which is what its derive already does by hand.
	Protocols []string `json:"protocols,omitempty"`
	// PlatformSwitches are the settings in this agent's OWN config that put it on a provider
	// platform by themselves, whatever yolo selects — packs/claude declares
	// CLAUDE_CODE_USE_BEDROCK in ~/.claude/settings.json's `env` block, which turns Claude Code
	// onto its own Bedrock client. yolo obeys a switch the USER wrote and deletes nothing it did
	// not write; when the switch is on and the agent's selected provider is not of that
	// platform, the credential gate sends the agent none of that platform's credentials, and the
	// launch says so in one line naming both fixes (a `-p` over a provider of the platform, or
	// removing the key; docs/reference/providers.md PP-D1). A switch the
	// agent's own derive wrote there at `yolo host apply` is yolo's: the line says so, and the
	// next apply that stops asserting it removes it (docs/reference/host-agent-environment.md HC-D25).
	// See PlatformSwitch.
	//
	// A PACK FACT because core knows no agent's settings file or variable (OQ-CS8): the pack
	// says where its agent's switch lives, and core reads it there. ON `program` ALONE: the
	// switch is a fact about that binary's own configuration.
	PlatformSwitches []PlatformSwitch `json:"platform_switches,omitempty"`
	// PlatformRegions say which of a platform's region variables THIS program reads, where it
	// reads fewer than the platform's providers list under `region_env_name`: packs/opencode
	// declares that opencode reads AWS_REGION on "aws-bedrock" and not AWS_DEFAULT_REGION,
	// which opencode 1.18.32's Bedrock loader never consults (it falls back to "us-east-1"
	// instead). The region pre-flight then asks this program for a region among its own list
	// alone, so a launch that delivers opencode only AWS_DEFAULT_REGION is refused rather than
	// sent to a region nobody chose (packload.ProviderRegionGaps; docs/reference/providers.md
	// BR-D18). See PlatformRegion.
	//
	// A PACK FACT for the reason `platform_switches` is one: which variable a binary reads is a
	// fact about that binary, and core names no variable. ON `program` ALONE. A platform the
	// program lists nothing for is asked about every variable its providers list.
	PlatformRegions []PlatformRegion `json:"platform_regions,omitempty"`
	// UnlistedBackgroundModels says this program sends requests for models its selection does
	// not name, and yolo does not pin to the provider's list: a background, review, memory or
	// helper model the program picks itself, or ids nobody has measured. The wire bridge's
	// model allowlist (docs/design/wire-bridge-gateway.md Part 5, WG-I40) then admits every
	// model this program sends and logs an off-list one, because refusing them would break the
	// program's own features: the design requires an agent's background traffic to be on the
	// list before the bridge's default-on refusal applies to it (model-lists-and-pickers.md
	// §14.3). packs/codex declares it (its review and memories models bypass the picker, and
	// pointing them at listed ids is MM-D9's unbuilt step), and packs/copilot (which ids its
	// background requests carry is unmeasured). A program that declares nothing is refused an
	// off-list model like claude, whose tiers yolo pins to the list (MM-D2).
	//
	// A PACK FACT for `platform_switches`' reason: what a binary sends is that binary's fact,
	// and core names no agent. ON `program` ALONE.
	UnlistedBackgroundModels bool `json:"unlisted_background_models,omitempty"`
	// ExactMenuRefuses says this program's model menu shows exactly a list only through a filter
	// that also refuses every model off it, so the pack's derive writes that filter only while the
	// governing profile's `enforce_models` is on, and with it off yolo does not narrow the menu
	// (docs/design/model-lists-and-pickers.md MM-D5, MM-D29). packs/opencode declares it: its
	// `provider.<id>.whitelist` is the one lever opencode has, and any model it leaves out fails as
	// "Model not found". It covers every list a `models` `only` narrowed, and the whole list of
	// each provider ExactMenuRefusal.Providers names. `yolo check` is its one reader: it says, per
	// agent and provider, when a profile's switch leaves such a menu unnarrowed
	// (packload.UnnarrowedMenus). A program that declares nothing is never named there.
	//
	// A PACK FACT for `platform_switches`' reason: what an agent's menu can do is that agent's
	// fact, and core names no agent. ON `program` ALONE.
	ExactMenuRefuses *ExactMenuRefusal `json:"exact_menu_refuses,omitempty"`
	// AgentFiles names the AGENT FILES this program's env derive may compose (a term coined in
	// docs/design/model-lists-and-pickers.md MM-D33; agentfiles.go carries the definition): an
	// environment variable the program reads a file's PATH from, mapped to that file's name. The
	// derive composes the file's CONTENT under the variable, a string written as it is or a table
	// written as JSON, and only where the notch writes agent files, which it is told as
	// ctx.agent_files. A jail does: its per-agent env writer puts the content beside the agent's env
	// file as `<bin>.<name>`, owner-only, rewritten on every entry and removed with it, and points
	// the variable there. The host notch writes none, so a value composed there is withheld, never
	// handed to the program as a value. packs/copilot declares COPILOT_PROVIDERS_CONFIG →
	// providers.json, the file copilot shows a whole model list from (MM-D31), which carries its
	// provider's key as literal text.
	//
	// A PACK FACT for `platform_switches`' reason: which variable names a file and what the file
	// holds are facts about one program, and core names no agent. ON `program` ALONE.
	AgentFiles map[string]string `json:"agent_files,omitempty"`
	// NeedsModelList names the provider PLATFORMS (`platform`'s open vocabulary) on which this
	// program has no model catalog and no default model of its own, so it starts only on a model
	// some list names: a pack's, the user's config, a profile's `model`, or the list yolo fetches
	// from the platform itself (docs/design/model-lists-and-pickers.md OQ-MM6; for "aws-bedrock"
	// the aws-auth daemon's). A launch that selects a provider of such a platform for this program
	// with none of those, and whose fetch failed, is refused, saying why and what to add
	// (internal/cli/run's bedrockmodels.go). It is also what asks a launch to fetch the list at
	// all. packs/copilot declares "aws-bedrock": copilot has no Bedrock catalog, and its BYOK
	// refuses to start without a model. A program that declares nothing is never refused for a
	// missing list, since it falls back on its own catalog (MM-D32).
	//
	// A PACK FACT for `platform_switches`' reason: what a binary can start on is that binary's
	// fact, and core names no agent. ON `program` ALONE.
	NeedsModelList []string `json:"needs_model_list,omitempty"`
	// BuiltInProviders names the providers this program ships its own client and model list
	// for, and which of them serves a yolo provider's plan where the name alone gets it wrong
	// (docs/reference/providers.md#bi-oq-3, ruled 2026-10-05: yolo writes no model
	// entry over any provider an agent has built in, and the agent uses its own list). Core reads
	// it for each derive's ctx.built_in_providers (packload.BuiltInProvidersFor), for the launch's
	// profile line, which says the agent reaches the provider through its own client or cannot
	// reach it at all, and for the plan's key name (ProviderPlan.APIKeyEnvName). packs/pi,
	// packs/omp and packs/opencode declare it. See BuiltInProviders.
	//
	// A PACK FACT for `platform_switches`' reason: which providers a binary implements is that
	// binary's fact, and core names no agent. NAMES, NEVER MODELS: yolo keeps the names of an
	// agent's own providers and none of their lists. ON `program` ALONE. The list goes stale when
	// the program adds a provider, and until its pack names the new one yolo writes over it
	// (the design's R3).
	BuiltInProviders *BuiltInProviders `json:"built_in_providers,omitempty"`
	// ReadsSharedModels declares that this program reads the SHARED FORM of a model file: a
	// top-level `sharedModels` holding a model's facts once, and a model row saying `extends`
	// to use them (docs/design/model-lists-and-pickers.md OQ-ML5, ML-D11). Core reads it for
	// each derive's ctx.reads_shared_models (packload.ReadsSharedModels), and a derive writes
	// the shared form only when it is true; otherwise it writes every row with its facts in
	// full. The form is a downstream pi build's: stock pi (1.0.1, measured) accepts both keys
	// and ignores them, so a row relying on them silently gets pi's generic sizes, which is why
	// the default is full rows and why the pack that ships a pi build reading the form, not
	// core, is the one that says so.
	//
	// A PACK FACT for `built_in_providers`' reason: what a binary reads is that binary's fact,
	// and core names no agent. ON `program` ALONE, and on a FORK (`fork_of`) it replaces the
	// base's, since the fork supplies the bytes (packload.forkedProgram; ML-D14).
	ReadsSharedModels bool `json:"reads_shared_models,omitempty"`

	// --- instructions (docs/reference/workspace-instruction-files.md, IF-D7; instructions.go) ---
	// Reads are the workspace-relative name patterns the agent (this contribution's `agent`) loads
	// (stored in Contribution.Reads.Patterns, shared with briefing producer's Reads.Access),
	// Ignore is the one mechanism that stops it, and Redeliver gives back the user-level file that
	// mechanism also drops. An agent with no Ignore is unsupported.
	Ignore    *InstructionsIgnore    `json:"ignore,omitempty"`
	Redeliver *InstructionsRedeliver `json:"redeliver,omitempty"`

	// --- adapter (docs/reference/protocol-resolution.md#the-three-declarations, OQ-PR1) ---
	// Adapts is the protocol PAIR this contribution converts, and Address is where the
	// converted wire is served. Together they are the whole kind: an adapter says WHAT it
	// turns into WHAT, and WHERE — and nothing about who runs it.
	//
	// A NESTED OBJECT rather than two flat fields, because `from` is already this struct's
	// pack-relative SOURCE PATH and would have to mean a protocol name here. Platforms and
	// Capabilities are shared across kinds precisely because each is ONE question asked of
	// two sources; "which directory" and "which wire" are two questions, so sharing the
	// spelling would be the coincidence that field reuse is not for. (Two Go fields tagged
	// `from` is also not an option: encoding/json drops both.)
	Adapts *AdapterPair `json:"adapts,omitempty"`
	// Address is the URL that speaks `adapts.to`, and the resolver hands it to an agent
	// exactly as it would hand over a provider's own endpoint. It is checked like a
	// provider base_url — http/https, no userinfo — for that field's reason: a manifest is
	// the most shareable artifact yolo has, and a credential in one is in front of everyone
	// who installs the pack.
	//
	// WHERE IT COMES FROM DEPENDS ON THE SHAPE
	// (docs/reference/protocol-resolution.md#the-adapters-address). An adapter that ships
	// its own daemon declares the address that daemon binds; one naming a remote gateway or
	// a proxy the user already runs carries an address the user owns, and yolo neither
	// defaults it nor moves it. The declaration is identical in all three, which is the
	// point — only the presence of a sibling `service` contribution tells them apart.
	Address string `json:"address,omitempty"`

	// --- service (docs/reference/wire-bridge.md §2.1, WB-D16) ---
	// The service half of the §2.1 decomposition table, exactly — the fields a
	// daemon needs to run and be found, and nothing from the table's loophole
	// column. Name (REQUIRED, shared with provider/profile above) is the service's
	// whole identity; the two daemon halves are at-least-one.
	JailDaemon *ServiceJailDaemon `json:"jail_daemon,omitempty"`
	// HostDaemon is the service's HOST half: the argv a host launch (`yolo host --`, the
	// wrappers) and a macos-user launch run as a launch-owned child when the one agent they
	// start is paired through this service, or, for a pure worker (a service no adaptation
	// names), beside the command (internal/launchservice; docs/reference/host-notch-services.md
	// OQ-HS4, HS-D29). It runs for a pack yolo ships or a local one, never a fetched one
	// (HS-D27), and is restarted under the jail daemon's `restart` when it dies (HS-D28). On
	// macos-user an admitted host half that serves the pack's adaptation is why the guest
	// declines the service's JailDaemon; a refused one, or one serving no adaptation, leaves
	// the JailDaemon to run in the guest unless the guest declines it for a reason of its own,
	// such as a declared Endpoint (docs/reference/macos-user-provisioning.md JD-9 (b)), so a
	// fetched pack's service that declares one runs on neither side.
	HostDaemon *ServiceHostDaemon `json:"host_daemon,omitempty"`
	// Endpoint is the service's endpoint FILE NAME: the file lands at
	// /run/yolo-services/<endpoint> (paths.ServiceEndpointExt, ".endpoint", is the
	// naming convention). A bare file name — the directory is core's, so a pack
	// cannot aim the file somewhere else. Optional in the schema: a service that
	// publishes nothing (a pure worker) declares none, and the wire-bridge pack
	// — whose whole discovery story is the file — declares one.
	// On macos-user a service declaring one has its jail daemon declined: the file's
	// directory is a container path the sandbox has no counterpart of (JD-9).
	Endpoint string `json:"endpoint,omitempty"`
	// ViaAddress is the base URL a service serves `via` routes under (OQ-WG7 (b),
	// docs/design/wire-bridge-gateway.md): a profile whose `via` names this service's pack
	// puts its agent on `<via_address>/agent/<name>/`. Service-only, loopback http with an
	// explicit port and no path; a service that declares none serves no via route, and a
	// profile naming its pack is refused at the launch.
	ViaAddress string `json:"via_address,omitempty"`
	// Platforms is WHERE THE THING CAN EXIST AT ALL (the loophole half's same-named
	// field, same semantics: `<goos>` or `<goos>/<goarch>` entries, absent =
	// everywhere). Read by TWO kinds, and the field is declared once because it is one
	// question: for `service` it is where the daemon can run, and for `program` it is
	// where the VENDOR PUBLISHES A BUILD.
	//
	// The service half is still CARRIED VERBATIM — no consumer reads it yet. The
	// program half has one: GenerateAgentLaunchers declines to write a launcher for a
	// program this machine is not in the list of, which is what the field bought (this
	// doc said "not consumed by this build" of both halves until the program half
	// landed). Until then `platforms` on a `program` decoded clean and was dropped by
	// InstallContributions — accepted-and-ignored, the shape this schema refuses
	// everywhere else, and it cost a red CI job: an arm64 Linux jail selecting `omp`
	// ran the install and met the vendor's own `unsupported platform linux-arm64`
	// refusal the first time the agent was used.
	//
	// Its closed GOOS/GOARCH vocabulary is deliberately NOT re-enumerated here:
	// packdecl is dependency-free, and a second spelling of
	// internal/loopholedecl's list is exactly the drift the one-vocabulary rule
	// exists to prevent. Whoever builds the consumer imports the same list. What IS
	// checked here is the shape a list can be wrong in without the vocabulary
	// (validateContribution) — and the reason a misspelled GOOS is not the silent
	// nothing loopholedecl's closed list exists to prevent is that the decline NAMES
	// the declared set beside this machine's platform, so `linux-x64` is read next to
	// `linux/amd64` in one sentence.
	Platforms []string `json:"platforms,omitempty"`
	// Serves is the CAPABILITIES — named jobs — this service implements
	// (docs/reference/pack-system.md), the same open vocabulary the loophole
	// half declares. Carried verbatim; `supersedes` against a served capability is
	// the consumer that will read it.
	Serves []string `json:"serves,omitempty"`
	// Settings is the config keys THIS service owns, mirroring the loophole
	// half's `settings` declarations (internal/loopholedecl.Setting). Carried
	// verbatim — the resolved-settings-file machinery is the consumer's, and no
	// shipped service declares a key in this build.
	Settings []ServiceSetting `json:"settings,omitempty"`

	// --- profile (docs/reference/providers.md#declaring-and-selecting-a-profile) ---
	// Provider is the profile's WHOLE BODY since OQ-PT8 shrank the kind (providers.md#oq-pt8
	// is the ruling): a profile is a NAMED SELECTION OVER A PROVIDER —
	// `name` is the selector the user types, `provider` is what it selects — and
	// everything a `kind: "profile"` used to carry besides (a config patch, launch
	// flags, an env map) was never a profile at all. Those are CONTRIBUTIONS GATED ON A
	// PROFILE NAME, which is the `profile` modifier above; the decomposition table in
	// §5.2 is the migration, and the `bedrock` profile is its one worked case (packs/claude's
	// when the migration ran; packs/bedrock ships it since docs/reference/providers.md BR-D15).
	//
	// MANDATORY (§5.2 property 3): a profile naming no provider is the two-meanings
	// problem the definition exists to end, and the mandatory declaration is what makes
	// the modifier's name reference something — an unmatched name becomes diagnosable
	// instead of silently inert (stringly-typed-references-principle.md).
	//
	// It names an entry of the composed `providers` table, resolved at launch — not a
	// credential and not a host read, which is why the kind makes no host-access claim.
	Provider string `json:"provider,omitempty"`
	// EnforceModels is a profile's model-list enforcement switch (ProfileContribution's), a
	// profile FIELD like `via` rather than a provider option: it decides whether a narrowed
	// list refuses, which is a fact about the selection, not a knob the provider declares.
	// Absent means on. `profile` only; refused on every other kind.
	EnforceModels *bool `json:"enforce_models,omitempty"`
	// RequiresProvider is a TOMBSTONE for the name the field carried before OQ-PT8:
	// decodable, so a manifest written against the old shape gets the migration named
	// (retiredFieldProblems) instead of the strict decoder's bare `json: unknown field`.
	// Nothing reads the value — a profile does not REQUIRE a provider, it IS a selection
	// of one, which is why the name changed rather than only the field's neighbours.
	RequiresProvider string `json:"requires_provider,omitempty"`
	// Launch and Env are TOMBSTONES for the two body halves the profile kind used to
	// carry and no kind carries any more — `launch` was profile-only from the start, and
	// `env`'s kind spells its map `vars`. Both are refused with the migration named
	// (retiredFieldProblems) rather than left to an unhelpful unknown-field error. Raw
	// json, because a tombstone's job is to be SEEN and refused, never understood — and
	// the old env map's null-means-unset decoder (EnvValue) dies with the body that
	// needed it.
	Launch json.RawMessage `json:"launch,omitempty"`
	Env    json.RawMessage `json:"env,omitempty"`

	// --- mcp-auth (docs/design/mcp-auth-sharing.md §6) ---
	// The agent-neutral shape of this pack's native MCP sign-in store. It is schema metadata,
	// not a live store read or sharing behavior.
	MCPAuthStore                string         `json:"store,omitempty"`
	MCPAuthFormat               string         `json:"format,omitempty"`
	MCPAuthEntriesAt            []string       `json:"entries_at,omitempty"`
	MCPAuthCompanions           [][]string     `json:"companions,omitempty"`
	MCPAuthEmptyStore           string         `json:"empty_store,omitempty"`
	MCPAuthLock                 *MCPAuthLock   `json:"lock,omitempty"`
	MCPAuthFields               *MCPAuthFields `json:"fields,omitempty"`
	MCPAuthRereadsBeforeRefresh bool           `json:"rereads_before_refresh,omitempty"`
	MCPAuthLoginHint            string         `json:"login_hint,omitempty"`
	MCPAuthUnsupportedReason    string         `json:"unsupported_reason,omitempty"`

	// MCPSignInBundle is populated only by the grouped TOML reader.
	MCPSignInBundle *MCPSignInBundle `json:"-"`

	// Raw carries kind-specific structured payloads that do not fit a scalar field
	// — a `config` contribution's surface definition (the agentcfg surface schema),
	// decoded by internal/agentcfg/manifest, and an `mcp` contribution's server
	// entry, in mcp_servers' shape (Manifest.MCPContributions, packdecl.go), kept as RawMessage
	// so packdecl stays free of an engine dependency (same reason Manifest.Surfaces
	// is RawMessage).
	Raw json.RawMessage `json:"config,omitempty"`

	// --- directory: read-only agent directory map (docs/reference/agent-directory-map.md) ---
	// At (declared above) names an owned home-relative root; AddsTo adds entries under
	// another pack's owned root. MeasuredAgainst records the vendor version the map was
	// surveyed against. DirectoryClass/DirectoryCredential/DirectoryNote apply to an opaque
	// or single-file root; DirectoryEntries maps root-relative paths/globs to DirectoryEntry.
	AddsTo              string                    `json:"adds_to,omitempty"`
	MeasuredAgainst     string                    `json:"measured_against,omitempty"`
	DirectoryClass      string                    `json:"class,omitempty"`
	DirectoryCredential bool                      `json:"credential,omitempty"`
	DirectoryNote       string                    `json:"note,omitempty"`
	DirectoryEntries    map[string]DirectoryEntry `json:"entries,omitempty"`
}

// viaDelivery is one value of the closed `via` enum: the name a pack author writes on
// a `program` contribution, and the legacy Install.Kind the jail's installer renders
// it as.
type viaDelivery struct {
	name        string
	installKind string
}

// knownVias is THE authority for the `via` vocabulary, closed in the same sense
// kinds.go's kind set is closed — core has to know how to DELIVER a mechanism before a
// pack may name it, so a value outside this list is not a mechanism yolo can install.
//
// It exists as one list because the set had been spelled independently in three places
// — unknownViaSkip (packdecl.go), InstallContributions and validateContribution — with
// nothing coupling them. Measured: teaching BOTH switches in this file a third value
// left every test green while the tolerant decoder, which the in-jail read goes
// through, still dropped every contribution using it. The author would have seen a
// manifest that validated, and the jail would have installed nothing, with the skip
// note the only evidence and no test able to see the disagreement.
//
// Declaration order is the order the diagnostics list them in (KnownVias), so it is
// the order a pack author reads in an error message; it is not otherwise meaningful.
var knownVias = []viaDelivery{
	{name: "npm", installKind: "npm"},
	{name: "installer", installKind: "native"},
	// A FORK (fork.go): three names for one mechanism, `via: "source"` → Install.Kind
	// "source" → receipt `kind: "build"` (entrypoint.ReceiptKindBuild).
	{name: ViaSource, installKind: InstallKindSource},
	// A program built from its pack's own tree (packtree.go, BG-D1): the source launcher delivers
	// it as it delivers a fork, but its bytes are the pack's, not a pinned address's.
	{name: ViaPack, installKind: InstallKindSource},
	// A program fetched host-side from a Homebrew tap (brew.go, PT-D13): the host runs the user's
	// brew and admits verified bytes into the tap store; jails receive them read-only, and
	// `yolo host` runs brew's own copy.
	{name: ViaBrew, installKind: InstallKindBrew},
}

// KnownVia reports whether v names a delivery mechanism this build knows. An empty
// string is NOT known — a program that names no mechanism installs nothing, and it is
// a hard problem on both decode paths rather than version skew (unknownViaSkip).
func KnownVia(v string) bool {
	for _, d := range knownVias {
		if d.name == v {
			return true
		}
	}
	return false
}

// KnownVias returns the closed via set in declaration order, for diagnostics and
// tests. Callers join it into their own sentence ("npm or installer").
func KnownVias() []string {
	out := make([]string, len(knownVias))
	for i, d := range knownVias {
		out[i] = d.name
	}
	return out
}

// viaList renders the closed set the way the validator's diagnostics name it
// ("npm, installer or source"), so the message cannot outlive the vocabulary it quotes.
func viaList() string {
	vias := KnownVias()
	if len(vias) < 2 {
		return strings.Join(vias, "")
	}
	return strings.Join(vias[:len(vias)-1], ", ") + " or " + vias[len(vias)-1]
}

// NpmPackageProblem reports why an npm `package` selector is unusable, or "" when its
// SHAPE is fine.
//
// A SHAPE check and deliberately nothing more. It refuses the spellings npm itself
// refuses — whitespace, a quote, a doubled `@` — and asks no further question: whether
// the name exists, whether the version resolves, and whether a range is a good idea are
// registry and policy questions, and a manifest validator that answered them would
// either need the network or would encode a version policy nobody ruled on. Anything
// npm would accept, this accepts: `@scope/name`, `@scope/name@1.2.3`, `name@latest`,
// `name@^1.0.0` all pass.
//
// It exists because the field was checked for PRESENCE ONLY, and the value's next reader
// is the in-jail launcher, where diagnosis is worst. internal/entrypoint's splitNpmSpec
// returns the version selector VERBATIM by design (npm accepts an exact version, a
// dist-tag and a range in the same position, and choosing between them is not that
// function's business), so npmInstallSpec reconstructs a typo like `foo@@1.2.3`
// unchanged and hands it to `npm install -g` inside the container — a failure the pack
// author never sees. The shape is knowable on the HOST, at authoring time, from the
// string alone; that is what this moves.
//
// Version-invariant, like validateSupersedes' rules and unlike a closed enum: every
// spelling refused here is a typo both ends of a version boundary agree about, so it is
// safe on the tolerant decode path too and cannot become the `tier` incident again.
func NpmPackageProblem(pkg string) string {
	if pkg == "" {
		return "" // empty is the required-field check's own message
	}
	for _, r := range pkg {
		switch {
		case unicode.IsSpace(r):
			return fmt.Sprintf("contains whitespace (U+%04X) — npm resolves the whole string as "+
				"one package selector, so a space makes it name nothing", r)
		case r == '"' || r == '\'' || r == '`':
			return fmt.Sprintf("contains a quote (%q) — a selector is not shell-quoted; the "+
				"quote would become part of the package name npm looks up", r)
		case r < 0x20 || r == 0x7f:
			return fmt.Sprintf("contains a control character (U+%04X)", r)
		}
	}
	// A DOUBLED `@` ANYWHERE, tested as a substring rather than only at the separator
	// position. `@` is legal in exactly two places — a scope's leading character and the
	// one version separator — so two adjacent ones are never a selector npm resolves,
	// whether they land as `foo@@1.2.3` (an empty version) or `@@scope/name` (a scope
	// whose name starts with `@`). One substring test covers both, and a positional
	// version would have to re-derive splitNpmSpec's separator rule to say less.
	//
	// A TRAILING `@` is deliberately NOT refused: `npm install foo@` is an error, but the
	// value never reaches npm that way — internal/entrypoint's splitNpmSpec reads it as
	// "no version at all", on the stated grounds that the author's evident intent is the
	// unversioned package, so npmInstallSpec renders `foo@latest`. Refusing here would
	// break an accommodation that already ships, which is stricter than the shapes npm
	// itself refuses.
	if strings.Contains(pkg, "@@") {
		return "has a doubled \"@\" — `@` is legal only as a scope's first character and as " +
			"the one version separator, so `name@@1.2.3` asks npm for an empty version"
	}
	return ""
}

// installKindFor returns the legacy Install.Kind a via renders as, and "" for a via
// this build does not know (including the empty one). The empty result is what makes
// an unknown mechanism inert downstream rather than mis-installed.
func installKindFor(via string) string {
	for _, d := range knownVias {
		if d.name == via {
			return d.installKind
		}
	}
	return ""
}

// Contributions returns the pack's declared contributions. THE accessor every
// read path uses — the legacy-shaped projections below (InstallContributions,
// HostFileContributions, …) are all derived from it, so a consumer that wants
// "the installs" or "the host files" reads them without touching the manifest
// shape.
func (m *Manifest) Contributions() []Contribution {
	return m.Contributes
}

// The projections below group the flat contributions by kind into the per-effect
// shapes core consumes (Install, HostFile, Mount, ...), so a caller that wants "the
// install" or "the host files" reads them through one accessor rather than
// filtering the contribution list itself.

// InstallContributions returns EVERY program contribution as a legacy Install, in
// declaration order. Empty when the pack declares none.
//
// Plural because a pack declaring two programs means two programs. This used to
// `return` inside the loop and hand back only the FIRST, so a pack wanting
// `shellcheck` + `shfmt` (or `jq` + `yq`) silently got a launcher for one of them —
// while DepRequirements below looped to completion, so the HOST path already reported
// both. The jail was the side dropping data, with no diagnostic.
//
// `program` is CombineExclusive by BIN NAME, not per pack (kinds.go): two packs both
// installing `fzf` is still a collision, one pack installing two different bins never
// was. And since the launchers moved to ~/.yolo/bin/launch — ordered after /bin — N
// launchers carry no more shadowing risk than one.
func (m *Manifest) InstallContributions() []Install {
	var out []Install
	for _, c := range m.Contributions() {
		// A NEED installs nothing (OQ-PS11): another selected pack's recipe provides it, or
		// the binary is already on PATH, and either way no launcher is this pack's to write.
		if !c.Provides() {
			continue
		}
		// A FORK INSTALLS NOTHING OF ITS OWN (FP-D5): its program is the base's, and it reaches
		// every reader through the copy of the base's contribution the selection rewrites
		// (packload.ApplyForks), which carries no fork_of. Projecting this one as well would
		// give one bin two programs — two launchers, two footprint owners, two agent names.
		if c.IsFork() {
			continue
		}
		in := Install{Bin: c.Bin, Flags: c.Flags, NodeFloor: c.NodeFloor}
		// The KIND comes from the closed via table, never from a case in this switch:
		// that is the coupling to KnownVia, and it is what stops this projection from
		// learning a mechanism the decoders would still drop (see knownVias). A via
		// this build does not know renders an empty Kind — inert, not mis-installed.
		in.Kind = installKindFor(c.Via)
		// The update verb is projected for EVERY via, not inside the switch below: it
		// names what the PROGRAM does to itself, so it is orthogonal to how the program
		// arrived. An npm-delivered CLI with a working self-update verb is a real case,
		// and a projection that only carried it for installers would silently discard
		// it (OQ-PD14).
		in.UpdateVerb = c.Update
		in.UpdateProbeURL = m.UpdateProbeByBin[c.Bin]
		// The pre-launch refresh too, for the same reason: it is what the PROGRAM does to
		// its own add-ons, whichever mechanism delivered the program. Copied rather than
		// aliased, so a consumer that edits its Install cannot reach back into the manifest.
		if c.Refresh != nil {
			r := Refresh{Argv: append([]string(nil), c.Refresh.Argv...), Lock: c.Refresh.Lock,
				DueOnChange: append([]string(nil), c.Refresh.DueOnChange...)}
			if len(r.DueOnChange) == 0 {
				r.DueOnChange = nil
			}
			if o := c.Refresh.OnlyIf; o != nil {
				r.OnlyIf = &RefreshOnlyIf{Files: append([]string(nil), o.Files...),
					ProjectFiles: append([]string(nil), o.ProjectFiles...), Contains: append([]string(nil), o.Contains...)}
			}
			// The pack's session homes, so a watched file resolves in the session's own copy
			// (Refresh.SessionHomes).
			r.SessionHomes = m.SessionHomes()
			in.Refresh = &r
		}
		// The probe arguments and the temporary-directory caches too, for the same reason: what
		// the PROGRAM answers at once and where it caches what it compiles, whichever mechanism
		// delivered it. Copied, for Refresh's reason.
		if len(c.ProbeArgs) > 0 {
			in.ProbeArgs = append([]string(nil), c.ProbeArgs...)
		}
		if amv, ok := m.AdvisoryMinVersionByBin[c.Bin]; ok {
			cp := amv
			in.AdvisoryMinVersion = &cp
		}
		if c.HerdrAgent != nil {
			in.HerdrAgent = *c.HerdrAgent
		}
		if len(c.ResumeArgs) > 0 {
			in.ResumeArgs = append([]string(nil), c.ResumeArgs...)
		}
		if len(c.TempCaches) > 0 {
			in.TempCaches = append([]string(nil), c.TempCaches...)
		}
		if len(c.SandboxTmpdirEnv) > 0 {
			in.SandboxTmpdirEnv = append([]string(nil), c.SandboxTmpdirEnv...)
		}
		// The platform list is projected for EVERY via, for UpdateVerb's reason: it
		// names where the VENDOR publishes, which is a fact about the program rather
		// than about how it arrives. An npm package with per-platform optional
		// dependencies and a curl-piped installer refuse on the same machine for the
		// same reason, and a projection carrying it for one of them would leave the
		// other's decline unexpressible.
		in.Platforms = c.Platforms
		// The install hints too, for every via: they are the program's OTHER recipes, which the
		// user's provisioner order may rank above the one this projection installs
		// (docs/reference/provisioner-sets.md PS-D12). Copied, for Refresh's reason.
		if len(c.InstallHints) > 0 {
			in.InstallHints = make(map[string]string, len(c.InstallHints))
			for k, v := range c.InstallHints {
				in.InstallHints[k] = v
			}
		}
		// The model menu too, for every via: it is what the PROGRAM prints and reads, whichever
		// mechanism delivered it. Copied, for Refresh's reason.
		if c.ModelMenu != nil {
			m := *c.ModelMenu
			m.Catalog = append([]string(nil), c.ModelMenu.Catalog...)
			m.Flag = append([]string(nil), c.ModelMenu.Flag...)
			m.Clear = append([]string(nil), c.ModelMenu.Clear...)
			if len(m.Clear) == 0 {
				m.Clear = nil
			}
			if c.ModelMenu.Set != nil {
				m.Set = make(map[string]string, len(c.ModelMenu.Set))
				for k, v := range c.ModelMenu.Set {
					m.Set[k] = v
				}
			}
			in.ModelMenu = &m
		}
		// The pack's session homes with it, so the menu's files resolve in the session's own copy
		// (ModelMenu.SessionHomes). Outside the block above, whose `m` is the menu.
		if in.ModelMenu != nil {
			in.ModelMenu.SessionHomes = m.SessionHomes()
		}
		// The launch selection too, for the model menu's reason, and copied for Refresh's.
		in.LaunchSelection = c.LaunchSelection.clone()
		if in.LaunchSelection != nil && !c.IsFork() {
			in.LaunchSelection.Computed = m.launchComputedFor(c.Bin)
		}
		if c.HostWrapper != nil {
			hw := *c.HostWrapper
			in.HostWrapper = &hw
		}
		switch c.Via {
		case "npm":
			in.Package = c.Package
			// Inside the switch: validation refuses the field on every other via, since its
			// entries are relative to the directory npm installs the package into.
			if len(c.ModelCatalog) > 0 {
				in.ModelCatalog = append([]string(nil), c.ModelCatalog...)
			}
		case "installer":
			in.InstallerURL = c.URL
			// Inside the switch, unlike the verb: only the native launcher prunes, and
			// validation refuses the field on every other via.
			in.VersionsDir = c.VersionsDir
			// Inside the switch for VersionsDir's reason: only the native launcher runs an
			// installer. Copied, for Refresh's reason.
			if len(c.InstallerEnv) > 0 {
				in.InstallerEnv = make(map[string]string, len(c.InstallerEnv))
				for k, v := range c.InstallerEnv {
					in.InstallerEnv[k] = v
				}
			}
		case ViaSource:
			// A base program the fork rewrite replaced the delivery of: the fork's address,
			// recipe and outputs, and the fork pack's name for every line that says whose
			// bytes these are. Copied, so an Install edited by a consumer cannot reach back.
			in.Source, in.Build, in.ForkedBy, in.ForkRoot = c.Source, c.Build, c.ForkedBy, c.ForkRoot
			in.ForkPatchBranchDir = c.ForkPatchBranchDir
			in.ForkPatchBranchRepoIdentity = c.ForkPatchBranchRepoIdentity
			in.Produces = append([]string(nil), c.Produces...)
			in.Inputs = append([]string(nil), c.Inputs...)
			in.BuildCaches = CloneBuildCaches(c.BuildCaches)
			// A patched fork's series directory and follow rule ride along, so every reader of
			// the program can tell a patched fork from a plain one (Install.IsPatchedFork).
			in.Patches, in.Follow, in.PatchBranch = c.Patches, c.Follow, c.PatchBranch
		case ViaPack:
			// A PACK-TREE program (packtree.go): its source directory, its program file and its
			// build line, and the two paths its store entry holds, synthesized from the bin. No
			// Source, ForkedBy or pin: IsPackTree keeps every fork reader away from it. Copied,
			// for Refresh's reason.
			in.PackFrom, in.PackRun, in.Build = c.From, c.Run, c.Build
			in.Produces = PackTreeProduces(c.Bin)
			in.BuildCaches = CloneBuildCaches(c.BuildCaches)
			if len(c.Prebuilt) > 0 {
				in.Prebuilt = make(map[string]PrebuiltBuild, len(c.Prebuilt))
				for k, v := range c.Prebuilt {
					in.Prebuilt[k] = v
				}
			}
		case ViaBrew:
			// A HOMEBREW TAP program (brew.go, PT-D11, PT-D13): `formula` is the one spelling,
			// and the brew install hint is derived from it automatically.
			in.Formula = c.Formula
			in.BrewPath = c.Path
			if c.Formula != "" {
				in.InstallHints = map[string]string{"brew": c.Formula}
			}
		}
		out = append(out, in)
	}
	return out
}

// DepRequirement is one binary a pack needs on the host, with the per-manager package
// names that provide it (env-manager plan Phase 6). Below the jail notch, where yolo
// bakes no image, this is what a dep check probes for and, if missing, turns into a
// runnable install line.
type DepRequirement struct {
	// Bin is the binary that must be on PATH (e.g. "psql").
	Bin string
	// Hints maps a host package manager to the package providing Bin. May be empty:
	// then yolo can report Bin missing but not a remedy.
	Hints map[string]string
	// SelfInstall is the command the PACK ITSELF declares for this binary, derived from a
	// `program` contribution's via/url/package — `npm install -g <pkg>`, or for an installer
	// URL the download-check-run command InstallerRemedy spells. Empty for a need (a
	// `program` with no recipe), which by definition installs nothing, and for a program with no recognized
	// `via`.
	//
	// It exists because routing a tool with a FIRST-PARTY installer through a distro
	// package manager is a staleness trap: measured 2026-08-02, nixpkgs was current for
	// claude-code/codex/pi-coding-agent and 16 releases behind for github-copilot-cli
	// (1.0.61 vs 1.0.77), with nothing in the packaging to say which. The pack already
	// declares the tool's own updater — the mechanism these CLIs are designed around — so
	// that is the remedy to lead with, and no new schema is needed to know it.
	//
	// It is a SUGGESTION the user runs, never something yolo runs. A curl-to-shell is a
	// different trust proposition from `brew install` (yolo already flags an installer URL
	// `⚠ review` in the footprint), and running one is env-manager Phase 4.3's
	// confirm-gated territory.
	SelfInstall string
	// SelfInstallVia is the `via` SelfInstall was derived from ("npm" or "installer"), "" when
	// there is no SelfInstall. The host dependency gate reads it to run an installer's remedy with
	// no terminal (docs/reference/provisioner-sets.md PS-D1), a fact about the remedy's kind that the
	// command string must not be parsed to recover.
	SelfInstallVia string
	// Platforms is a `program` contribution's `platforms` — where its vendor publishes a build
	// — and empty for a need, which installs nothing and so has no vendor to ask.
	// UnpublishedReason is the only reader.
	Platforms []string
	// Need is true for a `program` entry with no recipe (Contribution.IsNeed): the binary must
	// already be on PATH, or come from another selected pack's recipe. The host notches read it
	// where `requires` used to be the kind they keyed on — a need gets no install offer of its own.
	Need bool
}

// UnpublishedReason is Install.UnpublishedReason for this requirement: why its program cannot be
// installed on goos/goarch, or "" when it can (or it is a need). The one installable-
// program predicate, asked of the host dep probe's projection of the same contribution.
func (d DepRequirement) UnpublishedReason(goos, goarch string) string {
	return unpublishedReason(d.Platforms, goos, goarch)
}

// selfInstallCommand derives the pack's OWN install command for a program contribution, or
// "" when the kind/via carries none. Kept beside the via/url/package field docs because
// that is where a reader looks for what those fields mean.
func selfInstallCommand(c Contribution) string {
	if !c.Provides() {
		return "" // a need installs nothing; that is the whole difference
	}
	switch c.Via {
	case "npm":
		if c.Package == "" {
			return ""
		}
		return "npm install -g " + c.Package
	case "installer":
		if c.URL == "" {
			return ""
		}
		return InstallerRemedy(c.URL)
	case ViaSource:
		// A fork has no command a user could run on the host: it is built in a capture jail
		// and never on the host (§12), and the host notch's copy is not built yet.
		return ""
	case ViaBrew:
		if c.Formula == "" {
			return ""
		}
		return "brew install " + c.Formula
	}
	return ""
}

// InstallerCheckVerb is the `yolo internal` verb an installer remedy checks its download with
// (InstallerRemedy), dispatched in internal/cli on this constant.
const InstallerCheckVerb = "installer-check"

// InstallerRemedy is the host's remedy for a `via: installer` program: DOWNLOAD, CHECK, RUN, in
// one subshell, never a pipe into a shell (docs/reference/provisioner-sets.md PS-D4):
//
//	(f=$(mktemp) && trap 'rm -f "$f"' EXIT && curl -fsSL <url> -o "$f" &&
//	 yolo internal installer-check <url> "$f" && bash "$f" </dev/null)
//
// BASH runs the script, as the jail's launcher runs it (_run_installer), and not `sh`: GitHub's
// copilot installer and Claude Code's are bash scripts (a bash array, `[[ =~ ]]`), and where
// /bin/sh is dash (Debian, Ubuntu) `sh "$f"` stopped at the first bash-only line and installed
// nothing. A POSIX installer runs under bash unchanged. The command line around the script stays
// POSIX, because the dependency gate runs it with `sh -c`.
//
// The check (internal/installerbody) refuses a web page, a binary or non-text bytes naming the
// URL, as the jail's launcher refuses them, where a pipe handed an ELF body to `sh` for a shell
// error that did not say which URL served it. The prompt prints exactly this command, so the
// dependency rule's "the exact command each install would run" holds as written. The subshell
// scopes the temp file's removal and keeps the command safe to paste: its `trap` and any early
// exit end the subshell, not the user's shell. `</dev/null` is PS-D1's stdin half; the gate runs
// the whole command with no controlling terminal as well (DepRequirement.SelfInstallVia).
//
// The URL is shell-quoted where it lands, which a plain URL does not change. `yolo` is found on
// the PATH the remedy runs with; where there is none the check cannot run, and the `&&` chain
// then runs nothing.
func InstallerRemedy(url string) string {
	u := shquote.Quote(url)
	return `(f=$(mktemp) && trap 'rm -f "$f"' EXIT && curl -fsSL ` + u + ` -o "$f" && yolo internal ` +
		InstallerCheckVerb + ` ` + u + ` "$f" && bash "$f" </dev/null)`
}

// DepRequirements returns every program contribution, recipe and need alike, as the host-dep
// requirements the dep checker probes. A contribution with no hints still needs its bin,
// but yolo has no remedy to offer, so it is reported as unprobeable-remedy rather than
// omitted — the caller decides. Only contributions with a Bin are returned.
//
// A need is here for the reason it exists: below the jail notch yolo bakes no image, so
// "this binary must exist" is the same host question as "yolo would install this", and
// answering it through a second probe would let the two disagree. The two shapes differ in
// what they do to a JAIL (a recipe gets a launcher, a need gets an assertion), not in what
// they ask of a host.
func (m *Manifest) DepRequirements() []DepRequirement {
	var out []DepRequirement
	for _, c := range m.Contributions() {
		if c.Kind != KindProgram {
			continue
		}
		// A fork's bin is its base's, and the base pack's program (rewritten with the fork's
		// delivery) is the one requirement for it: counted here as well it would be a second
		// report of one binary, attributed to a pack that installs nothing.
		if c.Bin == "" || c.IsFork() {
			continue
		}
		hints := c.InstallHints
		if c.Via == ViaBrew && c.Formula != "" {
			hints = map[string]string{"brew": c.Formula}
		}
		d := DepRequirement{Bin: c.Bin, Hints: hints, SelfInstall: selfInstallCommand(c)}
		if d.SelfInstall != "" {
			d.SelfInstallVia = c.Via
		}
		d.Platforms = c.Platforms // nil on a need, which takes no platforms
		d.Need = c.IsNeed()
		out = append(out, d)
	}
	return out
}

// RequiredBins returns this pack's NEEDS — its `program` entries with no recipe — in
// declaration order. Distinct from DepRequirements (which folds these in with the recipes
// for the host probe) because the JAIL asserts only these: a recipe's bin that is absent is
// normal, since its launcher installs it on first use. Whether another selected pack
// provides a need is packload.ResolveProgramNeeds' question, not this manifest's.
func (m *Manifest) RequiredBins() []DepRequirement {
	var out []DepRequirement
	for _, c := range m.Contributions() {
		if !c.IsNeed() || c.Bin == "" {
			continue
		}
		out = append(out, DepRequirement{Bin: c.Bin, Hints: c.InstallHints, Need: true})
	}
	return out
}

// AutonomyPosture is one side of an autonomy contribution (§4.2): the config-managed
// keys and launch flags that express either the autonomous (no-prompts) or guarded
// (prompts-on) posture for the pack's agent. A config patch on a surface the SAME pack owns
// folds into that surface's managed layer (keyed by "agent/name"), and one on a surface
// another pack owns contributes keys as a config-overlay does; launch flags merge into the
// binary's launch flags. It is not a second config writer — it is a notch-gated patch.
type AutonomyPosture struct {
	// configLocations is the source row for each surface DTO in Config. Grouped TOML
	// retains these separately because Config stays engine-neutral JSON.
	configLocations []ManifestLocation
	configReplaces  []bool
	// Config patches config surfaces while the notch selects this posture. Reuses the config
	// surface schema — agent/name identify the target surface, path and codec are required as
	// for every surface entry, managed carries the keys — kept as RawMessage for the same
	// reason config's Raw is: packdecl stays free of the agentcfg engine dependency, and the
	// engine decodes it.
	//
	// AN ENTRY'S TARGET DECIDES WHICH OF TWO THINGS IT IS:
	//
	//   - On a surface THIS pack declares, it folds into that surface's MANAGED layer
	//     (packload.SurfacesFor), above capture and host: the pack asserting its own
	//     permission keys per notch (claude's bypass keys in a jail, its prompts at the host).
	//   - On a surface ANOTHER pack declares, it is a POSTURE OVERLAY — a term coined by
	//     docs/reference/pack-system.md (notch-scoped OQ-3's build, NS-D19) for a
	//     config-overlay body gated on the posture. It takes the config-overlay path
	//     (packoverlay.Collect): the same owner check, the same fold slot BELOW the owner's
	//     managed ("owner still wins"), the same later-wins order at the autonomy
	//     contribution's position, the same `config-overlay:<pack>` provenance. It is how a
	//     personal or company pack sets another pack's setting for one confinement only — a
	//     scalar only the host gets (`guarded`), or only a jail (`autonomous`) — without editing
	//     the owner or spelling a notch name. It contributes KEYS, so config-overlay's
	//     refusals apply to it: `defaults`, `mode`, `retireOnFirstRender` and `readsHost` are
	//     refused, `managed` must be non-empty, and its `path` and `codec` must be the owner's
	//     (manifest.DecodePostureOverlay, packoverlay.Collect). An ownerless one is inert and
	//     reported as an `autonomy` orphan at a notch that selects its posture.
	//
	// An older build reading a posture overlay folds it nowhere, which FAILS CLOSED: the key
	// renders at no notch rather than at every one.
	Config json.RawMessage `json:"config,omitempty"`
	// Launch is the flags to inject for a binary in this posture (e.g.
	// ["--dangerously-skip-permissions"] for autonomous, [] for guarded).
	Launch []AutonomyLaunch `json:"launch,omitempty"`
	// Lists are this posture's POSTURE LISTS — a term coined by
	// docs/reference/pack-system.md, posture lists for a `config-list` body declared
	// inside a posture: entries appended to an array of a pack-owned surface ONLY while the
	// notch selects this posture. `guarded.lists` therefore reach the host notch (and an
	// unset target) and no jail; `autonomous.lists` reach every jail and not the host.
	//
	// A POSTURE LIST MAY NAME ANOTHER PACK'S SURFACE, as a posture overlay (Config) may. It is
	// the same cross-pack join a `config-list` is (packoverlay.Collect places both through one
	// pass, against one owner set): an append cannot contend, because the fold dedups by whole
	// value, so two packs' lists on one array never collide. That is what lets a personal pack
	// give a surface another pack owns a host-only entry (pi-automode in pi's `packages`, the
	// design's motivating case) without editing the owner, and without spelling a notch name
	// in a manifest. Use a list for an array entry and a posture overlay for a key: a key in
	// `managed` REPLACES an array whole.
	//
	// Each entry is validated by config-list's own rules (configListBodyProblems). An older
	// build reading a manifest that carries this field drops it (DecodeTolerant ignores an
	// unknown nested field), which FAILS CLOSED: the entry renders nowhere rather than at
	// every notch.
	Lists []PostureList `json:"lists,omitempty"`
}

// PostureList is one config-list body inside an autonomy posture (AutonomyPosture.Lists):
// the same three fields a `config-list` contribution carries, with the posture it sits under
// as its only gate.
type PostureList struct {
	// Surface is the target surface identity, "agent/name". Parsed by the collector
	// (manifest.ParseSurfaceID), exactly as a config-list's is.
	Surface string `json:"surface,omitempty"`
	// Path is the RFC 6901 JSON Pointer to the array — Contribution.Path's rules.
	Path string `json:"path,omitempty"`
	// Add is the entries — Contribution.Add's rules: required, a JSON array, no null inside.
	Add json.RawMessage `json:"add,omitempty"`
}

// Posture names one side of an autonomy contribution: the key it is spelled under in a
// manifest, and the label a report names it by.
type Posture string

// The two postures. The notch's confinement profile picks one through its AgentAutonomy bit
// (render.ProfileFor): autonomous at jail, guest and preview; guarded at host and unset.
const (
	PostureAutonomous Posture = "autonomous"
	PostureGuarded    Posture = "guarded"
)

// PostureOf returns the posture an autonomy policy bit selects — PostureFor's selection as a
// value, for the readers that hold a declaration's posture rather than a manifest.
func PostureOf(autonomy bool) Posture {
	if autonomy {
		return PostureAutonomous
	}
	return PostureGuarded
}

// AutonomyLaunch is a per-binary launch-flag set within a posture. Grouped launch rows carry
// their own source and replacement metadata so a consumer can fold them without collapsing rows.
type AutonomyLaunch struct {
	Bin   string   `json:"bin"`
	Flags []string `json:"flags,omitempty"`
	// Subcommands are the words that, as argv[1], run a subcommand of Bin that does NOT take
	// these flags in front of it: a launch whose first argument is one of them gets nothing
	// from this row (packload.InjectLaunchFlags), at every carrier — the host rewrite, the
	// generated launcher and wrapper, and the interactive alias, which is withheld for such a
	// bin so the launcher decides per invocation. A program whose root options belong to its
	// interactive mode only needs it: Muse Code refuses `muse --yolo exec …` with `unknown
	// argument 'exec'`, so an unconditional prefix broke every `muse <subcommand>` in a jail.
	// Each word is compared with argv[1] exactly as typed. An older build reading this field
	// ignores it (DecodeTolerant drops an unknown nested field) and prefixes the flags to
	// every invocation, which is the behavior before the field existed.
	Subcommands []string         `json:"subcommands,omitempty"`
	Origin      ManifestOrigin   `json:"-"`
	Location    ManifestLocation `json:"-"`
	Replace     bool             `json:"-"`
}

// AutonomyContribution is a pack's autonomy declaration: the two postures. Returns nil
// when the pack declares none (every pack that never touches permission posture).
type AutonomyContribution struct {
	Autonomous *AutonomyPosture
	Guarded    *AutonomyPosture
}

// AutonomyContributions returns the pack's autonomy declaration, or nil when it declares
// no autonomy contribution. A decoded manifest carries at most one: the strict decoder
// refuses a second and the tolerant one drops it (validateSingleAutonomy). For a manifest
// built by hand this reads the FIRST, as ListContributions does.
func (m *Manifest) AutonomyContributions() *AutonomyContribution {
	for _, c := range m.Contributions() {
		if c.Kind != KindAutonomy {
			continue
		}
		return &AutonomyContribution{Autonomous: cloneAutonomyPosture(c.Autonomous), Guarded: cloneAutonomyPosture(c.Guarded)}
	}
	return nil
}

func cloneAutonomyPosture(p *AutonomyPosture) *AutonomyPosture {
	if p == nil {
		return nil
	}
	out := *p
	out.Config = append(json.RawMessage(nil), p.Config...)
	out.Launch = append([]AutonomyLaunch(nil), p.Launch...)
	for i := range out.Launch {
		out.Launch[i].Flags = append([]string(nil), p.Launch[i].Flags...)
		out.Launch[i].Subcommands = append([]string(nil), p.Launch[i].Subcommands...)
	}
	out.Lists = append([]PostureList(nil), p.Lists...)
	for i := range out.Lists {
		out.Lists[i].Add = append(json.RawMessage(nil), p.Lists[i].Add...)
	}
	out.configLocations = append([]ManifestLocation(nil), p.configLocations...)
	out.configReplaces = append([]bool(nil), p.configReplaces...)
	return &out
}

// PostureFor returns the posture selected by an autonomy policy: the autonomous posture
// when autonomy is true, the guarded posture otherwise. Returns nil when the pack has no
// autonomy contribution or the selected posture is empty.
func (m *Manifest) PostureFor(autonomy bool) *AutonomyPosture {
	ac := m.AutonomyContributions()
	if ac == nil {
		return nil
	}
	if autonomy {
		return ac.Autonomous
	}
	return ac.Guarded
}

// OptionDefault is one value in a provider's `options` map — the profile surface the
// provider declares (ProviderContribution.Options). It must tell a JSON null from an
// empty string, and it carries that distinction as an explicit bit rather than letting
// map[string]string collapse the null to "".
//
// THE NULL MEANS *DECLARED, NO DEFAULT* — a decision on the record rather than an
// accident of sharing a decoder (docs/reference/providers.md §"How the table composes",
// the options-map carve-out): an option a profile may set, and whose absence hands the
// derive nothing. It is NOT the merge-patch delete convention that null carries almost
// everywhere else in this config. The reason to depart: un-declaring an option is
// something nobody wants (an unset option already reaches the derive as nothing, so a
// user gains nothing by removing one their provider offers), while "keep the option,
// drop the default" is a real override — and since the two readings would otherwise
// pick different behaviours for the same syntax, the rule is written into the type's own
// documentation, which is the place a reader lands when they ask what the null did.
//
// The empty STRING, by contrast, is a real default: an option whose default is "".
type OptionDefault struct {
	// Defaulted is true only when the JSON value was a string — the option HAS a
	// default, and Value is it. False (a JSON null) leaves the option declared and
	// defaultless: a profile may set it, and until one does the derive reads nothing.
	Defaulted bool
	// Value is the default the profile inherits when it does not state the option
	// itself. Consulted only when Defaulted is true.
	Value string
}

// UnmarshalJSON accepts a JSON string or a JSON null, and refuses everything else — a
// number or a bool in an options map is an author's typo, and a silent false would turn
// it into an option that quietly has no default.
func (v *OptionDefault) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*v = OptionDefault{}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*v = OptionDefault{Defaulted: true, Value: s}
	return nil
}

// OptionDefaultFromValue lowers an ALREADY-DECODED JSON value into an OptionDefault —
// the same rule UnmarshalJSON applies, for the one place a provider's options arrive
// without going through this package's decoder: the user's `providers` entry, which
// internal/config holds as an OrderedMap and validates field by field.
//
// It is the entry point on purpose, not a convenience. The two spellings of a provider
// (a pack's manifest and a user's config entry) are the same entry in the same composed
// table, so "what may sit in an options map" cannot be two predicates without the two
// layers drifting into accepting different files. ok=false refuses the value, and the
// caller words the refusal; the RULE — string, or null meaning declared-no-default, and
// nothing else — is stated once, here and in UnmarshalJSON, which this function mirrors
// value for value.
func OptionDefaultFromValue(v any) (OptionDefault, bool) {
	switch t := v.(type) {
	case nil:
		return OptionDefault{}, true
	case string:
		return OptionDefault{Defaulted: true, Value: t}, true
	}
	return OptionDefault{}, false
}

// ProfileContribution is one named selection over a provider: the name it answers to —
// the selector the user writes in `profile` or `-p` — and the provider it selects.
// That is the whole kind (OQ-PT8); a body lives on the contributions the `profile`
// modifier gates, not here.
type ProfileContribution struct {
	Name string
	// Via names the SERVICE PACK that carries this profile's agent traffic (OQ-WG6/WG7),
	// "" for the agent's own client. Selecting the profile adds that pack the way `needs`
	// does, and the agent's derive is handed the service's per-agent URL (ctx.via_url).
	Via string
	// Provider is MANDATORY (§5.2 property 3): the schema refuses a declaration without
	// one, so a ProfileContribution in memory always carries a selection. It is what the
	// lowering reads and what ResolveProfiles resolves the option map against.
	Provider string
	// EnforceModels is the profile's model-list ENFORCEMENT SWITCH
	// (docs/design/model-lists-and-pickers.md MM-D5, OQ-WG3's switch): nil or true means on,
	// the default. On, every refusal yolo installs for a narrowed list refuses a model
	// outside it; off, the list only shapes the agents' menus.
	EnforceModels *bool
}

// Profiles returns every profile the pack declares, in declaration order — which is the
// later-wins fold order, so it must not be normalized here.
//
// A SLICE, not a first-match accessor: a pack may ship as many selections as it has
// intentions (`bedrock` and `glm` on one pack is the ordinary case). The name is
// sole-owned WITHIN the pack (validateProfileNames), so the slice never carries two
// entries a ProfileFor lookup would have to choose between.
func (m *Manifest) Profiles() []ProfileContribution {
	var out []ProfileContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindProfile {
			continue
		}
		out = append(out, ProfileContribution{Name: c.Name, Provider: c.Provider, Via: c.Via,
			EnforceModels: c.EnforceModels})
	}
	return out
}

// ProfileFor returns the pack's profile declaration named by `name`, or nil when the pack
// declares none — the shape the launch disclosure keys off ("did any selected pack DECLARE
// this selection?"), beside DeclaredProfileNames, the union a selected name must answer to.
//
// The selector is the name the user chose (`profile`, `-p`), which is what makes
// this the open-selector twin of PostureFor(autonomy bool): same body, different
// authority for the choice (§3.1).
func (m *Manifest) ProfileFor(name string) *ProfileContribution {
	for _, c := range m.Contributions() {
		if c.Kind != KindProfile || c.Name != name {
			continue
		}
		return &ProfileContribution{Name: c.Name, Provider: c.Provider, Via: c.Via,
			EnforceModels: c.EnforceModels}
	}
	return nil
}

// ProviderEndpoint is one protocol's half of a provider: the URL that speaks it and the
// wire protocol that URL speaks. Both are SERVICE facts — the same for every user of the
// provider — which is why a pack may declare them and why neither can carry a credential
// (validateContribution refuses userinfo in a base_url for exactly that reason).
type ProviderEndpoint struct {
	// BaseURL is the endpoint's root URL. Must be http/https and carry no userinfo —
	// `https://user:tok@host/v1` is a credential in a file a pack ships to strangers.
	BaseURL string `json:"base_url,omitempty"`
	// WireAPI is the wire protocol that URL speaks, named in yolo's CANONICAL protocol
	// vocabulary — one of the closed set KnownWireAPIs returns, the same enum the
	// `providers` config key composes into: the enum that tightens one tightens both
	// (internal/config's validateWireAPI asks packdecl for the set), or the two validators
	// would disagree about what a provider is. It is a protocol name, NOT a wire value:
	// nothing consumes it verbatim. Each agent's derive translates it into that agent's
	// own spelling and emits no entry at all for a protocol that agent cannot speak
	// (docs/reference/providers.md §3.4 / OQ-PT1).
	WireAPI string `json:"wire_api,omitempty"`
}

// ProviderContribution is one provider a pack ships: a name and the service facts that
// go with it. The credential is deliberately absent — the only key-shaped field is the
// NAME of the variable the user hydrates.
type ProviderContribution struct {
	Name string
	// SelectName is the user's `name` for the provider (RC-D68): when set, the only name the
	// provider's own configuration answers to in a selection, in place of Name. Agent configs,
	// environment variables and config paths keep Name.
	SelectName string
	// Aliases are names for exactly the provider's own configuration (RC-D68).
	Aliases []string
	Model   string
	// Via is the optional service pack that carries this provider's traffic.
	Via           string
	Variants      map[string]ProviderVariant
	VariantOrder  []string
	EveryModel    *ProviderModel
	ModelRows     map[string]ProviderModel
	ModelOrder    []string
	Endpoints     map[string]ProviderEndpoint
	APIKeyEnvName EnvNames
	// Inherits is the provider this one inherits from; see Contribution.ProviderInherits.
	Inherits string
	// Platform is what service this provider is (OQ-BR2); see the field's own comment on
	// Contribution.
	Platform string
	Region   string
	// RegionEnvName makes a region its platform's launch requirement; see the field's own
	// comment on Contribution.
	RegionEnvName []string
	// RegionFile is where the platform's agents keep a region the environment does not carry;
	// see the field's own comment on Contribution.
	RegionFile   *RegionFile
	Models       map[string]string
	ModelOptions ModelFacts
	// Options is the profile surface this provider declares — the key set a profile for
	// it may carry, with each option's default. The profile-schema owner (OQ-CS4); see
	// the field's own comment on Contribution for why it is flat and what null means.
	Options map[string]OptionDefault
	// Capabilities are the named jobs this provider performs for itself — §6.1 clause 1's
	// provider-block half. It composes into the launch's providers table under the same
	// `capabilities` key a user's own entry declares, so the two layers merge like every
	// other field rather than needing a reader each.
	Capabilities []string
	// PinnedEndpoint pins the provider's address against the user layer; see the field's own
	// comment on Contribution.
	PinnedEndpoint bool
}

// Providers returns every provider the pack ships, in declaration order.
//
// A SLICE, not a first-match accessor like AutonomyContributions: the exclusivity this
// kind is sole-owned under is per NAME, so a pack declaring two DIFFERENT providers is
// the ordinary multi-provider pack and nothing here may fold them into one. The same
// name twice is the collision, and that is validateContributions' to refuse — it can see
// the siblings, which an accessor cannot.
func (m *Manifest) Providers() []ProviderContribution {
	var out []ProviderContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindProvider {
			continue
		}
		out = append(out, ProviderContribution{
			Name:           c.Name,
			SelectName:     c.ProviderSelectName,
			Aliases:        append([]string(nil), c.ProviderAliases...),
			Model:          c.ProviderModel,
			Via:            c.Via,
			Variants:       c.ProviderVariants,
			VariantOrder:   append([]string(nil), c.ProviderVariantOrder...),
			EveryModel:     c.EveryProviderModel,
			ModelRows:      c.ProviderModels,
			ModelOrder:     append([]string(nil), c.ProviderModelOrder...),
			Endpoints:      c.Endpoints,
			APIKeyEnvName:  c.APIKeyEnvName,
			Inherits:       c.ProviderInherits,
			Platform:       c.Platform,
			Region:         c.Region,
			RegionEnvName:  c.RegionEnvName,
			RegionFile:     c.RegionFile,
			Models:         c.Models,
			ModelOptions:   c.ModelOptions,
			Options:        c.Options,
			Capabilities:   c.Capabilities,
			PinnedEndpoint: c.PinnedEndpoint,
		})
	}
	return out
}

// NativeCapabilities returns the capability set this pack declares for the BUILT-IN
// authentication source of the program it installs at bin — §6.1 clause 1's pack.json
// half, and the only declaration a launch with no active profile can resolve to.
//
// Keyed by BIN rather than by an agent field, because a program contribution has no
// `agent`: the bin IS the agent's name in this vocabulary, which is the same identity
// packload.AgentEnv discovers its env producer through ("the one selected pack that
// installs the agent's CLI"). A pack that installs no CLI declares no built-in source
// and answers nothing here — right for the declarative-facts packs (zai, kilo), whose
// whole content is a provider and a profile.
//
// First match wins and the loop does not merge two: `program` is CombineExclusive per
// bin, so a second contribution naming one bin is a collision the loader already refuses.
func (m *Manifest) NativeCapabilities(bin string) []string {
	if bin == "" {
		return nil
	}
	for _, c := range m.Contributions() {
		if c.Provides() && c.Bin == bin {
			return c.Capabilities
		}
	}
	return nil
}

// HoldsProviderSets reports whether the program this pack installs at bin declares
// `provider_sets` (docs/reference/providers.md AP-D2): whether its agent may be handed
// an active set of more than one profile. Keyed by bin for NativeCapabilities' reason.
func (m *Manifest) HoldsProviderSets(bin string) bool {
	if bin == "" {
		return false
	}
	for _, c := range m.Contributions() {
		if c.Provides() && c.Bin == bin {
			return c.ProviderSets
		}
	}
	return false
}

// HasProviderConsumerSurface reports whether the program this pack installs at bin
// declares any provider or model consumer surface: protocols, built_in_providers,
// platform_switches, provider_sets, needs_model_list, reads_shared_models,
// launch_selection, model_menu, provider_env, or provider_keys. Non-LLM utility
// programs (such as MCP servers or CLI tools that declare none of these) return false.
func (m *Manifest) HasProviderConsumerSurface(bin string) bool {
	if m == nil || bin == "" {
		return false
	}
	if _, hasProviderEnv := m.ProviderEnvByBin[bin]; hasProviderEnv || len(m.ProviderKeys(bin)) > 0 {
		return true
	}
	for _, c := range m.Contributions() {
		if !c.Provides() || c.Bin != bin {
			continue
		}
		return len(c.Protocols) > 0 ||
			c.BuiltInProviders != nil ||
			len(c.PlatformSwitches) > 0 ||
			c.ProviderSets ||
			len(c.NeedsModelList) > 0 ||
			c.ReadsSharedModels ||
			c.LaunchSelection != nil ||
			c.ModelMenu != nil
	}
	return false
}

// AdapterPair is the protocol pair an adapter converts: the wire it reads and the wire it
// speaks. Both names are ENDPOINT KEYS — the same vocabulary `protocols` and a provider's
// `endpoints` map use — because the whole point is that the three declarations compare.
type AdapterPair struct {
	// From is the protocol the adapter's upstream speaks: a provider offering this is one
	// the adapter can front.
	From string `json:"from"`
	// To is the protocol the adapter itself serves at Address: an agent speaking this can
	// be pointed there.
	To string `json:"to"`
	// FromPlatforms are provider PLATFORMS (a provider's `platform`, OQ-BR2's marker) whose
	// providers the adapter fronts though they name no `from` endpoint: the service the
	// declaring pack contributes reaches such a provider itself, composing the upstream from
	// the provider's own facts. packs/wire-bridge's `openai -> anthropic` adapter declares
	// "aws-bedrock": the wire bridge reaches Bedrock runtime's OpenAI-compatible route at an
	// address it composes from the provider's region, because a pack cannot know the region
	// (docs/design/wire-bridge-gateway.md §2.1, WG-I39). The address composed onto such a
	// provider is marked for a profile that routes through that service alone (a `via`
	// naming its pack), because an agent with its own client for the platform uses that
	// client on every other profile.
	//
	// ONLY BESIDE A SERVICE: a remote gateway or a proxy the user runs cannot compose an
	// upstream for a provider that names none, so adapterProblems refuses the list on a pack
	// that contributes no `service`. An open vocabulary like `platform` itself: a platform the
	// service does not reach composes an address it idles on, saying why.
	FromPlatforms []string `json:"from_platforms,omitempty"`
}

// AdapterContribution is one protocol conversion a pack declares: the pair and the address.
//
// A SLICE accessor, like Providers() and Services(): exclusivity is per PAIR, so one pack
// declaring several conversions is ordinary (the shipped bridge declares two) and nothing
// here may fold them. The same pair twice within one pack is validateAdapterPairs' to
// refuse — it can see the siblings, which an accessor cannot.
type AdapterContribution struct {
	From, To, Address string
	// FromPlatforms is AdapterPair.FromPlatforms: the platforms whose providers count as
	// offering From.
	FromPlatforms []string
}

// Adapters returns every protocol conversion the pack declares, in declaration order.
func (m *Manifest) Adapters() []AdapterContribution {
	var out []AdapterContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindAdapter || c.Adapts == nil {
			continue
		}
		out = append(out, AdapterContribution{
			From: c.Adapts.From, To: c.Adapts.To, Address: c.Address,
			FromPlatforms: c.Adapts.FromPlatforms,
		})
	}
	return out
}

// SpokenProtocols returns the wire protocols the program this pack installs at bin
// speaks, in the declared preference order — the agent half of the resolver's three
// declarations (docs/reference/protocol-resolution.md#the-three-declarations).
//
// Keyed by BIN, and discovered exactly as NativeCapabilities is, for that accessor's
// reason: a `program` contribution has no `agent` field, the bin IS the agent's name in
// this vocabulary, and it is the identity packload.AgentEnv already finds an env producer
// through. A pack that installs no CLI answers nothing here — right for the
// declarative-facts packs (zai, kilo), which speak for a provider and never for an agent.
//
// NIL IS "UNCONSTRAINED", not "speaks nothing": the empty list is refused at authoring
// time (protocolsProblems), so nil can only mean the pack declared no preference, which
// the degenerate-inputs table resolves DIRECT for every provider. A caller must not read
// nil as an empty set and refuse on it.
//
// First match wins and the loop does not merge two: `program` is CombineExclusive per bin,
// so a second contribution naming one bin is a collision the loader already refuses.
func (m *Manifest) SpokenProtocols(bin string) []string {
	if bin == "" {
		return nil
	}
	for _, c := range m.Contributions() {
		if c.Provides() && c.Bin == bin {
			return c.Protocols
		}
	}
	return nil
}

// ServiceJailDaemon is a service's IN-JAIL half: an argv run under the existing
// `yolo-jaild supervise` machinery, composed into YOLO_JAIL_DAEMONS in the loophole
// JailDaemon wire shape VERBATIM — {name, cmd, restart} (wire-bridge.md §5). The env
// var is ONE frozen contract with ONE writer (internal/loopholes' runtimeArgsFor,
// read in-jail by the supervisor's ParseEnv), and a service's daemon joins the same
// list through that writer rather than forking it: the source-skew gate cannot see
// an env contract, so the two halves of any shape change must land together.
//
// REQUIREMENT (OQ-HD4, ruled 2026-10-15, docs/reference/host-daemon-ownership.md#OQ-HD4): a
// service's jail daemon is a REQUEST-SCOPED FORWARDER THAT HOLDS NO UNFLUSHED STATE, the same
// requirement loopholedecl.JailDaemon states. Its authoritative state is host-side, so it is
// stopped without a drain (the supervisor's SIGTERM, five seconds, SIGKILL teardown, a container
// stop, any reclaim of an orphan), and there is no graceful-stop key, by ruling. A daemon that
// would need one does not fit this declaration: a declaration problem, not a silent data loss.
type ServiceJailDaemon struct {
	// Cmd is the argv, run as-is in the jail. No tokens are substituted — a
	// service has no module dir to resolve against, unlike the loophole
	// half's {jail_loophole_dir}.
	Cmd []string `json:"cmd"`
	// Restart is the supervisor's restart policy: "always", "on-failure" (the
	// default) or "no" — the same three values, and the same default, the
	// loophole jail_daemon's restart carries (internal/loopholedecl.ValidRestarts;
	// the supervisor's ParseEnv is the reader for both).
	Restart string `json:"restart,omitempty"`
}

// ServiceHostDaemon is a service's HOST half, run by internal/launchservice as a child of the
// one host or macos-user launch whose agent is paired through the service (or, for a pure
// worker, beside its command: HS-D29), for that launch's lifetime
// (docs/reference/host-notch-services.md OQ-HS3, OQ-HS4). The launch hands it its address and
// caller token in a 0600 input file, never on the argv, and stops it when the command exits.
// A host half runs for a pack yolo ships or a local one (packload.Pack.MayRunHostHalf); a
// fetched pack's is refused by name (HS-D27, OQ-HS5), and on macos-user its service's jail
// daemon then runs in the guest instead, unless the service declares an Endpoint, which the
// guest declines whatever its host half's admission (launchservice.AdmitServiceHosts;
// macos-user-provisioning.md JD-9 (b)). One that dies while its agent runs is restarted on
// its address under the service's `jail_daemon.restart`, "on-failure" when it declares none
// (HS-D28).
type ServiceHostDaemon struct {
	// Cmd is the argv. Its first word must be `yolo`, which the launch resolves to its own
	// binary (execx.SelfExecArgv): the host ships only `yolo`, and host daemons are
	// `yolo internal daemon <name>`. No token is substituted.
	Cmd []string `json:"cmd"`
}

// ServiceSetting is one config key a service owns, mirroring the loophole half's
// `settings` declaration (internal/loopholedecl.Setting: key, type, scope,
// default, description). Carried verbatim — the resolved-settings-file machinery
// is the consumer's, so the type vocabulary is NOT re-enumerated here for the
// same reason Platforms' is not: one list, one drift to fear.
type ServiceSetting struct {
	// Key is the name a config supplies under the service's settings namespace.
	Key string `json:"key"`
	// Type is the value type the declaration implies (loopholedecl's four-value
	// set: string | bool | int | string_list). Required once a consumer resolves
	// settings; carried verbatim until then.
	Type string `json:"type"`
	// Scope is who the key is shared across ("user" | "workspace" in the loophole
	// half's vocabulary). Empty means the consumer's default.
	Scope string `json:"scope,omitempty"`
	// Default is the value carried when no config supplies one, in the declared
	// type's JSON shape. Omitted is the type's zero, same as the loophole half.
	Default any `json:"default,omitempty"`
	// Description is the one-line human summary. Optional.
	Description string `json:"description,omitempty"`
}

// ServiceContribution is one service a pack contributes: the §2.1 service half,
// carried as one value so a consumer reads the daemon, the endpoint and the
// declaration-side facts (platforms, serves, settings) from one accessor rather
// than filtering Contribution entries itself — the same shape rule the provider
// projection follows.
type ServiceContribution struct {
	Name       string
	JailDaemon *ServiceJailDaemon
	HostDaemon *ServiceHostDaemon
	Endpoint   string
	ViaAddress string
	Platforms  []string
	Serves     []string
	Settings   []ServiceSetting
}

// Services returns every service the pack declares, in declaration order.
//
// A SLICE, not a first-match accessor: exclusivity for this kind is per NAME, so
// a pack contributing two DIFFERENT services is ordinary and nothing here may
// fold them. The same name twice within one pack is validateContributions' to
// refuse (validateServiceNames), which can see the siblings — an accessor cannot.
func (m *Manifest) Services() []ServiceContribution {
	var out []ServiceContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindService {
			continue
		}
		out = append(out, ServiceContribution{
			Name:       c.Name,
			JailDaemon: c.JailDaemon,
			HostDaemon: c.HostDaemon,
			Endpoint:   c.Endpoint,
			ViaAddress: c.ViaAddress,
			Platforms:  c.Platforms,
			Serves:     c.Serves,
			Settings:   c.Settings,
		})
	}
	return out
}

// DefaultSkillsDir is the conventional pack-relative directory a `skills`
// contribution reads when it declares no `from` — and what a zero-ceremony pack (a
// bare skills/ dir, no manifest at all) uses. Every pack yolo ships relies on it.
const DefaultSkillsDir = "skills"

// SkillsSource is the pack-relative source directory THIS skills contribution reads:
// its declared `from`, or DefaultSkillsDir when absent.
//
// It exists because `from` used to be accepted and silently ignored on `skills` — all
// three readers (two on the jail path, one at the host) hardcoded "skills" — so a pack
// declaring `{"kind":"skills","from":"my-skills"}` got skills/ read instead, with no
// warning. One resolver, called by every reader, is what keeps the three from drifting
// again; the shape mirrors hostBriefingProse's `from`-first-then-convention precedence
// for `briefing`.
//
// Kind is NOT checked here: it is a method on the contribution the caller has already
// filtered by kind, and returning "skills" for a `files` contribution would be a worse
// answer than trusting the caller. Callers that hold a whole manifest use
// SkillsSources.
func (c Contribution) SkillsSource() string {
	if c.IsSourcedSkill() {
		return ""
	}
	if c.From != "" {
		return c.From
	}
	return DefaultSkillsDir
}

// SkillsSources returns the resolved pack-relative source dir of every `skills`
// contribution, in declaration order, deduplicated.
//
// Deduplicated as a FALLBACK only. Two content contributions naming one source are refused
// on the strict path (validateDuplicateContentSources, docs/reference/pack-system.md#oq-pb5 —
// several audiences are one `agents` list), but the tolerant in-jail decode runs no sibling
// checks, and there a repeat is still ONE tree to read: the jail path stages the union of
// these into a per-pack dir, so a repeat would copy the same content twice for no effect.
//
// EMPTY for a pack with no `skills` contribution, and that is load-bearing rather than
// incidental: the jail's zero-ceremony merge reads DefaultSkillsDir for such a pack, so
// the caller supplies that fallback (see run.packSkillSourceDirs) instead of this
// returning a source the manifest never claimed.
func (m *Manifest) SkillsSources() []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range m.Contributions() {
		if c.Kind != KindSkills || c.IsSourcedSkill() {
			continue
		}
		src := c.SkillsSource()
		if seen[src] {
			continue
		}
		seen[src] = true
		out = append(out, src)
	}
	return out
}

// DefaultBriefingDir is the conventional pack-relative DIRECTORY a pack ships briefing prose
// from: every regular *.md directly inside it (docs/reference/pack-system.md#briefing-directory, #oq-pb1). It sits
// beside DefaultSkillsDir for the reason that directory exists — a component directory is a
// location only yolo reads, where a root instruction file is also read by every agent working
// in the pack's repository (P1).
//
// It is a directory rather than a root BRIEFING.md because one file cannot be the unit per-file
// governance routes (docs/reference/pack-system.md#briefing-governance), and because uppercase root Markdown is the repository's grammar,
// which is how AGENTS.md acquired its second reader.
const DefaultBriefingDir = "briefing"

// repositoryInstructionFiles are the basenames agent tools read as a REPOSITORY'S OWN
// instructions, wherever in a tree they sit. Copilot CLI alone reads all three
// (the retired briefing-defaults design's prior-art survey). Exact case: that is how the tools match them.
var repositoryInstructionFiles = []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md"}

// RepositoryInstructionFileNames returns the basenames RepositoryInstructionFile refuses, in a
// fresh slice. For a reader that has to ENUMERATE them — `yolo pack lint` naming a root file it
// will not ship — rather than test one path.
func RepositoryInstructionFileNames() []string {
	return append([]string(nil), repositoryInstructionFiles...)
}

// RepositoryInstructionFile reports whether the pack-relative path rel has a basename an agent
// tool reads as a repository's own instructions: AGENTS.md, CLAUDE.md or GEMINI.md, exact case.
//
// THE ONE AUTHORITY FOR P1 ("one file, one reader", docs/reference/pack-system.md#oq-pb2): such a
// file is never a briefing SOURCE — not as a declared `from` (validateContribution refuses it)
// and not inside DefaultBriefingDir (packload.LoadDir refuses it). At ANY depth, because the
// tools read those names in subdirectories too, so depth does not make one safe, and an allowed
// exception is how the dual use comes back one pack at a time.
//
// It is about SOURCES only. A DESTINATION is a path in an agent's home, and five shipped ones
// end in AGENTS.md because that is the file those agents read; `after: "host:AGENTS.md"` names a
// host file. Neither is a source, and neither is asked.
func RepositoryInstructionFile(rel string) bool {
	if rel == "" {
		return false
	}
	base := path.Base(path.Clean(rel))
	for _, n := range repositoryInstructionFiles {
		if base == n {
			return true
		}
	}
	return false
}

// ConventionalBriefingFile reports whether the pack-relative path rel has the SHAPE of a
// conventional briefing source: `briefing/<name>.md`, exactly one level inside
// DefaultBriefingDir, matching `*.md` with Go's path.Match semantics. Case-sensitive on both
// halves — `Briefing/x.md` and `briefing/x.MD` are not the convention.
//
// Shape only, deliberately. Whether the file exists, is regular and non-empty is the reader's
// question, and a reserved basename inside the directory (`briefing/AGENTS.md`) answers TRUE
// here and is refused by packload.LoadDir — which is where "this file is in the convention AND
// may not be" becomes one message naming the move, instead of a file that silently fails to
// match anything.
func ConventionalBriefingFile(rel string) bool {
	if rel == "" {
		return false
	}
	clean := path.Clean(rel)
	dir, base := path.Split(clean)
	if dir != DefaultBriefingDir+"/" {
		return false
	}
	ok, _ := path.Match("*.md", base)
	return ok
}

// SourceKey is the cleaned pack-relative source THIS content contribution names — the key
// per-file governance matches on (docs/reference/pack-system.md#briefing-governance, #briefing-r4) and OQ-PB5 refuses a
// duplicate of.
//
//   - A declared `from` is path.Clean'd, so `./briefing/a.md` and `briefing/a.md` are one key.
//   - An omitted `from` on `skills` is DefaultSkillsDir: the skills tree is ONE unit, so
//     `{"kind":"skills"}` and `{"kind":"skills","from":"skills"}` name the same source.
//   - An omitted `from` on `briefing` is "": it names the REMAINDER of DefaultBriefingDir —
//     every file no sibling names — which is not a path, and must never compare equal to one.
//
// Kind is otherwise NOT checked, and neither is `agent`: a destination sources nothing (P5), so
// a caller asking for a destination's key has already made the mistake this cannot repair.
func (c Contribution) SourceKey() string {
	if c.From == "" {
		if c.Kind == KindSkills {
			return DefaultSkillsDir
		}
		if c.Kind == KindBriefing && c.Derive != "" {
			return DefaultBriefingDir + "/" + c.Derive + ".md"
		}
		return ""
	}
	return path.Clean(c.From)
}

// IsBriefingProducer reports whether c declares a Lua-computed briefing producer
// (`kind: "briefing"` content with `derive` set).
func (c Contribution) IsBriefingProducer() bool {
	return c.Kind == KindBriefing && c.Agent == "" && c.Derive != ""
}

// BriefingRead declares one core-owned access source a briefing producer may read.
type BriefingRead struct {
	Access   string `json:"access,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

// ContributionReads holds the `reads` declaration for either `instructions` (workspace-relative
// file patterns) or a `briefing` producer (core-owned access sources).
type ContributionReads struct {
	Patterns []string
	Access   []BriefingRead
}

func (r ContributionReads) IsZero() bool {
	return len(r.Patterns) == 0 && len(r.Access) == 0
}

func (r ContributionReads) Clone() ContributionReads {
	return ContributionReads{
		Patterns: append([]string(nil), r.Patterns...),
		Access:   append([]BriefingRead(nil), r.Access...),
	}
}

func (r ContributionReads) MarshalJSON() ([]byte, error) {
	if len(r.Access) > 0 {
		return json.Marshal(r.Access)
	}
	if len(r.Patterns) > 0 {
		return json.Marshal(r.Patterns)
	}
	return []byte("null"), nil
}

func (r *ContributionReads) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*r = ContributionReads{}
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return err
	}
	if len(items) == 0 {
		*r = ContributionReads{}
		return nil
	}
	first := bytes.TrimSpace(items[0])
	if len(first) > 0 && first[0] == '{' {
		access := make([]BriefingRead, 0, len(items))
		for _, item := range items {
			var br BriefingRead
			dec := json.NewDecoder(bytes.NewReader(item))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&br); err != nil {
				return err
			}
			access = append(access, br)
		}
		*r = ContributionReads{Access: access}
		return nil
	}
	var patterns []string
	if err := json.Unmarshal(trimmed, &patterns); err != nil {
		return err
	}
	*r = ContributionReads{Patterns: patterns}
	return nil
}

// ReservedBriefingSourceProblem is the refusal for a briefing SOURCE whose basename is a
// repository instruction file (RepositoryInstructionFile), naming the move. field labels the
// problem ("contributes[2].from", or a pack-relative location for a file found inside
// DefaultBriefingDir); rel is the offending pack-relative path.
//
// Exported so packload.LoadDir's refusal of `briefing/AGENTS.md` spells the same remedy as the
// manifest's: one ruling (OQ-PB2), one sentence.
func ReservedBriefingSourceProblem(field, rel string) string {
	clean := path.Clean(rel)
	base := path.Base(clean)
	target := DefaultBriefingDir + "/prose.md"
	msg := fmt.Sprintf("%s %q: a file named %s is a repository's own agent instructions — agent "+
		"tools read that name at any depth — so yolo never ships it as pack prose. ", field, rel, base)
	if dir, _ := path.Split(clean); dir == DefaultBriefingDir+"/" {
		return msg + fmt.Sprintf("Rename it inside %s/, e.g. `git mv %s %s`, and point any "+
			"\"from\" naming it at %q", DefaultBriefingDir, shquote.Quote(clean), target, target)
	}
	return msg + fmt.Sprintf("Move the prose under %s/ with another name, e.g. `git mv %s %s`, "+
		"then set from = %q — or drop \"from\", and this entry carries every "+
		"%s/*.md no other entry names", DefaultBriefingDir, shquote.Quote(clean), target, target,
		DefaultBriefingDir)
}

// contentNoun names what a content contribution of kind k ships, for a refusal that has to
// spell the addressed alternative.
func contentNoun(k Kind) string {
	switch k {
	case KindBriefing:
		return "prose"
	case KindSkills:
		return "skills"
	}
	return "tree"
}

// orPlaceholder returns v, or placeholder when v is empty — for a refusal that echoes a field
// the author may not have written.
func orPlaceholder(v, placeholder string) string {
	if v == "" {
		return placeholder
	}
	return v
}

// LoopholeSources returns the pack-relative module directory of every `loophole`
// contribution, in declaration order, deduplicated.
//
// THE accessor for the kind, and deliberately the ONLY thing this package offers for it:
// what a loophole DOES lives in <from>/loophole.toml, which is outside pack.json and
// therefore outside this package's reach (it has no pack root and no internal imports —
// kinds.go). Everything else — the footprint claims, the approval strings, discovery —
// goes through packload, which has a Root and may import internal/loopholedecl.
//
// Deduplicated because two contributions naming one module are one loophole; the exclusivity
// rule is per NAME, and the same `from` twice is a repeat of one declaration rather than a
// self-collision. (Two DIFFERENT `from` paths with the same basename IS a self-collision, and
// it is not detectable here — a basename is not the loophole name until the manifest's own
// `name` has been read and agreed with it. That check belongs to the launch pre-flight.)
func (m *Manifest) LoopholeSources() []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range m.Contributions() {
		if c.Kind != KindLoophole || c.From == "" {
			continue
		}
		if seen[c.From] {
			continue
		}
		seen[c.From] = true
		out = append(out, c.From)
	}
	return out
}

// HostFileContributions returns the reads-host contributions as legacy HostFiles.
func (m *Manifest) HostFileContributions() []HostFile {
	var out []HostFile
	for _, c := range m.Contributions() {
		if c.Kind == KindReadsHost {
			out = append(out, HostFile{From: c.Host, To: c.Into})
		}
	}
	return out
}

// HostMountContributions returns the mount contributions as {From (host-home
// source), To (/ctx destination)} pairs. Unlike reads-host the source may be a
// directory and the destination is an arbitrary /ctx path. Origin-gated: the
// caller honors these unconditionally since OQ-TP9 retired the origin gate
// (packload.HonoredHostFiles).
func (m *Manifest) HostMountContributions() []HostFile {
	var out []HostFile
	for _, c := range m.Contributions() {
		if c.Kind == KindMount {
			out = append(out, HostFile{From: c.Host, To: c.Into, Optional: c.Optional, SamePlatform: c.SamePlatform})
		}
	}
	return out
}

// EnvContribution is one `kind: "env"` declaration as the env fold consumes it: the
// vars it sets and, when it is gated, the one gate — a profile name or a provider platform.
type EnvContribution struct {
	Vars map[string]string
	// WhenMount is the contribution's `when_mount`, "" when it names no delivered mount. It
	// is kept beside the gates so a fold and a static disclosure see the same declaration.
	WhenMount string
	// JailOnly is the contribution's `jail_only` fact, kept so a fold can withhold it on
	// unconfined `yolo host` exactly as the declaration says.
	JailOnly bool
	// Bin marks a private client-specific projection, excluded from ordinary env folds.
	Bin string
	// Profile is the NAME gate, "" when the contribution carries none. MANDATORY to be
	// resolvable: the name is a reference into the declared profile set (§5.2 property
	// 3), so an unmatched name is inert rather than an error — the same skip the
	// config-overlay gate applies, for the same reason.
	Profile string
	// Platform is the PROVIDER gate (docs/reference/providers.md OQ-BR8,
	// ruled 2026-09-29), "" when the contribution carries none: the contribution reaches each
	// agent whose selected profile resolves to a provider declaring this platform, whatever
	// that profile is named and whoever declared the provider. It is how a pack's provider
	// fact keys on the provider rather than on a profile name — aws-auth's credentials pointer
	// reaches `-p bedrock`, a user's own `bedrock-sso` profile over the same provider, and a
	// user's own provider with "platform": "aws-bedrock" alike. An unknown platform is inert.
	// At most one of Profile and Platform is set (validateContribution).
	Platform string
	// ServedBy is the contribution's `served_by`, "" when it points at no yolo daemon.
	ServedBy string
	// RegionProfileSetting is the contribution's `region_profile_setting`, "" when it names none.
	RegionProfileSetting string
}

// Gated reports whether the contribution carries a gate at all.
func (e EnvContribution) Gated() bool { return e.Profile != "" || e.Platform != "" }

// GateLabel is the gate in words, for a line that says when the contribution is delivered:
// `profile "bedrock"` or `platform "aws-bedrock"`, "" for an ungated one.
func GateLabel(profile, platform string) string {
	switch {
	case platform != "":
		return "platform " + strconv.Quote(platform)
	case profile != "":
		return "profile " + strconv.Quote(profile)
	}
	return ""
}

// EnvServedBy maps each variable an UNCONDITIONAL `env` contribution declares with
// `served_by` to the jail daemon it points at, later contributions winning a key exactly as
// EnvContributions merges the values. A gated contribution's is on its EnvContribution. nil
// when no unconditional contribution declares one.
func (m *Manifest) EnvServedBy() map[string]string {
	var out map[string]string
	for _, c := range m.Contributions() {
		if c.Kind != KindEnv || c.Profile != "" || c.Platform != "" {
			continue
		}
		for k := range c.Vars {
			if c.Bin != "" {
				continue
			}
			if c.ServedBy == "" {
				if out != nil {
					delete(out, k)
				}
				continue
			}
			if out == nil {
				out = map[string]string{}
			}
			out[k] = c.ServedBy
		}
	}
	return out
}

// EnvContributions returns every UNCONDITIONAL env contribution's vars merged into one
// map, later contributions winning a key. Static values only — no host reads — so this is
// never origin-gated. The one interpolation, loopholedecl.TokenListen beside `served_by`, is
// returned UNRESOLVED here: the credential scope resolves it to the served address of the
// daemon at launch (packload's servedFold). Returns nil when no pack sets env.
//
// A gated env contribution — `profile` or `platform` — is NOT in here, and that is the
// accessor's whole contract: folding a gated declaration unconditionally would make the gate
// a decoration. Its entries come back from GatedEnvContributions, whose consumer decides
// whether the gate holds — which is why no reader of this map has to know the gate exists.
func (m *Manifest) EnvContributions() map[string]string {
	var out map[string]string
	for _, c := range m.Contributions() {
		if c.Kind != KindEnv || c.Profile != "" || c.Platform != "" {
			continue
		}
		if c.Bin != "" || c.WhenMount != "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		for k, v := range c.Vars {
			out[k] = v
		}
	}
	return out
}

// GatedEnvContributions returns the env contributions a gate holds — a `profile` name or a
// provider `platform` — in declaration order, the later-wins order the unconditional map
// above folds in. Each entry carries its own gate; whether it holds is the caller's question,
// because the answer depends on the launch's selection, which the manifest does not see.
//
// A `when_mount` contribution is NOT in here, whether or not it is gated: its variables are
// set only when the named mount crossed, which only WhenMountEnvContributions carries. Folding
// it from this view would export the variable with no delivery fact behind it.
func (m *Manifest) GatedEnvContributions() []EnvContribution {
	var out []EnvContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindEnv || c.Bin != "" || c.WhenMount != "" || (c.Profile == "" && c.Platform == "") {
			continue
		}
		out = append(out, EnvContribution{Vars: c.Vars, Profile: c.Profile, Platform: c.Platform,
			JailOnly: c.JailOnly, ServedBy: c.ServedBy, RegionProfileSetting: c.RegionProfileSetting})
	}
	return out
}

// WhenMountEnvContributions returns every env contribution that names a mount (`when_mount`),
// gated or ungated, in declaration order, each carrying its facts as declared: the mount it
// waits on, jail_only, the profile/platform gate, served_by. Whether the named mount crossed
// this launch is the caller's question; the manifest cannot answer it.
func (m *Manifest) WhenMountEnvContributions() []EnvContribution {
	var out []EnvContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindEnv || c.Bin != "" || c.WhenMount == "" {
			continue
		}
		out = append(out, EnvContribution{Vars: c.Vars, WhenMount: c.WhenMount, JailOnly: c.JailOnly,
			Profile: c.Profile, Platform: c.Platform, ServedBy: c.ServedBy, RegionProfileSetting: c.RegionProfileSetting})
	}
	return out
}

// PrivateProgramEnvContributions returns client-specific env declarations separately from the
// ordinary jail-wide and profile/platform projections.
func (m *Manifest) PrivateProgramEnvContributions() []EnvContribution {
	var out []EnvContribution
	for _, c := range m.Contributions() {
		if c.Kind != KindEnv || c.Bin == "" {
			continue
		}
		vars := make(map[string]string, len(c.Vars))
		for key, value := range c.Vars {
			vars[key] = value
		}
		out = append(out, EnvContribution{Vars: vars, Bin: c.Bin, ServedBy: c.ServedBy})
	}
	return out
}

// MountContributions returns the skills/briefing/files contributions as legacy
// Mounts, reconstructing the from/to/hostOverlay a mount had. The magic-string
// `from` is reproduced so the existing mount consumers (skills vs briefing vs
// opaque) keep working until they too key off kind.
func (m *Manifest) MountContributions() []Mount {
	var out []Mount
	for _, c := range m.Contributions() {
		switch c.Kind {
		case KindSkills, KindFiles:
			out = append(out, Mount{From: c.From, To: c.Into})
		case KindBriefing:
			mt := Mount{From: c.From, To: c.Into}
			if strings.HasPrefix(c.After, "host:") {
				mt.HostOverlay = strings.TrimPrefix(c.After, "host:")
			}
			out = append(out, mt)
		}
	}
	return out
}

// ConfigOverlay is one config-overlay contribution: the identity of the surface it
// targets and the raw body it contributes to it.
//
// It is deliberately NOT foldable into SurfaceContributions' one concatenated array.
// A config contribution DECLARES a surface, so several of them are just a longer list;
// an overlay NAMES someone else's surface, so its target travels with its body and the
// two are only meaningful together.
type ConfigOverlay struct {
	// Surface is the target surface identity, "agent/name".
	Surface string
	// Profile gates the overlay on the active profile for the target agent.
	Profile string
	// Config is the raw overlay body or, for a posture overlay, one surface DTO.
	// It stays raw so packdecl does not depend on the surface engine.
	Config json.RawMessage
	// Posture is empty for a config-overlay contribution and otherwise identifies the
	// selected autonomy half whose surface row yielded this posture overlay.
	Posture Posture
	// HostOnly withholds a config-overlay contribution from confined notches (G6).
	HostOnly bool
	// WhenPack gates this config-overlay on the named pack being selected (G3).
	WhenPack string
	// Origin, Location and Replace retain format-specific composition metadata. For a
	// posture overlay, Location identifies that nested config array row rather than only
	// the enclosing autonomy declaration.
	Origin   ManifestOrigin   `json:"-"`
	Location ManifestLocation `json:"-"`
	Replace  bool             `json:"-"`
}

// ConfigOverlayContributions returns every config-overlay the pack declares, in
// declaration order — which is the FOLD order the engine applies (later wins), so the
// order must not be normalized here. Every overlay is returned regardless of its profile
// gate: the gate is a LAUNCH fact (which profile is active), not a declaration fact, and
// the readers that owe a per-launch answer — the collector that gates, the footprint that
// claims — both decide it from their own inputs rather than from a filtered projection.
//
// `config-overlay` contributions ONLY: an autonomy posture's `config` entry is declared under
// kind `autonomy`, and the readers that report by the kind the author wrote (the footprint's
// config-overlay claims) must not see one here. OverlayContributions is the walk that
// includes them.
func (m *Manifest) ConfigOverlayContributions() []ConfigOverlay {
	var out []ConfigOverlay
	for _, c := range m.Contributions() {
		if c.Kind == KindConfigOverlay {
			out = append(out, ConfigOverlay{Surface: c.Surface, Profile: c.Profile, Config: append(json.RawMessage(nil), c.Raw...),
				HostOnly: c.HostOnly, WhenPack: c.WhenPack, Origin: c.Origin, Location: c.Location, Replace: c.Replace})
		}
	}
	return out
}

// OverlayContributions returns every overlay CANDIDATE the pack declares — each
// `config-overlay` contribution (Posture "") and each entry of its autonomy contribution's
// posture `config` (Posture set) — in DECLARATION ORDER, which is the fold's later-wins order:
// a posture's entries stand at the autonomy contribution's position in `contributes`, the
// autonomous posture's before the guarded one's, each entry its own row with Surface spelled
// "agent/name" from the entry.
//
// A CANDIDATE, because an autonomy entry is a POSTURE OVERLAY only when it names a surface its
// own pack does not declare (notch-scoped OQ-3's ruling, docs/reference/pack-system.md NS-D19). One
// that names the pack's own surface still folds into that surface's managed layer
// (packload.SurfacesFor), and telling the two apart needs the pack's decoded surfaces, which
// are the engine's. So every entry is yielded and the collector (packoverlay.Collect) skips
// the pack's own.
//
// BOTH postures are returned, whatever the notch, for ListContributions' reason: the collector
// decodes every body before it gates, so a malformed entry is reported at every notch. Only the
// FIRST autonomy contribution counts, the one PostureFor reads. A posture `config` that is not
// a JSON array of objects yields nothing: the engine's decode reports it (SurfacesForReport),
// and splitting it here would be a second, looser reading of the same bytes.
func (m *Manifest) OverlayContributions() []ConfigOverlay {
	var out []ConfigOverlay
	seenAutonomy := false
	for _, c := range m.Contributions() {
		switch c.Kind {
		case KindConfigOverlay:
			out = append(out, ConfigOverlay{Surface: c.Surface, Profile: c.Profile, Config: append(json.RawMessage(nil), c.Raw...),
				HostOnly: c.HostOnly, WhenPack: c.WhenPack, Origin: c.Origin, Location: c.Location, Replace: c.Replace})
		case KindAutonomy:
			if seenAutonomy {
				continue
			}
			seenAutonomy = true
			for _, half := range []struct {
				posture Posture
				decl    *AutonomyPosture
			}{{PostureAutonomous, c.Autonomous}, {PostureGuarded, c.Guarded}} {
				if half.decl == nil || len(half.decl.Config) == 0 {
					continue
				}
				var entries []json.RawMessage
				if err := json.Unmarshal(half.decl.Config, &entries); err != nil {
					continue
				}
				for i, entry := range entries {
					var id struct {
						Agent string `json:"agent"`
						Name  string `json:"name"`
					}
					if err := json.Unmarshal(entry, &id); err != nil {
						continue
					}
					agent := id.Agent
					if agent == "" {
						agent = m.Agent
					}
					location := ManifestLocation{File: c.Origin.File, Key: fmt.Sprintf("%s.%s.config[%d]", c.Location.Key, half.posture, i)}
					replace := c.Replace
					if i < len(half.decl.configLocations) {
						location = half.decl.configLocations[i]
					}
					if i < len(half.decl.configReplaces) {
						replace = half.decl.configReplaces[i]
					}
					out = append(out, ConfigOverlay{Surface: agent + "/" + id.Name,
						Config: append(json.RawMessage(nil), entry...), Posture: half.posture,
						Origin: c.Origin, Location: location, Replace: replace})
				}
			}
		}
	}
	return out
}

// ConfigList is one config-list contribution: the surface it targets, the array inside it,
// and the entries appended there.
//
// Like ConfigOverlay, its target travels with its body: it NAMES someone's surface, so the
// two are only meaningful together.
type ConfigList struct {
	// Surface is the target surface identity, "agent/name".
	Surface string
	// Path is the RFC 6901 JSON Pointer to the array, validated: non-empty, starting with
	// "/", every step a non-empty object key. internal/jsonptr.Parse splits it.
	Path string
	// Add is the raw `add` array, validated as a JSON array with no null anywhere in it,
	// and possibly empty (a no-op) or absent (a remove-only list). Canonical JSON rather than
	// the author's bytes, since cleanJSON5 re-marshals every manifest; the engine decodes it,
	// for the same reason ConfigOverlay.Config is raw — packdecl stays free of the engine.
	Add json.RawMessage
	// Remove is the raw `remove` array, validated as `add` is; nil when the contribution
	// declares none. Always nil for a posture list, which takes `add` only.
	Remove json.RawMessage
	// RemoveMatching deletes array elements whose string values contain any of these
	// substrings (G2). Always nil for a posture list.
	RemoveMatching []string
	// Profile is the `profile` gate of a `config-list` contribution, "" for none — keyed on
	// the target surface's owning agent, as a config-overlay's is. Always "" for a posture
	// list, whose one gate is the posture.
	Profile string
	// Posture is "" for a `config-list` contribution, which contributes at every notch, and
	// the posture a POSTURE LIST sits under (AutonomyPosture.Lists) for one declared inside an
	// autonomy contribution, which contributes only while the notch selects that posture.
	// ListContributions is the one projection that sets it; ConfigListContributions never
	// does.
	Posture Posture
	// HostOnly withholds this config-list from confined notches (G6).
	HostOnly bool
	// JailOnly withholds this config-list from unconfined host renders.
	JailOnly bool
	// WhenPack gates this config-list on the named pack being selected (G3).
	WhenPack string
}

// ConfigListContributions returns every config-list the pack declares, in declaration
// order — which is the FOLD order the engine appends in (after pack order), so it must not
// be normalized here. `config-list` contributions ONLY: a posture list is declared under
// kind `autonomy`, and the readers that report by the kind the author wrote (the footprint's
// config-list claims) must not see one here. ListContributions is the walk that includes
// them.
func (m *Manifest) ConfigListContributions() []ConfigList {
	var out []ConfigList
	for _, c := range m.Contributions() {
		if c.Kind == KindConfigList {
			out = append(out, ConfigList{Surface: c.Surface, Path: c.Path, Add: c.Add,
				Remove: c.Remove, RemoveMatching: append([]string(nil), c.RemoveMatching...),
				Profile: c.Profile, HostOnly: c.HostOnly, JailOnly: c.JailOnly, WhenPack: c.WhenPack})
		}
	}
	return out
}

// ListContributions returns every list body the pack declares — each `config-list`
// contribution (Posture "") and each posture list of its autonomy contribution (Posture
// set) — in DECLARATION ORDER, which is the fold order (pack-system.md#config-list-order):
// a posture's lists stand at the autonomy contribution's position in `contributes`, the
// autonomous posture's before the guarded one's.
//
// BOTH postures are returned, whatever the notch. Selecting one is a render fact, and the
// collector gates AFTER decoding every body (packoverlay.Collect), so a malformed entry is
// reported at every notch — including the one it would never render at, or its author would
// not hear it until they ran the other one.
//
// Only the FIRST autonomy contribution counts, the one PostureFor reads, so a posture's
// config, its launch flags and its lists always come from one declaration. Decoding already
// guarantees one (validateSingleAutonomy refuses a second, DecodeTolerant drops it); the guard
// below keeps a hand-built manifest's projection agreeing with PostureFor.
func (m *Manifest) ListContributions() []ConfigList {
	var out []ConfigList
	seenAutonomy := false
	for _, c := range m.Contributions() {
		switch c.Kind {
		case KindConfigList:
			out = append(out, ConfigList{Surface: c.Surface, Path: c.Path, Add: c.Add,
				Remove: c.Remove, RemoveMatching: append([]string(nil), c.RemoveMatching...),
				Profile: c.Profile, HostOnly: c.HostOnly, JailOnly: c.JailOnly, WhenPack: c.WhenPack})
		case KindAutonomy:
			if seenAutonomy {
				continue
			}
			seenAutonomy = true
			for _, half := range []struct {
				posture Posture
				decl    *AutonomyPosture
			}{{PostureAutonomous, c.Autonomous}, {PostureGuarded, c.Guarded}} {
				if half.decl == nil {
					continue
				}
				for _, l := range half.decl.Lists {
					out = append(out, ConfigList{Surface: l.Surface, Path: l.Path, Add: l.Add,
						Posture: half.posture})
				}
			}
		}
	}
	return out
}

// SurfaceContributions returns the raw JSON of every config contribution's
// surface definition, concatenated into one array — the shape Manifest.Surfaces
// held. Empty when the pack declares no config surface.
func (m *Manifest) SurfaceContributions() json.RawMessage {
	var raws []json.RawMessage
	for _, c := range m.Contributions() {
		if c.Kind == KindConfig && len(c.Raw) > 0 {
			raws = append(raws, c.Raw)
		}
	}
	return mergeSurfaceArrays(raws)
}

// WritableDirContributions / SharedDirContributions return the state contributions
// at each scope as legacy home-relative dir lists.
func (m *Manifest) WritableDirContributions() []string { return m.stateDirs("workspace") }
func (m *Manifest) SharedDirContributions() []string   { return m.stateDirs("machine") }

func (m *Manifest) stateDirs(scope string) []string {
	var out []string
	for _, c := range m.Contributions() {
		if c.Kind != KindState {
			continue
		}
		s := c.Scope
		if s == "" {
			s = "workspace"
		}
		if s == scope {
			out = append(out, c.At)
		}
	}
	return out
}

// DeclaresMachineState reports whether at is one of this pack's machine-scope `state` dirs —
// the one predicate that decides whether a shared-tier hook may link into it, read by the boot
// (entrypoint's declaresSharedDir, before the hook runs) and by every host read through
// validateHookStates, so `yolo pack lint` and `yolo check` refuse what the boot refuses
// (docs/design/pack-conventions.md PC-D15). The match is exact, as the boot's always was.
func (m *Manifest) DeclaresMachineState(at string) bool {
	for _, d := range m.SharedDirContributions() {
		if d == at {
			return true
		}
	}
	return false
}

// HookLinksIntoMachineState reports whether the named hook links into its `at`, which the pack
// must therefore declare as machine-scope state. unshare_directory takes an `at` too but is
// exempt by purpose: it undoes a link into a dir the pack NO LONGER declares.
func HookLinksIntoMachineState(hook string) bool {
	return hook == "shared_credentials" || hook == "shared_directory"
}

// UndeclaredHookStateProblem is the refusal of a shared-tier hook whose `at` names no
// machine-scope state this pack declares, with its next step. ONE sentence for both readers: the
// boot prefixes it with the pack and hook, a host read with the contribution's label.
//
// The next step depends on the pack. When `at` is already one of its WORKSPACE-scope states, the
// step is to change that state's scope: adding a second, machine-scope state at the same path
// declares it at both scopes, which validateStateScopes refuses because every podman launch of
// it fails on a duplicate mount destination.
func (m *Manifest) UndeclaredHookStateProblem(at string) string {
	for _, d := range m.WritableDirContributions() {
		if d == at {
			return fmt.Sprintf("\"at\" names %q, which this pack declares as a workspace-scope "+
				"state, not a machine-scope one — set that state's \"scope\" to \"machine\" and give "+
				"it because = \"<why every workspace shares it>\" (a second state at %q would "+
				"declare it at both scopes, which is refused), or point \"at\" at a machine state it "+
				"declares", at, at)
		}
	}
	return fmt.Sprintf("\"at\" names %q, which is no machine-scope state this pack declares — add "+
		"a [[state]] table with at = %q, scope = \"machine\" and because = \"<why every "+
		"workspace shares it>\" to its manifest, or point \"at\" at a machine state it declares",
		at, at)
}

// validateStateScopes refuses a path ONE pack declares as `state` at both scopes. The launch
// binds the workspace state from the per-workspace overlay and the machine state from the
// machine store, both at /home/agent/<at>, and nothing removes either, so podman refuses the
// container with "duplicate mount destination", naming no pack. A repeat at one scope is one
// bind (packload's union deduplicates it) and is not refused. Across packs the same collision
// is possible and is not checked here: one manifest cannot see another.
func (m *Manifest) validateStateScopes() []string {
	var problems []string
	first := map[string]map[string]int{} // at -> scope -> first index
	for i, c := range m.Contributes {
		if c.Kind != KindState || c.At == "" {
			continue
		}
		scope := c.Scope
		if scope == "" {
			scope = "workspace"
		}
		if scope != "workspace" && scope != "machine" {
			continue // validateContribution's problem, reported there
		}
		other := "machine"
		if scope == "machine" {
			other = "workspace"
		}
		if j, dup := first[c.At][other]; dup {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: state %q is declared at %s scope and at %s scope "+
					"(contributes[%d]) — both bind /home/agent/%s, which the jail refuses as a "+
					"duplicate mount; keep one of the two and give it the \"scope\" it needs "+
					"(\"machine\" if a shared_credentials or shared_directory hook links into it)",
				i, c.At, scope, other, j, c.At))
		}
		if first[c.At] == nil {
			first[c.At] = map[string]int{}
		}
		if _, seen := first[c.At][scope]; !seen {
			first[c.At][scope] = i
		}
	}
	return problems
}

// validateHookStates refuses on the host what the boot refuses at the hook step: a shared-tier
// hook whose `at` is no machine state of its pack. A missing `at` is the per-contribution check's
// problem, not this one's.
func (m *Manifest) validateHookStates() []string {
	var problems []string
	for i, c := range m.Contributes {
		if c.Kind != KindHook || c.At == "" || !HookLinksIntoMachineState(c.Hook) || m.DeclaresMachineState(c.At) {
			continue
		}
		problems = append(problems, fmt.Sprintf("contributes[%d]: hook %q: %s", i, c.Hook,
			m.UndeclaredHookStateProblem(c.At)))
	}
	return problems
}

// HookContributions returns the hook contributions as legacy Hooks.
func (m *Manifest) HookContributions() []Hook {
	var out []Hook
	for _, c := range m.Contributions() {
		if c.Kind == KindHook {
			var hv *HostViewDecl
			if c.HostView != nil {
				cp := *c.HostView
				hv = &cp
			}
			out = append(out, Hook{Name: c.Hook, File: c.From, SharedDir: c.At,
				Args: append([]string(nil), c.Flags...), HostView: hv})
		}
	}
	return out
}

// mergeSurfaceArrays concatenates several JSON arrays of surface DTOs into one
// array. Each Raw is expected to be a JSON array (the shape Manifest.Surfaces and
// a config contribution's `config` body both use); a single-object body is
// wrapped. Returns nil for no input.
func mergeSurfaceArrays(raws []json.RawMessage) json.RawMessage {
	if len(raws) == 0 {
		return nil
	}
	var all []json.RawMessage
	for _, r := range raws {
		var arr []json.RawMessage
		if err := json.Unmarshal(r, &arr); err == nil {
			all = append(all, arr...)
			continue
		}
		// Not an array — treat the whole thing as one surface object.
		all = append(all, r)
	}
	out, err := json.Marshal(all)
	if err != nil {
		return nil
	}
	return out
}

// validateContributions reports every structural problem in a `contributes` list:
// an unknown kind, or a required field missing for the kind. Kept per-kind and
// loud, matching the legacy Validate.
func (m *Manifest) validateContributions() []string {
	var problems []string
	for i, c := range m.Contributes {
		problems = append(problems, validateContributionAtWithPackAgent(i, c, m.Agent)...)
	}
	problems = append(problems, m.validateProviderNames()...)
	problems = append(problems, m.validateProfileNames()...)
	problems = append(problems, m.validateServiceNames()...)
	problems = append(problems, m.validateProgramBins()...)
	problems = append(problems, m.validateAdapterPairs()...)
	problems = append(problems, m.validateFilesDestinations()...)
	problems = append(problems, m.validateAddressedFiles()...)
	problems = append(problems, m.validateToAuthoring()...)
	problems = append(problems, m.validateDuplicateContentSources()...)
	problems = append(problems, m.validateSingleAutonomy()...)
	problems = append(problems, m.validateSingleInstructions()...)
	problems = append(problems, m.validateSingleMCPAuth()...)
	problems = append(problems, m.validateServicePointers()...)
	problems = append(problems, m.validatePatchedOwnerKeys()...)
	problems = append(problems, m.validatePatchBranchOrSeries()...)
	problems = append(problems, m.validateDescribes()...)
	problems = append(problems, m.validateStateScopes()...)
	problems = append(problems, m.validateHookStates()...)
	problems = append(problems, m.validateHookHostViews()...)
	problems = append(problems, m.validatePackAgentConsistency()...)
	return problems
}

// validatePackAgentConsistency enforces SC-D3 on the strict authoring path: when a pack
// declares a top-level `agent`, any `instructions`, `config`, or `autonomy` surface entry
// that explicitly names a different `agent` is refused. Address-bearing contributions
// (`config-overlay`, `config-list`) are left untouched because `surface` is a target address,
// not a pack identity.
func (m *Manifest) validatePackAgentConsistency() []string {
	if m.Agent == "" {
		return nil
	}
	var problems []string
	for i, c := range m.Contributes {
		label := fmt.Sprintf("contributes[%d]", i)
		switch c.Kind {
		case KindInstructions:
			if c.Agent != "" && c.Agent != m.Agent {
				problems = append(problems, fmt.Sprintf(
					"%s: kind %q: \"agent\" is %q, but the pack's agent is %q. "+
						"Remove \"agent\" from this instructions entry to use the pack's agent, or set it to %q.",
					label, c.Kind, c.Agent, m.Agent, m.Agent))
			}
		case KindConfig:
			for _, id := range surfaceAgentEntries(c.Raw) {
				if id.Agent != "" && id.Agent != m.Agent {
					problems = append(problems, fmt.Sprintf(
						"%s: config file %s/%s: \"agent\" is %q, but the pack's agent is "+
							"%q. Remove \"agent\" from it to use the pack's agent, "+
							"or set it to %q.",
						label, id.Agent, id.Name, id.Agent, m.Agent, m.Agent))
				}
			}
		case KindAutonomy:
			for _, half := range []struct {
				name string
				decl *AutonomyPosture
			}{{"autonomous", c.Autonomous}, {"guarded", c.Guarded}} {
				if half.decl == nil || len(half.decl.Config) == 0 {
					continue
				}
				for j, id := range surfaceAgentEntries(half.decl.Config) {
					if id.Agent != "" && id.Agent != m.Agent {
						problems = append(problems, fmt.Sprintf(
							"%s.%s.config[%d]: config file %s/%s: \"agent\" is %q, but the "+
								"pack's agent is %q. Remove \"agent\" from it to use the "+
								"pack's agent, or set it to %q.",
							label, half.name, j, id.Agent, id.Name, id.Agent, m.Agent, m.Agent))
					}
				}
			}
		}
	}
	return problems
}

type surfaceAgentEntry struct {
	Agent string `json:"agent"`
	Name  string `json:"name"`
}

func surfaceAgentEntries(raw json.RawMessage) []surfaceAgentEntry {
	if len(raw) == 0 {
		return nil
	}
	var many []surfaceAgentEntry
	if err := json.Unmarshal(raw, &many); err == nil {
		return many
	}
	var one surfaceAgentEntry
	if err := json.Unmarshal(raw, &one); err == nil {
		return []surfaceAgentEntry{one}
	}
	return nil
}

// describesProblems refuses a `describes` (Contribution.Describes) anywhere but on `briefing` or
// `skills` CONTENT, in `reserved`'s position and for its reason: the host briefing and skills
// composers are its only readers, so on any other kind it would be a gate that silently gates
// nothing. A DESTINATION (`agent` set) sources nothing (P5), so there is nothing for it to gate
// either. An entry naming no kind, or `briefing` itself, is refused on both decode paths: both
// ends of a version boundary agree neither is a kind content can be about. Whether a kind EXISTS
// is validateDescribes' question, asked on the strict path only.
func describesProblems(label string, c Contribution) []string {
	if len(c.Describes) == 0 {
		return nil
	}
	var problems []string
	switch {
	case c.Kind != KindBriefing && c.Kind != KindSkills:
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"describes\" — it says which of the pack's own kinds a "+
				"BRIEFING's prose or a SKILLS tree is about, so only \"briefing\" and \"skills\" "+
				"have content to withhold where they do not apply", label, c.Kind))
	case c.Agent != "" && c.Kind == KindSkills:
		problems = append(problems, fmt.Sprintf(
			"%s: a skills DESTINATION (agent %q) takes no \"describes\" — it ships no skill of "+
				"its own to withhold; put \"describes\" on the content entry that names "+
				"the tree: {\"kind\":\"skills\",\"from\":\"skills\",\"describes\":[\"<kind>\"]}",
			label, c.Agent))
	case c.Agent != "":
		problems = append(problems, fmt.Sprintf(
			"%s: a briefing DESTINATION (agent %q) takes no \"describes\" — it ships no prose of "+
				"its own to withhold; put \"describes\" on the content entry that names "+
				"the file: {\"kind\":\"briefing\",\"from\":\"briefing/<file>.md\",\"describes\":[\"<kind>\"]}",
			label, c.Agent))
	}
	for i, k := range c.Describes {
		switch {
		case k == "":
			problems = append(problems, fmt.Sprintf(
				"%s.describes[%d]: empty kind — name the kind of this pack's own entry "+
					"the content is about", label, i))
		case k == KindBriefing && c.Kind == KindSkills:
			problems = append(problems, fmt.Sprintf(
				"%s.describes[%d]: \"briefing\" — a skill cannot be about the pack's briefing; "+
					"name the kind of this pack's own entry the skill explains (an "+
					"\"intercept\", a \"loophole\", ...)", label, i))
		case k == KindBriefing:
			problems = append(problems, fmt.Sprintf(
				"%s.describes[%d]: \"briefing\" — a briefing cannot be about itself; name the kind "+
					"of this pack's own entry the prose explains (an \"intercept\", a "+
					"\"loophole\", ...)", label, i))
		}
	}
	return problems
}

// validateDescribes is `describes`' STRICT half: every kind it names must be one this build
// knows, and one the manifest itself declares. The field states what the pack's OWN prose is
// about, so a kind the pack does not declare makes the gate a statement about another pack's
// contribution, which this pack cannot keep true, and a misspelled kind would withhold the prose
// at the host for a kind that does not exist.
//
// Strict path only, like validateFilesDestinations and every sibling in this family: the sibling
// half needs the whole list, and the unknown-kind half is version skew. A kind a newer build adds
// may be named here by a pack it ships, and an older in-jail reader that refused it would brick
// the boot, the `tier` incident's shape (DecodeTolerant). No jail reads the field, so letting the
// tolerant path pass it costs nothing.
func (m *Manifest) validateDescribes() []string {
	declared := map[Kind]bool{}
	for _, c := range m.Contributes {
		declared[c.Kind] = true
	}
	var problems []string
	for i, c := range m.Contributes {
		for j, k := range c.Describes {
			switch {
			case k == "" || k == KindBriefing:
				continue // describesProblems' refusal, reported there
			case !KnownKind(k):
				problems = append(problems, fmt.Sprintf("contributes[%d].describes[%d]: %s",
					i, j, ValidateKind(k)))
			case !declared[k]:
				problems = append(problems, fmt.Sprintf(
					"contributes[%d].describes[%d]: %q — this pack declares no %q entry, "+
						"and \"describes\" names the kinds of the pack's OWN entries its prose "+
						"is about. Declare the %s here, or drop it from \"describes\"",
					i, j, string(k), string(k), string(k)))
			}
		}
	}
	return problems
}

// BriefingDeriveSlugProblem returns "" when name is a valid lower-case briefing producer slug,
// or a human-readable problem string otherwise.
func BriefingDeriveSlugProblem(name string) string {
	if name == "" {
		return "must not be empty"
	}
	prevHyphen := true
	for i := 0; i < len(name); i++ {
		b := name[i]
		isAlnum := (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
		if isAlnum {
			prevHyphen = false
			continue
		}
		if b == '-' && !prevHyphen && i+1 < len(name) {
			prevHyphen = true
			continue
		}
		return fmt.Sprintf("%q must be a lower-case slug (a-z, 0-9, and single hyphens between segments, e.g. \"finishing\")", name)
	}
	return ""
}

// briefingDeriveProblems validates `derive` and `reads` on a contribution:
//   - `derive` is valid only on `briefing` content (`agent` unset), must be a lower-case slug,
//     and is mutually exclusive with `from` and `into`.
//   - `reads` is valid only on a briefing producer (`briefing` content with `derive`), each
//     entry must name a non-empty `access` source, and `access` names must not repeat.
func briefingDeriveProblems(label string, c Contribution) []string {
	var problems []string
	if c.Derive != "" {
		switch {
		case c.Kind != KindBriefing:
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take \"derive\" — only a \"briefing\" entry can declare a briefing producer",
				label, c.Kind))
		case c.Agent != "":
			problems = append(problems, fmt.Sprintf(
				"%s: a briefing DESTINATION (agent %q) takes no \"derive\" — it declares where addressed "+
					"content lands and ships none of its own; drop \"agent\" or remove \"derive\"",
				label, c.Agent))
		default:
			if prob := BriefingDeriveSlugProblem(c.Derive); prob != "" {
				problems = append(problems, fmt.Sprintf("%s.derive: %s", label, prob))
			}
			if c.From != "" {
				problems = append(problems, fmt.Sprintf(
					"%s: a briefing producer (derive %q) takes no \"from\" — it computes prose from "+
						"derive.lua rather than reading a file; remove \"from\" or remove \"derive\"",
					label, c.Derive))
			}
			if c.Into != "" {
				problems = append(problems, fmt.Sprintf(
					"%s: a briefing producer (derive %q) takes no \"into\" — address it with "+
						"\"agents\" (or omit both to broadcast)",
					label, c.Derive))
			}
		}
	}
	if len(c.Reads.Patterns) > 0 || len(c.Reads.Access) > 0 {
		if c.Kind != KindBriefing || c.Derive == "" || c.Agent != "" {
			if c.Kind == KindBriefing {
				problems = append(problems, fmt.Sprintf(
					"%s: \"reads\" is only valid on a briefing producer (a \"briefing\" entry with \"derive\")",
					label))
			}
		} else if len(c.Reads.Patterns) > 0 {
			problems = append(problems, fmt.Sprintf(
				"%s: \"reads\" on a briefing producer must be access objects (e.g. [{\"access\":\"git\"}]), not strings",
				label))
		} else {
			seen := map[string]int{}
			for j, r := range c.Reads.Access {
				if strings.TrimSpace(r.Access) == "" {
					problems = append(problems, fmt.Sprintf(
						"%s.reads[%d].access: must not be empty — name the access source (e.g. \"git\")",
						label, j))
					continue
				}
				if first, dup := seen[r.Access]; dup {
					problems = append(problems, fmt.Sprintf(
						"%s.reads[%d]: duplicate access source %q (first at reads[%d])",
						label, j, r.Access, first))
					continue
				}
				seen[r.Access] = j
			}
		}
	}
	return problems
}

// argv. A service declares no listen address of its own (only a loophole's `jail_daemon.listen`
// is one), so nothing resolves the token and the daemon would be handed an empty string. The
// addresses a service answers at are its adapters' `address` and its `via_address`, which core
// moves on a shared network namespace (docs/plans/notch-convergence.md NC-D45).
func appendServiceListenTokenProblems(problems []string, label, half string, cmd []string) []string {
	for _, a := range cmd {
		if strings.Contains(a, loopholedecl.TokenListen) {
			return append(problems, fmt.Sprintf(
				"%s: %s.cmd names %q, but a pack service declares no listen address for it "+
					"to resolve to — the service answers at its adapters' \"address\" and its "+
					"\"via_address\", so read those instead", label, half, loopholedecl.TokenListen))
		}
	}
	return problems
}

// validateServicePointers refuses an `env` value naming loopholedecl.TokenListen whose
// `served_by` is a service this manifest declares. A service has no listen address, so the
// pointer could never be composed and would be withheld on every launch (NC-D45). A pointer
// served by a loophole daemon, or by a service another pack declares, is not decidable here;
// the credential scope names it at launch instead.
func (m *Manifest) validateServicePointers() []string {
	services := map[string]bool{}
	for _, c := range m.Contributes {
		if c.Kind == KindService && c.Name != "" {
			services[c.Name] = true
		}
	}
	var problems []string
	for i, c := range m.Contributes {
		if c.Kind != KindEnv || !services[c.ServedBy] {
			continue
		}
		keys := make([]string, 0, len(c.Vars))
		for k := range c.Vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.Contains(c.Vars[k], loopholedecl.TokenListen) {
				problems = append(problems, fmt.Sprintf(
					"contributes[%d]: env var %q names %q, but it is \"served_by\" %q, a pack "+
						"service, which declares no listen address — write the service's "+
						"\"via_address\" or adapter \"address\" literally", i, k,
					loopholedecl.TokenListen, c.ServedBy))
			}
		}
	}
	return problems
}

// validateSingleAutonomy refuses a SECOND `autonomy` contribution in ONE pack. A pack declares
// its two postures in one contribution (KindAutonomy), and every posture reader takes the
// first: PostureFor for the config patch and launch flags, ListContributions for the posture
// lists.
//
// The failure it replaces is the silent kind. One contribution per posture is the natural way
// to write two postures, and it used to decode clean: the second one's lists and flags rendered
// at no notch, with no problem, no orphan and no note, while `yolo pack footprint` claimed they
// appended (docs/reference/pack-system.md NS-D11). packload.Collisions cannot see it,
// because the autonomy claim's target is the pack's own name and one pack is never a collision.
//
// Strict path only, like validateFilesDestinations and for the same reason: the boot path
// treats any problem as fatal. The tolerant decoder SKIPS the second one with a note instead
// (secondAutonomySkip), so a jail boots and every reader there still sees one declaration.
func (m *Manifest) validateSingleAutonomy() []string {
	var problems []string
	first := -1
	for i, c := range m.Contributes {
		if c.Kind != KindAutonomy {
			continue
		}
		if first < 0 {
			first = i
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"contributes[%d]: a second \"autonomy\" entry (first at contributes[%d]) — "+
				"a pack declares ONE, with both postures inside it, and only the first is read. "+
				"Move this one's \"autonomous\"/\"guarded\" into contributes[%d]", i, first, first))
	}
	return problems
}

// secondAutonomySkip is the tolerant decoder's note for an `autonomy` contribution after the
// pack's first (validateSingleAutonomy is the strict refusal), or "" for the first. firstAt is
// the first one's index, or -1 when none has been seen.
func secondAutonomySkip(i int, c Contribution, firstAt int) string {
	if c.Kind != KindAutonomy || firstAt < 0 {
		return ""
	}
	return fmt.Sprintf(
		"contributes[%d]: skipping a second \"autonomy\" entry (first at "+
			"contributes[%d]) — a pack declares one, with both postures inside it, so this "+
			"one's postures are not rendered (the host refuses the manifest until they are "+
			"merged)", i, firstAt)
}

// validateSingleMCPAuth refuses a second store declaration in one pack: every consumer needs
// one unambiguous store adapter for the pack's program.
func (m *Manifest) validateSingleMCPAuth() []string {
	var problems []string
	first := -1
	for i, c := range m.Contributes {
		if c.Kind != KindMCPAuth {
			continue
		}
		if first < 0 {
			first = i
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"contributes[%d]: a second \"mcp-auth\" declaration (first at contributes[%d]) — a pack declares only one",
			i, first))
	}
	return problems
}

func secondMCPAuthSkip(i int, c Contribution, firstAt int) string {
	if c.Kind != KindMCPAuth || firstAt < 0 {
		return ""
	}
	return fmt.Sprintf("contributes[%d]: skipping a second \"mcp-auth\" declaration (first at contributes[%d]) — a pack declares only one", i, firstAt)
}

// validateFilesDestinations refuses a SECOND `files` destination for one agent in ONE pack —
// pi-pack-extensions.md §8 invariant 1 / OQ-1, "one files destination per agent; a second is a
// load error", which shipped unimplemented with the slot mechanism.
//
// The failure it replaces is the silent-and-divergent kind, which is why the ruling called for a
// load error rather than a report. With `pi` declaring two slots, one addressed contribution
// landed in ONE of them in the jail (the alias table is a map, so the last declaration wins) and
// in BOTH at the host (destination borrowing dedups by path, and two paths are two destinations).
// Neither notch said anything, and the two answers were different — measured 2026-09-21.
//
// Cross-pack this needs no sibling: two packs both declaring a `files` destination for `pi` are
// two packs claiming the agent name `pi`, which packload.AgentNameCollisions already refuses at
// the launch pre-flight, `yolo host apply` and `yolo check`.
//
// Strict path only, like validateServiceNames and its siblings: DecodeTolerant validates entries
// one at a time and cannot see siblings, and the boot path treats any problem as fatal — so a
// cross-version read must not acquire a new way to refuse a jail. Every HOST read is strict, so an
// author hears it at `pack lint`, `check`, `apply` and the launch pre-flight.
func (m *Manifest) validateFilesDestinations() []string {
	var problems []string
	seen := map[string]int{}
	for i, c := range m.Contributes {
		// A DESTINATION, not a contribution of the kind: `agent` + `into` and no `from`
		// (validateContribution refuses the pair). The ADDRESSED side has its own rule, one
		// function down.
		if c.Kind != KindFiles || c.Agent == "" {
			continue
		}
		if first, dup := seen[c.Agent]; dup {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: a second \"files\" destination for agent %q (first at "+
					"contributes[%d]). A pack gets one \"files\" destination per agent, because "+
					"agents = [%q] would name both and a jail and `yolo host` could pick different ones. "+
					"Keep one \"into\", or give the second tree to a "+
					"pack that provides its own agent.", i, c.Agent, first, c.Agent))
			continue
		}
		seen[c.Agent] = i
	}
	return problems
}

// validateAddressedFiles refuses a SECOND addressed `files` tree aimed at one agent by ONE pack.
//
// The reason is the LAYOUT, not tidiness: an addressed tree lands at `<the agent's slot>/<this
// pack>`, one directory per CONTRIBUTING pack (packload.SlotLanding), so two trees from one pack
// aimed at one agent name ONE path. MEASURED 2026-09-21, and the two notches disagreed about it as
// thoroughly as they can: the jail emitted two `-v` binds at the same destination, which podman
// refuses with "duplicate mount destination" naming neither contribution, while the host render —
// which writes per FILE — merged both trees into that directory and said nothing. The pre-flight
// that exists to catch exactly this could not see it, because it reads the DECLARED `into` and an
// addressed contribution has none.
//
// Refused rather than made to work (docs/reference/pack-system.md#SC-D7, OQ-D12): merging two
// trees into one subdirectory is a mechanism the jail does not have — a bind mount cannot union
// two sources — so honoring the arrangement means staging a merged tree, which nothing here does.
// The remedy is one directory: put both trees under a single `from`. Legalizing it later deletes
// this check and costs nothing that ever worked.
//
// Cross-pack this cannot fire, and that is structural rather than lucky: the landing path carries
// the contributing pack's name, and two packs in one launch cannot share a name.
//
// Strict path only, like every sibling in this family (validateServiceNames): DecodeTolerant
// validates entries one at a time and cannot see siblings, and the boot treats a problem as fatal.
// The decision points are all strict anyway — the LAUNCHER decodes strictly even when the jail it
// starts does not, so the mounts are refused before podman sees them.
func (m *Manifest) validateAddressedFiles() []string {
	pack := m.Name
	if pack == "" {
		pack = "<pack>"
	}
	var problems []string
	seen := map[string]int{}
	seenTo := map[string]int{}
	for i, c := range m.Contributes {
		if c.Kind != KindFiles || (len(c.Agents) == 0 && len(c.To) == 0) {
			continue
		}
		for _, a := range c.Agents {
			if a == "" {
				continue // validateContribution's problem, reported there
			}
			if first, dup := seen[a]; dup {
				problems = append(problems, fmt.Sprintf(
					"contributes[%d]: a second addressed \"files\" tree for agent %q (first at "+
						"contributes[%d]) — an addressed tree lands at <%s's files slot>/%s, one "+
						"directory per contributing pack, so both of these name ONE path: the jail "+
						"refuses the duplicate mount and the host would silently merge them. Put "+
						"both trees under a single \"from\" directory",
					i, a, first, a, pack))
				continue
			}
			seen[a] = i
		}
		for _, target := range c.To {
			if target == "" {
				continue
			}
			if first, dup := seenTo[target]; dup {
				problems = append(problems, fmt.Sprintf(
					"contributes[%d]: a second addressed \"files\" tree for slot %q (first at "+
						"contributes[%d]) — an addressed tree lands at <%s>/%s, one "+
						"directory per contributing pack, so both of these name ONE path: the jail "+
						"refuses the duplicate mount and the host would silently merge them. Put "+
						"both trees under a single \"from\" directory",
					i, target, first, target, pack))
				continue
			}
			seenTo[target] = i
		}
	}
	return problems
}

// validateToAuthoring enforces authoring-only `to` rules (SC-D5): empty `to = []` and duplicate
// entries in a single `to` list are refused on the strict path, while DecodeTolerant deduplicates.
func (m *Manifest) validateToAuthoring() []string {
	var problems []string
	for i, c := range m.Contributes {
		if c.To == nil {
			continue
		}
		if len(c.To) == 0 {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: \"to\" must name at least one slot address (omit \"to\" to broadcast, or name \"<agent>/<slot>\")", i))
			continue
		}
		seen := map[string]bool{}
		for j, addr := range c.To {
			if seen[addr] {
				problems = append(problems, fmt.Sprintf(
					"contributes[%d].to[%d]: duplicate slot address %q", i, j, addr))
				continue
			}
			seen[addr] = true
		}
	}
	return problems
}

// validateDuplicateContentSources refuses two CONTENT contributions of one kind in ONE pack that
// name the same source (docs/reference/pack-system.md#oq-pb5): the same cleaned `from`, or both
// omitting it and so both naming the convention. `briefing` and `skills` only — the two kinds
// per-file governance covers.
//
// An ERROR, not a dedup, because it contradicts the rule the governance predicate rests on: a
// named file has exactly ONE governing contribution (pack-system.md#briefing-governance), and with two the answer to "where does
// this file go?" is whichever the reader happened to meet first. Every legitimate shape already
// has a one-contribution spelling — `agents: [a, b]` for several audiences, silence for all of
// them — so nothing that works is lost. It is also what lets a synthesized host-side copy be
// matched back to its governor by SourceKey alone.
//
// DESTINATIONS (`agent` set) are outside the rule: they source nothing (P5), and two of them in
// one pack are validateFilesDestinations' business for the kind where that matters.
//
// Strict path only, like validateAddressedFiles and every sibling in this family: DecodeTolerant
// validates entries one at a time and cannot see siblings, and the boot treats a problem as fatal.
// The LAUNCHER decodes strictly, so this is the launch refusal; the tolerant readers keep a dedup
// as the fallback for the in-jail read.
func (m *Manifest) validateDuplicateContentSources() []string {
	type key struct {
		kind Kind
		src  string
	}
	var problems []string
	seen := map[key]int{}
	for i, c := range m.Contributes {
		if (c.Kind != KindBriefing && c.Kind != KindSkills) || c.Agent != "" || c.IsSourcedSkill() {
			continue
		}
		k := key{c.Kind, c.SourceKey()}
		first, dup := seen[k]
		if !dup {
			seen[k] = i
			continue
		}
		named := fmt.Sprintf("the source %q", k.src)
		if k.src == "" {
			named = fmt.Sprintf("every %s/*.md no other entry names (both omit \"from\")",
				DefaultBriefingDir)
		}
		// The example keeps the duplicated `from` whenever the source is not the kind's
		// convention: dropping it would move the merged contribution onto the convention and
		// stop the named file being delivered at all.
		fromPart := ""
		if c.Derive != "" {
			fromPart = fmt.Sprintf(",\"derive\":%q", c.Derive)
		} else if k.src != "" && !(c.Kind == KindSkills && k.src == DefaultSkillsDir) {
			fromPart = fmt.Sprintf(",\"from\":%q", k.src)
		}
		problems = append(problems, fmt.Sprintf(
			"contributes[%d]: a second %q entry naming %s (first at contributes[%d]) — a "+
				"source has exactly one governing entry, so two would each route the same "+
				"files and neither would be the rule. Make them one entry: list every "+
				"audience in one \"agents\" array (e.g. {\"kind\":%q%s,\"agents\":[\"claude\",\"pi\"]}), "+
				"or omit both \"into\" and \"agents\" to reach every agent",
			i, string(c.Kind), named, first, string(c.Kind), fromPart))
	}
	return problems
}

// validateAdapterPairs refuses one PAIR declared twice by ONE pack.
//
// Cross-pack the pair is sole-owned and packload.Collisions' exclusive loop is the check —
// the claim target carries both halves, so two packs declaring `openai → anthropic` group
// onto it. Within a pack that loop is silent by design (`len(packSet) < 2`), and the
// failure it would leave behind is the silent kind the provider validator describes: the
// resolver takes the first match, so a second declaration would be dead while the footprint
// showed two healthy conversions — at two different addresses, which is the way to get a
// jail pointed at a listener nobody started.
//
// Strict path only, like its two siblings: DecodeTolerant validates entries one at a time
// and cannot see siblings.
func (m *Manifest) validateAdapterPairs() []string {
	var problems []string
	seen := map[string]int{}
	hasService := false
	for _, c := range m.Contributes {
		if c.Kind == KindService {
			hasService = true
		}
	}
	for i, c := range m.Contributes {
		if c.Kind != KindAdapter || c.Adapts == nil || c.Adapts.From == "" || c.Adapts.To == "" {
			continue
		}
		// A PLATFORM THE ADAPTER FRONTS IS REACHED BY THE PACK'S OWN SERVICE, which composes an
		// upstream for a provider that names none (AdapterPair.FromPlatforms). A pack whose
		// adapter names a remote gateway or a proxy the user runs has no daemon to compose one.
		if len(c.Adapts.FromPlatforms) > 0 && !hasService {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: adapts.from_platforms needs a `service` in the same pack — a provider "+
					"of those platforms names no %s address, so only the pack's own daemon can reach it, "+
					"and this pack runs none", i, c.Adapts.From))
		}
		key := c.Adapts.From + " -> " + c.Adapts.To
		if first, dup := seen[key]; dup {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: the adaptation %s is declared again (first at contributes[%d]) — "+
					"a protocol pair is sole-owned, and the resolver takes the first match, so the "+
					"second declaration would be dead while the footprint showed two conversions at "+
					"two addresses", i, key, first))
			continue
		}
		seen[key] = i
	}
	return problems
}

// platformsProblems checks the `platforms` list: which kinds may carry it, and the ways
// one can be wrong WITHOUT the closed GOOS/GOARCH vocabulary this package may not import
// (the field's own doc records that ruling).
//
// The kind gate is `update`'s and `profile`'s, in their position and for their reason: a
// field no consumer reads on this kind is a declaration that silently does nothing. It is
// the two kinds that ask "where can this exist at all" — `service` (where the daemon runs)
// and `program` (where the vendor publishes) — and nothing else has an answer to give.
//
// EMPTY-LIST AND ENTRY SHAPE ARE loopholedecl.parsePlatforms', argument for argument. An
// empty list is refused rather than read as "everywhere": a list the author wrote and left
// empty declares support for nothing, so honoring it literally makes the declaration inert
// on every machine while honoring it loosely ignores what they wrote — neither is a good
// silence, so it is an error with both fixes in it. `null` and an absent key are the same
// thing (nil), which is what keeps every manifest written before the key meaning what it
// meant.
// capabilitiesProblems checks the `capabilities` list — the two-kind field's guard,
// written in platformsProblems' shape because it is the same shape of mistake: a list
// declared on a kind that has no consumer for it is a fact nothing can ever read.
//
// The two kinds are the two AUTHENTICATION SOURCES a launch can resolve to (the field's
// own doc has the split): a `provider` speaks for itself, and a `program` speaks for the
// built-in login its CLI uses when no profile selects a provider. No third kind names a
// source, so no third kind takes the field.
//
// The NAMES are not checked, deliberately, and this is the same open-vocabulary ruling
// `serves` and the provider `endpoints` keys carry: a capability core does not know is
// one no `mcp_servers.<name>.provides` names, which suppresses nothing and refuses
// nothing. Closing the set here would make the next capability the `tier` incident again
// — a manifest a newer host staged refusing an older baked entrypoint's boot.
func capabilitiesProblems(label string, c Contribution) []string {
	if c.Capabilities == nil {
		return nil
	}
	if c.Kind != KindProgram && c.Kind != KindProvider {
		return []string{fmt.Sprintf(
			"%s: kind %q does not take \"capabilities\" — the list names the jobs an "+
				"AUTHENTICATION SOURCE performs for itself, which only \"provider\" (the "+
				"source a profile selects) and \"program\" (the built-in login the CLI uses "+
				"when no profile does) have an answer to; no consumer reads it on this kind",
			label, c.Kind)}
	}
	var problems []string
	for i, entry := range c.Capabilities {
		if strings.TrimSpace(entry) == "" {
			problems = append(problems, fmt.Sprintf(
				"%s.capabilities[%d]: empty entry — each one is a capability NAME, the same "+
					"vocabulary an mcp_servers entry's \"provides\" is spelled in "+
					"(e.g. \"web_search\")", label, i))
		}
	}
	return problems
}

// protocolsProblems checks the `protocols` list — the agent's wire declaration
// (docs/reference/protocol-resolution.md#the-three-declarations), guarded in
// capabilitiesProblems' shape because it is the same shape of mistake: a list declared on
// a kind that has no consumer for it is a fact nothing can ever read.
//
// ONE KIND, and it is `program` rather than `program` + `requires`: the resolver asks the
// pack that OWNS an agent's CLI which wires that agent speaks, and it finds that pack by
// bin ownership over the INSTALL contributions (packload.AgentEnv's "the one selected pack
// that installs the agent's CLI"). A `requires` declares a binary it does not install and
// owns no launcher path for, so nothing resolves through it.
//
// The NAMES are not checked, and that is the endpoint key set's own open-vocabulary
// ruling carried over — the field's doc has the argument. What IS checked is the shape a
// list can be wrong in without a vocabulary, which is platformsProblems' rule: an empty
// list declares support for nothing, so it is refused with both fixes in the message
// rather than silently read as "everywhere" or as "nothing".
func protocolsProblems(label string, c Contribution) []string {
	if c.Protocols == nil {
		return nil
	}
	if c.Kind != KindProgram {
		return []string{fmt.Sprintf(
			"%s: kind %q does not take \"protocols\" — the list names the wire protocols a "+
				"PROGRAM can be pointed at, which only \"program\" (the kind that installs the "+
				"agent's CLI) has an answer to; no consumer reads it on this kind", label, c.Kind)}
	}
	if len(c.Protocols) == 0 {
		return []string{label + ": \"protocols\" is an empty list, which declares that this " +
			"program speaks nothing — omit the key to leave the agent unconstrained (every " +
			"provider resolves directly), or name the wires it speaks (e.g. [\"anthropic\"])"}
	}
	var problems []string
	seen := map[string]int{}
	for i, entry := range c.Protocols {
		if strings.TrimSpace(entry) == "" {
			problems = append(problems, fmt.Sprintf(
				"%s.protocols[%d]: empty entry — each one is a protocol NAME, the key a "+
					"provider files an endpoint under (e.g. \"anthropic\", \"openai\")", label, i))
			continue
		}
		// A repeat is refused rather than deduplicated: the list is a PREFERENCE ORDER, and
		// a name appearing twice states two different preferences for one wire — there is no
		// reading of it that is not the author's mistake.
		if first, dup := seen[entry]; dup {
			problems = append(problems, fmt.Sprintf(
				"%s.protocols[%d]: %q is already declared at [%d] — the list is a preference "+
					"order, so one protocol may appear once", label, i, entry, first))
			continue
		}
		seen[entry] = i
	}
	return problems
}

// refreshProblems validates a `program`'s pre-launch refresh (the Refresh type carries the
// shape). field is the label of the `refresh` object itself.
//
// Every refusal here is a declaration that would otherwise do nothing, or do something other
// than it says, WITHOUT a message: an empty argv runs the bare program (an interactive agent)
// as a "refresh"; an empty word reaches the vendor as a zero-length argument; a lock with no
// directory above it guards no store; and a lock outside the home is not the pack's to take.
func refreshProblems(field string, r *Refresh) []string {
	var problems []string
	if len(r.Argv) == 0 {
		problems = append(problems, field+".argv: required — the refresh is the program's own "+
			"argv (bin omitted), and an empty one would launch the program itself as the \"refresh\"")
	}
	for i, w := range r.Argv {
		if strings.TrimSpace(w) == "" {
			problems = append(problems, fmt.Sprintf(
				"%s.argv[%d]: empty word — the refresh is the program's own argv, and an "+
					"empty argument reaches the vendor as one", field, i))
		}
	}
	if r.Lock == "" {
		return append(problems, field+".lock: required — the home-relative lock directory, "+
			"inside the store the refresh writes (e.g. \".pi/.yolo-update.lock\"); "+
			"a refresh with no lock is two jails writing one store at once")
	}
	before := len(problems)
	problems = appendPathProblems(problems, field+".lock", r.Lock)
	if len(problems) > before {
		return problems
	}
	clean := path.Clean(r.Lock)
	if clean != r.Lock || !strings.Contains(clean, "/") {
		problems = append(problems, fmt.Sprintf(
			"%s.lock: %q must be a clean home-relative path NAMING A DIRECTORY INSIDE A STORE "+
				"(\"<store>/<lock>\") — the lock's parent is the directory the refresh writes, and "+
				"a lock with none above it guards nothing", field, r.Lock))
	}
	if !strings.HasPrefix(path.Base(clean), StoreBookkeepingPrefix) {
		problems = append(problems, fmt.Sprintf(
			"%s.lock: %q must be named %s<something> (e.g. \".pi/.yolo-update.lock\") — "+
				"the lock lives inside the store, and only a name with that prefix is known to be "+
				"yolo's bookkeeping rather than the tool's content; a store holding nothing but an "+
				"unmarked lock reads as populated, and the shared_directory hook discards a "+
				"workspace's real tree for it", field, r.Lock, StoreBookkeepingPrefix))
	}
	problems = append(problems, dueOnChangeProblems(field+".due_on_change", r.DueOnChange)...)
	return append(problems, onlyIfProblems(field+".only_if", r.OnlyIf)...)
}

// onlyIfProblems validates a refresh's worth-running test (Refresh.OnlyIf): at least one file and
// at least one string; each file a clean relative file path — home-relative, or relative to the
// directory the program starts in — and each string non-empty and on one line.
func onlyIfProblems(field string, o *RefreshOnlyIf) []string {
	if o == nil {
		return nil
	}
	var problems []string
	if len(o.Files)+len(o.ProjectFiles) == 0 {
		problems = append(problems, field+": names no file — list the home-relative \"files\" or the "+
			"\"project_files\" (relative to where the program starts) whose content makes the refresh worth running")
	}
	for _, list := range []struct {
		name  string
		files []string
	}{{"files", o.Files}, {"project_files", o.ProjectFiles}} {
		if list.files != nil {
			problems = append(problems, dueOnChangeProblems(field+"."+list.name, list.files)...)
		}
	}
	if len(o.Contains) == 0 {
		problems = append(problems, field+".contains: required — the fixed strings whose presence in a "+
			"listed file makes the refresh worth running")
	}
	for i, s := range o.Contains {
		if s == "" || strings.ContainsAny(s, "\r\n\x00") {
			problems = append(problems, fmt.Sprintf("%s.contains[%d]: must be a non-empty string on one line", field, i))
		}
	}
	return problems
}

// DecodeVersionCompatibility reads the pack-owned data carried by a declared files
// contribution. The data is deliberately separate from the program contribution so a
// previously released reader can retain the program while ignoring this generic file effect.
func DecodeVersionCompatibility(data []byte, probeArgs []string) (*VersionCompatibility, []string) {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, []string{"compatibility data: expected one JSON object"}
	}
	values := map[string]string{}
	for dec.More() {
		tok, err = dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, []string{"compatibility data: expected a JSON object key"}
		}
		if _, duplicate := values[key]; duplicate {
			return nil, []string{"compatibility data: duplicate field " + strconv.Quote(key)}
		}
		if key != "refuse_at_or_above" && key != "message" {
			return nil, []string{"compatibility data: unknown field " + strconv.Quote(key)}
		}
		var value string
		if err := dec.Decode(&value); err != nil {
			return nil, []string{"compatibility data: field " + strconv.Quote(key) + " must be a string"}
		}
		values[key] = value
	}
	closing, err := dec.Token()
	if err != nil || closing != json.Delim('}') {
		return nil, []string{"compatibility data: malformed JSON object"}
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, []string{"compatibility data: trailing or malformed data after JSON object"}
	}
	compatibility := &VersionCompatibility{
		RefuseAtOrAbove: values["refuse_at_or_above"],
		Message:         values["message"],
	}
	var problems []string
	if !numericVersionTriplet(compatibility.RefuseAtOrAbove) {
		problems = append(problems, "compatibility data.refuse_at_or_above: must be a numeric major.minor.patch version with components of at most 9 digits")
	}
	if len(probeArgs) == 0 {
		problems = append(problems, "compatibility data requires the program's declared probe_args so the launcher can read its installed version")
	}
	if strings.TrimSpace(compatibility.Message) == "" || len(compatibility.Message) > 500 {
		problems = append(problems, "compatibility data.message: must be a non-empty refusal of at most 500 bytes")
	}
	for _, r := range compatibility.Message {
		if unicode.IsControl(r) {
			problems = append(problems, "compatibility data.message: must be one printable line")
			break
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return compatibility, nil
}

func numericVersionTriplet(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 9 || len(part) > 1 && part[0] == '0' {
			return false
		}
		if _, err := strconv.ParseUint(part, 10, 32); err != nil {
			return false
		}
	}
	return true
}

// versionsDirProblems validates Contribution.VersionsDir. It is refused off a `program`
// delivered `via: "installer"` for `update`'s reason — the native launcher's version prune is
// its one reader, so anywhere else it would be a declaration that silently does nothing — and
// it must be a clean home-relative directory below the home itself, because the prune removes
// entries of it.
func versionsDirProblems(label string, c Contribution) []string {
	if c.VersionsDir == "" {
		return nil
	}
	field := label + ".versions_dir"
	if c.Kind != KindProgram || c.Via != "installer" {
		return []string{fmt.Sprintf(
			"%s: only a \"program\" with via \"installer\" takes \"versions_dir\" — the native "+
				"launcher's version prune is its one reader, and nothing else would read it", field)}
	}
	problems := appendPathProblems(nil, field, c.VersionsDir)
	if len(problems) > 0 {
		return problems
	}
	if clean := path.Clean(c.VersionsDir); clean != c.VersionsDir || clean == "." {
		problems = append(problems, fmt.Sprintf(
			"%s: %q must be a clean home-relative directory path (no ./, //, or trailing /) "+
				"naming a directory below the home", field, c.VersionsDir))
	}
	return problems
}

// installerEnvProblems validates Contribution.InstallerEnv. It is refused off a `program`
// delivered `via: "installer"` for versions_dir's reason: the native launcher is its one reader.
// A present-but-empty object is refused for due_on_change's reason (omitting the key is the way
// to set nothing), and so is a name a process environment cannot carry, the launcher's own
// names, and a value with a NUL byte, which no environment can hold.
func installerEnvProblems(label string, c Contribution) []string {
	if c.InstallerEnv == nil {
		return nil
	}
	field := label + ".installer_env"
	if c.Kind != KindProgram || c.Via != "installer" {
		return []string{fmt.Sprintf(
			"%s: only a \"program\" with via \"installer\" takes \"installer_env\" — the native "+
				"launcher runs the vendor's installer with it, and nothing else would read it", field)}
	}
	if len(c.InstallerEnv) == 0 {
		return []string{field + ": an empty object sets nothing — omit the key, or name the " +
			"variables the installer needs, e.g. installer_env = { PREFIX = \"~/.local\" }"}
	}
	var problems []string
	for _, k := range sortedKeys(c.InstallerEnv) {
		switch {
		case !validEnvName(k):
			problems = append(problems, fmt.Sprintf(
				"%s: %q is not an environment variable name — use letters, digits and _, not "+
					"starting with a digit", field, k))
		case k == "HOME":
			problems = append(problems, fmt.Sprintf(
				"%s: %q is the launcher's to set — it decides where the launcher looks for the "+
					"program; name the installer's own variable for where it installs instead "+
					"(copilot's is PREFIX)", field, k))
		case k == "PATH":
			problems = append(problems, fmt.Sprintf(
				"%s: %q is the launcher's to set — it is how the installer finds curl, tar and "+
					"the rest of its tools; remove it", field, k))
		case strings.HasPrefix(k, "YOLO_") || strings.HasPrefix(k, "_YOLO_"):
			problems = append(problems, fmt.Sprintf(
				"%s: %q is one of yolo's own variables, which a pack may not set for an installer — "+
					"remove it", field, k))
		}
		if strings.ContainsRune(c.InstallerEnv[k], 0) {
			problems = append(problems, fmt.Sprintf(
				"%s.%s: the value holds a NUL byte, which no process environment can carry — "+
					"remove it", field, k))
		}
	}
	return problems
}

// validEnvName reports whether s is a POSIX environment variable name as a shell spells one:
// an ASCII letter or _, then letters, digits and _. The launcher splices it as part of one
// argv word for env(1), and a name outside this set is one no shell could export either.
func validEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// dueOnChangeProblems validates Refresh.DueOnChange: each entry is a clean home-relative FILE
// path the launcher hashes. A present-but-empty list is refused for platforms' reason: it
// declares a trigger that can never fire, where omitting the key is the stated way to have
// none. A duplicate is refused because it can only be a typo for a second file.
func dueOnChangeProblems(field string, files []string) []string {
	if files == nil {
		return nil
	}
	if len(files) == 0 {
		return []string{field + ": an empty list watches nothing — omit the key for a " +
			"stamp-only refresh, or name the files whose content should make it due " +
			"(e.g. [\".pi/agent/settings.json\"])"}
	}
	var problems []string
	seen := map[string]bool{}
	for i, f := range files {
		label := fmt.Sprintf("%s[%d]", field, i)
		if strings.TrimSpace(f) == "" {
			problems = append(problems, label+": empty path")
			continue
		}
		before := len(problems)
		problems = appendPathProblems(problems, label, f)
		if len(problems) > before {
			continue
		}
		if path.Clean(f) != f || strings.HasSuffix(f, "/") || f == "." {
			problems = append(problems, fmt.Sprintf(
				"%s: %q must be a clean home-relative FILE path (no ./, //, or trailing /)", label, f))
			continue
		}
		if seen[f] {
			problems = append(problems, fmt.Sprintf("%s: %q is listed twice", label, f))
		}
		seen[f] = true
	}
	return problems
}

func platformsProblems(label string, c Contribution) []string {
	if c.Platforms == nil {
		return nil
	}
	if c.Kind != KindProgram && c.Kind != KindService {
		return []string{fmt.Sprintf(
			"%s: kind %q does not take \"platforms\" — the list answers \"where can this "+
				"exist at all\", which only \"program\" (where the vendor publishes a build) "+
				"and \"service\" (where the daemon runs) have an answer to; no consumer reads "+
				"it on this kind", label, c.Kind)}
	}
	if len(c.Platforms) == 0 {
		return []string{label + ": \"platforms\" is an empty list, which declares support " +
			"for nothing — omit the key to mean every platform, or name the ones that work " +
			"(e.g. [\"linux/amd64\", \"darwin/arm64\"])"}
	}
	var problems []string
	for i, entry := range c.Platforms {
		if strings.TrimSpace(entry) == "" {
			problems = append(problems, fmt.Sprintf(
				"%s.platforms[%d]: empty entry — each one is \"<goos>\" or \"<goos>/<goarch>\", "+
					"spelled as Go spells them", label, i))
			continue
		}
		// One '/' at most: the entry is a pair, not a path, and "linux/amd64/v3" is an
		// author reaching for a microarchitecture the grammar has no room for — it would
		// otherwise match no machine at all, quietly.
		if strings.Count(entry, "/") > 1 {
			problems = append(problems, fmt.Sprintf(
				"%s.platforms[%d]=%q has more than one \"/\" — an entry is \"<goos>\" or "+
					"\"<goos>/<goarch>\", nothing deeper", label, i, entry))
		}
	}
	return problems
}

// knownRestart reports whether v names a supervisor restart policy. The values are
// spelled here and NOT re-read from internal/loopholedecl (whose ValidRestarts is
// the loophole manifest's authority) for the reason the package doc states:
// packdecl is dependency-free, and the shared READER — supervisor.ParseEnv, which
// both the loophole and the service halves of YOLO_JAIL_DAEMONS feed — is what
// keeps the two spellings honest, not a third import edge. A fourth value must be
// added to the supervisor's accepted set and here in the same change, which is
// exactly the coupling kinds_test.go's combine pin provides for kinds.
func knownRestart(v string) bool {
	switch v {
	case "always", "on-failure", "no":
		return true
	}
	return false
}

// validateProgramBins refuses, within ONE pack, the two ways of declaring a program BIN twice
// that cannot mean anything (PS-D20, docs/reference/provisioner-sets.md):
//
//   - a NEED beside a RECIPE for the same bin: the pack's own recipe already provides it, so the
//     need asks for nothing;
//   - two RECIPES whose `platforms` overlap: on a machine both are published for, two
//     recipes compete for one launcher, and every first-match-wins reader keyed by bin
//     (NativeCapabilities, SpokenProtocols, ...) answers from whichever came first.
//
// Two recipes whose platforms do NOT overlap are allowed, as they were before needs existed:
// an installer published for darwin beside an npm package published for linux is one program
// with a recipe per machine, and only one of them is ever live. Two needs for one bin are
// left alone too — redundant, never wrong. Cross-pack, two recipes for one bin are PS-D18's
// refusal (packload.ProgramProviderCollisions) and a need beside a recipe is the normal case.
// A fork is skipped — its bin is its base's by design (FP-D5). Strict path only, for
// validateServiceNames' reason.
func (m *Manifest) validateProgramBins() []string {
	var problems []string
	needAt := map[string]int{}
	recipesAt := map[string][]int{}
	for i, c := range m.Contributes {
		if c.Kind != KindProgram || c.Bin == "" || c.IsFork() {
			continue
		}
		if c.IsNeed() {
			if r := recipesAt[c.Bin]; len(r) > 0 {
				problems = append(problems, needBesideRecipe(i, r[0], c.Bin))
			} else if _, seen := needAt[c.Bin]; !seen {
				needAt[c.Bin] = i
			}
			continue
		}
		if n, seen := needAt[c.Bin]; seen {
			problems = append(problems, needBesideRecipe(n, i, c.Bin))
			delete(needAt, c.Bin)
		}
		for _, j := range recipesAt[c.Bin] {
			if platformsOverlap(m.Contributes[j].Platforms, c.Platforms) {
				problems = append(problems, fmt.Sprintf(
					"contributes[%d]: program %q has a second recipe (first at contributes[%d]) "+
						"for a platform the first also covers — one pack carries one recipe per "+
						"machine. Give each recipe `platforms` that do not overlap, or delete one",
					i, c.Bin, j))
				break
			}
		}
		recipesAt[c.Bin] = append(recipesAt[c.Bin], i)
	}
	return problems
}

func needBesideRecipe(need, recipe int, bin string) string {
	return fmt.Sprintf(
		"contributes[%d]: program %q is declared with no recipe beside this pack's own recipe "+
			"for it at contributes[%d] — the recipe already provides it, so delete the entry "+
			"with no \"via\"", need, bin, recipe)
}

// platformsOverlap reports whether two `platforms` lists share a machine. An empty list means
// every platform; an entry naming only a GOOS covers every architecture on it, as
// publishedFor reads it.
func platformsOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	for _, x := range a {
		xos, xarch, _ := strings.Cut(x, "/")
		for _, y := range b {
			yos, yarch, _ := strings.Cut(y, "/")
			if xos == yos && (xarch == "" || yarch == "" || xarch == yarch) {
				return true
			}
		}
	}
	return false
}

// validateServiceNames refuses a service NAME declared twice by ONE pack.
//
// Cross-pack, the name is sole-owned and packload.Collisions' exclusive loop is the
// check — the claim target is the bare name, so two packs contributing one service
// group on it. Within a pack that loop is silent by design (`len(packSet) < 2`), and
// the failure it would leave behind is worse than a silent provider replacement: the
// composed YOLO_JAIL_DAEMONS is a LIST, so the second declaration would start a
// SECOND daemon under the same name, doubling the log file and racing on the one
// endpoint file. The provider validator's reasoning (validateProviderNames) holds
// here with sharper teeth, and the same authoring-time-only placement: strict path
// only, because DecodeTolerant validates entries one at a time and cannot see
// siblings.
func (m *Manifest) validateServiceNames() []string {
	var problems []string
	seen := map[string]int{}
	for i, c := range m.Contributes {
		if c.Kind != KindService || c.Name == "" {
			continue
		}
		if first, dup := seen[c.Name]; dup {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: service %q is declared again (first at contributes[%d]) — a "+
					"service name is sole-owned, and the daemon list is keyed by name, so the "+
					"second declaration would start a second daemon racing on the same log and "+
					"endpoint file", i, c.Name, first))
			continue
		}
		seen[c.Name] = i
	}
	return problems
}

// validateProfileNames refuses a profile NAME declared twice by ONE pack (providers.md#declaring-and-selecting-a-profile).
//
// Within a pack the name is sole-owned: it is the selector value, and ProfileFor returns
// the FIRST match, so a second declaration with the same name would silently replace the
// first in every fold while the footprint showed two healthy variants. Cross-pack the
// same name is NOT owned — profile `bedrock` in two packs is two unrelated declarations
// that happen to share a selector value — so nothing here looks beyond one manifest, and
// packload.Collisions never sees a profile collision either (the claim target carries the
// pack name for exactly that reason).
//
// Strict path only, like validateProviderNames: DecodeTolerant validates entries one at a
// time and cannot see siblings.
func (m *Manifest) validateProfileNames() []string {
	var problems []string
	seen := map[string]int{}
	for i, c := range m.Contributes {
		if c.Kind != KindProfile || c.Name == "" {
			continue
		}
		if first, dup := seen[c.Name]; dup {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: profile %q is declared again (first at contributes[%d]) — a "+
					"profile name is sole-owned within a pack: it is the selector value, and "+
					"the second declaration would silently replace the first", i, c.Name, first))
			continue
		}
		seen[c.Name] = i
	}
	return problems
}

// validateProviderNames refuses a provider NAME declared twice by ONE pack.
//
// Cross-pack, the name is sole-owned and packload.Collisions' exclusive loop is the
// check — the claim target is the bare name, so two packs shipping `zai` group on it.
// Within a pack that loop is silent by design (`len(packSet) < 2`), and the failure it
// would leave behind is the silent kind: the composed providers table is keyed by name,
// so the second declaration would REPLACE the first while every footprint and lint run
// showed two healthy claims. So this is the authoring-time half, strict path only — the
// same place `retiredFieldProblems` draws the authoring/jail line, and for the same
// reason: DecodeTolerant validates entries one at a time and cannot see siblings.
func (m *Manifest) validateProviderNames() []string {
	var problems []string
	seen := map[string]int{}
	for i, c := range m.Contributes {
		if c.Kind != KindProvider || c.Name == "" {
			continue
		}
		if first, dup := seen[c.Name]; dup {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: provider %q is declared again (first at contributes[%d]) — a "+
					"provider name is sole-owned, and the composed providers table is keyed by "+
					"name, so the second declaration would silently replace the first", i, c.Name, first))
			continue
		}
		seen[c.Name] = i
	}
	return problems
}

// validateContributionAtWithPackAgent reports the structural problems of ONE contributes entry,
// labeled with its index. Shared by the strict path (validateContributions, which
// validates every entry) and the tolerant path (DecodeTolerant, which validates only
// the entries it keeps but labels them by their ORIGINAL index — the position the
// author sees in pack.json — so a skipped unknown kind never shifts a sibling's label).
func validateContributionAtWithPackAgent(i int, c Contribution, packAgent string) []string {
	label := fmt.Sprintf("contributes[%d]", i)
	if c.Kind == "" {
		return []string{label + ": missing \"kind\""}
	}
	if msg := ValidateKind(c.Kind); msg != "" {
		return []string{label + ": " + msg}
	}
	return validateContributionWithPackAgent(label, c, packAgent)
}

// ValidBinName reports whether name is a BARE PROGRAM NAME — a single PATH segment, the
// only shape a `bin` field may have.
//
// It is the traversal guard for the one manifest field that names a FILE YOLO WRITES
// rather than a path yolo reads: a host launch wrapper (hostwrap.Generate), a jail lazy
// launcher (GenerateAgentLaunchers), and a blocked-tool shim (GenerateShims) are all filed
// at filepath.Join(dir, name), so a bin carrying path structure writes an executable
// OUTSIDE the generated directory — and the canonical target of such a write is a
// bashrc. The schema refuses it here; the writers re-ask this predicate as
// defense-in-depth for callers that bypass the loaders.
//
// Colons are refused for the PATH's sake: a name containing the list separator could
// never be resolved by a PATH lookup, so a manifest declaring one has misnamed something.
// "." and ".." are refused as filenames in their own right.
func ValidBinName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, "/:")
}

// ValidPackName is the grammar a pack REFERENCE must satisfy where the schema names one
// (a profile's `via`): a bare name — ValidBinName's refusals, because the name becomes a
// staging directory — and no "=", the profile-selector separator (validateNeeds refuses
// it on `needs` for the same reason).
func ValidPackName(name string) bool {
	return ValidBinName(name) && !strings.Contains(name, "=")
}

// ViaAddressProblem returns why a service's `via_address` cannot serve via routes, or "".
// Loopback http with an explicit port and nothing after it: the daemon BINDS this address
// (so it must be this jail's loopback, as an adapter's is), and every via route hangs off
// it as /agent/<name>/ (so a path of its own would be a second prefix nothing composes).
func ViaAddressProblem(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "is not a URL: " + err.Error()
	}
	if u.Scheme != "http" {
		return "must be http:// — the bridge serves the jail's loopback in the clear, as an adapter does"
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return "must name the jail's loopback (127.0.0.1, localhost or ::1) — the service binds it"
	}
	if u.Port() == "" {
		return "must carry an explicit port — the service binds it, and a default port is a guess"
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "must be a bare scheme://host:port — every via route hangs off it as /agent/<name>/"
	}
	return ""
}

// binProblem appends the bare-program-name refusal for a bin field. Split from
// validateContribution's kind switch because FOUR fields route through it (program,
// requires, launch, autonomy launch) and their messages must not drift.
func binProblem(problems []string, field, bin string) []string {
	if bin == "" || ValidBinName(bin) {
		return problems // empty is the required-field check's own message
	}
	return append(problems, field+": must be a bare program name — no \"/\", \"..\", "+
		"\":\" or absolute path ("+bin+")")
}

// appendWhenMountProblems checks an env's `when_mount`: a relative path in the namespace its
// mount's `into` names, the same rules as any path (appendPathProblems), and spelled cleanly so
// that the exact-match comparison against a mount's `into` is a comparison of one spelling.
func appendWhenMountProblems(problems []string, field, p string) []string {
	before := len(problems)
	problems = appendPathProblems(problems, field, p)
	if len(problems) == before && (path.Clean(p) != p || p == ".") {
		problems = append(problems, fmt.Sprintf(
			"%s: must be a clean relative path with no \".\", empty, or doubled \"/\" segments (%q)", field, p))
	}
	return problems
}

// validateContribution checks one entry's required fields for its kind, and
// runs the path guards on every path-bearing field.
func validateContribution(label string, c Contribution) []string {
	return validateContributionWithPackAgent(label, c, "")
}

func validateContributionWithPackAgent(label string, c Contribution, packAgent string) []string {
	var problems []string
	req := func(field, val string) {
		if val == "" {
			problems = append(problems, fmt.Sprintf("%s: kind %q needs %q", label, c.Kind, field))
		}
	}
	if c.Kind != KindMCPAuth && c.hasMCPAuthFields() {
		problems = append(problems, fmt.Sprintf(
			`%s: kind %q does not take "store" or other mcp-auth declaration fields`, label, c.Kind))
	}
	// `profile` gates TWO kinds, and the refusal is this schema's standing answer to a
	// field that would otherwise be accepted and ignored: `launch` is contemplated and
	// has no consumer, so a `profile` on any other kind is a declaration that silently
	// does nothing — the exact defect `requires does not take "via"` refuses below, for
	// the same reason. Ahead of the kind switch so a kind added tomorrow inherits the
	// refusal instead of learning about it the hard way.
	if c.Profile != "" && c.Kind != KindConfigOverlay && c.Kind != KindConfigList && c.Kind != KindEnv {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"profile\" — the modifier gates config-overlay and "+
				"config-list (on the target config file's agent) and env (on the launch's profile "+
				"table); no consumer reads it on this kind", label, c.Kind))
	}
	// `node_floor` is program's alone, refused in `profile`'s position and for `profile`'s
	// reason: the only consumer is the launcher generator's interpreter resolution, so a floor
	// on a content kind is a declaration that silently governs nothing.
	// `served_by` is env's alone, refused in `profile`'s position and for its reason: the only
	// consumer is the env fold's served-at-this-notch filter.
	if c.JailOnly && c.Kind != KindEnv && c.Kind != KindDirectory && c.Kind != KindConfigList {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"jail_only\" — declare it on an \"env\", \"directory\", or \"config-list\" entry instead",
			label, c.Kind))
	}
	// `optional` and `same_platform` are mount's delivery gates, refused everywhere else: on any
	// other kind no consumer reads them, so the declaration would silently do nothing.
	if c.Optional && c.Kind != KindMount {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"optional\" — declare it on a \"mount\" entry instead; "+
				"no consumer reads it on this kind", label, c.Kind))
	}
	if c.SamePlatform && c.Kind != KindMount {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"same_platform\" — declare it on a \"mount\" entry instead; "+
				"no consumer reads it on this kind", label, c.Kind))
	}
	// `when_mount` names the delivered pack mount (its `into`) an env declaration waits on. Only
	// an ordinary env reads it: a private program env is delivered by its client alone, and no
	// other kind has variables to withhold.
	if c.WhenMount != "" {
		switch {
		case c.Kind != KindEnv:
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take \"when_mount\" — declare it on an \"env\" entry instead; "+
					"only env has variables to withhold until a mount is delivered", label, c.Kind))
		case c.Bin != "":
			problems = append(problems, fmt.Sprintf(
				"%s: private program env does not take \"when_mount\" — only a jail launch delivers it "+
					"already; remove the field", label))
		default:
			problems = appendWhenMountProblems(problems, label+".when_mount", c.WhenMount)
		}
	}
	if c.HostOnly {
		switch {
		case c.Kind != KindFiles && c.Kind != KindConfigList && c.Kind != KindConfigOverlay:
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take \"host_only\" — declare it on a \"files\", \"config-list\", or \"config-overlay\" entry instead",
				label, c.Kind))
		case c.Kind == KindFiles && c.Agent != "":
			problems = append(problems, fmt.Sprintf(
				"%s: a files DESTINATION (agent %q) does not take \"host_only\"", label, c.Agent))
		case c.JailOnly:
			problems = append(problems, fmt.Sprintf(
				"%s: \"host_only\" and \"jail_only\" cannot both be true on the same entry", label))
		}
	}
	if c.ServedBy != "" && c.Kind != KindEnv {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"served_by\" — it names the jail daemon an \"env\" "+
				"entry's variables point at, so only \"env\" has variables to withhold",
			label, c.Kind))
	}
	if c.ServedBy != "" && strings.TrimSpace(c.ServedBy) != c.ServedBy {
		problems = append(problems, fmt.Sprintf(
			"%s: \"served_by\" %q has surrounding whitespace, so it could never name a daemon",
			label, c.ServedBy))
	}
	// `platform` is provider's DECLARATION (OQ-BR2) and env's / mcp's GATE (OQ-BR8, OQ-BR22),
	// refused in `profile`'s position and for its reason: on any other kind no consumer reads it.
	if c.Platform != "" && c.Kind != KindProvider && c.Kind != KindEnv && c.Kind != KindMCP {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"platform\" — it says what service a PROVIDER is, and on "+
				"\"env\" or \"mcp\" gates the entry on the selected provider being that service; no "+
				"consumer reads it on this kind", label, c.Kind))
	}
	if c.ProviderInherits != "" && c.Kind != KindProvider {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"inherits\" — it names the PROVIDER a provider starts from, "+
				"and no consumer reads it on this kind", label, c.Kind))
	}
	if c.PinnedEndpoint && c.Kind != KindProvider {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"pinned_endpoint\" — it pins a PROVIDER's address against "+
				"the user's `providers` entry, and no consumer reads it on this kind", label, c.Kind))
	}
	// ONE GATE PER CONTRIBUTION. A `profile` gate names a profile and a `platform` gate the
	// service a profile's provider is; with both, the contribution would need a rule for which
	// one wins, and the answer "both must hold" is a profile name gate again, the D5 trap a
	// second profile over one provider falls into (OQ-BR8).
	if c.Kind == KindEnv && c.Platform != "" && c.Profile != "" {
		problems = append(problems, fmt.Sprintf(
			"%s: an \"env\" entry takes one gate, \"profile\" or \"platform\", not both — "+
				"a provider fact keys on the platform alone, so a second profile over the same "+
				"provider gets it too", label))
	}
	if c.Platform != "" {
		if prob := PlatformProblem(label+": \"platform\"", c.Platform); prob != "" {
			problems = append(problems, prob)
		}
	}
	if c.NodeFloor != "" && c.Kind != KindProgram {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"node_floor\" — it selects the interpreter a PROGRAM's "+
				"entrypoint is exec'd under, so only \"program\" has an entrypoint to run", label, c.Kind))
	}
	if prob := nodeFloorProblem(label+": \"node_floor\"", c.NodeFloor); prob != "" {
		problems = append(problems, prob)
	}
	// `provider_sets` is program's alone, for `node_floor`'s reason: it is a fact about what the
	// agent a program installs can hold, and a `profile` key names that program's bin.
	if c.ProviderSets && c.Kind != KindProgram {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"provider_sets\" — it declares that the agent a PROGRAM "+
				"installs holds several providers in one session, so only \"program\" has an agent "+
				"to declare it for", label, c.Kind))
	}
	// `reads_shared_models` is program's alone, for `built_in_providers`' reason: it says what
	// the program reads, so only a kind that installs one has a program to say it of.
	if c.ReadsSharedModels && c.Kind != KindProgram {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"reads_shared_models\" — it declares that the PROGRAM this "+
				"entry installs reads a model file's shared form, so only \"program\" has a "+
				"program to declare it for", label, c.Kind))
	}
	// `model_catalog` is an npm program's alone: its entries are relative to the directory npm
	// installs the program's package into, so no other kind, and no other via, has that
	// directory for them to name a file in.
	problems = append(problems, modelCatalogProblems(label, c)...)
	// `model_menu` is a program's alone: the launcher runs it before exec'ing the program.
	problems = append(problems, modelMenuProblems(label, c)...)
	// `launch_selection` is a program's alone: it hands one launch of the program its selection.
	problems = append(problems, launchSelectionProblems(label, c)...)
	if c.HostWrapper != nil && c.Kind != KindProgram {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"host_wrapper\" — only \"program\" installs a binary "+
				"that yolo host apply can wrap", label, c.Kind))
	}
	// `exact_menu_refuses` is a program's alone: it says how that program's model menu narrows.
	problems = append(problems, exactMenuProblems(label, c)...)
	// `agent_files` is a program's alone: it names files that program's env derive composes.
	problems = append(problems, agentFilesProblems(label, c)...)
	// `built_in_providers` is a program's alone: it names the providers that program implements.
	problems = append(problems, builtInProvidersProblems(label, c)...)
	// `reserved` is skills' alone, refused in `profile`'s position and for `profile`'s reason:
	// the only consumer is the skills destination walk, so a reserved name on any other kind is
	// a declaration that silently protects nothing.
	if len(c.Reserved) > 0 && c.Kind != KindSkills {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"reserved\" — it fences CHILDREN of a skills "+
				"destination, so only \"skills\" has a tree to fence", label, c.Kind))
	}
	problems = append(problems, reservedProblems(label, c.Reserved, c.ReservedNotes)...)
	problems = append(problems, projectDirsProblems(label, c)...)
	problems = append(problems, warnsAboveCharsProblems(label, c)...)
	problems = append(problems, describesProblems(label, c)...)
	problems = append(problems, briefingDeriveProblems(label, c)...)
	problems = append(problems, filesSlotProblems(label, c)...)
	// `update` is program's alone, refused in `profile`'s position and for `profile`'s
	// reason: a verb declared on `requires` (which installs nothing) or on a content kind
	// is read by no consumer, so accepting it would be a declaration that silently does
	// nothing. Only `program` has a program to run it against.
	if len(c.Update) > 0 && c.Kind != KindProgram {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"update\" — the verb runs the installed PROGRAM "+
				"against itself, so only \"program\" has anything to run it on", label, c.Kind))
	}
	// `refresh` is program's alone for the same reason: the launcher runs the refresh
	// through the installed program, so on any other kind no consumer reads it.
	if c.Refresh != nil && c.Kind != KindProgram {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"refresh\" — a pre-launch refresh runs the installed "+
				"PROGRAM from its launcher, so only \"program\" has a launcher to run it from",
			label, c.Kind))
	}
	if c.Refresh != nil && c.Kind == KindProgram {
		problems = append(problems, refreshProblems(label+".refresh", c.Refresh)...)
	}
	problems = append(problems, probeArgsProblems(label, c)...)
	problems = append(problems, herdrAgentProblems(label, c)...)
	problems = append(problems, resumeArgsProblems(label, c)...)
	problems = append(problems, tempCachesProblems(label, c)...)
	problems = append(problems, sandboxTmpdirEnvProblems(label, c)...)
	problems = append(problems, versionsDirProblems(label, c)...)
	problems = append(problems, installerEnvProblems(label, c)...)
	// fork_of, source, build and produces are a fork's alone (fork.go): refused on every other
	// kind and every other via, in `update`'s position and for its reason.
	problems = append(problems, forkFieldPlacementProblems(label, c)...)
	problems = append(problems, buildCachesProblems(label, c)...)
	problems = append(problems, sourcedSkillProblems(label, c)...)
	problems = append(problems, packTreeFieldPlacementProblems(label, c)...)
	problems = append(problems, brewFieldPlacementProblems(label, c)...)
	problems = append(problems, fallbackPlacementProblems(label, c)...)
	problems = append(problems, platformsProblems(label, c)...)
	problems = append(problems, capabilitiesProblems(label, c)...)
	problems = append(problems, protocolsProblems(label, c)...)
	problems = append(problems, platformSwitchProblems(label, c)...)
	problems = append(problems, platformRegionProblems(label, c)...)
	problems = append(problems, needsModelListProblems(label, c)...)
	if c.UnlistedBackgroundModels && c.Kind != KindProgram {
		problems = append(problems, fmt.Sprintf("%s: kind %q does not take \"unlisted_background_models\" — "+
			"it says which models a PROGRAM sends, so only \"program\" has an answer", label, c.Kind))
	}
	problems = append(problems, regionFileProblems(label, c)...)
	problems = append(problems, regionProfileSettingProblems(label, c)...)
	problems = append(problems, envOverrideProblems(label, c)...)
	// `adapts` and `address` are the adapter's whole body, refused elsewhere in `profile`'s
	// position and for its reason: on any other kind they are read by no consumer, so
	// accepting them would be a declaration that silently does nothing. Ahead of the kind
	// switch so a kind added tomorrow inherits the refusal.
	if c.Kind != KindAdapter {
		for _, f := range []struct {
			name string
			set  bool
		}{{"adapts", c.Adapts != nil}, {"address", c.Address != ""}} {
			if !f.set {
				continue
			}
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take %q — a protocol pair and the address that serves it "+
					"are the \"adapter\" kind's whole body; no consumer reads either on this kind",
				label, c.Kind, f.name))
		}
	}
	// `via_address` is the service kind's own (OQ-WG7): on any other kind no daemon binds it.
	if c.ViaAddress != "" {
		if c.Kind != KindService {
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take \"via_address\" — it is the address a SERVICE serves "+
					"via routes under; no consumer reads it on this kind", label, c.Kind))
		} else if why := ViaAddressProblem(c.ViaAddress); why != "" {
			problems = append(problems, fmt.Sprintf("%s: via_address %q %s", label, c.ViaAddress, why))
		}
	}
	// `path` and `add` are the config-list kind's whole body, refused elsewhere in
	// `profile`'s position and for its reason: on any other kind they are read by no
	// consumer. PRESENCE is the test, so an empty `add: []` is refused too — it is still a
	// declared field. config-overlay is named in the message's migration because it is the
	// kind an author reaching for "append to this array" writes first, and there `add`
	// would be silently ignored while the merge patch replaced the array.
	// `add` is also the `models` kind's append verb (models.go), where it carries model entries
	// rather than JSON values for an array; modelsProblems checks it there.
	problems = append(problems, modelsProblems(label, c)...)
	if c.Kind != KindConfigList {
		for _, f := range []struct {
			name string
			set  bool
		}{{"path", c.Path != "" && !(c.Kind == KindProgram && c.Via == ViaBrew)}, {"add", len(c.Add) > 0 && c.Kind != KindModels},
			{"remove", len(c.Remove) > 0}, {"remove_matching", len(c.RemoveMatching) > 0}} {
			if !f.set {
				continue
			}
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take %q — a JSON Pointer to an array and the entries "+
					"added to or removed from it are the \"config-list\" kind's whole body; no "+
					"consumer reads them on this kind. To add entries to an array without replacing it, write "+
					"a [[config_list]] table with surface = \"<agent>/<name>\", "+
					"path = \"/<key>\" and add = [...]", label, c.Kind, f.name))
		}
	}
	// `agent`/`agents` are the AUDIENCE pair, and they are refused everywhere else for
	// `profile`'s reason and in `profile`'s position — ahead of the kind switch, so a kind
	// added tomorrow inherits the refusal instead of accepting a field nothing reads on it.
	// `briefing`, `skills` and `files` are the three kinds whose content MANY packs deliver
	// into destinations AGENT packs name — the only place "who is this for?" is a question
	// with more than one answer.
	if c.Kind != KindBriefing && c.Kind != KindSkills && c.Kind != KindFiles && c.Kind != KindInstructions {
		if c.Kind == KindModels {
			// `models` alone accepts an audience, and only its scoped `only` form reads it.
			// Its body validation handles the verb/empty-list rules; this reuses the bin
			// namespace guard without admitting the singular destination identity.
			for i, a := range c.Agents {
				problems = binProblem(problems, fmt.Sprintf("%s.agents[%d]", label, i), a)
			}
		} else {
			for _, f := range []struct {
				name string
				set  bool
			}{{"agent", c.Agent != ""}, {"agents", len(c.Agents) > 0}} {
				if !f.set {
					continue
				}
				problems = append(problems, fmt.Sprintf(
					"%s: kind %q does not take %q — a destination's identity and an entry's "+
						"audience are read for \"briefing\", \"skills\" and \"files\" only; no "+
						"consumer reads either on this kind", label, c.Kind, f.name))
			}
		}
		if c.To != nil {
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take \"to\" — slot addressing is read for \"briefing\", "+
					"\"skills\" and \"files\" only; no consumer reads it on this kind", label, c.Kind))
		}
	}
	// `reads`, `ignore` and `redeliver` are the `instructions` kind's whole body, refused elsewhere
	// for `forward`'s reason: nothing reads them on another kind.
	if c.Kind != KindInstructions && c.Kind != KindBriefing && !c.Reads.IsZero() {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"reads\" — it is part of the \"instructions\" kind's body "+
				"(or a \"briefing\" producer); no consumer reads it on this kind", label, c.Kind))
	}
	if c.Kind != KindInstructions {
		for _, f := range []struct {
			name string
			set  bool
		}{{"ignore", c.Ignore != nil}, {"redeliver", c.Redeliver != nil}} {
			if f.set {
				problems = append(problems, fmt.Sprintf(
					"%s: kind %q does not take %q — it is part of the \"instructions\" kind's body; "+
						"no consumer reads it on this kind", label, c.Kind, f.name))
			}
		}
	}
	// `forward` is intercept's whole body, refused elsewhere in `profile`'s position and for
	// its reason: on any other kind no shim execs it.
	if len(c.Forward) > 0 && c.Kind != KindIntercept {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"forward\" — it is the argv an \"intercept\" shim execs; "+
				"no consumer reads it on this kind", label, c.Kind))
	}
	// `guard` likewise: only a blocked-tool's shim reads it.
	if c.Guard != "" && c.Kind != KindBlockedTool {
		problems = append(problems, fmt.Sprintf(
			"%s: kind %q does not take \"guard\" — it makes a \"blocked-tool\" shim refuse by "+
				"path; no consumer reads it on this kind", label, c.Kind))
	}
	if c.WhenPack != "" {
		switch {
		case c.Kind != KindFiles && c.Kind != KindConfigList && c.Kind != KindConfigOverlay:
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take \"when_pack\" — owner-gating is read for \"files\", "+
					"\"config-list\", and \"config-overlay\" entries only", label, c.Kind))
		case c.Kind == KindFiles && c.Agent != "":
			problems = append(problems, fmt.Sprintf(
				"%s: a files DESTINATION (agent %q) does not take \"when_pack\"", label, c.Agent))
		case c.Kind == KindFiles && c.Into == "":
			problems = append(problems, fmt.Sprintf(
				"%s: \"when_pack\" requires \"into\" — addressed entries already gate on their "+
					"target agent's pack", label))
		case !ValidPackName(c.WhenPack):
			problems = append(problems, fmt.Sprintf(
				"%s.when_pack: %q is not a valid pack name", label, c.WhenPack))
		}
	}
	if c.Provenance != "" {
		switch {
		case c.Kind != KindFiles:
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q does not take \"provenance\" — vendored-file provenance is read for "+
					"\"files\" entries only", label, c.Kind))
		case c.Agent != "":
			problems = append(problems, fmt.Sprintf(
				"%s: a files DESTINATION (agent %q) does not take \"provenance\"", label, c.Agent))
		case c.From == "" || c.Into == "":
			problems = append(problems, fmt.Sprintf(
				"%s: \"provenance\" requires both \"from\" and \"into\"", label))
		default:
			problems = appendPathProblems(problems, label+".provenance", c.Provenance)
		}
	}
	switch c.Kind {
	case KindBlockedTool:
		problems = append(problems, guardProblems(label, c)...)
	case KindIntercept:
		req("bin", c.Bin)
		problems = binProblem(problems, label+".bin", c.Bin)
		problems = append(problems, interceptProblems(label, c)...)
	case KindProgram:
		req("bin", c.Bin)
		problems = binProblem(problems, label+".bin", c.Bin)
		// An EMPTY word in the verb is refused rather than dropped. The launcher passes
		// the list to the program as argv, so an empty element reaches the vendor as a
		// zero-length argument — which `claude ""` and friends read as a malformed
		// subcommand, from a manifest that looked fine. The list may be absent; it may
		// not contain nothing.
		for i, w := range c.Update {
			if strings.TrimSpace(w) == "" {
				problems = append(problems, fmt.Sprintf(
					"%s.update[%d]: empty word — the verb is the program's own argv, and an "+
						"empty argument reaches the vendor as one", label, i))
			}
		}
		// `via` is a CLOSED enum, and the strict refusal below is only half the rule: the
		// tolerant path skips an unknown value instead of refusing it, so a third delivery
		// mechanism cannot brick a jail on a pre-`just load` image (packdecl.unknownViaSkip,
		// program-delivery.md §6.2 / R6). An EMPTY via stays a hard problem on both paths.
		//
		// The sibling closed enums with the SAME future-skew shape — `state`'s scope, the
		// hook names (KnownHooks), and the manifest-level `skills_tier` — are deliberately
		// NOT widened here: each is skew-sensitive in exactly this way, and whoever adds a
		// value to one extends its tolerance first, in its own change.
		//
		// MEMBERSHIP IS KnownVia's, not this switch's, so the strict refusal and the
		// tolerant skip cannot come to disagree about which values exist (knownVias).
		// What stays here is the per-value REQUIRED FIELD, which is this function's own
		// business — the switch below adds no member and can subtract none.
		switch {
		case c.Via == "":
			// NO RECIPE: a need (OQ-PS11). What a `requires` was, and held to what a
			// `requires` accepted — every other field is a recipe's or an agent's, and on a
			// need no consumer would read it.
			problems = append(problems, needFieldProblems(label, c)...)
		case !KnownVia(c.Via):
			problems = append(problems, fmt.Sprintf("%s: unknown via %q (%s)", label, c.Via, viaList()))
		case c.Via == "npm":
			req("package", c.Package)
			// PRESENCE was the whole check until 2026-09-02, and presence is not enough: the
			// value's next reader is the in-jail launcher, which reconstructs the selector
			// VERBATIM (entrypoint's splitNpmSpec/npmInstallSpec) and hands it to
			// `npm install -g` inside the container, where the author never sees the failure.
			// The SHAPE is decidable here, from the string alone, with no registry and no
			// version policy — see NpmPackageProblem for exactly how far it goes.
			if prob := NpmPackageProblem(c.Package); prob != "" {
				problems = append(problems, fmt.Sprintf("%s.package %q: %s", label, c.Package, prob))
			}
		case c.Via == "installer":
			req("url", c.URL)
		case c.Via == ViaSource:
			// A FORK: its four fields required, and the program fields that are its base's
			// refused (fork.go says which, and why).
			problems = append(problems, forkProblems(label, c)...)
		case c.Via == ViaPack:
			// A PROGRAM BUILT FROM THE PACK'S OWN TREE: `from` and `run` required, `build` and
			// `prebuilt` checked when present, and the other vias' delivery fields refused
			// (packtree.go says which, and why).
			problems = append(problems, packTreeProblems(label, c)...)
		case c.Via == ViaBrew:
			// A HOMEBREW TAP PROGRAM: `formula` required and fully qualified, optional clean
			// relative `path`, and other vias' delivery fields refused (brew.go, PT-D11, PT-D13).
			problems = append(problems, brewProblems(label, c)...)
		}
	case KindSkills, KindBriefing, KindFiles:
		// A contribution of these three kinds is ONE OF TWO THINGS, and which one is decided by
		// `agent` alone (docs/reference/pack-system.md#briefing-p5):
		//
		//   - A DESTINATION (`agent` set) is where addressed content lands: an agent pack's
		//     `{agent, into}`. It needs `into` — the path is the whole declaration — and it
		//     SOURCES NOTHING, for every kind. `from` on one is refused rather than
		//     accepted-and-ignored, because reading it as content is the overload that made a
		//     files slot a mount with addressed mounts nested inside it (pi-pack-extensions.md
		//     §3), and on briefing/skills it made every agent pack's destination line read the
		//     pack's own root prose into its own agent. `agent` without `into` stays refused.
		//
		//   - CONTENT (no `agent`) is what a pack ships. It names its route by `into` (a path),
		//     by `agents` (an audience whose destination is borrowed from the pack owning that
		//     agent), or — for `briefing` and `skills` only — by NEITHER, which is a BROADCAST to
		//     every destination of the kind the selected pack set declares (P2, "silence means
		//     broadcast", and now a manifest can say it). That is exactly what core's synthetic
		//     zero-ceremony borrower does, so the resolver already handles the nil audience.
		//
		// `files` is the exception on both axes, and the reason is the same one twice: it has no
		// CONVENTIONAL source (it is CombineExclusive over an arbitrary tree, so the declaration
		// is the only thing that can name it, and `from` stays required) and its destinations
		// are agent-specific slot TYPES (pi extensions, themes), so "every agent" has no meaning
		// for it (docs/reference/pack-system.md#briefing-non-goals). `skills` and `briefing` each have a convention
		// — DefaultSkillsDir, and every *.md directly inside DefaultBriefingDir — so an omitted
		// `from` there names the convention rather than nothing.
		switch {
		case c.IsBuiltTree():
			// A BUILT TREE (patchedext.go): a patched extension, `source` and `patches` in place of
			// `from` (docs/reference/pi-extensions.md §4), or an unmodified one, `source` alone
			// (docs/reference/pi-extension-store-builds.md §4.1), landing at the `into` it names.
			problems = append(problems, builtTreeProblems(label, c)...)
		case c.Agent != "":
			if c.To != nil {
				problems = append(problems, fmt.Sprintf(
					"%s: a %s DESTINATION (agent %q) takes no \"to\" — it declares where addressed "+
						"content lands; drop \"to\"", label, c.Kind, c.Agent))
			}
			if c.Into == "" && len(c.Agents) > 0 {
				// `agent` beside `agents` validated before P5 (an audience made `into` optional
				// whatever else the entry carried), so the one shape this switch newly refuses
				// gets a message that spells both readings rather than a bare `needs "into"`.
				problems = append(problems, fmt.Sprintf(
					"%s: kind %q needs \"into\" — \"agent\" makes it a DESTINATION, which "+
						"names where addressed content lands. If this entry is CONTENT for %v, "+
						"drop \"agent\" ({\"kind\":%q,\"agents\":[...]}); if it is %q's "+
						"destination, give it \"into\" and drop \"agents\"",
					label, c.Kind, c.Agents, string(c.Kind), c.Agent))
			} else {
				req("into", c.Into)
			}
			if c.From != "" {
				problems = append(problems, fmt.Sprintf(
					"%s: a %s DESTINATION (agent %q) takes no \"from\" — it declares where "+
						"addressed content lands and ships none of its own; to ship the pack's "+
						"own %s, address it: {\"kind\":%q,\"agents\":[%q],\"from\":%q}",
					label, c.Kind, c.Agent, contentNoun(c.Kind), string(c.Kind), c.Agent, c.From))
			}
		case c.Kind == KindFiles:
			req("from", c.From)
			if c.Into == "" && len(c.Agents) == 0 && c.To == nil {
				problems = append(problems, fmt.Sprintf(
					"%s: kind \"files\" needs \"into\" or \"agents\" (or \"to\") — unlike briefing and "+
						"skills it cannot broadcast: it has no conventional source, and its "+
						"destinations are agent-specific slot types, so \"every agent\" means "+
						"nothing for it. Name the audience: {\"kind\":\"files\",\"agents\":[\"<agent>\"],\"from\":%q} (or \"to\":\"<agent>/<slot>\")",
					label, orPlaceholder(c.From, "<tree>")))
			}
		case c.Kind == KindBriefing && c.From != "" && RepositoryInstructionFile(c.From):
			problems = append(problems, ReservedBriefingSourceProblem(label+".from", c.From))
		}
		// `into` and `agents` ARE TWO ANSWERS TO ONE QUESTION, and an entry gives at most
		// one. A destination has one right answer PER AGENT, so `into` cannot be inferred
		// while the agent set is unknown — and a selector supplies precisely that missing
		// input. Naming the audience therefore makes the destination inferable
		// (packload.ResolveDestinations borrows it from the pack that OWNS that agent), and
		// naming both would be a content pack asserting a path it has no business knowing
		// (docs/reference/agent-briefings.md#the-two-halves-and-why-neither-knows-the-others-business, #ba-p4). Naming NEITHER is the broadcast above.
		if len(c.Agents) > 0 && c.Into != "" && !c.IsBuiltTree() {
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q takes \"into\" or \"agents\", not both — an entry that "+
					"names its audience has its destination inferred from the pack that owns "+
					"that agent, and must not name a path it cannot keep current",
				label, c.Kind))
		}
		if len(c.To) > 0 && c.Into != "" && !c.IsBuiltTree() {
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q takes \"into\" or \"to\", not both — an entry addressing a "+
					"slot has its landing path owned by the agent pack",
				label, c.Kind))
		}
		if len(c.To) > 0 && len(c.Agents) > 0 {
			problems = append(problems, fmt.Sprintf(
				"%s: kind %q takes \"to\" or \"agents\", not both — use \"to\" for slot addressing",
				label, c.Kind))
		}
		for i, addr := range c.To {
			if prob := SlotAddressProblem(addr); prob != "" {
				problems = append(problems, fmt.Sprintf("%s.to[%d]: %s", label, i, prob))
			}
		}
		// The audience namespace IS the bin namespace (OQ-BA1), so it gets the bin
		// namespace's guard — reusing binProblem is what stops the two drifting apart.
		problems = binProblem(problems, label+".agent", c.Agent)
		for i, a := range c.Agents {
			if a == "" {
				problems = append(problems, fmt.Sprintf(
					"%s.agents[%d]: empty agent name", label, i))
				continue
			}
			problems = binProblem(problems, fmt.Sprintf("%s.agents[%d]", label, i), a)
		}
		if IsRepoRelativeFrom(c.From) {
			problems = append(problems, repoSourceProblems(label+".from", c)...)
		} else {
			problems = appendPathProblems(problems, label+".from", c.From)
		}
		problems = appendPathProblems(problems, label+".into", c.Into)
		// A DESTINATION IN THE JAIL HOME MAY NOT BE ON PATH. `files` is the kind this
		// matters for — an arbitrary tree at an arbitrary path — but skills and briefing
		// share the guard rather than being exempted by omission: nothing about a skills
		// dir at ~/.local/bin is more sensible, and a guard the reader has to check three
		// case arms to find the shape of is how the fourth kind gets added without it.
		problems = appendJailPathProblems(problems, label+".into", c.Into)
	case KindConfig:
		if len(c.Raw) == 0 {
			problems = append(problems, label+": config needs a \"config\" definition")
		}
	case KindConfigOverlay:
		req("surface", c.Surface)
		if len(c.Raw) == 0 {
			problems = append(problems, label+": config-overlay needs a \"config\" body")
		}
	case KindConfigList:
		req("surface", c.Surface)
		req("path", c.Path)
		problems = append(problems, configListProblems(label, c)...)
	case KindState:
		req("at", c.At)
		problems = appendPathProblems(problems, label+".at", c.At)
		// State is the STRONGER case for the PATH guard, not a weaker one: `files` mounts
		// read-only, but a state subtree is WRITABLE, so a state dir on PATH lets whatever
		// runs in the jail put its own executable there later. The destination is refused
		// for the same reason either way — kind "program" is how a name reaches PATH.
		problems = appendJailPathProblems(problems, label+".at", c.At)
		if c.Scope != "" && c.Scope != "workspace" && c.Scope != "machine" {
			problems = append(problems, fmt.Sprintf("%s: unknown scope %q (workspace or machine)", label, c.Scope))
		}
		if c.Scope == "machine" && c.Why == "" {
			problems = append(problems, label+": machine-scope state needs a \"because\" (it leaks across workspaces)")
		}
	case KindReadsHost:
		req("host", c.Host)
		problems = appendPathProblems(problems, label+".host", c.Host)
	case KindMount:
		req("host", c.Host)
		req("into", c.Into)
		problems = appendPathProblems(problems, label+".host", c.Host)
		problems = appendPathProblems(problems, label+".into", c.Into)
	case KindEnv:
		if c.Bin != "" {
			req("served_by", c.ServedBy)
			problems = append(problems, binProblem(nil, label+".bin", c.Bin)...)
			if c.Profile != "" || c.Platform != "" {
				problems = append(problems, label+": private program env takes neither a profile nor a platform gate")
			}
			if c.JailOnly {
				problems = append(problems, label+": private program env does not take \"jail_only\" — "+
					"only a jail launch delivers it already; remove the flag")
			}
		}
		if len(c.Vars) == 0 {
			problems = append(problems, label+": env needs a non-empty \"vars\" map")
		}
		for k, v := range c.Vars {
			if k == "" {
				problems = append(problems, label+": env has an empty variable name")
			}
			if c.Bin != "" {
				for rest := v; ; {
					start := strings.IndexByte(rest, '{')
					if start < 0 {
						break
					}
					tail := rest[start:]
					end := strings.IndexByte(tail, '}')
					if end < 0 {
						problems = append(problems, fmt.Sprintf("%s: private client env var %q has an incomplete substitution", label, k))
						break
					}
					token := tail[:end+1]
					if token != "{caller_token}" && token != "{listen}" && token != "{client_trust}" {
						problems = append(problems, fmt.Sprintf("%s: private client env var %q has unknown substitution %s", label, k, token))
					}
					if (token == "{caller_token}" || token == "{client_trust}") && v != token {
						problems = append(problems, fmt.Sprintf("%s: private client env var %q must use %s as its whole value", label, k, token))
					}
					rest = tail[end+1:]
				}
				continue
			}
			// {listen} is the one token an env value takes, and only beside `served_by`:
			// it resolves to where the named daemon serves at this launch, so without a
			// daemon it names nothing (docs/plans/notch-convergence.md §2.4, NC-D41).
			if c.ServedBy == "" && strings.Contains(v, loopholedecl.TokenListen) {
				problems = append(problems, fmt.Sprintf(
					"%s: env var %q names %q, which resolves to the listen address of the "+
						"daemon the entry is \"served_by\" — declare \"served_by\" or "+
						"write the address literally", label, k, loopholedecl.TokenListen))
			}
			// {caller_token} scopes a daemon's caller token to the agents this contribution
			// reaches (loopholedecl.TokenCallerToken), so it needs the daemon, the gate that
			// makes the contribution per agent, and the whole value.
			if strings.Contains(v, loopholedecl.TokenCallerToken) {
				switch {
				case c.ServedBy == "":
					problems = append(problems, fmt.Sprintf(
						"%s: env var %q names %q, which resolves to the caller token of the daemon "+
							"the entry is \"served_by\" — declare \"served_by\"",
						label, k, loopholedecl.TokenCallerToken))
				case c.Profile == "" && c.Platform == "":
					problems = append(problems, fmt.Sprintf(
						"%s: env var %q names %q in an entry with no gate, which every "+
							"process of the jail receives. yolo gives a caller token only to the "+
							"agents whose selection reaches it, "+
							"so declare the \"platform\" (or \"profile\") it serves.",
						label, k, loopholedecl.TokenCallerToken))
				case v != loopholedecl.TokenCallerToken:
					problems = append(problems, fmt.Sprintf(
						"%s: env var %q names %q inside a longer value — a client sends the token "+
							"verbatim as its credential, so it must be the whole value",
						label, k, loopholedecl.TokenCallerToken))
				}
			}
		}
	case KindHook:
		if c.Hook == "" {
			problems = append(problems, label+": hook needs a \"hook\" name")
		} else if !knownHook(c.Hook) {
			problems = append(problems, fmt.Sprintf("%s: unknown hook %q", label, c.Hook))
		} else {
			// The name was the ONLY thing checked here until 2026-09-21, so a hook missing
			// the path it acts on validated on the host and failed at boot. The required set
			// is per-hook data (hookRequiredFields), because it is the hook's contract
			// rather than the kind's — and a RETIRED name reaches this arm too, with no
			// entry, which is right: its own migration message is the whole answer.
			// PRESENCE ONLY, DELIBERATELY. A hook's `from` and `at` are ALREADY
			// path-validated by the shared pre-pass above (appendPathProblems over
			// `.from`, which every contribution runs), so `../outside/secrets` is
			// refused at decode without anything here — MEASURED 2026-09-21 against a
			// review finding that claimed it decoded with zero problems. Adding a second
			// appendPathProblems call here duplicates that refusal and reads, to the next
			// person, as evidence the pre-pass does not cover hooks.
			for _, f := range hookRequiredFields[c.Hook] {
				switch f {
				case "from":
					if c.From == "" {
						problems = append(problems, fmt.Sprintf(
							"%s: hook %q needs \"from\" (the home-relative path it acts on)",
							label, c.Hook))
					}
				case "at":
					if c.At == "" {
						problems = append(problems, fmt.Sprintf(
							"%s: hook %q needs \"at\" (a machine-scope state dir this pack declares)",
							label, c.Hook))
					}
				}
			}
			problems = append(problems, hookFlagsProblems(label, c)...)
			problems = append(problems, hostViewProblems(label, c)...)
		}
	case KindMCPSignInBundle:
		problems = append(problems, signInBundleProblems(label, c.MCPSignInBundle)...)
	case KindMCPAuth:
		if c.Bin != "" {
			problems = append(problems, label+`: kind "mcp-auth" does not take "bin" — its store declaration is pack-wide, not bound to one program`)
		}
		problems = append(problems, mcpAuthProblems(label, c.MCPAuthDeclaration())...)
	case KindInstructions:
		problems = append(problems, instructionsProblems(label, c, packAgent)...)
	case KindAutonomy:
		if c.Autonomous == nil && c.Guarded == nil {
			problems = append(problems, label+": autonomy needs at least one of \"autonomous\" or \"guarded\"")
		}
		problems = append(problems, validateAutonomyPosture(label+".autonomous", c.Autonomous)...)
		problems = append(problems, validateAutonomyPosture(label+".guarded", c.Guarded)...)
	case KindProvider:
		req("name", c.Name)
		problems = append(problems, validateProviderEndpoints(label, c.Endpoints)...)
		problems = append(problems, c.APIKeyEnvName.Problems(label)...)
		if c.ProviderInherits != "" && c.ProviderInherits == c.Name {
			problems = append(problems, fmt.Sprintf("%s: \"inherits\" names the provider itself (%q). "+
				"Name the provider whose settings it starts from, or remove the key.", label, c.Name))
		}
		// An agent builds its service's host name from the region (RegionProblem), so a pack's
		// is held to one DNS label as a user's is.
		if c.Region != "" {
			if prob := RegionProblem(label+": \"region\"", c.Region); prob != "" {
				problems = append(problems, prob)
			}
		}
		problems = append(problems, regionEnvNameProblems(label, c.RegionEnvName)...)
		// The variables are a fact about a PLATFORM (the requirement keys on it, OQ-BR2), so a
		// list with no platform to attach it to requires nothing of anybody.
		if len(c.RegionEnvName) > 0 && c.Platform == "" {
			problems = append(problems, label+": \"region_env_name\" names the variables a "+
				"platform's agents read their region from, so it needs the \"platform\" it is a fact "+
				"about — declare one (such as \"aws-bedrock\") beside it")
		}
		for alias, facts := range c.ModelOptions {
			if _, exists := c.Models[alias]; !exists {
				problems = append(problems, fmt.Sprintf("%s: model_options.%s needs a matching models alias", label, alias))
			}
			if len(facts) == 0 {
				problems = append(problems, fmt.Sprintf("%s: model_options.%s has no facts", label, alias))
			}
			if v, has := facts["vendor"]; has && v != nil && !ValidModelVendor(*v) {
				problems = append(problems, fmt.Sprintf("%s: model_options.%s.vendor %q is not one lowercase "+
					"token naming the model's maker, such as \"anthropic\" or \"openai\"", label, alias, *v))
			}
		}
		// The option NAMES are the one thing here worth checking: they are the key set
		// every profile for this provider is measured against, so an empty one declares a
		// key no profile can ever spell and the refusal downstream would quote it. The
		// VALUES need no check from this layer — OptionDefault's decoder already refused
		// anything that is neither a string nor null, and what a default MEANS is the
		// derive's business, not the manifest's (docs/reference/providers.md §"Profiles and
		// options": no value validation happens in core, at any layer).
		for _, k := range sortedKeys(c.Options) {
			if k == "" {
				problems = append(problems, label+": provider has an empty option name")
			}
		}

	case KindProfile:
		// Both fields ARE the kind (§5.2): the name is the selector, the provider is the
		// selection, and a declaration missing either is unreachable in a different way —
		// a nameless one answers to nothing, a providerless one selects nothing. Property
		// 3 makes the second MANDATORY on purpose: the `profile` modifier references a
		// name, and a name that resolves to no provider would be a gate that silently
		// gates nothing.
		req("name", c.Name)
		req("provider", c.Provider)
		// A name containing "=" is unspellable on the launch flags: -p/--profile
		// dispatch their value grammar on it (bare name vs cli=name).
		if c.Via != "" && !ValidPackName(c.Via) {
			problems = append(problems, fmt.Sprintf("%s: kind \"profile\" via %q is not a pack "+
				"name — via names the service pack that carries this profile's traffic "+
				"(e.g. \"wire-bridge\"), and it is resolved against the embedded official packs "+
				"at launch", label, c.Via))
		}
		if strings.Contains(c.Name, "=") {
			problems = append(problems, label+": kind \"profile\" name "+strconv.Quote(c.Name)+
				" must not contain '=' — the -p/--profile value grammar dispatches on it "+
				"(bare name = every selected pack; cli=name = one CLI)")
		}
		// Nor a comma, since a comma separates the entries of one agent's list
		// (docs/reference/providers.md OQ-AP1): `-p pi=zai,openrouter`.
		if strings.Contains(c.Name, ",") {
			problems = append(problems, label+": kind \"profile\" name "+strconv.Quote(c.Name)+
				" must not contain ',' — the -p/--profile value grammar separates the profiles "+
				"of one agent's list with it (-p pi=zai,openrouter)")
		}
		// `config` is a body half the kind carried before OQ-PT8 and the one tombstone
		// cannot catch, because `config` is a live field on two other kinds. Here it is
		// the old variant patch, and the migration is the modifier.
		if len(c.Raw) > 0 {
			problems = append(problems, label+": kind \"profile\" does not take \"config\" "+
				"— a profile is a selection over a provider (name + provider), and the "+
				"patch it used to carry is a config-overlay entry with \"profile\" "+
				"set to this profile's name")
		}
	case KindLoophole:
		// `from` is REQUIRED, unlike skills/briefing and like files: a loophole module has
		// no conventional location to fall back to, and the whole contribution is the
		// pointer. It is also the only thing that can name the loophole, since the module
		// dir's basename IS the loophole's name (loadManifest enforces the agreement), so a
		// missing `from` is not a defaultable omission — it is a claim with no target.
		req("from", c.From)
		problems = appendPathProblems(problems, label+".from", c.From)
		// `into` is deliberately NOT required and NOT accepted-and-ignored: a loophole
		// module is not delivered to a home-relative destination at all. Its host half is
		// spawned by the run pipeline and its jail half is bind-mounted at a path core
		// owns (/etc/yolo-jail/loopholes/<name>), so there is no destination for a pack to
		// name. A declared one would be a field that silently does nothing, which is the
		// defect `skills`' ignored `from` already cost this repo once.
		if c.Into != "" {
			problems = append(problems, label+": loophole does not take \"into\" — a loophole "+
				"module is not staged to a home-relative path; its host half runs on the host and "+
				"its jail half is mounted at /etc/yolo-jail/loopholes/<name>, which core owns")
		}
	case KindAdapter:
		// The pair and the address ARE the kind
		// (protocol-resolution.md#the-three-declarations). A pairless adapter converts
		// nothing; an addressless one converts something and gives the resolver nowhere to
		// point — and the resolver's whole output is an address, so either omission is a
		// declaration with no answer in it.
		switch {
		case c.Adapts == nil:
			problems = append(problems, label+": kind \"adapter\" needs \"adapts\" "+
				"(adapts = { from = \"<protocol>\", to = \"<protocol>\" }) — the pair it converts")
		default:
			if c.Adapts.From == "" || c.Adapts.To == "" {
				problems = append(problems, label+": adapts needs both \"from\" and \"to\" — "+
					"they are protocol names, spelled as a provider files an endpoint under "+
					"them (e.g. adapts = { from = \"openai\", to = \"anthropic\" })")
			} else if c.Adapts.From == c.Adapts.To {
				// A pair with one member converts nothing, and it is not inert: it would
				// claim the pair, so a real adapter for it could never be selected beside it.
				problems = append(problems, fmt.Sprintf(
					"%s: adapts.from and adapts.to are both %q — an adaptation between one "+
						"protocol and itself converts nothing, and it would claim the pair a real "+
						"one needs", label, c.Adapts.From))
			}
			if c.Adapts.FromPlatforms != nil && len(c.Adapts.FromPlatforms) == 0 {
				problems = append(problems, label+": adapts.from_platforms is an empty list, which fronts "+
					"no platform — omit the key instead")
			}
			for i, p := range c.Adapts.FromPlatforms {
				if msg := PlatformProblem(fmt.Sprintf("%s.adapts.from_platforms[%d]", label, i), p); msg != "" {
					problems = append(problems, msg)
				}
			}
		}
		req("address", c.Address)
		problems = append(problems, endpointURLProblems(label+".address", c.Address)...)
	case KindService:
		// The name and at least one daemon half ARE the kind (wire-bridge.md §2.1):
		// a nameless service owns nothing (the supervisor log, the endpoint file and
		// the collision target are all name-keyed), and a daemonless one runs nothing
		// in either namespace — the endpoint would then name a file nothing writes.
		req("name", c.Name)
		if c.JailDaemon == nil && c.HostDaemon == nil {
			problems = append(problems, label+": kind \"service\" needs \"jail_daemon\" or "+
				"\"host_daemon\" (at least one), because a service with neither runs nothing.")
		}
		// The restart policy is the SUPERVISOR's closed enum, and the daemon shares it
		// with the loophole half by contract: one reader (supervisor.ParseEnv) turns
		// both spellings into behavior, so a value the supervisor would silently
		// treat as on-failure is refused here rather than typo-tolerated. Unlike the
		// closed enums validateSkillsTier documents, this set has no tolerant path —
		// it lives identically on both sides of the version boundary, because the
		// reader that interprets it is the same baked binary for both.
		if c.JailDaemon != nil {
			if c.JailDaemon.Restart != "" && !knownRestart(c.JailDaemon.Restart) {
				problems = append(problems, fmt.Sprintf(
					"%s: unknown jail_daemon.restart %q (always, on-failure or no)",
					label, c.JailDaemon.Restart))
			}
			if len(c.JailDaemon.Cmd) == 0 {
				problems = append(problems, label+": jail_daemon needs a non-empty \"cmd\"")
			}
			problems = appendServiceListenTokenProblems(problems, label, "jail_daemon", c.JailDaemon.Cmd)
		}
		if c.HostDaemon != nil && len(c.HostDaemon.Cmd) == 0 {
			problems = append(problems, label+": host_daemon needs a non-empty \"cmd\"")
		}
		if c.HostDaemon != nil {
			problems = appendServiceListenTokenProblems(problems, label, "host_daemon", c.HostDaemon.Cmd)
		}
		// The endpoint is a BARE FILE NAME, not a path: the file lands at
		// /run/yolo-services/<endpoint>, and the directory is core's — an
		// endpoint with structure in it would aim a write outside the directory
		// the schema reserved, which is the same traversal shape appendPathProblems
		// refuses for relative paths. ValidBinName is the exact guard (no "/", ":",
		// no "." or ".."), reused so the two cannot drift.
		if c.Endpoint != "" && !ValidBinName(c.Endpoint) {
			problems = append(problems, label+".endpoint: must be a bare file name — it "+
				"lands at /run/yolo-services/<endpoint> ("+c.Endpoint+")")
		}
		// THE ANTI-LOOPHOLE, as a refusal rather than a comment (kinds.go carries the
		// reasoning): `host` is THE grant-shaped field on a contribution — a read of
		// the host home — and the one thing §2.1 says a service never has. There are
		// no other grant fields to refuse (this struct has no binds, devices,
		// intercepts or jail_env; those are loophole-manifest vocabulary), so this one
		// refusal is the whole boundary, and naming the kind that DOES take the field
		// is the migration.
		if c.Host != "" {
			problems = append(problems, label+": kind \"service\" does not take \"host\" — a "+
				"service holds no grant and crosses no boundary. A daemon "+
				"that reads the host is a kind \"loophole\" entry, which yolo reviews "+
				"for each host access.")
		}
	case KindDirectory:
		problems = append(problems, validateDirectoryContribution(label, c)...)
	}
	return problems
}

// configListProblems checks a config-list's pointer, its entries and the one field it must
// not carry. The target surface's identity is NOT parsed here — that is the engine's
// manifest.ParseSurfaceID, reported by the collector exactly as it is for a config-overlay,
// so the two kinds cannot come to disagree about what an identity is.
func configListProblems(label string, c Contribution) []string {
	var problems []string
	if len(c.Raw) > 0 {
		problems = append(problems, label+": kind \"config-list\" does not take \"config\" — "+
			"its entries ARE its body, in \"add\"; a config body is a config-overlay, which "+
			"REPLACES an array rather than appending to it")
	}
	if c.Path != "" {
		problems = append(problems, configListPathProblems(label+".path", c.Path)...)
	}
	if len(c.Add) == 0 && len(c.Remove) == 0 && len(c.RemoveMatching) == 0 {
		return append(problems, label+": kind \"config-list\" needs \"add\" or \"remove\" "+
			"(or \"remove_matching\") — a JSON array of the entries to append or delete ([] is a declared no-op)")
	}
	if len(c.Add) > 0 {
		problems = append(problems, configListEntriesProblems(label, "add", "append", c.Add)...)
	}
	if len(c.Remove) > 0 {
		problems = append(problems, configListEntriesProblems(label, "remove", "delete", c.Remove)...)
	}
	for i, pat := range c.RemoveMatching {
		if pat == "" {
			problems = append(problems, fmt.Sprintf(
				"%s.remove_matching[%d]: pattern must not be empty", label, i))
		}
	}
	return problems
}

// postureListProblems checks one posture list (AutonomyPosture.Lists) by config-list's
// rules: the two required identities, then configListBodyProblems — the SAME checks a
// `config-list` contribution gets, so the two spellings of one append cannot come to
// disagree about what a well-formed entry is. The surface identity is the collector's to
// parse, as it is for a config-list.
func postureListProblems(label string, l PostureList) []string {
	var problems []string
	const what = "a posture list (a config-list body)"
	for _, f := range []struct{ name, val string }{{"surface", l.Surface}, {"path", l.Path}} {
		if f.val == "" {
			problems = append(problems, fmt.Sprintf("%s: %s needs %q", label, what, f.name))
		}
	}
	return append(problems, configListBodyProblems(label, what, l.Path, l.Add)...)
}

// configListBodyProblems checks a config-list BODY — its pointer (when set; a missing one is
// the caller's required-field message) and its entries — wherever it is declared: as a
// `config-list` contribution, or as a posture list inside an autonomy posture. `what` names
// the declaration in the "needs add" message.
func configListBodyProblems(label, what, path string, add json.RawMessage) []string {
	var problems []string
	if path != "" {
		problems = append(problems, configListPathProblems(label+".path", path)...)
	}
	if len(add) == 0 {
		problems = append(problems, label+": "+what+" needs \"add\" — a JSON "+
			"array of the entries to append ([] is a declared no-op)")
		return problems
	}
	return append(problems, configListEntriesProblems(label, "add", "append", add)...)
}

// configListEntriesProblems checks one entries array of a config-list body — `add` or
// `remove`, named by field, with its verb in the messages: a JSON array, with no null
// anywhere inside it.
func configListEntriesProblems(label, field, verb string, raw json.RawMessage) []string {
	var problems []string
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return append(problems, fmt.Sprintf("%s.%s: %v", label, field, err))
	}
	entries, ok := v.([]any)
	if !ok {
		return append(problems, fmt.Sprintf(
			"%s.%s: must be a JSON array of the entries to %s, not %s — even one entry "+
				"is written [entry]", label, field, verb, jsonTypeName(v)))
	}
	for i, e := range entries {
		if at, found := firstNull(e, nil); found {
			problems = append(problems, fmt.Sprintf(
				"%s.%s[%d]%s: null is not an entry — TOML cannot encode it, and in the merge "+
					"patches beside this kind null means DELETE, which a list entry can never "+
					"ask for", label, field, i, jsonptr.Format(at)))
		}
	}
	return problems
}

// configListPathProblems validates a config-list pointer: RFC 6901 syntax (jsonptr.Parse,
// the ONE grammar the engine also walks it with), not the root, and no empty step.
func configListPathProblems(field, p string) []string {
	tokens, err := jsonptr.Parse(p)
	if err != nil {
		hint := ""
		if !strings.HasPrefix(p, "/") {
			// Only the missing slash is corrected. A dot is NOT rewritten to a step: it is a
			// key byte in a pointer, and guessing "a.b" means two keys is the ambiguity the
			// pointer spelling exists to remove.
			hint = fmt.Sprintf(" — a pointer, not a dotted path: %q, with \"/\" between "+
				"nested keys", "/"+p)
		}
		return []string{fmt.Sprintf("%s: %v%s", field, err, hint)}
	}
	for i, t := range tokens {
		if t == "" {
			return []string{fmt.Sprintf(
				"%s %q: step %d is an empty key — a trailing or doubled \"/\" is almost always a "+
					"typo, and an empty key is not one a config-list may target", field, p, i+1)}
		}
	}
	return nil
}

// firstNull reports the location (as pointer tokens under the entry) of the first null in
// v, walking object keys in sorted order so the message is deterministic.
func firstNull(v any, at []string) ([]string, bool) {
	switch t := v.(type) {
	case nil:
		return at, true
	case []any:
		for i, e := range t {
			if loc, ok := firstNull(e, append(at[:len(at):len(at)], strconv.Itoa(i))); ok {
				return loc, true
			}
		}
	case map[string]any:
		for _, k := range sortedKeys(t) {
			if loc, ok := firstNull(t[k], append(at[:len(at):len(at)], k)); ok {
				return loc, true
			}
		}
	}
	return nil, false
}

// jsonTypeName names a decoded JSON value's type the way an author reads it.
func jsonTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "an object"
	case string:
		return "a string"
	case float64:
		return "a number"
	case bool:
		return "a boolean"
	}
	return fmt.Sprintf("%T", v)
}

// validateAutonomyPosture checks one posture's shape: each launch entry needs a bin, and each
// posture list passes config-list's rules (postureListProblems). The config patch's surface
// schema is validated by the engine at decode time (packdecl stays free of the agentcfg
// dependency), so here we only enforce the structural invariants packdecl owns.
//
// A posture holding ONLY lists is a valid posture: nothing requires a config patch or a
// launch flag beside them, which is the shape a contributor pack's posture takes when all it
// adds is a host-only entry to a surface another pack owns.
func validateAutonomyPosture(label string, p *AutonomyPosture) []string {
	if p == nil {
		return nil
	}
	var problems []string
	for i, l := range p.Launch {
		if l.Bin == "" {
			problems = append(problems, fmt.Sprintf("%s.launch[%d]: needs a \"bin\"", label, i))
		}
		problems = binProblem(problems, fmt.Sprintf("%s.launch[%d].bin", label, i), l.Bin)
		problems = append(problems, launchSubcommandProblems(fmt.Sprintf("%s.launch[%d]", label, i), l)...)
	}
	for i, l := range p.Lists {
		problems = append(problems, postureListProblems(fmt.Sprintf("%s.lists[%d]", label, i), l)...)
	}
	return problems
}

// launchSubcommandProblems refuses a launch row's `subcommands` word no argv[1] could be
// compared with usefully: an empty word, one with whitespace (a launch compares one argv word),
// a flag (a row exempting a flag would read as "no flags when the user typed a flag", which is
// the identical-flag skip's job, not this list's), or a word named twice. A list on a row
// with no flags is refused too: it exempts nothing.
func launchSubcommandProblems(label string, l AutonomyLaunch) []string {
	var problems []string
	if len(l.Subcommands) > 0 && len(l.Flags) == 0 {
		problems = append(problems, label+": \"subcommands\" exempt words from this row's flags, "+
			"and it declares none; drop \"subcommands\" or add the flags")
	}
	seen := map[string]bool{}
	for i, w := range l.Subcommands {
		field := fmt.Sprintf("%s.subcommands[%d]", label, i)
		switch {
		case w == "":
			problems = append(problems, field+": a subcommand word is empty; name it as typed")
		case strings.ContainsAny(w, " \t\n"):
			problems = append(problems, fmt.Sprintf("%s: subcommand word %q holds whitespace, and "+
				"a launch compares each word with ONE argv word, argv[1]", field, w))
		case strings.HasPrefix(w, "-"):
			problems = append(problems, fmt.Sprintf("%s: %q is a flag, not a subcommand word; a "+
				"launch compares each word with argv[1] as typed", field, w))
		case seen[w]:
			problems = append(problems, fmt.Sprintf("%s: subcommand word %q is named twice", field, w))
		}
		seen[w] = true
	}
	return problems
}

// validateProviderEndpoints checks each endpoint's address and protocol: the base_url
// must be an http/https URL carrying NO userinfo, and the wire_api — when the endpoint
// declares one — must be in the closed set KnownWireAPIs returns.
//
// The userinfo half is the credential rule, and it is a refusal rather than a warning
// because a manifest is the most shareable artifact yolo has: `https://user:tok@host/v1`
// puts a working credential in front of everyone who installs the pack, and a URL check
// that only asked "does it parse" would wave it through. The scheme half is the same rule
// pointed the other way — a `file://` or bare-host URL is a fact about the local machine
// a stranger's manifest cannot know.
//
// The wire_api half is closed because the value is TRANSLATED, not passed through: it
// composes into the providers table, the table crosses to the jail as YOLO_PROVIDERS with
// no re-validation, and each derive maps it onto that agent's own spelling — emitting no
// entry at all for a protocol that agent cannot speak (docs/reference/providers.md §3.4).
// A name outside the set is therefore one NO derive can translate: it would reach every
// consumer as no protocol, silently, from a jail that booted green. The enum is the same
// one internal/config enforces for user-written providers (validateWireAPI asks
// KnownWireAPIs), because the two spellings of a provider are the same entry in the same
// table.
//
// THE SET IS SKEW-SENSITIVE, and this refusal is only the AUTHORING half of the rule (the
// same split validateSkillsTier documents for its own two-value risk): a pack staged by a newer host may name a
// wire protocol this build has never heard of, and refusing it on the tolerant path would
// be the `tier` incident again. DecodeTolerant drops the unknown VALUE and reports it
// (unknownWireAPISkip); an endpoint that declares NO wire_api is simply unremarkable here,
// so the skip's output passes this check clean.
// ProviderAddressConflictMessage is the ONE refusal both layers give a provider entry
// carrying the `base_url` shorthand AND an `endpoints` map. internal/config's
// validateProviders spends it on an entry a user wrote; packload.ComposeProviders spends
// it on the same entry COMPOSED — a user `base_url` over a pack that ships `endpoints`
// merges per field into exactly the pair this names, which is the pair the validator
// refuses (docs/reference/providers.md §4.1, OQ-PT2). One text, not two wordings, because
// a message stated twice is the same drift a vocabulary stated twice is: the layer that
// refuses the input and the layer that composes the output would come to disagree about
// whether the pair is a defect at all.
//
// Overriding a pack that ships endpoints stays spellable, and the message says how: write
// the URL under the protocol — `endpoints.<protocol>.base_url` — the same per-field merge
// in the shape the pack already used. What the refusal costs is only the shorthand as an
// override spelling, and the shorthand is precisely what is ambiguous once more than one
// protocol is in play.
const ProviderAddressConflictMessage = "base_url and endpoints are both set — base_url is " +
	"the single-protocol shorthand and cannot be combined with it. Move the URL into " +
	"endpoints, under the protocol it speaks."

// endpointURLProblems is the ONE rule for every address a manifest ships — a provider's
// `endpoints.<protocol>.base_url` and an adapter's `address`. One function rather than two
// copies, because the two are the same fact wearing different field names: a URL a pack
// hands a stranger, which some agent's process will be pointed at.
//
// The userinfo half is the credential rule, and it is a refusal rather than a warning
// because a manifest is the most shareable artifact yolo has: `https://user:tok@host/v1`
// puts a working credential in front of everyone who installs the pack, and a URL check
// that only asked "does it parse" would wave it through. The scheme half is the same rule
// pointed the other way — a `file://` or bare-host URL is a fact about the local machine a
// stranger's manifest cannot know.
//
// An EMPTY string reports nothing here: whether the field is required is the caller's
// question (a provider endpoint and an adapter each say so in their own words), and
// answering it twice would print two messages for one omission.
func endpointURLProblems(label, raw string) []string {
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", label, err)}
	}
	var problems []string
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		problems = append(problems, fmt.Sprintf(
			"%s: must be an http or https URL (%s)", label, raw))
	}
	if parsed.User != nil {
		problems = append(problems, fmt.Sprintf(
			"%s: must not carry userinfo — %q is a credential in a file a pack ships to "+
				"strangers; name an env var the user hydrates instead", label, raw))
	}
	return problems
}

func validateProviderEndpoints(label string, endpoints map[string]ProviderEndpoint) []string {
	var problems []string
	for _, proto := range sortedKeys(endpoints) {
		ep := endpoints[proto]
		u := ep.BaseURL
		if u == "" {
			problems = append(problems, fmt.Sprintf("%s.endpoints[%q]: needs a \"base_url\"", label, proto))
			continue
		}
		problems = append(problems, endpointURLProblems(
			fmt.Sprintf("%s.endpoints[%q].base_url", label, proto), u)...)
		if w := ep.WireAPI; w != "" && !KnownWireAPI(w) {
			problems = append(problems, fmt.Sprintf(
				"%s.endpoints[%q].wire_api: unknown wire_api %q (%s) — the derives translate "+
					"this value into each agent's own spelling, and a name outside the set "+
					"translates to nothing, so no agent would get the provider at all", label, proto, w, wireAPIList()))
		}
	}
	return problems
}

// knownWireAPIs is THE canonical protocol vocabulary (docs/reference/providers.md §3.0a,
// OQ-PT1): three PROTOCOL-shaped names, chosen to be NOBODY'S dialect, so a derive cannot
// pass one through and have it work by accident. `openai-chat` and `openai-completions`
// were one protocol under two agents' spellings and collapse into `openai-chat-completions`;
// codex's `responses` loses its spelling in favour of `openai-responses`. A canonical name
// names a protocol — it is never a value any agent reads.
//
// It is closed in the same sense kinds.go's kind set is, but what the closure guards is no
// longer a verbatim crossing: each derive translates canonical → its own agent's spelling
// and emits NOTHING for a protocol that agent cannot speak (§3.4). A name outside the set
// is therefore not "a name some agent happens to know" — it is a name no derive can
// translate, which reaches every consumer as no protocol at all, silently, from a jail
// that booted green. Refusing it here is that failure moved to authoring time, where the
// pack author is still looking.
//
// It lives HERE and not beside the config key it composes into because both layers read
// one vocabulary: a provider a pack ships and the same provider a user writes over are
// the same entry in the same table, and the field's own doc (ProviderEndpoint.WireAPI)
// says the enum that tightens one tightens both. internal/config's validateWireAPI asks
// KnownWireAPIs for exactly that reason — a second copy of the literals is a second
// vocabulary that can drift away from the one this validator enforces.
//
// Sorted, because the enum's error message lists it and the message is a frozen string.
// Three values, one per protocol a provider can speak; a fourth is one line here PLUS a
// dialect row in every derive that can speak it — a protocol no derive translates is a
// name in this list that delivers nothing.
var knownWireAPIs = []string{"anthropic", "openai-chat-completions", "openai-responses"}

// KnownWireAPI reports whether v names a wire protocol this build knows. An empty string
// is NOT known — but for this field an empty value is the ABSENT claim rather than a
// defect (the field is omitempty, so "" and undeclared decode to the same fact, and an
// endpoint may leave the protocol to the consumer's own default), so emptiness is simply
// nobody's problem rather than the hard-problem-on-both-paths rule an empty `via` value follows.
func KnownWireAPI(v string) bool {
	for _, api := range knownWireAPIs {
		if v == api {
			return true
		}
	}
	return false
}

// KnownWireAPIs returns the closed wire_api set, sorted, for diagnostics and tests —
// internal/config's validateWireAPI is the non-test consumer, so the enum a user's config
// is held to and the enum a manifest is held to are one list.
func KnownWireAPIs() []string {
	out := make([]string, len(knownWireAPIs))
	copy(out, knownWireAPIs)
	return out
}

// wireAPIList renders the closed set the way the validator's diagnostics name it
// ("\"anthropic\", \"openai-chat-completions\" or \"openai-responses\""), so the
// message cannot outlive the vocabulary it quotes (viaList's rule).
func wireAPIList() string {
	parts := make([]string, len(knownWireAPIs))
	for i, v := range knownWireAPIs {
		parts[i] = strconv.Quote(v)
	}
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " or " + parts[len(parts)-1]
}

// sortedKeys returns a string-keyed map's keys sorted, so a validation pass over a map
// reports problems in a deterministic order — the same reason footprint.go sorts the maps
// it renders.
func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
