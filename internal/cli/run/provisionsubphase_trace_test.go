package run

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/provision"
)

// TestSetupScriptComposesEverySubphaseStep pins that the container's provisioning stage, built by the
// real setupScript caller, includes each timed subphase step (prune, mise_install, venv, bootstrap).
// Each step's own record is emitted when it runs, and is checked by the provision package's test.
func TestSetupScriptComposesEverySubphaseStep(t *testing.T) {
	script := setupScript(false)
	for name, step := range map[string]string{
		"prune":        provision.StepPruneStore,
		"mise_install": provision.StepMiseInstall,
		"venv":         provision.StepRunVenvPrecreate,
		"bootstrap":    provision.StepRunBootstrap,
	} {
		if !strings.Contains(script, step) {
			t.Errorf("setupScript does not compose the %s subphase step", name)
		}
	}
}
