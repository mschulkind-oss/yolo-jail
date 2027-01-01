package cli

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// This file holds the terminal-facing jail indicators (tmux/kitty) that wrap a
// `yolo` run. It was formerly internal/frontdoor's terminal.go; SetupJailIndicator
// is called only from the cli dispatch (runRun), so it lives here while the
// StartupBanner half moved next to its sole caller in internal/cli/run.

// projectName returns the jail label: $SM_PROJECT or the cwd basename.
func projectName() string {
	if p := os.Getenv("SM_PROJECT"); p != "" {
		return p
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return filepath.Base(cwd)
}

// SetupJailIndicator sets the terminal jail indicator (kitty tab or tmux pane
// border) and returns a restore func (or nil). Detection priority mirrors
// main(): KITTY_PID (and not TMUX) -> kitty; else tmux. YOLO_NO_TMUX=1 skips
// tmux. Only call this when NOT delegating (see the package doc).
//
// ITS RED HONORS NO_COLOR (https://no-color.org). The indicator is drawn by kitty or
// tmux rather than written as ANSI, but the red tab and border are color yolo adds, so
// they take the gate's NO_COLOR half (tty.NoColor, over this process's environment):
// with it set, the tab keeps its "🔒 JAIL <project>" title and the pane its border
// line and text, and neither turns red. The words carry the signal; the red repeats it.
//
// THE KITTY ARM STANDS DOWN IN A HERDR PANE (HR-D5, docs/reference/herdr-integration.md
// #kitty-indicator-stand-down-and-term_program). herdr removes KITTY_WINDOW_ID but not KITTY_PID, so the arm would fall back to
// `--match recent:0` and retitle the kitty tab holding all of herdr; the herdr label
// (run's herdragent.go) marks the pane instead. The tmux arm keeps running: herdr removes
// TMUX, so it acts only for a tmux started inside the pane, whose border is the right one
// to mark. HERDR_ENV is checked beside TERM_PROGRAM because herdr 0.7.5 leaves the outer
// terminal's TERM_PROGRAM in place.
func SetupJailIndicator() func() {
	if os.Getenv("KITTY_PID") != "" && os.Getenv("TMUX") == "" {
		if inHerdrPane() {
			return nil
		}
		return kittySetupJailTab()
	}
	return tmuxSetupJailPane()
}

// inHerdrPane reports whether this process runs in a herdr pane.
func inHerdrPane() bool {
	return os.Getenv("HERDR_ENV") == "1" || os.Getenv("TERM_PROGRAM") == "herdr"
}

// isattyStdin and tmuxCmd are vars so terminal_test.go can drive the real
// tmuxSetupJailPane without a tmux server. tmuxCmd is the ONE exec seam for every
// tmux call this file makes — a second, unseamed call site would be invisible to
// the restore-argv regressions, which assert on exactly what reaches tmux.
var isattyStdin = func() bool {
	return tty.IsTerminalFile(os.Stdin)
}

var tmuxCmd = func(args ...string) ([]byte, error) {
	return exec.Command("tmux", args...).Output()
}

// kittenCmd is the ONE exec seam for every `kitten @` call this file makes, for the
// reason tmuxCmd is: a test drives the real kittySetupJailTab and asserts on exactly
// what reaches kitty.
var kittenCmd = func(args ...string) ([]byte, error) {
	return exec.Command("kitten", append([]string{"@"}, args...)...).Output()
}

// kittenRun is a kitten call whose outcome nothing reads.
func kittenRun(args ...string) {
	_, _ = kittenCmd(args...)
}

// kittyTabMatch is the `--match` that names THIS launch's tab for every tab command, set and
// restore alike, resolved once at setup so a tab the user switches to or opens during a long launch
// is never the one the restore resets.
//
// `window_id:`, never `id:`: for a tab command kitty reads `id:` as a TAB id first and falls back to
// the tab holding window N only when no tab has that id, and tab and window ids are separate
// counters. A tab opened during the launch that took this window's number as its tab id was the
// one restored, and this launch's tab kept the jail's title and red. With no KITTY_WINDOW_ID, the
// tab focused now is looked up by its id (`kitten @ ls`); `recent:0` is the last resort, which names
// whatever tab is active when the restore runs.
func kittyTabMatch() string {
	if id := os.Getenv("KITTY_WINDOW_ID"); id != "" {
		return "window_id:" + id
	}
	if out, err := kittenCmd("ls"); err == nil {
		if id, ok := focusedKittyTab(out); ok {
			return "id:" + strconv.Itoa(id)
		}
	}
	return "recent:0"
}

// focusedKittyTab is the focused tab's id in the focused OS window of `kitten @ ls` output.
func focusedKittyTab(ls []byte) (int, bool) {
	var osWindows []struct {
		IsFocused bool `json:"is_focused"`
		Tabs      []struct {
			ID        int  `json:"id"`
			IsFocused bool `json:"is_focused"`
		} `json:"tabs"`
	}
	if json.Unmarshal(ls, &osWindows) != nil {
		return 0, false
	}
	for _, w := range osWindows {
		if !w.IsFocused {
			continue
		}
		for _, t := range w.Tabs {
			if t.IsFocused {
				return t.ID, true
			}
		}
	}
	return 0, false
}

func kittySetupJailTab() func() {
	if os.Getenv("KITTY_PID") == "" || !isattyStdin() {
		return nil
	}
	project := projectName()
	matchArg := kittyTabMatch()

	if _, err := kittenCmd("set-tab-title", "--match", matchArg, "🔒 JAIL "+project); err != nil {
		return nil
	}
	// The restore resets only a color this launch set: under NO_COLOR it set none, and a
	// reset to "none" would clear a tab color the user chose.
	colored := !tty.NoColor(nil)
	if colored {
		kittenRun("set-tab-color", "--match", matchArg,
			"active_bg=#cc0000", "active_fg=#ffffff", "inactive_bg=#880000", "inactive_fg=#cccccc")
	}

	return func() {
		// AN EMPTY TITLE CLEARS THE OVERRIDE, so the tab follows its window's title again, as it did
		// before this launch. kitty has no `get-tab-title` to save the old one by: the call this
		// replaced always failed, and the restore pinned every tab to the literal "bash".
		kittenRun("set-tab-title", "--match", matchArg, "")
		if colored {
			kittenRun("set-tab-color", "--match", matchArg,
				"active_bg=none", "active_fg=none", "inactive_bg=none", "inactive_fg=none")
		}
	}
}

// jailColorOpts are the border options whose jail value is COLOR alone, which
// NO_COLOR withholds. pane-border-status and pane-border-format are the border's line
// and its "🔒 JAIL" text, and stay.
var jailColorOpts = map[string]bool{"pane-border-style": true, "pane-active-border-style": true}

func tmuxSetupJailPane() func() {
	if os.Getenv("YOLO_NO_TMUX") == "1" {
		return nil
	}
	if os.Getenv("TMUX") == "" || !isattyStdin() {
		return nil
	}
	pane := os.Getenv("TMUX_PANE")
	jailDir := projectName()

	// THE SETUP IS ONE tmux INVOCATION. It used to be up to sixteen: a presence probe and a
	// value read per border option, the window name, the automatic-rename read, four option
	// writes, and the window writes. Each was a process spawn on every interactive launch.
	// tmux runs a ";"-chained list in order, so the reads complete before the writes that
	// follow them, and the reads' answers come back on stdout in the same order they were
	// asked. Each read is followed by a marker line, which is how the answers are split apart
	// again: an unset option prints nothing at all, so counting lines would not be enough.
	// The marker is per launch and unguessable, so no option VALUE can equal it. A fixed
	// marker was ambiguous: a pane-border-format set to that very text split the answers
	// wrong and lost the original title and border.
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	sectionMark := "@@yolo-jail-section-" + hex.EncodeToString(nonce[:]) + "@@"
	var batch []string
	add := func(cmd ...string) {
		if len(batch) > 0 {
			batch = append(batch, ";")
		}
		batch = append(batch, cmd...)
	}
	mark := func() { add("display-message", "-p", sectionMark) }

	borderOpts := []string{"pane-border-style", "pane-active-border-style", "pane-border-status", "pane-border-format"}
	// What this launch is about to write. Held as a map so the capture below can
	// recognise its OWN marks and decline to save them — see jailMark.
	jailValues := map[string]string{
		"pane-border-style":        "fg=red,bold",
		"pane-active-border-style": "fg=red,bold",
		"pane-border-status":       "bottom",
		"pane-border-format":       " 🔒 JAIL " + jailDir + " ",
	}
	// jailWindowName is written below and recognised on the read side, for the same reason
	// the border values are: a pane found already named JAIL is a previous launch that did
	// not clean up, and saving that name would rename the window to JAIL on every exit
	// forever. Treated as absent, so the restore leaves the name alone and the next clean
	// run has nothing to re-pin.
	//
	// KNOWN LIMIT, stated because the border half does better: an already-latched
	// window keeps the name JAIL. The border heals completely (it has an "unset"
	// spelling that falls back to the window/global value), but a name has no such
	// fallback and the original is unrecoverable — we cannot know what the window
	// was called before some earlier run renamed it. Turning `automatic-rename`
	// back on would re-derive one, and is deliberately NOT done: it would override
	// a user who turned it off on purpose, to fix a stale string.
	const jailWindowName = "JAIL"

	// READS. Presence and value are separate spellings: `show-option -p` prints nothing
	// when the pane has no pane-local override, which is the case that must restore by
	// UNSET, and `-v` prints the value ALONE and unquoted. The -pt form prints
	// `<name> "<value>"` with tmux's own quoting, and parsing that kept the literal quote
	// characters in the saved value.
	for _, opt := range borderOpts {
		add("show-option", "-pt", pane, opt)
		mark()
		add("show-option", "-pvt", pane, opt)
		mark()
	}
	add("display-message", "-p", "#{window_name}")
	mark()
	add("show-window-option", "-v", "automatic-rename")
	mark()

	// WRITES, in the same invocation and after every read above. Under NO_COLOR the two
	// style options are not SET, and are still captured and restored: the restore then puts
	// back what was already there, and it still heals a red border an earlier colored launch
	// left latched.
	noColor := tty.NoColor(nil)
	for _, opt := range borderOpts {
		if noColor && jailColorOpts[opt] {
			continue
		}
		add("set-option", "-pt", pane, opt, jailValues[opt])
	}
	add("set-window-option", "automatic-rename", "off")
	add("rename-window", jailWindowName)

	out, _ := tmuxCmd(batch...)
	// Split the answers on the marker lines. Section i is what read i printed, and a read
	// that printed nothing leaves its section empty.
	var sections []string
	var cur strings.Builder
	for _, line := range strings.SplitAfter(string(out), "\n") {
		if strings.TrimSuffix(line, "\n") == sectionMark {
			sections = append(sections, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteString(line)
	}
	section := func(i int) string {
		if i < len(sections) {
			return sections[i]
		}
		return ""
	}

	// The latch breaker, not an optimisation. If the value already there is one yolo
	// writes, a previous launch's restore did not run — killed by a signal, or discarded by
	// the argv bug below. Saving it would make this launch "restore" the jail border
	// permanently, and every launch after it would do the same, so a single missed restore
	// used to pin the border forever. A mark we recognise as ours is therefore treated as
	// absent, which lets the next clean exit put the pane back even though the pane it
	// found was dirty.
	//
	// It is keyed on the option's own jail value, not on a substring, so a user whose real
	// `pane-border-format` happens to mention a lock glyph keeps it.
	old := map[string]*string{}
	for i, opt := range borderOpts {
		presence := strings.TrimSpace(section(2*i)) != ""
		v := strings.TrimSuffix(strings.TrimSuffix(section(2*i+1), "\n"), "\r")
		if !presence || v == jailValues[opt] {
			old[opt] = nil
			continue
		}
		vv := v
		old[opt] = &vv
	}
	oldWindow := ""
	if n := strings.TrimSpace(section(2 * len(borderOpts))); n != jailWindowName {
		oldWindow = n
	}
	oldAutoRename := strings.TrimSpace(section(2*len(borderOpts) + 1))

	// Each command is built as its own ARGV SLICE and flattened without ever being
	// re-split. It used to be assembled as a string and split on whitespace, which
	// tore any value containing a space into separate arguments: a saved
	// `pane-border-format` of " 🔒 JAIL yolo-jail " became seven of them and tmux
	// answered `command set-option: too many arguments (need at most 2)`.
	//
	// That was catastrophic rather than partial, and it LATCHED. tmux parses a
	// ";"-separated list before executing any of it, so one bad command discards the
	// whole restore — and the next launch then captures the JAIL values as `old`,
	// which contain spaces, so every restore afterwards failed the same way and the
	// border never came back. Measured on tmux 3.7b.
	return func() {
		var cmds [][]string
		for _, opt := range borderOpts {
			if v := old[opt]; v != nil {
				cmds = append(cmds, []string{"set-option", "-pt", pane, opt, *v})
			} else {
				cmds = append(cmds, []string{"set-option", "-put", pane, opt})
			}
		}
		// A window name may contain spaces for the same reason, so it is one
		// argument too.
		if oldWindow != "" {
			cmds = append(cmds, []string{"rename-window", oldWindow})
		}
		if oldAutoRename == "on" {
			cmds = append(cmds, []string{"set-window-option", "automatic-rename", "on"})
		}
		if len(cmds) == 0 {
			return
		}
		var full []string
		for i, cmd := range cmds {
			if i > 0 {
				full = append(full, ";")
			}
			full = append(full, cmd...)
		}
		_, _ = tmuxCmd(full...)
	}
}
