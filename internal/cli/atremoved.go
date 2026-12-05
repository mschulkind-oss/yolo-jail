package cli

// atremoved.go is THE ONE REFUSAL of the removed `--at` flag (docs/reference/named-setups.md#removed-spellings,
// named-setups-plan.md slice 4a): where an agent runs is a named setup now, chosen with
// `--setup <name>`, so every parser that met `--at` (the launch, `yolo host`, `yolo apply`, the
// `yolo config` and `yolo surface` read verbs, `yolo pack build`) refuses it here, in one set of
// words, and each names the spelling that replaces the notch it typed.

import (
	"errors"
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// atFlag is the removed flag's spelling, read only to refuse it.
const atFlag = "--at"

// atRemoved is the launch's refusal of `--at <notch>` (atRemovedFor with no verb).
func atRemoved(notch string) error { return atRemovedFor("", notch) }

// atRemovedFor is the refusal of `--at <notch>` on verb ("" for the launch, else the verb's
// words after `yolo`, such as "apply" or "config get"), naming its replacement: for the launch,
// `yolo host` at the host notch and the setup the notch launched for the others; for a verb,
// that verb with `--setup` and the built-in the notch meant.
func atRemovedFor(verb, notch string) error {
	jailName := setup.Default(setupGOOS).Name
	var name string
	switch config.Confinement(notch) {
	case config.ConfinementHost:
		if verb == "" {
			return errors.New("`--at` is removed. Use `--setup <name>`. To run on the host, use this instead:\n" +
				"    yolo host -- <cmd>")
		}
		name = "host-self"
	case config.ConfinementGuest:
		// The Seatbelt setup the guest notch launched by default, as the yolo account; the
		// refusal names seatbelt-self beside it, for whoever ran it as themselves.
		name = config.SetupForRemovedRuntime(config.GuestRuntime)
	case config.ConfinementJail:
		name = jailName
	}
	spell := func(n string) string {
		if verb == "" {
			return "yolo --setup " + n + " -- <cmd>"
		}
		return "yolo " + verb + " --setup " + n
	}
	switch name {
	case "host-self":
		return errors.New("`--at` is removed. Use `--setup <name>`. To run on the host, use this setup:\n" +
			"    " + spell(name))
	case "seatbelt-yolo-account":
		return errors.New("`--at` is removed. Use `--setup <name>`. To run in a Seatbelt sandbox on a Mac, use this setup:\n" +
			"    " + spell(name) + "\n  (or " + spell("seatbelt-self") + ", to run as your own user)")
	case jailName:
		return errors.New("`--at` is removed. Use `--setup <name>`. To run in a container, use this setup:\n" +
			"    " + spell(name))
	}
	if notch == "" {
		return fmt.Errorf("`--at` is removed. Use `--setup <name>` (`yolo setup list` names them):\n"+
			"    %s", spell(jailName))
	}
	return fmt.Errorf("`--at` is removed. Use `--setup <name>` (`yolo setup list` names them):\n"+
		"    %s\n  (yolo does not know %q as a place to run agents.)", spell(jailName), notch)
}

// lookupNamedSetup is the setup a verb's `--setup <name>` names, a built-in or one of the user
// config's `[setups.*]`, or the refusal naming what is defined (setup.Lookup).
func lookupNamedSetup(name string) (setup.Setup, error) {
	_, user, _ := config.SelectedSetupFromConfig()
	return setup.Lookup(name, user)
}

// setupNotch is the confinement notch a setup acts at (setup.Setup.Kind, named as the notch
// vocabulary the verbs still route on until slice 5 retires it).
func setupNotch(s setup.Setup) config.Confinement { return config.Confinement(s.Kind().String()) }
