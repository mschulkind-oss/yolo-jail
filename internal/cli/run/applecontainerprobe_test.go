package run

// applecontainerprobe_test.go pins probeAppleContainer's Apple Container 1.8.0 Aqua fallback:
// `container system status` can fail in a gui-domain session while the apiserver answers
// `container image ls`, and a launch must not be refused then. Both failing stays a refusal.

import (
	"strings"
	"testing"
	"time"
)

func TestProbeAppleContainerFallsBackToImageLsInAquaSession(t *testing.T) {
	o := &Options{}
	fillDefaults(o)
	var asked []string
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		asked = append(asked, strings.Join(argv, " "))
		switch strings.Join(argv, " ") {
		case "container system status":
			return ExecResult{Ran: true, RC: 1, Stderr: "Error: apiserver is not running and not registered with launchd"}
		case "container image ls":
			return ExecResult{Ran: true, RC: 0, Stdout: "REPOSITORY  TAG\n"}
		}
		return ExecResult{Ran: false}
	}
	ok, reason := o.probeAppleContainer()
	if !ok || reason != "" {
		t.Fatalf("probeAppleContainer = %v,%q; want true,\"\" when container image ls answers", ok, reason)
	}
	if strings.Join(asked, " | ") != "container system status | container image ls" {
		t.Errorf("asked %q; want status first, then image ls", asked)
	}
}

func TestProbeAppleContainerRefusesWhenStatusAndImageLsBothFail(t *testing.T) {
	o := &Options{}
	fillDefaults(o)
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 1, Stderr: "Error: apiserver is not running"}
	}
	ok, reason := o.probeAppleContainer()
	if ok {
		t.Fatal("probeAppleContainer said running though both container system status and container image ls failed")
	}
	if reason == "" {
		t.Error("the refusal has no reason; a fail-closed probe must name what failed")
	}
}
