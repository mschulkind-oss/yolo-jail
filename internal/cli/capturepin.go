package cli

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// capturePinUsage is the help for the durable-pin verbs of `yolo capture` (GC-D4).
const capturePinUsage = `yolo capture pin|unpin|pins — keep a stored capture until you say otherwise

  yolo capture pins [--all]         list durable pins (--all: every stored key, pinned or not)
  yolo capture pin <key> [reason]   keep this exact capture key; automatic cleanup never removes it
  yolo capture unpin <key>          release the pin; cleanup may retire the key again

A pin is explicit and lasts until you unpin it: pressure, age windows and superseded
status never evict a pinned key. A pinned key still counts toward the capture store's
size, so pins can put the store over its limit; ` + "`yolo stores`" + ` and ` + "`yolo check`" + ` say so.`

// captureIsPinVerb reports whether the first capture argument names a pin verb.
func captureIsPinVerb(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "pin", "unpin", "pins":
		return true
	}
	return false
}

// captureStoreForPins is the store the pin verbs act on; a variable so a test points it at a
// temp store without touching the real home.
var captureStoreForPins = func() *capture.Store { return &capture.Store{Dir: paths.CapturesDir()} }

// capturePinVerb runs `yolo capture pin|unpin|pins`. Exit 0 succeeded, 1 refused (with its
// next step), 2 a usage mistake.
func capturePinVerb(args []string, out, errw io.Writer) int {
	verb, rest := args[0], args[1:]
	var words []string
	all := false
	for _, a := range rest {
		switch {
		case isHelpToken(a):
			fmt.Fprintln(out, capturePinUsage)
			return 0
		case a == "--all" && verb == "pins":
			all = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo capture %s: unexpected flag %q\n\n%s\n", verb, a, capturePinUsage)
			return 2
		default:
			words = append(words, a)
		}
	}
	store := captureStoreForPins()
	switch verb {
	case "pins":
		if len(words) != 0 {
			fmt.Fprintf(errw, "yolo capture pins: takes no key (got %q)\n\n%s\n", words[0], capturePinUsage)
			return 2
		}
		return capturePinList(store, all, out, errw)
	case "pin":
		if len(words) == 0 {
			fmt.Fprintf(errw, "yolo capture pin: name the capture key to keep\n  `yolo capture pins --all` lists the stored keys.\n")
			return 2
		}
		return capturePin(store, words[0], strings.Join(words[1:], " "), out, errw)
	default:
		if len(words) != 1 {
			fmt.Fprintf(errw, "yolo capture unpin: name exactly one pinned key\n  `yolo capture pins` lists the pins.\n")
			return 2
		}
		return captureUnpin(store, words[0], out, errw)
	}
}

// storedCaptureKey reports whether key names a stored capture, with a refusal message when
// the key is invalid or the store cannot be read. An invalid key is refused before any
// filesystem name is built from it.
func storedCaptureKey(store *capture.Store, key string) (bool, error) {
	// IsPinned fails with pinned=false only for an invalid key (a malformed pin record
	// reports pinned=true), so that case is the refusal.
	if pinned, err := store.IsPinned(key); err != nil && !pinned {
		return false, fmt.Errorf("%q is not a capture key", key)
	}
	keys, err := store.EntryKeys()
	if err != nil {
		return false, fmt.Errorf("the capture store could not be read: %v", err)
	}
	for _, k := range keys {
		if k == key {
			return true, nil
		}
	}
	return false, nil
}

func capturePin(store *capture.Store, key, reason string, out, errw io.Writer) int {
	stored, err := storedCaptureKey(store, key)
	if err != nil {
		fmt.Fprintf(errw, "yolo capture pin: %v\n  Run `yolo capture pins --all` for the keys you can pin.\n", err)
		return 1
	}
	if !stored {
		fmt.Fprintf(errw, "yolo capture pin: no stored capture has the key %q, so there is nothing to keep\n"+
			"  Run `yolo capture pins --all` for the keys you can pin, or `yolo capture <program>` to record one first.\n", key)
		return 1
	}
	if reason == "" {
		reason = "pinned with yolo capture pin"
	}
	if err := store.Pin(context.Background(), key, reason); err != nil {
		fmt.Fprintf(errw, "yolo capture pin: could not record the pin: %v\n  Nothing changed; retry, or run `yolo check` if the store's disk is read-only.\n", err)
		return 1
	}
	fmt.Fprintf(out, "pinned %s — automatic cleanup will never remove it; `yolo capture unpin %s` releases it\n", key, key)
	return 0
}

func captureUnpin(store *capture.Store, key string, out, errw io.Writer) int {
	stored, err := storedCaptureKey(store, key)
	if err != nil {
		fmt.Fprintf(errw, "yolo capture unpin: %v\n  Run `yolo capture pins` for the keys that are pinned.\n", err)
		return 1
	}
	pinned, _ := store.IsPinned(key)
	if !pinned && !stored {
		fmt.Fprintf(errw, "yolo capture unpin: %q is neither pinned nor a stored capture\n  Run `yolo capture pins` for the keys that are pinned.\n", key)
		return 1
	}
	if err := store.Unpin(context.Background(), key); err != nil {
		fmt.Fprintf(errw, "yolo capture unpin: could not release the pin: %v\n  Nothing changed; retry.\n", err)
		return 1
	}
	if !pinned {
		fmt.Fprintf(out, "%s was not pinned; nothing to release\n", key)
		return 0
	}
	fmt.Fprintf(out, "unpinned %s — automatic cleanup may retire it again\n", key)
	return 0
}

func capturePinList(store *capture.Store, all bool, out, errw io.Writer) int {
	pinned, perr := store.PinnedKeys()
	if perr != nil {
		fmt.Fprintf(errw, "yolo capture pins: a pin record could not be read (%v); cleanup treats every capture as pinned until it is fixed\n"+
			"  Delete or repair the unreadable record under the capture store's gc/pins directory, then run `yolo capture pins` again.\n", perr)
	}
	keys, err := store.EntryKeys()
	if err != nil {
		fmt.Fprintf(errw, "yolo capture pins: the capture store could not be read: %v\n  Run `yolo check` for the cause.\n", err)
		return 1
	}
	stored := map[string]bool{}
	for _, k := range keys {
		stored[k] = true
	}
	var names []string
	for k := range pinned {
		names = append(names, k)
	}
	if all {
		for _, k := range keys {
			if !pinned[k] {
				names = append(names, k)
			}
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		if all {
			fmt.Fprintln(out, "no captures are stored")
		} else {
			fmt.Fprintln(out, "no durable pins; `yolo capture pin <key>` keeps a capture (`yolo capture pins --all` lists the keys)")
		}
		return 0
	}
	for _, k := range names {
		state := "pinned"
		switch {
		case !pinned[k]:
			state = "unpinned"
		case !stored[k]:
			state = "pinned (no stored capture has this key)"
		}
		fmt.Fprintf(out, "%s\t%s\n", k, state)
	}
	return 0
}
