package telemetryd

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
)

// Main is the `yolo internal daemon telemetry` entry point.
func Main(argv []string) int {
	return telemetryMain(argv, signalStop)
}

func signalStop() <-chan struct{} {
	stop := make(chan struct{})
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-sigCh; close(stop) }()
	return stop
}

func telemetryMain(argv []string, stopFn func() <-chan struct{}) int {
	fs := flag.NewFlagSet("yolo-telemetryd", flag.ContinueOnError)
	endpoint := fs.String("endpoint", "", "Endpoint file to publish (jail-facing loopback-TLS)")
	socket := fs.String("socket", "", "AF_UNIX socket to bind (behind yolo's front)")
	settings := fs.String("settings", "", "Grant file written by yolo for this launch")
	launchInput := fs.String("launch-input", "", "Host-private launch input file naming the container")
	metricsPath := fs.String("metrics-path", "", "Override hurld/v1 metrics.ndjson path (default ~/.local/state/hurld/metrics.ndjson)")
	deepProbeScript := fs.String("deep-probe-script", "", "Override hurld-deep-probe/v1 deep_probe.js path (default ~/.local/share/hurld/yeet/deep_probe.js)")
	selfCheck := fs.Bool("self-check", false, "Emit status and exit (used by `yolo check`)")
	if err := fs.Parse(argv); err != nil {
		return 2
	}

	if *selfCheck {
		return SelfCheck(*settings, *metricsPath, *deepProbeScript)
	}

	switch {
	case *socket == "" && *endpoint == "":
		fmt.Fprintln(os.Stderr, "yolo-telemetryd: one of --endpoint or --socket is required")
		return 2
	case *socket != "" && *endpoint != "":
		fmt.Fprintln(os.Stderr, "yolo-telemetryd: --endpoint and --socket are mutually exclusive")
		return 2
	}

	if _, err := ReadLaunchInput(*launchInput); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	cfg := Config{
		SettingsPath:    *settings,
		LaunchInputPath: *launchInput,
		MetricsPath:     *metricsPath,
		DeepProbeScript: *deepProbeScript,
	}
	handler := BuildHandler(cfg)
	stop := stopFn()

	serve := func() error { return hostservice.ServeEndpoint(handler, *endpoint, stop) }
	if *socket != "" {
		serve = func() error { return hostservice.ServeFrontedUnix(handler, *socket, stop) }
	}
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, "yolo-telemetryd:", err)
		return 1
	}
	return 0
}

// SelfCheck checks the grant file (when present) and reports whether hurld/v1
// and hurld-deep-probe/v1 are present on the host.
func SelfCheck(settingsPath, metricsPath, deepProbeScript string) int {
	if settingsPath != "" {
		if _, err := os.Stat(settingsPath); err == nil {
			if _, block, rerr := loopholegrant.Read(settingsPath); rerr != nil {
				fmt.Fprintf(os.Stderr, "FAIL: telemetry settings file %s is unreadable: %v\n", settingsPath, rerr)
				return 1
			} else if block != nil {
				fmt.Printf("grant self: %s\n", block.Kinds[GrantSelf].Standing)
			}
		}
	}
	if metricsPath == "" {
		metricsPath = DefaultMetricsPath()
	}
	if deepProbeScript == "" {
		deepProbeScript = DefaultDeepProbeScript()
	}
	if _, err := os.Stat(metricsPath); err != nil {
		fmt.Printf("NOTE: hurld/v1 metrics stream not found at %s (Stage 1 metrics will return degraded refusal until hurld is running)\n", metricsPath)
	} else {
		fmt.Printf("OK: hurld/v1 metrics stream present at %s\n", metricsPath)
	}
	if _, err := exec.LookPath("yeet"); err != nil {
		fmt.Println("NOTE: yeet not found on PATH (Stage 2 hurld-deep-probe/v1 will return degraded refusal until yeet is installed)")
	} else if _, err := os.Stat(deepProbeScript); err != nil {
		fmt.Printf("NOTE: hurld-deep-probe/v1 script not found at %s\n", deepProbeScript)
	} else {
		fmt.Printf("OK: hurld-deep-probe/v1 ready (%s)\n", deepProbeScript)
	}
	return 0
}
