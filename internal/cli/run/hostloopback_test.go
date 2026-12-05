package run

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// The decision function is the half of the host-loopback fix that CAN be tested
// from a development jail: nobody here has a pasta host, and podman-in-podman
// forces --net=host, so the argv is the only thing a unit test can hold. It is
// also the half that can brick the product — a wrong --network flag stops a jail
// from starting at all — which is why the sweep below exists alongside the named
// cases: the named cases pin the intended behaviour, the sweep pins the SAFETY
// PROPERTY over every input combination there is.

const pastaArg = "--network=pasta:--map-host-loopback,169.254.1.2"

// slirpArgs is spelled out rather than taken from slirpForwardingArgs() on
// purpose: these two flags ARE the contract, and a test that calls the function
// it is testing would follow any future edit silently. Both are load-bearing and
// measured (see slirp4netnsHostAddr) — the option alone forwards the host's
// loopback to an address the jail never dials, because podman aims
// host.containers.internal at the host's GLOBAL address under slirp4netns.
var slirpArgs = []string{
	"--network=slirp4netns:allow_host_loopback=true",
	"--add-host=host.containers.internal:10.0.2.2",
}

func TestDecideHostLoopback(t *testing.T) {
	tests := []struct {
		name string
		f    hostLoopbackFacts
		args []string
		// warn is a substring the warning must contain; "" demands silence.
		warn string
		// disp is the plan's own verdict; "" demands that this decision reached NO
		// CONCLUSION, which reaches the jail as paths.HostLoopbackUnknown and is a
		// value the in-jail witness can never escalate on.
		disp string
	}{
		// --- the fix firing ---
		{
			name: "pasta confirmed on the default path emits the map flag",
			f:    hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true, support: supportConfirmed},
			args: []string{pastaArg},
			disp: paths.HostLoopbackRequested,
		},
		{
			name: "slirp4netns confirmed on the default path emits the option AND the hosts entry",
			f:    hostLoopbackFacts{netMode: "bridge", backend: "slirp4netns", rootless: true, support: supportConfirmed},
			args: slirpArgs,
			disp: paths.HostLoopbackRequested,
		},

		// --- the slirp4netns FALLBACK: an old pasta host that can be made to work ---
		{
			name: "an old pasta with a usable slirp4netns is switched to it rather than degraded",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportAbsent, fallbackSupport: supportConfirmed,
				version: "pasta 2024_01_01.abc"},
			args: slirpArgs,
			warn: "yolo launched this jail on slirp4netns instead",
			disp: paths.HostLoopbackRequested,
		},
		{
			// Taken here too — with no forwarding option on the argv, pasta does not
			// forward loopback at any version — but the note may not claim the pasta
			// is old when yolo never got an answer out of it.
			name: "a pasta that could not be probed also gets the fallback, without being blamed",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportUnknown, fallbackSupport: supportConfirmed},
			args: slirpArgs,
			warn: "could not confirm this host's pasta supports",
			disp: paths.HostLoopbackRequested,
		},
		{
			// The whole point of "fallback, not preference": slirp4netns is the older
			// and slower stack, so a host whose pasta works must never be moved to it.
			name: "a working pasta is preferred even when slirp4netns is available",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportConfirmed, fallbackSupport: supportConfirmed},
			args: []string{pastaArg},
			disp: paths.HostLoopbackRequested,
		},
		{
			// The fallback is pasta-only. A slirp4netns host that cannot be confirmed
			// has nothing to fall back TO — asking pasta instead would be a preference
			// inversion nobody ruled on, so the honest warning stands.
			name: "an unconfirmable slirp4netns host is not rescued by the fallback fact",
			f: hostLoopbackFacts{netMode: "bridge", backend: "slirp4netns", rootless: true,
				support: supportAbsent, fallbackSupport: supportConfirmed},
			warn: "slirp4netns --help",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			name: "an old pasta whose slirp4netns cannot do it either says which of the two failed",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportAbsent, fallbackSupport: supportAbsent},
			warn: "does not advertise",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			name: "an old pasta on a host with no slirp4netns at all says that instead",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportAbsent, fallbackSupport: supportUnknown},
			warn: "reports no usable",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			// No ARGV, ever, on a rootful host — the fallback included. The DISCLOSURE
			// is a separate question and has its own block below; this row is a fact
			// about the argv and carries no rootfulPodman, so it also pins the shape
			// where podman was never read at all.
			name: "the fallback is never taken on a rootful host",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: false,
				support: supportAbsent, fallbackSupport: supportConfirmed},
		},
		{
			name: "the fallback is never taken under an explicit network.mode",
			f: hostLoopbackFacts{netMode: "none", backend: "pasta", rootless: true,
				support: supportAbsent, fallbackSupport: supportConfirmed},
			warn: "network.mode is set to 'none'",
		},
		{
			name: "the opt-out suppresses the fallback too, and names the argv it suppressed",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportAbsent, fallbackSupport: supportConfirmed, optOut: true},
			warn: slirpArgs[0],
		},

		// --- a podman too old to NAME its rootless stack (below podman 5.1) ---
		{
			// The CI regression of 2026-09-03, as a decision: GitHub's runner images
			// downgraded podman 5.8.4 → 4.9.3, whose `podman info` has no
			// rootlessNetworkCmd, and every jail-facing service went unreachable
			// while nothing in this repo had changed.
			name: "a podman that names no stack is rescued by its own slirp4netns",
			f: hostLoopbackFacts{netMode: "bridge", backend: "", rootless: true,
				backendUnnamed: true, fallbackSupport: supportConfirmed,
				podmanVersion: "4.9.3"},
			args: slirpArgs,
			warn: "does not report which rootless",
			disp: paths.HostLoopbackRequested,
		},
		{
			name: "the rescue names the podman version so the user knows what they have",
			f: hostLoopbackFacts{netMode: "bridge", backend: "", rootless: true,
				backendUnnamed: true, fallbackSupport: supportConfirmed,
				podmanVersion: "4.9.3"},
			args: slirpArgs,
			warn: "podman (4.9.3) does not report",
			disp: paths.HostLoopbackRequested,
		},
		{
			// The bar is podman's OWN slirp4netns, advertising the control. Without
			// it there is nothing to ask for, and silence is byte-for-byte today's
			// behaviour — the one outcome this file may always produce.
			name: "a podman that names no stack and has no usable slirp4netns stays silent",
			f: hostLoopbackFacts{netMode: "bridge", backend: "", rootless: true,
				backendUnnamed: true, fallbackSupport: supportUnknown},
			args: nil,
		},
		{
			name: "a podman that names no stack whose slirp4netns lacks the control stays silent",
			f: hostLoopbackFacts{netMode: "bridge", backend: "", rootless: true,
				backendUnnamed: true, fallbackSupport: supportAbsent},
			args: nil,
		},
		{
			// The whole point of the flag being POSITIVE. An empty backend with no
			// backendUnnamed is a podman that never answered, and it must stay in the
			// silence it has always had even with a confirmed slirp4netns beside it.
			name: "an empty backend WITHOUT the unnamed fact is still a podman that said nothing",
			f: hostLoopbackFacts{netMode: "bridge", backend: "", rootless: true,
				fallbackSupport: supportConfirmed},
			args: nil,
		},
		{
			name: "a rootful podman that names no stack is never touched",
			f: hostLoopbackFacts{netMode: "bridge", backend: "", rootless: false,
				backendUnnamed: true, fallbackSupport: supportConfirmed},
			args: nil,
		},
		{
			name: "an explicit network.mode keeps the rescue away too, and silently",
			f: hostLoopbackFacts{netMode: "none", backend: "", rootless: true,
				backendUnnamed: true, fallbackSupport: supportConfirmed},
			args: nil,
		},
		{
			name: "the opt-out suppresses the rescue and names the argv it suppressed",
			f: hostLoopbackFacts{netMode: "bridge", backend: "", rootless: true,
				backendUnnamed: true, fallbackSupport: supportConfirmed, optOut: true},
			warn: slirpArgs[0],
		},

		// --- capability not positively confirmed: emit nothing, say why ---
		{
			name: "pasta without the flag warns with the version and the check command",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportAbsent, probeCmd: "/usr/bin/pasta --help", version: "pasta 2024_01_01.abc"},
			warn: "Upgrade passt to 2024_08_21",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			name: "pasta version is echoed so the user knows what they have",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportAbsent, version: "pasta 2024_01_01.abc"},
			warn: "(reported: pasta 2024_01_01.abc)",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			name: "pasta that could not be probed says so rather than blaming the version",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportUnknown, probeCmd: "/usr/bin/pasta --help"},
			warn: "could not confirm it",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			name: "pasta with no binary at all names that instead of a probe",
			f:    hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true, support: supportUnknown},
			warn: "could not find a pasta binary",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			name: "slirp4netns without the flag warns and emits nothing",
			f: hostLoopbackFacts{netMode: "bridge", backend: "slirp4netns", rootless: true,
				support: supportAbsent, version: "slirp4netns version 0.3.0"},
			warn: "slirp4netns --help",
			disp: paths.HostLoopbackUnsupported,
		},

		// --- unrecognised / rootful: silence, exactly today's behaviour ---
		{
			name: "an unrecognised backend emits nothing and says nothing",
			f:    hostLoopbackFacts{netMode: "bridge", backend: "netavark", rootless: true, support: supportConfirmed},
		},
		{
			name: "an unreadable podman info (empty backend) emits nothing and says nothing",
			f:    hostLoopbackFacts{netMode: "bridge", backend: "", rootless: true, support: supportConfirmed},
		},
		{
			// "Never touched" is about the ARGV. rootless: false with no positive
			// rootfulPodman fact is the shape of a podman that never answered — the case
			// yolo has learned nothing about and may therefore claim nothing about.
			name: "rootful podman is never touched, even reporting pasta",
			f:    hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: false, support: supportConfirmed},
		},

		// --- a ROOTFUL podman: no argv, and no silence either (OQ-R3) ---
		{
			// The F7 defect. A rootful bridge does not forward the host's loopback
			// (measured 2026-09-16 on podman 5.8.6 + netavark: a host listener on
			// 0.0.0.0 answers at the gateway, the same listener on 127.0.0.1 answers
			// nowhere), and svcendpoint binds 127.0.0.1 unconditionally — so every
			// jail-facing service is down. This used to print NOTHING and tell the jail
			// `unknown`, which is the one value the fatal witness never escalates: a
			// total outage with no line anywhere, the shape the whole subsystem exists
			// to end.
			name: "a rootful podman is told what will not work rather than left silent",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: false,
				rootfulPodman: true, support: supportConfirmed},
			warn: "runs as root",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			// `unsupported`, not `unknown`: "yolo identified the stack and could not
			// make it forward" is what a rootful bridge is, and `unknown` would claim
			// yolo never asked. Neither escalates, so nothing starts refusing.
			name: "the rootful disclosure names the services and the two things that do work",
			f: hostLoopbackFacts{netMode: "bridge", backend: "netavark", rootless: false,
				rootfulPodman: true, podmanVersion: "5.8.6"},
			warn: "podman on this host (5.8.6) runs as root",
			disp: paths.HostLoopbackUnsupported,
		},
		{
			// OQ-R1 outranks the disclosure exactly as it outranks the argv: the mode is
			// the user's, and the explicit-mode warning below cannot be borrowed here
			// because it promises pasta/slirp4netns forwarding a rootful host never gets.
			name: "a rootful podman under an explicit network.mode stays the user's call",
			f: hostLoopbackFacts{netMode: "none", backend: "pasta", rootless: false,
				rootfulPodman: true, support: supportConfirmed},
		},
		{
			// Nothing is wrong on this launch: the jail is on this machine's own stack,
			// so the daemons publish 127.0.0.1 and the assembler tells the jail `shared`.
			// A rootful warning here would send a reader after a hop they do not have.
			name: "host mode on a rootful podman has nothing to disclose",
			f: hostLoopbackFacts{netMode: "host", backend: "pasta", rootless: false,
				rootfulPodman: true, support: supportConfirmed},
		},
		{
			// The hatch's existing rule, applied to the new message: it swallows the
			// whole plan rather than half-speaking, which is what "the opt-out also
			// swallows the old-pasta warning" already pins for the pasta twin. There is
			// no argv to name here, so the hatch's own line stays quiet too — it speaks
			// only where it suppressed a flag.
			name: "the opt-out swallows the rootful disclosure rather than half-speaking",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: false,
				rootfulPodman: true, optOut: true},
		},

		// --- an explicit network.mode belongs to the user (OQ-R1) ---
		{
			name: "an explicit mode is never overridden, and is warned about",
			f:    hostLoopbackFacts{netMode: "none", backend: "pasta", rootless: true, support: supportConfirmed},
			warn: "network.mode is set to 'none'",
		},
		{
			name: "host mode shares the host stack, so there is nothing to warn about",
			f:    hostLoopbackFacts{netMode: "host", backend: "pasta", rootless: true, support: supportConfirmed},
		},
		{
			name: "an explicit mode on a backend we could not fix anyway stays silent",
			f:    hostLoopbackFacts{netMode: "none", backend: "netavark", rootless: true, support: supportConfirmed},
		},

		// --- the escape hatch ---
		{
			name: "the opt-out suppresses the flag and names what it suppressed",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportConfirmed, optOut: true},
			warn: pastaArg,
		},
		{
			name: "the opt-out is silent when it is suppressing nothing",
			f: hostLoopbackFacts{netMode: "bridge", backend: "netavark", rootless: true,
				support: supportConfirmed, optOut: true},
		},
		{
			name: "the opt-out also swallows the old-pasta warning rather than half-speaking",
			f: hostLoopbackFacts{netMode: "bridge", backend: "pasta", rootless: true,
				support: supportAbsent, optOut: true},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := decideHostLoopback(tc.f)
			if !slices.Equal(got.args, tc.args) {
				t.Errorf("args = %v, want %v", got.args, tc.args)
			}
			switch {
			case tc.warn == "" && got.warning != "":
				t.Errorf("expected silence, got warning:\n%s", got.warning)
			case tc.warn != "" && !strings.Contains(got.warning, tc.warn):
				t.Errorf("warning missing %q:\n%s", tc.warn, got.warning)
			}
			if got.disposition != tc.disp {
				t.Errorf("disposition = %q, want %q", got.disposition, tc.disp)
			}
			// The rendered pair, which is where "no conclusion" acquires its
			// spelling: a plan that names no disposition still tells the jail
			// something, and what it tells it is `unknown` (OQ-R6). Every launch
			// carries exactly one pair, so ABSENT is left to mean only "the launcher
			// predates this variable".
			wantDisp := tc.disp
			if wantDisp == "" {
				wantDisp = paths.HostLoopbackUnknown
			}
			wantEnv := []string{"-e", paths.HostLoopbackEnvVar + "=" + wantDisp}
			if env := jailLoopbackEnvArgs(got.disposition); !slices.Equal(env, wantEnv) {
				t.Errorf("jailEnvArgs = %v, want %v", env, wantEnv)
			}
		})
	}
}

// TestDecideHostLoopbackDispositionMatchesTheArgv is the property the in-jail
// witness's severity hangs off, swept over every input combination: the jail is
// told `requested` if and ONLY if the forwarding option actually went out on the
// argv.
//
// Both directions are failures with teeth, and in opposite ways. A `requested`
// that was not requested is a jail refused (once OQ-R2 flips) for a limitation of
// the host — precisely the refusal OQ-R3 rejected, arriving by the back door. A
// forwarding option emitted while the jail is told `unsupported` or nothing is a
// real fault reported as "your host is old", which sends the reader to upgrade
// passt for a dead daemon.
//
// Kept separate from the named cases for the same reason
// TestDecideHostLoopbackOnlyEmitsOnPositiveFacts is: those say what the feature
// does, this says what it can never do, and it has to survive somebody adding a
// backend, a support state, or a network mode.
func TestDecideHostLoopbackDispositionMatchesTheArgv(t *testing.T) {
	forEveryHostLoopbackFact(func(f hostLoopbackFacts) {
		got := decideHostLoopback(f)
		emitted := len(got.args) > 0
		if emitted != (got.disposition == paths.HostLoopbackRequested) {
			t.Errorf("%+v: argv %v but disposition %q — the jail's severity must "+
				"track what was actually requested", f, got.args, got.disposition)
		}
		// The only other value there is. An unrecognised spelling would
		// be read as "not attributable" in-jail, which is safe but silent
		// — so it must not be reachable from here.
		if got.disposition != "" &&
			got.disposition != paths.HostLoopbackRequested &&
			got.disposition != paths.HostLoopbackUnsupported {
			t.Errorf("%+v: unknown disposition %q", f, got.disposition)
		}
		// And what actually reaches the container: one pair, always, whose value is
		// one of the three spellings THIS file may produce. `shared` is deliberately
		// not among them — the shapes that have it never reach this decision, so a
		// plan that claimed it would be claiming something it cannot know (see
		// jailLoopbackEnvArgs, and the emission point in assembleRunCmd).
		env := jailLoopbackEnvArgs(got.disposition)
		if len(env) != 2 || env[0] != "-e" {
			t.Fatalf("%+v: jailEnvArgs = %v, want one -e pair", f, env)
		}
		val, ok := strings.CutPrefix(env[1], paths.HostLoopbackEnvVar+"=")
		if !ok {
			t.Fatalf("%+v: jailEnvArgs named the wrong variable: %v", f, env)
		}
		switch val {
		case paths.HostLoopbackRequested, paths.HostLoopbackUnsupported, paths.HostLoopbackUnknown:
		default:
			t.Errorf("%+v: rendered disposition %q is not a spelling this file may emit", f, val)
		}
	})
}

// forEveryHostLoopbackFact calls fn once per combination of every input the
// decision has: the effective network mode, the backend podman reported, the
// capability verdict for it, the slirp4netns FALLBACK verdict, rootlessness, whether
// podman positively said it is ROOTFUL, and the opt-out. Shared by the sweeps below
// so a new input dimension is added in
// ONE place — the slirp4netns fallback was added as a sixth, and a sweep that had
// been left behind would have gone on passing while covering nothing.
func forEveryHostLoopbackFact(fn func(hostLoopbackFacts)) {
	netModes := []string{"bridge", "host", "none", "private"}
	backends := []string{"pasta", "slirp4netns", "netavark", "cni", ""}
	supports := []hostLoopbackSupport{supportUnknown, supportConfirmed, supportAbsent}

	for _, netMode := range netModes {
		for _, backend := range backends {
			for _, support := range supports {
				for _, fallback := range supports {
					for _, rootless := range []bool{true, false} {
						for _, optOut := range []bool{true, false} {
							// backendUnnamed is the SEVENTH dimension, and it is swept
							// against every backend rather than only against "" on
							// purpose: production sets it only when the backend is
							// empty, so the combinations that cannot happen are exactly
							// the ones where a decision reading the flag without
							// re-checking the backend would show up as an emission
							// nobody intended.
							for _, unnamed := range []bool{true, false} {
								// rootfulPodman is the EIGHTH dimension, and it is swept
								// against rootless: true as well — production sets the two
								// from one reading, so the impossible pair is exactly where
								// a decision that consulted the rootful fact without the
								// rootless gate would show up.
								for _, rootful := range []bool{true, false} {
									fn(hostLoopbackFacts{
										netMode: netMode, backend: backend, rootless: rootless,
										support: support, fallbackSupport: fallback,
										backendUnnamed: unnamed, rootfulPodman: rootful,
										optOut: optOut,
									})
								}
							}
						}
					}
				}
			}
		}
	}
}

// TestSlirpForwardingArgsPinTheNameTheDaemonsAdvertise is the bridge between the
// literal every other test in this file pins and the two facts it depends on: the
// slirp4netns host address, and the name yolo's host daemons publish for a jail to
// dial. The hosts entry is the whole reason the slirp4netns path works at all
// (podman aims host.containers.internal at the host's GLOBAL address under that
// stack), so pinning a name the daemons do not advertise would be a silent no-op.
func TestSlirpForwardingArgsPinTheNameTheDaemonsAdvertise(t *testing.T) {
	if !slices.Equal(slirpForwardingArgs(), slirpArgs) {
		t.Fatalf("slirpForwardingArgs() = %v, want the reviewed literal %v", slirpForwardingArgs(), slirpArgs)
	}
	want := "--add-host=" + svcendpoint.DefaultAdvertiseHost + ":" + slirp4netnsHostAddr
	if !slices.Contains(slirpForwardingArgs(), want) {
		t.Errorf("the hosts entry must aim %s at the slirp4netns host address; args = %v",
			svcendpoint.DefaultAdvertiseHost, slirpForwardingArgs())
	}
}

// TestReachabilityOptOutArgsForwardsOnlyWhenSet. The witness's escape hatch is
// typed on the HOST and honoured in the JAIL, and a container inherits nothing
// from the launcher's environment — so this forwarding is the entire mechanism. It
// is also the one an unlaunchable jail depends on, which is why it must not be
// conditional on anything else.
func TestReachabilityOptOutArgsForwardsOnlyWhenSet(t *testing.T) {
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	if got := o.reachabilityOptOutArgs(); got != nil {
		t.Errorf("an unset hatch must add nothing to the argv, got %v", got)
	}

	o.Getenv = func(k string) string {
		if k == paths.AllowUnreachableServicesEnv {
			return "1"
		}
		return ""
	}
	want := []string{"-e", paths.AllowUnreachableServicesEnv + "=1"}
	if got := o.reachabilityOptOutArgs(); !slices.Equal(got, want) {
		t.Errorf("reachabilityOptOutArgs = %v, want %v", got, want)
	}
}

// TestDecideHostLoopbackOnlyEmitsOnPositiveFacts sweeps EVERY combination of the
// inputs and asserts the one property that keeps a bad detection from bricking a
// user's environment: an argv is emitted if and only if every fact is positive —
// the default network mode, a rootless podman, a backend yolo recognises, a
// capability it confirmed by asking (its own, or slirp4netns's as the pasta
// fallback), and no opt-out. Anything else must fall back to emitting nothing,
// which is byte-for-byte the behaviour before this feature.
//
// This is deliberately a separate test from the named cases above. Those say what
// the feature does; this says what it can never do, and it is the one that has to
// survive somebody adding a backend or a support state.
func TestDecideHostLoopbackOnlyEmitsOnPositiveFacts(t *testing.T) {
	forEveryHostLoopbackFact(func(f hostLoopbackFacts) {
		// The fallback widens this predicate by exactly one term, and only for
		// pasta: a confirmed slirp4netns can stand in for an unconfirmable pasta,
		// never for an unrecognised backend, a rootful podman, or an explicit mode.
		confirmed := f.support == supportConfirmed ||
			(f.backend == backendPasta && f.fallbackSupport == supportConfirmed)
		// The UNNAMED-backend arm is the only shape that may emit without a
		// recognised backend, and it is spelled out as its own term rather than
		// folded into mappableBackend: what makes it safe is not that yolo
		// recognised a stack — it did not — but that podman positively produced a
		// slirp4netns that advertises host-loopback control.
		unnamed := f.backend == "" && f.backendUnnamed &&
			f.fallbackSupport == supportConfirmed
		wantEmit := f.netMode == "bridge" && f.rootless && !f.optOut &&
			((confirmed && mappableBackend(f.backend)) || unnamed)
		got := decideHostLoopback(f)
		if wantEmit != (len(got.args) > 0) {
			t.Errorf("%+v: emitted %v, wantEmit=%v", f, got.args, wantEmit)
			return
		}
		// A flag that is emitted must be one of the two argvs reviewed here — never
		// an improvised one, and never half of the slirp4netns pair.
		if len(got.args) > 0 &&
			!slices.Equal(got.args, []string{pastaArg}) &&
			!slices.Equal(got.args, slirpArgs) {
			t.Errorf("%+v: unexpected argv %v", f, got.args)
		}
	})
}

// TestDecideHostLoopbackNeverSwitchesStacksSilently. The fallback moves a jail onto
// a network stack the host's podman did not choose — slower, and a surprise to
// anyone measuring throughput — so the one path that does it must always say so.
// The healthy pasta path stays silent, which is what keeps the line worth reading.
func TestDecideHostLoopbackNeverSwitchesStacksSilently(t *testing.T) {
	forEveryHostLoopbackFact(func(f hostLoopbackFacts) {
		got := decideHostLoopback(f)
		// Any slirp4netns argv emitted for a host whose stack yolo did NOT read as
		// slirp4netns is a stack yolo chose on the host's behalf — the old-pasta
		// fallback and the unnamed-backend rescue alike. Stated as "not
		// slirp4netns" rather than as a list of the two so a third door into the
		// same argv cannot be added silently.
		fellBack := slices.Equal(got.args, slirpArgs) && f.backend != backendSlirp4netns
		if fellBack && !strings.Contains(got.warning, "slirp4netns") {
			t.Errorf("%+v: switched this jail to slirp4netns without saying so: %q", f, got.warning)
		}
		if slices.Equal(got.args, []string{pastaArg}) && got.warning != "" {
			t.Errorf("%+v: the healthy path must be silent, got:\n%s", f, got.warning)
		}
	})
}

// TestDecideHostLoopbackNeverDegradesSilently is the sweep F7 is a member of, stated
// as a property rather than as a host class: a launch told `unsupported` — "yolo
// identified this stack and could not make it forward" — must SAY so at launch.
//
// That value never escalates (OQ-R3), so the in-jail witness will not fail the boot
// over it; the launch output is therefore the ONLY place a user can learn that every
// jail-facing service is down, and a silent `unsupported` is an outage with nothing
// printed anywhere. A rootful podman was exactly that for months, filed as `unknown`
// with no message at all, which is why this is swept rather than named: the next host
// class yolo learns to identify has to answer the same question.
func TestDecideHostLoopbackNeverDegradesSilently(t *testing.T) {
	forEveryHostLoopbackFact(func(f hostLoopbackFacts) {
		got := decideHostLoopback(f)
		if got.disposition == paths.HostLoopbackUnsupported && got.warning == "" {
			t.Errorf("%+v: told the jail %q — a limitation the witness will not escalate — "+
				"and printed nothing at launch", f, got.disposition)
		}
	})
}

// podmanInfoFixture is the shape of real `podman info --format json` output
// (trimmed to the fields read, values from podman 5.8.4). Keeping a realistic
// nesting rather than a hand-flattened blob is the point: the parse is the step
// that turns a host fact into an argv, and a fixture that does not match reality
// would validate nothing.
const podmanInfoFixture = `{
  "host": {
    "rootlessNetworkCmd": "pasta",
    "security": {"rootless": true, "seccompEnabled": true},
    "pasta": {
      "executable": "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta",
      "package": "Unknown",
      "version": "pasta 2026_07_16.090d739\nCopyright Red Hat\nGNU General Public License, version 2 or later\n"
    },
    "slirp4netns": {
      "executable": "/bin/slirp4netns",
      "package": "Unknown",
      "version": "slirp4netns version 1.3.4\ncommit: 129916bd"
    }
  },
  "store": {"graphDriverName": "overlay"}
}`

func TestParsePodmanInfo(t *testing.T) {
	info, ok := parsePodmanInfo(podmanInfoFixture)
	if !ok {
		t.Fatal("expected the fixture to parse")
	}
	if info.Host.RootlessNetworkCmd != "pasta" {
		t.Errorf("rootlessNetworkCmd = %q, want pasta", info.Host.RootlessNetworkCmd)
	}
	// Dereferenced, not just non-nil: the pointer exists so that a MISSING key and a
	// key that says false are different facts (see the field's own comment), so a
	// test that only checked presence would pass for either.
	if info.Host.Security.Rootless == nil || !*info.Host.Security.Rootless {
		t.Errorf("rootless = %v, want a present true", info.Host.Security.Rootless)
	}
	if !strings.HasSuffix(info.Host.Pasta.Executable, "/pasta") {
		t.Errorf("pasta executable = %q", info.Host.Pasta.Executable)
	}
	if got := firstLine(info.Host.Pasta.Version); got != "pasta 2026_07_16.090d739" {
		t.Errorf("firstLine(version) = %q", got)
	}
}

// podmanInfoOldFixture is `podman info --format json` from a podman BELOW
// minPodmanReportingVersion — the shape Ubuntu 24.04 LTS's stock podman (4.9.3)
// presents, and the one GitHub's hosted runners went back to on 2026-08-31. The load-bearing difference from podmanInfoFixture is a NEGATIVE:
// there is no `rootlessNetworkCmd` key at all, because libpod/define/info.go did
// not have the field until v5.1.0 (checked 2026-09-04 against v4.9.3, v5.0.0 and
// v5.1.0). Everything else is present and healthy, which is the whole point —
// this host can forward the loopback, yolo just could not read which stack it
// would use.
const podmanInfoOldFixture = `{
  "host": {
    "security": {"rootless": true, "seccompEnabled": true},
    "slirp4netns": {
      "executable": "/bin/slirp4netns",
      "package": "slirp4netns-1.2.1-1build2",
      "version": "slirp4netns version 1.2.1\ncommit: 09e31e92fa3d2a1d3ca8a5d6dbf6e5e2b3c5"
    }
  },
  "store": {"graphDriverName": "overlay"},
  "version": {"APIVersion": "4.9.3", "Version": "4.9.3", "Os": "linux"}
}`

// TestParsePodmanInfoReadsAPodmanTooOldToNameItsStack pins the parse half of the
// rescue: the missing key decodes to "" without an error (so the info is USABLE,
// not garbage), rootlessness and the slirp4netns executable still arrive, and the
// version block — whose inner key is capitalised inside a lower-cased outer one —
// is read for the diagnostic.
func TestParsePodmanInfoReadsAPodmanTooOldToNameItsStack(t *testing.T) {
	info, ok := parsePodmanInfo(podmanInfoOldFixture)
	if !ok {
		t.Fatal("a podman below 5.1 answers perfectly good JSON; it must parse")
	}
	if info.Host.RootlessNetworkCmd != "" {
		t.Errorf("rootlessNetworkCmd = %q, want empty — the field does not exist below podman %s",
			info.Host.RootlessNetworkCmd, minPodmanReportingVersion)
	}
	if info.Host.Security.Rootless == nil || !*info.Host.Security.Rootless {
		t.Errorf("rootless = %v, want a present true", info.Host.Security.Rootless)
	}
	if info.Host.Slirp4netns.Executable != "/bin/slirp4netns" {
		t.Errorf("slirp4netns executable = %q", info.Host.Slirp4netns.Executable)
	}
	if info.Version.Version != "4.9.3" {
		t.Errorf("version.Version = %q, want 4.9.3 — the inner key is capitalised",
			info.Version.Version)
	}
}

func TestParsePodmanInfoRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "not json", "podman: command not found", "[]"} {
		if _, ok := parsePodmanInfo(in); ok {
			t.Errorf("parsePodmanInfo(%q) = ok, want failure", in)
		}
	}
}

// fakeHostExec answers `<argv...>` from canned results keyed by the joined argv,
// and reports "did not run" for anything unmatched — the same safe default the
// check package's fixture uses. No subprocess is ever started.
func fakeHostExec(cases map[string]ExecResult) func([]string, string, []string, time.Duration) ExecResult {
	return func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if r, ok := cases[strings.Join(argv, " ")]; ok {
			return r
		}
		return ExecResult{Ran: false}
	}
}

// hostExec installs fakeHostExec on o, with the one difference the readiness gate made
// (podmanready.go): a `podman info --format json` entry is the GATE'S answer, not a query
// the facts gathering runs. A clean one becomes o's Podman facts through the production
// acceptPodmanFacts; any other (did not run, non-zero, timed out, not a JSON object) is a
// gate that did not answer, which leaves no facts. The fake Exec no longer answers `info`
// at all, so a hostLoopbackFactsFor that asked podman again would read nothing.
func hostExec(o *Options, cases map[string]ExecResult) {
	o.Exec = fakeHostExec(gateAnswerFrom(o, cases))
}

// gateAnswerFrom seeds o's Podman facts from cases' `info` entry and returns cases without
// it (hostExec says why).
func gateAnswerFrom(o *Options, cases map[string]ExecResult) map[string]ExecResult {
	rest := map[string]ExecResult{}
	for argv, res := range cases {
		if strings.HasSuffix(argv, " info --format json") {
			var obj map[string]any
			if res.Ran && !res.Timeout && res.RC == 0 && json.Unmarshal([]byte(res.Stdout), &obj) == nil && obj != nil {
				o.acceptPodmanFacts(res.Stdout)
			}
			continue
		}
		rest[argv] = res
	}
	return rest
}

func TestProbeHostLoopbackSupport(t *testing.T) {
	const helpWithFlag = "Usage: pasta [OPTION]...\n  --map-host-loopback ADDR\tTranslate ADDR to refer to host\n"
	const helpWithout = "Usage: pasta [OPTION]...\n  --map-gw\tMap the gateway\n"

	tests := []struct {
		name     string
		exe      string
		lookPath map[string]string
		exec     map[string]ExecResult
		want     hostLoopbackSupport
		wantCmd  string
	}{
		{
			name: "the flag in --help output confirms support",
			exe:  "/usr/bin/pasta",
			exec: map[string]ExecResult{
				"/usr/bin/pasta --help": {Ran: true, RC: 0, Stdout: helpWithFlag},
			},
			want:    supportConfirmed,
			wantCmd: "/usr/bin/pasta --help",
		},
		{
			name: "help on stderr with a non-zero exit still counts as evidence",
			exe:  "/usr/bin/pasta",
			exec: map[string]ExecResult{
				"/usr/bin/pasta --help": {Ran: true, RC: 1, Stderr: helpWithFlag},
			},
			want:    supportConfirmed,
			wantCmd: "/usr/bin/pasta --help",
		},
		{
			name: "help without the flag is a positive absence",
			exe:  "/usr/bin/pasta",
			exec: map[string]ExecResult{
				"/usr/bin/pasta --help": {Ran: true, RC: 0, Stdout: helpWithout},
			},
			want:    supportAbsent,
			wantCmd: "/usr/bin/pasta --help",
		},
		{
			name: "empty output is 'could not ask', not 'does not have it'",
			exe:  "/usr/bin/pasta",
			exec: map[string]ExecResult{
				"/usr/bin/pasta --help": {Ran: true, RC: 0},
			},
			want:    supportUnknown,
			wantCmd: "/usr/bin/pasta --help",
		},
		{
			name: "a timeout is unknown",
			exe:  "/usr/bin/pasta",
			exec: map[string]ExecResult{
				"/usr/bin/pasta --help": {Ran: true, Timeout: true, Stdout: helpWithFlag},
			},
			want:    supportUnknown,
			wantCmd: "/usr/bin/pasta --help",
		},
		{
			name:     "no executable from podman info falls back to PATH",
			lookPath: map[string]string{"passt": "/opt/passt"},
			exec: map[string]ExecResult{
				"/opt/passt --help": {Ran: true, RC: 0, Stdout: helpWithFlag},
			},
			want:    supportConfirmed,
			wantCmd: "/opt/passt --help",
		},
		{
			name: "nothing to ask at all is unknown with no command to echo",
			want: supportUnknown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := &Options{}
			fillDefaults(o)
			o.LookPath = func(name string) (string, bool) {
				p, ok := tc.lookPath[name]
				return p, ok
			}
			hostExec(o, tc.exec)
			got, cmd := o.probeHostLoopbackSupport(tc.exe, []string{"pasta", "passt"}, pastaMapHostLoopbackFlag)
			if got != tc.want {
				t.Errorf("support = %v, want %v", got, tc.want)
			}
			if cmd != tc.wantCmd {
				t.Errorf("probeCmd = %q, want %q", cmd, tc.wantCmd)
			}
		})
	}
}

// TestHostLoopbackFactsForFailSafe pins the gathering half's failure paths: every
// one of them must produce facts that decide to nothing. These are the paths a
// real host takes when something is off, and they are exactly the paths nobody
// can rehearse on a pasta host from here.
func TestHostLoopbackFactsForFailSafe(t *testing.T) {
	tests := []struct {
		name     string
		rt       string
		isMacOS  bool
		lookPath map[string]string
		exec     map[string]ExecResult
	}{
		{name: "a non-podman runtime is out of scope", rt: "container"},
		{
			name:    "macOS is out of scope even on podman",
			rt:      "podman",
			isMacOS: true,
			exec: map[string]ExecResult{
				"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: podmanInfoFixture},
			},
			lookPath: map[string]string{"podman": "/usr/bin/podman"},
		},
		{name: "no podman on PATH", rt: "podman"},
		{
			name:     "podman info that fails to run",
			rt:       "podman",
			lookPath: map[string]string{"podman": "/usr/bin/podman"},
			exec:     map[string]ExecResult{"/usr/bin/podman info --format json": {Ran: false}},
		},
		{
			name:     "podman info that exits non-zero",
			rt:       "podman",
			lookPath: map[string]string{"podman": "/usr/bin/podman"},
			exec: map[string]ExecResult{
				"/usr/bin/podman info --format json": {Ran: true, RC: 125, Stderr: "cannot connect"},
			},
		},
		{
			name:     "podman info that times out",
			rt:       "podman",
			lookPath: map[string]string{"podman": "/usr/bin/podman"},
			exec: map[string]ExecResult{
				"/usr/bin/podman info --format json": {Ran: true, Timeout: true, Stdout: podmanInfoFixture},
			},
		},
		{
			name:     "podman info that is not JSON",
			rt:       "podman",
			lookPath: map[string]string{"podman": "/usr/bin/podman"},
			exec: map[string]ExecResult{
				"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: "host:\n  arch: amd64\n"},
			},
		},
		{
			// These two PARSE, which is what makes them the sharp edge of the rootful
			// disclosure rather than more of the same: `rootless` decodes to false for an
			// answer that says nothing about rootlessness, so a decision reading the
			// boolean alone would warn a host it learned nothing about that its rootful
			// networking is broken. The nil check in hostLoopbackFactsFor is the whole
			// difference, and these are the inputs that exercise it.
			name:     "podman info that parses with no host block at all",
			rt:       "podman",
			lookPath: map[string]string{"podman": "/usr/bin/podman"},
			exec: map[string]ExecResult{
				"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: `{}`},
			},
		},
		{
			name:     "podman info that is the JSON literal null",
			rt:       "podman",
			lookPath: map[string]string{"podman": "/usr/bin/podman"},
			exec: map[string]ExecResult{
				"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: `null`},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := &Options{IsMacOS: tc.isMacOS}
			fillDefaults(o)
			o.IsMacOS = tc.isMacOS
			o.Getenv = func(string) string { return "" }
			o.LookPath = func(name string) (string, bool) {
				p, ok := tc.lookPath[name]
				return p, ok
			}
			hostExec(o, tc.exec)

			plan := decideHostLoopback(o.hostLoopbackFactsFor(tc.rt, "bridge"))
			if len(plan.args) != 0 {
				t.Errorf("emitted %v, want nothing", plan.args)
			}
			if plan.warning != "" {
				t.Errorf("expected silence, got warning:\n%s", plan.warning)
			}
			// And the jail is told NOTHING. A host yolo could not read anything about
			// is exactly the case where a claim in either direction would be invented,
			// and the in-jail witness treats an absent variable as "not attributable"
			// — the only value that cannot cost a jail once OQ-R2 flips.
			if plan.disposition != "" {
				t.Errorf("disposition = %q, want nothing carried into the jail", plan.disposition)
			}
		})
	}
}

// TestHostLoopbackFactsForPasta walks the whole gathering path on a host that
// reports pasta and a pasta binary that advertises the flag — the case the fix
// exists for, assembled from the two real subprocess outputs it depends on.
func TestHostLoopbackFactsForPasta(t *testing.T) {
	const pastaExe = "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta"
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.LookPath = func(name string) (string, bool) {
		if name == "podman" {
			return "/usr/bin/podman", true
		}
		return "", false
	}
	hostExec(o, map[string]ExecResult{
		"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: podmanInfoFixture},
		pastaExe + " --help":                 {Ran: true, RC: 0, Stdout: "  --map-host-loopback ADDR\tTranslate ADDR to refer to host\n"},
	})

	f := o.hostLoopbackFactsFor("podman", "bridge")
	if f.backend != "pasta" || !f.rootless || f.support != supportConfirmed {
		t.Fatalf("facts = %+v, want pasta/rootless/confirmed", f)
	}
	if f.version != "pasta 2026_07_16.090d739" {
		t.Errorf("version = %q, want the first line only", f.version)
	}
	if got := decideHostLoopback(f); !slices.Equal(got.args, []string{pastaArg}) {
		t.Errorf("args = %v, want %v", got.args, []string{pastaArg})
	}
}

// podmanInfoNoSlirpFixture is podman's answer on a host with NO slirp4netns
// installed: the helper block is present but empty. Measured 2026-08-17 by
// running `podman info` with the binary off podman's PATH — podman reports "" for
// the executable rather than omitting the block or erroring, which is what makes
// "" a positive "podman has none" rather than a fact yolo failed to read.
const podmanInfoNoSlirpFixture = `{
  "host": {
    "rootlessNetworkCmd": "pasta",
    "security": {"rootless": true},
    "pasta": {
      "executable": "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta",
      "version": "pasta 2024_01_01.abc\n"
    },
    "slirp4netns": {"executable": "", "package": "", "version": ""}
  }
}`

// slirpHelpWithFlag is the real slirp4netns 1.3.4 line the probe greps for.
const slirpHelpWithFlag = "Usage: slirp4netns [OPTION]... PID|PATH|FD [TAPNAME]\n" +
	"--disable-host-loopback  prohibit connecting to 127.0.0.1:* on the host namespace\n"

// recordingHostExec is hostExec that also appends every argv it was asked for,
// so a test can assert a subprocess was NOT run as easily as that it was. Both
// directions matter here: the fallback probe must not cost a healthy host a third
// subprocess, and it must never reach a binary podman did not name. Like hostExec,
// the `info` entry is the readiness gate's answer, never a run the recorder sees.
func recordingHostExec(o *Options, cases map[string]ExecResult, ran *[]string) {
	inner := fakeHostExec(gateAnswerFrom(o, cases))
	o.Exec = func(argv []string, dir string, env []string, d time.Duration) ExecResult {
		*ran = append(*ran, strings.Join(argv, " "))
		return inner(argv, dir, env, d)
	}
}

// TestHostLoopbackFactsForSlirpFallback walks the whole gathering path on the host
// this feature exists for: a rootless podman on pasta, a pasta too old to forward
// loopback, and a slirp4netns that podman knows about and that advertises
// host-loopback control. The outcome must be a WORKING jail on the older stack,
// not the warn-and-launch it used to be.
func TestHostLoopbackFactsForSlirpFallback(t *testing.T) {
	const pastaExe = "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta"
	var ran []string
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.LookPath = func(name string) (string, bool) {
		if name == "podman" {
			return "/usr/bin/podman", true
		}
		return "", false
	}
	recordingHostExec(o, map[string]ExecResult{
		"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: podmanInfoFixture},
		pastaExe + " --help":                 {Ran: true, RC: 0, Stdout: "Usage: pasta\n  --map-gw\tMap the gateway\n"},
		"/bin/slirp4netns --help":            {Ran: true, RC: 0, Stdout: slirpHelpWithFlag},
	}, &ran)

	f := o.hostLoopbackFactsFor("podman", "bridge")
	if f.support != supportAbsent || f.fallbackSupport != supportConfirmed {
		t.Fatalf("facts = %+v, want pasta absent / fallback confirmed", f)
	}
	plan := decideHostLoopback(f)
	if !slices.Equal(plan.args, slirpArgs) {
		t.Errorf("args = %v, want the slirp4netns pair %v", plan.args, slirpArgs)
	}
	if plan.disposition != paths.HostLoopbackRequested {
		t.Errorf("disposition = %q, want %q — the forwarding option DID go out",
			plan.disposition, paths.HostLoopbackRequested)
	}
	if !slices.Contains(ran, "/bin/slirp4netns --help") {
		t.Errorf("the fallback must be probed on this host, ran: %v", ran)
	}
}

// TestHostLoopbackFactsForPodmanTooOldToNameItsStack walks the gathering path on
// the host class that shipped this regression: a rootless podman below
// minPodmanReportingVersion, so `podman info` names no stack at all, with a
// slirp4netns podman knows about that advertises host-loopback control.
//
// It is driven through the SEAMS rather than by handing decideHostLoopback a
// fact struct, because the fact struct is the easy half. What can silently
// unbuild this is the gathering: an early return that treats an empty backend as
// "nothing more to learn" puts the host back in the unrecognised-backend silence
// with the decision still perfectly correct — which is exactly what it did before
// backendUnnamed existed.
func TestHostLoopbackFactsForPodmanTooOldToNameItsStack(t *testing.T) {
	var ran []string
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.LookPath = func(name string) (string, bool) {
		if name == "podman" {
			return "/usr/bin/podman", true
		}
		// A slirp4netns only YOLO can find is not evidence: podman is the process
		// that will exec it. An answer here would be a bug, and the assertion
		// below that the probe ran podman's path is what would catch it.
		return "/usr/bin/slirp4netns", true
	}
	recordingHostExec(o, map[string]ExecResult{
		"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: podmanInfoOldFixture},
		"/bin/slirp4netns --help":            {Ran: true, RC: 0, Stdout: slirpHelpWithFlag},
	}, &ran)

	f := o.hostLoopbackFactsFor("podman", "bridge")
	if !f.backendUnnamed || f.backend != "" || !f.rootless {
		t.Fatalf("facts = %+v, want a rootless podman that named no stack", f)
	}
	if f.fallbackSupport != supportConfirmed {
		t.Fatalf("fallbackSupport = %v, want confirmed — podman named a slirp4netns "+
			"that advertises the control", f.fallbackSupport)
	}
	if f.podmanVersion != "4.9.3" {
		t.Errorf("podmanVersion = %q, want 4.9.3 for the diagnostic", f.podmanVersion)
	}
	if !slices.Contains(ran, "/bin/slirp4netns --help") {
		t.Errorf("the rescue must probe PODMAN's slirp4netns, ran: %v", ran)
	}
	if slices.Contains(ran, "/usr/bin/slirp4netns --help") {
		t.Errorf("the rescue must never probe a binary podman did not name, ran: %v", ran)
	}

	plan := decideHostLoopback(f)
	if !slices.Equal(plan.args, slirpArgs) {
		t.Errorf("args = %v, want the slirp4netns pair %v", plan.args, slirpArgs)
	}
	if plan.disposition != paths.HostLoopbackRequested {
		t.Errorf("disposition = %q, want %q — the forwarding option DID go out",
			plan.disposition, paths.HostLoopbackRequested)
	}
	if !strings.Contains(plan.warning, "4.9.3") {
		t.Errorf("the note must name the podman the user has:\n%s", plan.warning)
	}
}

// TestHostLoopbackFactsForOldPodmanWithNoSlirp4netns is the other half of the
// rescue's bar, and the one that keeps it safe: the same old podman with NO
// slirp4netns podman can name must land back in silence. Emitting
// `--network=slirp4netns:…` on that host is a container that never starts, which
// is the single outcome hostloopback.go may not produce.
func TestHostLoopbackFactsForOldPodmanWithNoSlirp4netns(t *testing.T) {
	const infoNoSlirp = `{
  "host": {
    "security": {"rootless": true},
    "slirp4netns": {"executable": "", "package": "", "version": ""}
  },
  "version": {"Version": "4.3.1"}
}`
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.LookPath = func(name string) (string, bool) {
		if name == "podman" {
			return "/usr/bin/podman", true
		}
		return "", false
	}
	hostExec(o, map[string]ExecResult{
		"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: infoNoSlirp},
	})

	f := o.hostLoopbackFactsFor("podman", "bridge")
	if !f.backendUnnamed {
		t.Fatalf("facts = %+v, want the unnamed-backend fact recorded", f)
	}
	plan := decideHostLoopback(f)
	if len(plan.args) != 0 {
		t.Errorf("emitted %v, want nothing — podman named no slirp4netns to ask for", plan.args)
	}
	if plan.warning != "" {
		t.Errorf("expected silence, got:\n%s", plan.warning)
	}
	if plan.disposition != "" {
		t.Errorf("disposition = %q, want no conclusion carried into the jail", plan.disposition)
	}
}

// TestHostLoopbackFactsForNoFallbackProbeOnAHealthyHost. The fallback probe is a
// third subprocess on the launch path, and the overwhelmingly common host does not
// need it. Asserting it is not run keeps the gate a real one rather than a
// discarded answer — the same property the nested-podman argv test holds.
func TestHostLoopbackFactsForNoFallbackProbeOnAHealthyHost(t *testing.T) {
	const pastaExe = "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta"
	var ran []string
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.LookPath = func(name string) (string, bool) {
		if name == "podman" {
			return "/usr/bin/podman", true
		}
		return "", false
	}
	recordingHostExec(o, map[string]ExecResult{
		"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: podmanInfoFixture},
		pastaExe + " --help":                 {Ran: true, RC: 0, Stdout: "  --map-host-loopback ADDR\n"},
		"/bin/slirp4netns --help":            {Ran: true, RC: 0, Stdout: slirpHelpWithFlag},
	}, &ran)

	f := o.hostLoopbackFactsFor("podman", "bridge")
	if f.fallbackSupport != supportUnknown {
		t.Errorf("fallbackSupport = %v on a host that never needed one", f.fallbackSupport)
	}
	if slices.Contains(ran, "/bin/slirp4netns --help") {
		t.Errorf("a working pasta host must not pay for the fallback probe, ran: %v", ran)
	}
	if got := decideHostLoopback(f); !slices.Equal(got.args, []string{pastaArg}) {
		t.Errorf("args = %v, want pasta to keep winning", got.args)
	}
}

// podmanInfoRootfulFixture / podmanInfoUnknownBackendFixture are the two hosts whose
// ARGV is already decided before any capability matters: a rootful podman (where
// `rootlessNetworkCmd` is a containers.conf value it reports and never uses) and a
// backend yolo does not recognise. Trimmed to the fields read.
//
// The rootful one is the shape of this jail's own podman, read 2026-09-16: rootful,
// netavark, 5.8.6, with a `rootlessNetworkCmd` it will never use. Its version block
// is what the disclosure quotes back to the user, so it is present here.
const (
	podmanInfoRootfulFixture = `{
  "host": {
    "rootlessNetworkCmd": "pasta",
    "security": {"rootless": false},
    "pasta": {"executable": "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta", "version": "pasta 2026_07_16.090d739\n"}
  },
  "version": {"APIVersion": "5.8.6", "Version": "5.8.6", "Os": "linux"}
}`
	podmanInfoUnknownBackendFixture = `{
  "host": {
    "rootlessNetworkCmd": "netavark",
    "security": {"rootless": true},
    "pasta": {"executable": "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta", "version": "pasta 2026_07_16.090d739\n"}
  }
}`
)

// TestHostLoopbackFactsForRootfulPodman walks the gathering path on the host class
// F7 was measured on: a ROOTFUL podman with netavark, where the bridge gateway
// reaches the host only for a globally-bound listener and svcendpoint binds
// 127.0.0.1 unconditionally, so every jail-facing service is unreachable.
//
// It is driven through the SEAMS rather than by handing decideHostLoopback a fact
// struct, for the reason the unnamed-backend test states: the fact struct is the easy
// half, and what can silently unbuild this is the gathering. The rootful branch there
// returns before any capability is probed, so an edit that stopped recording the
// positive fact on the way out would leave the decision perfectly correct and put
// this host straight back into the silence that WAS the outage.
func TestHostLoopbackFactsForRootfulPodman(t *testing.T) {
	var ran []string
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.LookPath = func(name string) (string, bool) {
		if name == "podman" {
			return "/usr/bin/podman", true
		}
		return "", false
	}
	recordingHostExec(o, map[string]ExecResult{
		"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: podmanInfoRootfulFixture},
	}, &ran)

	f := o.hostLoopbackFactsFor("podman", "bridge")
	if f.rootless || !f.rootfulPodman {
		t.Fatalf("facts = %+v, want a podman that ANSWERED and said rootful", f)
	}
	if f.podmanVersion != "5.8.6" {
		t.Errorf("podmanVersion = %q, want 5.8.6 for the disclosure", f.podmanVersion)
	}
	// Nothing at all: the podman answer is the readiness gate's, and a rootful host
	// settles the argv on its own, so no helper is asked either.
	if len(ran) != 0 {
		t.Errorf("a rootful host settles the argv on its own; nothing should be run, ran: %v", ran)
	}

	plan := decideHostLoopback(f)
	if len(plan.args) != 0 {
		t.Errorf("emitted %v, want nothing — no flag makes a rootful bridge forward loopback", plan.args)
	}
	if plan.disposition != paths.HostLoopbackUnsupported {
		t.Errorf("disposition = %q, want %q: yolo read this stack and cannot make it forward, "+
			"which is not the same as never having asked", plan.disposition, paths.HostLoopbackUnsupported)
	}
	// The whole point of the fix: this launch SAYS something. The substrings are the
	// three things OQ-R3 puts on such a message — what breaks, what to run instead,
	// and which host it is talking about.
	for _, want := range []string{"runs as root", "Claude login refresh", "network.mode", "5.8.6"} {
		if !strings.Contains(plan.warning, want) {
			t.Errorf("the disclosure must name %q:\n%s", want, plan.warning)
		}
	}
}

// TestParsePodmanInfoTellsRootfulApartFromUnreadable pins the distinction the
// disclosure above hangs on, and the reason `rootless` is a *bool: a `podman info`
// that parses but carries no security block is NOT a podman saying it is rootful.
// Both answers leave `rootless` false, and only one of them is a host yolo may make
// a claim about — `{}` and `null` really do reach here (the adverse-hosts argv test
// in this package feeds both), and warning them about their rootful networking would
// be inventing the fact this whole file refuses to invent.
func TestParsePodmanInfoTellsRootfulApartFromUnreadable(t *testing.T) {
	info, ok := parsePodmanInfo(podmanInfoRootfulFixture)
	if !ok {
		t.Fatal("the rootful fixture must parse")
	}
	if info.Host.Security.Rootless == nil || *info.Host.Security.Rootless {
		t.Errorf("rootless = %v, want a PRESENT false", info.Host.Security.Rootless)
	}

	for name, in := range map[string]string{
		"an empty object":           `{}`,
		"the JSON literal null":     `null`,
		"a host block, no security": `{"host":{"rootlessNetworkCmd":"pasta"}}`,
		"an explicit null rootless": `{"host":{"security":{"rootless":null}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := parsePodmanInfo(in)
			if !ok {
				t.Fatalf("parsePodmanInfo(%s) refused to parse; this test is about answers that DO parse", in)
			}
			if got.Host.Security.Rootless != nil {
				t.Errorf("rootless = %v, want nil — nothing in %s says anything about rootlessness",
					got.Host.Security.Rootless, in)
			}
		})
	}
}

// TestHostLoopbackFactsForProbesOnlyWhereTheAnswerIsRead is the same gate
// TestHostLoopbackFactsForNoFallbackProbeOnAHealthyHost holds for the fallback probe,
// applied to the capability probe itself: every `<backend> --help` is a subprocess on
// the LAUNCH PATH, and three of the four branches above already know their answer
// without it.
//
// Asserting the probe did not run is what keeps each gate a real one rather than a
// discarded answer. A `return f` that gets deleted as a redundant early exit reads as
// a harmless cleanup and costs every launch on those hosts a subprocess — silently,
// because nothing in the output changes.
func TestHostLoopbackFactsForProbesOnlyWhereTheAnswerIsRead(t *testing.T) {
	const pastaExe = "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta"
	tests := []struct {
		name    string
		info    string
		netMode string
	}{
		{
			// OQ-R1: the decision is the user's, so the capability cannot change it.
			name: "an explicit network.mode has already decided", info: podmanInfoFixture, netMode: "none",
		},
		{
			name: "a rootful podman is out of scope whatever its pasta can do",
			info: podmanInfoRootfulFixture, netMode: "bridge",
		},
		{
			name: "an unrecognised backend has nothing to ask about",
			info: podmanInfoUnknownBackendFixture, netMode: "bridge",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var ran []string
			o := &Options{}
			fillDefaults(o)
			o.Getenv = func(string) string { return "" }
			o.LookPath = func(name string) (string, bool) {
				if name == "podman" {
					return "/usr/bin/podman", true
				}
				return "", false
			}
			recordingHostExec(o, map[string]ExecResult{
				"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: tc.info},
				pastaExe + " --help":                 {Ran: true, RC: 0, Stdout: "  --map-host-loopback ADDR\n"},
				"/bin/slirp4netns --help":            {Ran: true, RC: 0, Stdout: slirpHelpWithFlag},
			}, &ran)

			f := o.hostLoopbackFactsFor("podman", tc.netMode)
			for _, cmd := range ran {
				if strings.Contains(cmd, "pasta") || strings.Contains(cmd, "slirp4netns") {
					t.Errorf("asked the network stack a question nothing will read: %q (ran %v)", cmd, ran)
				}
			}
			if f.support != supportUnknown || f.fallbackSupport != supportUnknown {
				t.Errorf("facts = %+v, want no capability verdict at all", f)
			}
			// And the plan is still the safe one: nothing on the argv. The
			// explicit-mode branch warns, which is its own pinned behaviour.
			if plan := decideHostLoopback(f); len(plan.args) != 0 {
				t.Errorf("emitted %v, want nothing", plan.args)
			}
		})
	}
}

// TestHostLoopbackFallbackTrustsOnlyPodmansOwnLookup is the fail-safe with the
// sharpest edge in this feature. PODMAN is the process that will exec
// slirp4netns; a binary yolo can see on PATH and podman cannot is a container
// that fails to START — the one outcome this file may never produce — so an empty
// `podman info` executable must end the matter, however findable slirp4netns is
// from here.
func TestHostLoopbackFallbackTrustsOnlyPodmansOwnLookup(t *testing.T) {
	const pastaExe = "/nix/store/xxxx-podman-5.8.4/libexec/podman/pasta"
	var ran []string
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(string) string { return "" }
	o.LookPath = func(name string) (string, bool) {
		switch name {
		case "podman":
			return "/usr/bin/podman", true
		case "slirp4netns":
			return "/usr/local/bin/slirp4netns", true
		}
		return "", false
	}
	recordingHostExec(o, map[string]ExecResult{
		"/usr/bin/podman info --format json": {Ran: true, RC: 0, Stdout: podmanInfoNoSlirpFixture},
		pastaExe + " --help":                 {Ran: true, RC: 0, Stdout: "Usage: pasta\n  --map-gw\n"},
		"/usr/local/bin/slirp4netns --help":  {Ran: true, RC: 0, Stdout: slirpHelpWithFlag},
	}, &ran)

	f := o.hostLoopbackFactsFor("podman", "bridge")
	if f.fallbackSupport != supportUnknown {
		t.Errorf("fallbackSupport = %v; podman reported no slirp4netns, which settles it", f.fallbackSupport)
	}
	if slices.Contains(ran, "/usr/local/bin/slirp4netns --help") {
		t.Errorf("the fallback probe must never fall back to PATH, ran: %v", ran)
	}
	plan := decideHostLoopback(f)
	if len(plan.args) != 0 {
		t.Errorf("emitted %v, want the warn-and-launch path", plan.args)
	}
	if plan.disposition != paths.HostLoopbackUnsupported {
		t.Errorf("disposition = %q, want %q", plan.disposition, paths.HostLoopbackUnsupported)
	}
}

// TestHostLoopbackFactsForOptOut proves the escape hatch is read from the
// environment, since that is the only thing a user with a bricked launch can
// reach for.
func TestHostLoopbackFactsForOptOut(t *testing.T) {
	o := &Options{}
	fillDefaults(o)
	o.Getenv = func(k string) string {
		if k == hostLoopbackOptOutEnv {
			return "1"
		}
		return ""
	}
	o.LookPath = func(string) (string, bool) { return "", false }
	hostExec(o, nil)

	if f := o.hostLoopbackFactsFor("podman", "bridge"); !f.optOut {
		t.Errorf("optOut = false with %s=1", hostLoopbackOptOutEnv)
	}
}
