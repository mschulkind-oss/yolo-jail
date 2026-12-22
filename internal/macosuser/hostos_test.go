package macosuser

import (
	goruntime "runtime"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// THE LAUNCHER'S HOST OS IS THE PLAN'S OWN FACT (HCH-D5): every macOS-user session exports
// YOLO_HOST_OS=runtime.GOOS, and a composed layer's attempt at the name does not survive. The
// call site is runplan.go's sandboxEnv assembly; deleting it fails here.
func TestEveryPlanExportsTheLaunchersHostOS(t *testing.T) {
	env := brokerEndpointEnv()
	env.Set(paths.HostOSEnv, "plan9") // a composed layer's attempt
	plan := probePlan(t, env)
	if !SandboxEnvFileSets(plan.EnvFileContent, paths.HostOSEnv, goruntime.GOOS) {
		t.Errorf("the session env file does not export %s=%s:\n%s", paths.HostOSEnv, goruntime.GOOS, plan.EnvFileContent)
	}
	if v, _ := sandboxEnvFileValue(plan.EnvFileContent, paths.HostOSEnv); v != goruntime.GOOS {
		t.Errorf("the last %s in the env file is %q, want %q", paths.HostOSEnv, v, goruntime.GOOS)
	}
}
