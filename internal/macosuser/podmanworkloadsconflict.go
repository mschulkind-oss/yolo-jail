package macosuser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// PodmanWorkloadsConflict is another active VM. Yolo never stops it automatically.
type PodmanWorkloadsConflict struct {
	Name              string
	State             string
	RunningContainers *int // nil when the connection is not queryable
}

// PodmanWorkloadsRefusal is a refused start whose Recovery already names the command to run and
// ends with the retry. A caller prints it as the whole next step.
type PodmanWorkloadsRefusal struct {
	Cause    error
	Recovery string
}

func (e *PodmanWorkloadsRefusal) Error() string {
	return fmt.Sprintf("podman machine start %s failed: %v\n%s", PodmanWorkloadsMachine, e.Cause, e.Recovery)
}

func (e *PodmanWorkloadsRefusal) Unwrap() error { return e.Cause }

func (c PodmanWorkloadsConflict) Recovery() string {
	count := "running container count unavailable"
	if c.RunningContainers != nil {
		count = fmt.Sprintf("%d running containers", *c.RunningContainers)
	}
	return fmt.Sprintf("%s is currently %s (%s). Yolo will not stop another Podman machine. Stop it yourself:\n%s\nThen retry the launch.", c.Name, c.State, count, shquote.Join([]string{"podman", "machine", "stop", c.Name}))
}

func runPodmanBounded(bound time.Duration, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if stderr := strings.TrimSpace(string(ee.Stderr)); stderr != "" {
			err = fmt.Errorf("%w: %s", err, stderr)
		}
		return out, podmanExitError{err}
	}
	return out, err
}

func workloadsRunBounded(h podmanHost, bound time.Duration, bin string, args ...string) ([]byte, error) {
	if h.runBounded != nil {
		return h.runBounded(bound, bin, args...)
	}
	return h.run(bin, args...)
}

func workloadsConflict(h podmanHost, bin string) *PodmanWorkloadsConflict {
	out, err := workloadsRunBounded(h, 3*time.Second, bin, "machine", "list", "--format", "json")
	if err != nil {
		return nil
	}
	var rows []struct {
		Name     string
		Running  bool
		Starting bool
		State    string
	}
	if json.Unmarshal(out, &rows) != nil {
		return nil
	}
	for _, row := range rows {
		if row.Name == "" || row.Name == PodmanWorkloadsMachine {
			continue
		}
		state := row.State
		if row.Running {
			state = "running"
		} else if row.Starting {
			state = "starting"
		}
		if state != "running" && state != "starting" {
			continue
		}
		c := &PodmanWorkloadsConflict{Name: row.Name, State: state}
		ids, err := workloadsRunBounded(h, 3*time.Second, bin, "--connection", row.Name, "ps", "-q")
		if err == nil {
			n := len(strings.Fields(string(ids)))
			c.RunningContainers = &n
		}
		return c
	}
	return nil
}
