package cli

import (
	"fmt"
	"io"
	"os"
)

// surfaceUsage is the existing composition help, transferred to the surface namespace.
const surfaceUsage = `Usage: yolo surface <subcommand>

Show how yolo builds each agent config file it manages (settings, MCP, LSP and
mise config). See 'yolo config-ref'.

Subcommands:
  ls [--all]               List every config file yolo builds, with its path,
                           codec, mode and layers. It also shows whether edits
                           captured in a jail outrank every layer except the
                           computed and managed ones. Then it lists, for each
                           key, which pack set it through config-overlay and
                           whether that pack's value won. For each array, it
                           lists which packs added entries through config-list
                           and whether a higher layer replaces the array.
  render <agent[/file]> [flags]
                           Run the build and print what it would write for every
                           file of <agent>. It writes nothing. The 'host' layer is
                           the copy a launch puts under /ctx, which is what the
                           jail's boot builds from. A preview run outside the
                           jail that staged it reports that layer as unavailable
                           instead of substituting your own file. A copy the
                           launch labeled as yolo's own build counts as a
                           baseline, not a layer. On the host, it prints exactly
                           the file 'yolo host apply --assert' writes into your
                           real home from your configured packs. --explain adds
                           the per-key record yolo keeps.
  diff <agent[/file]> [flags]
                           Show the edits captured in a jail for <agent>, key by
                           key, compared with yolo's last build. Those edits
                           survive deleting the files and building them again.
                           This verb reports nothing else. 'yolo surface ls'
                           shows which layer set each key.
  reset <agent[/file]> [flags]
                           Discard those captured edits, so each file returns to
                           what its layers produce on the next launch. It runs
                           on the host even for a workspace, because it acts on
                           that jail's own home overlay and never on your real
                           home. It refuses while a jail for that workspace is
                           running, and names the command to run inside the jail
                           instead. On the host with host_management "own", it
                           builds the file again as 'yolo host apply --assert'
                           would, so your profile, servers and the packs' overlays
                           stay in it.
  promote <agent[/file]> [flags]
                           Turn edits captured in a jail into declared ones. yolo
                           writes them into a pack (by default your local pack,
                           which applies in every jail and on the host) and clears
                           them from the capture overlay, so the value is declared
                           in one place. Run it on the host, because it writes
                           under ~/.config/yolo-jail/, which no jail can write.
  capture <agent[/file]> [flags]
                           Record the edits now on disk into the overlay, without
                           waiting. Nothing is lost without it, because a jail
                           captures when it ends and the next boot captures again.
                           Use it to read 'diff' while the jail that made the edits
                           is still running. On the host with host_management "own",
                           it records the edits in your real home into the host's
                           capture store, as 'yolo host apply --assert' would, so
                           'diff --setup host-self' shows them before the next apply.

Choosing files:
  Use the identity that 'yolo surface ls' prints, such as pi/settings. A bare
  agent name selects all of that agent's files. The removed --surface flag is
  rejected with a hint.

render flags:
  --explain          Print, for each config key, which layer set it, instead of
                     the built file. The layers run in this order, and later ones
                     win: defaults, host, workspace, config-overlay, config-list,
                     overlay, managed. For each array that config-list adds to,
                     it lists the entries in order with the pack each came from,
                     or names the layer that replaced the assembled array.
  --help, -h         Show this help.

ls flags:
  --all              Include files that do not exist yet. The manifest declares
                     every agent's files, but a jail builds only the files of
                     the agents it selects.

ls, render, diff, reset and capture also take:
  --setup <name>     Ask about a different setup than the one your current
                     directory selects. Use a setup that runs in a jail (the
                     workspace you are standing in) or host-self (your real
                     home). It takes the same names and gives the same refusals
                     as 'yolo apply --setup'. yolo refuses a Seatbelt setup by
                     name, because it cannot show one here. It also refuses a
                     jail setup outside a workspace, instead of quietly answering
                     about the host. There is no --workspace flag, so cd into the
                     project you mean. (--at is removed.)

reset/capture also take:
  --force            reset and capture write files. On the host they act on your
                     real home and could overwrite your own config, so they
                     refuse there unless you pass --force. host_management "own"
                     exempts both, because yolo builds those files and keeps
                     their capture store. Under "none" there is no store, so
                     capture refuses even with --force. A reset of a workspace
                     from the host needs no --force, because those files belong
                     to that jail and not to you. It does refuse while that jail
                     is running, or while yolo cannot ask the container runtime
                     whether it is. --force overrides both.

promote flags:
  --keys a,b         Promote only these captured keys (default: all of them).
  --to <dest>        local (the default unless promotion_target is set in your
                     user config), or pack:<name>. "local" is
                     ~/.config/yolo-jail/local. It needs no packs entry, it is
                     applied after every other pack, and it applies on the host
                     and in every jail.
  --plan             Classify and print, and write nothing. Add --json for the
                     document.
  --force <keys>     Promote these keys even though their names look like
                     credentials. Name each key. There is no blanket form.
  --accept-promotion Write. Without it, promote prints the plan and writes
                     nothing.

yolo refuses to promote a key that is redundant (the layers already produce it),
dead (a layer that owns it overrides it where it sits), tied to the environment
(it holds a jail path), named like a credential, or outranked by a later pack's
config-overlay at the chosen destination. Each refusal names the key and the
reason.

Only a file in 'capture' mode collects edits made in a jail. Files in 'readonly',
'once' and 'copy' mode write no sidecar, so diff and reset do not apply to them.
Use 'user' as the agent for files declared with the host_files config key.

Every verb first prints one line on stderr that says what it is about: the
workspace or home, the setup, what selected it, and the capture store it reads.
Your current directory selects the target. A directory inside a workspace means
that workspace's jail, and any other directory means your real home. You cannot
turn that line off.

Examples:
  yolo surface ls                      # every config file yolo builds, and its mode
  yolo surface render claude           # what a launch would write for claude
  yolo surface diff claude/settings    # edits captured for one listed file
  yolo surface reset claude/settings   # discard that file's captured edits`

// runSurface is the registry handler for `yolo surface <subcommand>`.
func runSurface(args []string) int {
	rest := args
	if len(rest) > 0 {
		rest = rest[1:]
	}
	return surfaceRunW(rest, os.Stdout, os.Stderr)
}

// surfaceRunW routes composition verbs through their existing target and handler pipeline.
func surfaceRunW(args []string, out, errw io.Writer) int {
	if len(args) == 0 || isHelpToken(args[0]) {
		writeSurfaceUsage(out, colorForWriter(out))
		return 0
	}
	verb := args[0]
	rest, setupName, rc := extractSetupFlag("surface", verb, args[1:], errw)
	if rc != 0 {
		return rc
	}
	t, refusal := resolveConfigTarget(setupName)
	if refusal != "" {
		fmt.Fprintf(errw, "yolo surface %s: %s\n", verb, refusal)
		return 1
	}
	fmt.Fprintln(errw, t.disclosure())
	run, ok := surfaceColorVerbs[verb]
	if !ok {
		fmt.Fprintf(errw, "yolo surface: unknown subcommand %q\n\n%s\n", verb, surfaceUsage)
		return 2
	}
	return run(t, rest, out, errw, colorForWriter(out))
}

// surfaceColorVerbs is the explicit registration of existing color-aware composition handlers.
var surfaceColorVerbs = map[string]func(t configTarget, args []string, out, errw io.Writer, color bool) int{
	"render":  configRender,
	"ls":      configLs,
	"diff":    configDiff,
	"reset":   configReset,
	"capture": configCapture,
	"promote": configPromote,
}
