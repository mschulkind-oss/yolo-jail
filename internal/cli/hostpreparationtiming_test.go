package cli

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestHostPreparationTimingObserveDoesNotClaimWork(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"agent_updates":{"agentpack":true}`)
	t.Setenv(paths.TimingEnv, "1")
	t.Setenv(paths.VerboseEnv, "")
	var out syncBuffer
	if rc := hostApply(nil, io.Discard, &out, false, nil); rc != 0 {
		t.Fatalf("observe rc=%d: %s", rc, out.String())
	}
	if len(fx.builds) != 0 || strings.Contains(hostPerfFile(t), "preparation.registration") || strings.Contains(hostPerfFile(t), "preparation.admitted_read") {
		t.Fatal("observe claimed preparation work")
	}
}

func TestHostPreparationTimingReportsActualRegistrationFailure(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"agent_updates":{"agentpack":true}`)
	previous := preparationSpawn
	preparationSpawn = func() error { return errors.New("synthetic host registration failure") }
	t.Cleanup(func() { preparationSpawn = previous })
	t.Setenv(paths.TimingEnv, "1")
	t.Setenv(paths.VerboseEnv, "")
	var out syncBuffer
	if rc := hostApply([]string{"--assert"}, io.Discard, &out, false, strings.NewReader("")); rc != 1 {
		t.Fatalf("failed callback did not refuse: %d %s", rc, out.String())
	}
	log := hostPerfFile(t)
	assertSpansEnded(t, log, "preparation.registration")
	if !strings.Contains(log, "selected host trees: failed: synthetic host registration failure") || strings.Contains(log, "preparation.admitted_read") || len(fx.builds) != 0 {
		t.Fatalf("failed registration claimed later work: %s", log)
	}
}

func TestHostPreparationTimingEmptySelectionDoesNotClaimWork(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.writeHostConfig(t, treeHostOwn)
	writeFile(t, paths.UserConfigPath(), `{"packs":[],"host_management":"own"}`)
	t.Setenv(paths.TimingEnv, "1")
	t.Setenv(paths.VerboseEnv, "")
	var out syncBuffer
	if rc := hostApply([]string{"--assert"}, io.Discard, &out, false, strings.NewReader("")); rc != 0 {
		t.Fatalf("empty apply: %d %s", rc, out.String())
	}
	if len(fx.builds) != 0 || strings.Contains(hostPerfFile(t), "preparation.registration") || strings.Contains(hostPerfFile(t), "preparation.admitted_read") {
		t.Fatal("empty apply claimed preparation")
	}
}
