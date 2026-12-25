package cli

// subhelp.go is the registration point for per-subcommand `--help`.
//
// It exists because "what does this command do?" was, for most of the CLI, a
// question you could only ask by RUNNING the command. `yolo` is a hand-rolled
// dispatcher (dispatch.go's `registry`), so nothing parses flags before a
// handler is entered; an unrecognized `--help` therefore fell through each
// handler's own flag scan and the command simply did its work. That is worse
// than a missing feature — `yolo init --help` scaffolded a yolo-jail.jsonc and
// appended to .gitignore, `yolo init-user-config --help` wrote
// ~/.config/yolo-jail/config.jsonc, `yolo check --help` ran a full check
// including a nix build, and `yolo prune --help` walked the disk. Interrogating
// a tool must never change the machine (docs/reference/self-documenting-cli.md,
// item 1: help is a REQUEST — stdout, exit 0, no side effect).
//
// The shape is the one `run`/`config`/`pack`/`apply`/`describe`/`check-deps`
// already use, not a second convention: a plain-text `<cmd>Usage` const next to
// the handler, recognized via isHelpToken, answered at the TOP of the handler
// before any config load or any work. What is new here is only the REGISTRY of
// those texts — subcommandUsage — and it is new for one reason: a table keyed by
// the same names dispatch.go's `registry` is keyed by can be walked in a test,
// so "every command answers --help" is checkable by construction rather than by
// a list someone must remember to extend. See subhelp_test.go.
//
// Deliberately NOT done here: intercepting `--help` centrally in dispatchNative.
// `run` must not be intercepted — `yolo -- claude --help` has to reach the inner
// command, which is exactly why wantsTopLevelHelp counts only the first token
// (cli.go) and why runHelpRequested re-implements the scan with run's stricter
// rule (runcmd.go). A central interception would either break that invariant or
// need a per-command predicate anyway, which is what the valueFlags field is.

import (
	"io"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/stores"
)

// subUsage is one command's help registration.
type subUsage struct {
	// text is the full help, plain (no rich markup) so it is byte-stable off a
	// TTY and directly assertable in tests — the property runUsage documents.
	text string
	// valueFlags are this command's flags that consume the NEXT argv token as
	// their value. They are listed so that token is not mistaken for a help
	// request: `yolo init -m --help` asks to mount a path called `--help`, and
	// `yolo broker logs -n --help` asks for `--help` lines. This is the same
	// rule runHelpRequested applies to run's `--network`.
	valueFlags []string
}

// subcommandUsage maps every dispatch-registry key to its help text. EVERY key
// — a command missing from here has no discoverable help, which is the defect
// this table exists to make impossible to reintroduce silently
// (TestEveryRegisteredCommandAnswersHelp walks `registry`, not this map).
//
// Commands that already answered help before this table existed keep answering
// it their own way; their entry here points at the SAME const they print, so the
// table stays the one complete inventory without becoming a second source of
// truth for the text.
var subcommandUsage = map[string]subUsage{
	// Answers via runHelp/runHelpRequested (runcmd.go), whose scan is stricter
	// than helpRequested's: a bare token before `--` starts the inner command, so
	// `yolo run help` runs `help` IN the jail. valueFlags is left empty because
	// nothing here drives that path; run's `--network` skip lives in
	// runHelpRequested, next to the parse it mirrors.
	"run": {text: runUsage},
	// Answer inside their own testable bodies (case isHelpToken(a): ...).
	// config's own handler answers help and owns this shared usage. Its readable
	// set/add/unset verbs consume the next token after --file as a path.
	"config":  {text: configUsage, valueFlags: []string{"--file"}},
	"docs":    {text: docsUsage, valueFlags: []string{"--output", "--format"}},
	"surface": {text: surfaceUsage},
	"pack":    {text: packUsage},
	"skills":  {text: skillsUsage},
	"apply":   {text: applyUsage},
	// `host` answers inside hostMain, like pack/config/apply. valueFlags carries the
	// exec half's -p/--profile so `yolo host -p bedrock --help` is read as help rather
	// than as a profile named "--help".
	"host":              {text: hostUsage, valueFlags: []string{"-p", "--profile", "--format", "--agent"}},
	"capture":           {text: captureUsage},
	"programs":          {text: programsUsage},
	"describe":          {text: describeUsage},
	"resolve-home-path": {text: resolveHomePathUsage, valueFlags: []string{"--workspace"}},
	"check-deps":        {text: checkDepsUsage},
	// Answered via answerHelp, at the top of each handler.
	// --format's value is consumed for every command that takes it, so
	// `yolo check --format --help` asks for a format called "--help" (and is
	// refused as one) rather than reading as a help request — the rule init's -m
	// follows.
	"check": {text: checkUsage, valueFlags: []string{"--format"}},
	// doctor is an alias for check (same handler, same body), so it registers the
	// same text — which names the alias — rather than a near-duplicate that would
	// drift.
	"doctor": {text: checkUsage, valueFlags: []string{"--format"}},
	"stop":   {text: stopUsage, valueFlags: []string{"--setup"}},
	// --format's value is consumed, so `yolo ps --format --help` asks for a format
	// called "--help" (and is refused as one) rather than reading as a help
	// request — the same rule init's -m follows.
	"ps": {text: psUsage, valueFlags: []string{"--format", "--setup"}},
	// `--keep-images` was here until OQ-LS3 removed the flag: it is refused now
	// rather than parsed, so it consumes no value and `yolo prune --keep-images
	// --help` must reach the help (which explains the removal) instead of
	// reading `--help` as its number.
	"prune": {text: pruneUsage, valueFlags: []string{"--image-cache-keep", "--cache-age", "--nix-gc-max", "--format"}},
	// The text lives with the command, in internal/cli/stores, because that package
	// owns the flags it documents; this table stays the one complete inventory.
	"stores":      {text: stores.Usage, valueFlags: []string{"--setup"}},
	"artifacts":   {text: artifactsUsage, valueFlags: []string{"--mode", "--target"}},
	"nix-roots":   {text: nixRootsUsage, valueFlags: []string{"--format"}},
	"trace":       {text: traceUsage, valueFlags: []string{"-o"}}, // Reserved, unimplemented; the value is not help.
	"update":      {text: updateUsage, valueFlags: []string{"--from"}},
	"approve":     {text: approveUsage, valueFlags: []string{"--for", "--revoke", "--workspace", "--note", "--listen", "--reconcile", "--assets", "--jail", "--pane", "--accept-json"}},
	"github":      {text: githubUsage, valueFlags: []string{"--workspace"}},
	"herdr":       {text: herdrUsage},
	"access":      {text: accessUsage},
	"gh":          {text: ghUsage},
	"git-remote":  {text: gitRemoteUsage},
	"host-run":    {text: hostRunUsage, valueFlags: []string{"-C", "--name", "--timeout", "--format"}},
	"wait":        {text: waitUsage, valueFlags: []string{"-C", "--timeout"}},
	"paste":       {text: pasteUsage, valueFlags: []string{"--setup"}},
	"history":     {text: historyUsage, valueFlags: []string{"-C", "--since"}},
	"mcp-auth":    {text: mcpAuthUsage},
	"audit":       {text: auditUsage, valueFlags: []string{"--since", "--service", "--jail", "--workspace", "--set", "--grant"}},
	"loopholes":   {text: loopholesUsage, valueFlags: []string{"--format"}},
	"host-daemon": {text: hostDaemonUsage, valueFlags: []string{"-n", "--lines", "--format"}},
	"broker":      {text: brokerUsage, valueFlags: []string{"-n", "--lines", "--format"}},
	// Both flags consume the next token, so `yolo openai-auth import --from --help`
	// names a file called `--help` (and is refused as one) rather than reading as a
	// help request — the rule init's -m follows. `--host-socket` is parsed by the
	// delegated client and is deliberately absent from the help text: this verb
	// RESOLVES the socket for you, which is the reason it exists.
	"openai-auth": {text: openaiAuthUsage, valueFlags: []string{"--from", "--host-socket"}},
	// `--view-delay` consumes the next token, so `yolo claude-auth refresh --view-delay --help`
	// names a duration called "--help" (and is refused as one) rather than asking for help.
	"claude-auth": {text: claudeAuthUsage, valueFlags: []string{"--view-delay"}},
	// `--enterprise` and `--from` consume the next token.
	"copilot-auth":     {text: copilotAuthUsage, valueFlags: []string{"--enterprise", "--from"}},
	"auth":             {text: authUsage},
	"usage":            {text: usageCmdUsage},
	"init":             {text: initUsage, valueFlags: []string{"--mount", "-m"}},
	"init-user-config": {text: initUserConfigUsage},
	"config-ref":       {text: configRefUsage},
	"features":         {text: featuresUsage, valueFlags: []string{"--format"}},
	// Each verb's own help is yoloAccountVerbUsage's, answered inside runYoloAccount.
	"yolo-account": {text: yoloAccountUsage},
	// Answered inside setupMain; `new`'s --from consumes the next token.
	"setup": {text: setupUsage, valueFlags: []string{"--from"}},
	"env":   {text: envUsage, valueFlags: []string{"--workdir", "-w"}},
	// Answered inside their own testable bodies (allow.go, request.go).
	"allow":           {text: allowUsage},
	"request":         {text: requestUsage},
	"active-provider": {text: activeProviderUsage},
	"import":          {text: importUsage, valueFlags: []string{"--setup", "--without-profile"}},
	"try":             {text: tryUsage, valueFlags: []string{"--setup", "--without-profile"}},
	"catalog":         {text: catalogUsage, valueFlags: []string{"--from", "--session", "--dest", "--format", "--store", "--pins-dir", "--file", "--workspace"}},
}

// helpRequested reports whether args (the rewritten argv[1:], so args[0] is
// normally the subcommand token) asks for this command's help.
//
// It stops at `--`: everything after it belongs to an inner command, the
// invariant the first-token-only top-level rule (cli.go) exists to protect. It
// skips the value of each flag in valueFlags for the reason that field
// documents.
//
// The bare word `help` counts, matching isHelpToken and what `yolo config help`
// / `yolo pack help` already do. The one ambiguity that buys: a positional
// literally named `help` (`yolo yolo-account unshare help`) reads as a help request —
// write `./help` to mean the directory. Uniformity is worth more than that case.
func helpRequested(args []string, valueFlags ...string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return false
		case isHelpToken(a):
			return true
		case slices.Contains(valueFlags, a):
			i++ // its value, whatever it looks like
		}
	}
	return false
}

// answerHelp answers a help request for sub: it writes sub's registered usage to
// out and reports true, so the caller returns 0 having loaded no config, probed
// no runtime, and written no file. False means args was not a help request and
// the caller proceeds with its real work.
//
// Callers pass the literal command name rather than reading args[0], because
// args[0] is only the subcommand token when no global flag precedes it
// (Subcommand skips leading flags), and an alias dispatches under two names.
func answerHelp(sub string, args []string, out io.Writer) bool {
	spec, ok := subcommandUsage[sub]
	if !ok {
		return false
	}
	if !subcommandHelpRequested(sub, args) {
		return false
	}
	io.WriteString(out, spec.text+"\n")
	return true
}

// subcommandHelpRequested reports whether this invocation asks for the
// subcommand's own help. Run has a stricter scanner because `--help` after the
// inner command starts belongs to that command.
func subcommandHelpRequested(sub string, args []string) bool {
	if sub == "run" {
		return runHelpRequested(args)
	}
	spec, ok := subcommandUsage[sub]
	return ok && helpRequested(args, spec.valueFlags...)
}
