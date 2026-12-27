package run

// daemonadditions.go is the LAUNCH half of docs/design/attach-daemon-activation.md: which
// profile-served daemons a fresh container launch leaves out but freezes as startable later
// (its §3, "eligible additions"), and how an attach reads that frozen list back. The attach's
// transaction is attachadditions.go, and the in-jail half is internal/supervisor.

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

// additionWire is one entry of paths.JailDaemonAdditionsEnv, in supervisor.ParseAdditions' keys.
type additionWire struct {
	Name        string   `json:"name"`
	Cmd         []string `json:"cmd"`
	Restart     string   `json:"restart"`
	Listen      string   `json:"listen,omitempty"`
	CallerToken bool     `json:"caller_token,omitempty"`
	AnyPort     bool     `json:"any_port,omitempty"`
}

// eligibleAdditions is the value a fresh launch freezes in paths.JailDaemonAdditionsEnv, "" for
// none: every daemon in dropped (the ones withoutUnselectedProfileDaemons left out of the payload)
// whose other prerequisites this launch already has. initial is the payload that does start.
//
// WHAT IS LEFT OUT, each because an attach can add an in-jail process and nothing else:
//   - a loophole with a host daemon, since an unselected one's host half is not started either
//     (startLoopholesMatching) and no attach starts one;
//   - an http_proxy adapter and a selected HTTP front (ZRL-D4), which seal to a host half once;
//   - a TLS terminator, whose --add-host is container argv;
//   - a grant-declaring loophole whose binds or devices this launch withheld;
//   - one whose pointer this nested launch inherits (parentjailpointers.go);
//   - one that serves at an address the supervisor would not reserve: a pack service's adaptation
//     address, or a listen address another daemon here declares too.
//
// Listen is the DECLARED address. The supervisor reserves it in the namespace that will bind it,
// or, on a shared one, a free port there (§4.3).
func (o *Options) eligibleAdditions(sharesNetns bool, rt string, set loopholes.Set, packs []*packload.Pack,
	dropped, initial []loopholes.JailDaemonSpec) string {
	if len(dropped) == 0 || slices.Contains(paths.NativeRuntimes, rt) { // parity: NotApplicable — macos-user has no running jail to attach to, so each session starts the daemons its own profile needs
		return ""
	}
	inherited := o.parentJailPointers(rt, set)
	taken := map[string]int{}
	for _, hp := range declaredServedAddresses(initial, packs) {
		taken[hp]++
	}
	for _, s := range dropped {
		if s.Listen != "" {
			taken[s.Listen]++
		}
	}
	var out []additionWire
	for _, s := range dropped {
		if _, inherits := inherited[s.Name]; inherits || s.Intercepts || s.RequiredReady ||
			strings.HasPrefix(s.Name, loopholes.HTTPFrontDaemonPrefix) {
			continue
		}
		if !s.Service {
			lp, ok := set.Lookup(s.Name)
			if !ok || lp.HostDaemon != nil || lp.HTTPProxy != nil || lp.CallBroker != nil {
				continue
			}
			if len(lp.Grants) > 0 && len(o.composedGrants[lp.Name]) == 0 &&
				(len(lp.HostBindMount) > 0 || len(lp.HostDevices) > 0) {
				continue
			}
		}
		if s.Listen != "" && taken[s.Listen] > 1 {
			continue
		}
		if slices.ContainsFunc(declaredServedAddresses([]loopholes.JailDaemonSpec{s}, packs),
			func(hp string) bool { return hp != s.Listen }) {
			continue
		}
		namesListen := slices.ContainsFunc(s.Cmd, func(a string) bool {
			return strings.Contains(a, loopholedecl.TokenListen)
		})
		out = append(out, additionWire{Name: s.Name, Cmd: s.Cmd, Restart: s.Restart, Listen: s.Listen,
			CallerToken: s.CallerToken, AnyPort: sharesNetns && s.Listen != "" && namesListen})
	}
	// The supervisor's own parse has the last word, so nothing is promised that it would drop.
	running := make([]supervisor.Spec, len(initial))
	for i, s := range initial {
		running[i] = supervisor.Spec{Name: s.Name}
	}
	accepted, _, _ := supervisor.ParseAdditions(encodeAdditions(out), running)
	return encodeAdditions(slices.DeleteFunc(out, func(w additionWire) bool {
		return !slices.ContainsFunc(accepted, func(a supervisor.Addition) bool { return a.Name == w.Name })
	}))
}

// encodeAdditions is list's wire form, "" for an empty one.
func encodeAdditions(list []additionWire) string {
	if len(list) == 0 {
		return ""
	}
	data, err := json.Marshal(list)
	if err != nil {
		return "" // strings and bools always marshal
	}
	return string(data)
}

// daemonAdditionsEnvArgs freezes the eligible additions into the container.
func (o *Options) daemonAdditionsEnvArgs() []string {
	if o.daemonAdditions == "" {
		return nil
	}
	return []string{"-e", paths.JailDaemonAdditionsEnv + "=" + o.daemonAdditions}
}

// frozenAdditions is the eligible additions of the running jail whose inspected environment is
// envLines, by name. nil unless that jail PROVED it speaks the protocol (contractDaemonAdditions)
// and names what the transaction needs: a session an entry snapshot can be written for, and the
// launch id that ties a request to this jail.
func frozenAdditions(envLines []string) map[string]supervisor.Addition {
	tags, known := jailContractTags(envLines)
	if !known || !tags[contractDaemonAdditions] || !tags[contractSessionHangup] || !tags[contractSessionHomes] ||
		envLineValue(envLines, paths.LaunchIDEnv) == "" {
		return nil
	}
	list, _, _ := supervisor.ParseAdditions(envLineValue(envLines, paths.JailDaemonAdditionsEnv),
		supervisor.ParseEnv(envLineValue(envLines, "YOLO_JAIL_DAEMONS")))
	out := make(map[string]supervisor.Addition, len(list))
	for _, a := range list {
		out[a.Name] = a
	}
	return out
}

// splitMissing sorts the profile-served daemons this entry misses into those the running jail can
// add and those it cannot, which keep the attach-skew disposition. A frozen definition that serves
// at another declared address than this entry's packs say, or that differs on the caller token,
// cannot be added: this entry's clients are composed from its own. specs is this entry's payload,
// whose listen addresses this process may have moved already.
func (o *Options) splitMissing(envLines, missing []string, specs []loopholes.JailDaemonSpec) (
	add []supervisor.Addition, ineligible []string) {
	frozen := frozenAdditions(envLines)
	for _, name := range missing {
		a, ok := frozen[name]
		i := slices.IndexFunc(specs, func(s loopholes.JailDaemonSpec) bool { return s.Name == name })
		if !ok || i < 0 || a.CallerToken != specs[i].CallerToken || a.Listen != o.declaredListen(specs[i].Listen) {
			ineligible = append(ineligible, name)
			continue
		}
		add = append(add, a)
	}
	return add, ineligible
}

// declaredListen is the declared address behind a served one (servedAddress's inverse).
func (o *Options) declaredListen(served string) string {
	for from, to := range o.served.moved {
		if to == served {
			return from
		}
	}
	return served
}
