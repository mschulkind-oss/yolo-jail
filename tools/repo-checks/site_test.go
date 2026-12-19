package repochecks

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

type wranglerConfig struct {
	Assets struct {
		Directory string `toml:"directory"`
		Binding   string `toml:"binding"`
	} `toml:"assets"`
}

func TestSiteBuildOutputAndWorkerBindings(t *testing.T) {
	root := filepath.Join("..", "..")
	buildScriptPath := filepath.Join(root, "scripts", "build-site.sh")
	wranglerPath := filepath.Join(root, "docs-wrangler.toml")
	workerPath := filepath.Join(root, "docs-worker.js")

	var w wranglerConfig
	if _, err := toml.DecodeFile(wranglerPath, &w); err != nil {
		t.Fatalf("decode %s: %v", wranglerPath, err)
	}
	target := w.Assets.Directory
	if target == "" {
		t.Fatalf("docs-wrangler.toml missing assets.directory")
	}

	rawScript, err := os.ReadFile(buildScriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", buildScriptPath, err)
	}
	script := string(rawScript)

	// Check Vantage output directory matches Wrangler assets.directory.
	outRe := regexp.MustCompile(`\bbuild\s+userguide/\s+-o\s+([^\s"']+)`)
	matches := outRe.FindAllStringSubmatch(script, -1)
	if len(matches) == 0 {
		t.Fatalf("%s has no `vantage build userguide/ -o ...` command", buildScriptPath)
	}
	for _, m := range matches {
		if m[1] != target {
			t.Errorf("Vantage build output %q != Wrangler assets.directory %q", m[1], target)
		}
	}

	// Check <base href="/" /> injection runs after the last Vantage build.
	var uncommented []string
	for _, line := range strings.Split(script, "\n") {
		if !strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			uncommented = append(uncommented, line)
		}
	}
	active := strings.Join(uncommented, "\n")
	buildLocs := outRe.FindAllStringIndex(active, -1)
	lastBuildEnd := -1
	if len(buildLocs) > 0 {
		lastBuildEnd = buildLocs[len(buildLocs)-1][1]
	}
	baseIdx := strings.Index(active, `base href`)
	if baseIdx <= lastBuildEnd || !strings.Contains(active[lastBuildEnd:], target) {
		t.Errorf("%s must inject <base href=\"/\" /> into %s after the last Vantage build", buildScriptPath, target)
	}

	// Check Worker env.* bindings against docs-wrangler.toml.
	rawWorker, err := os.ReadFile(workerPath)
	if err != nil {
		t.Fatalf("read %s: %v", workerPath, err)
	}
	envRe := regexp.MustCompile(`\benv\.([A-Za-z_][A-Za-z0-9_]*)`)
	for _, m := range envRe.FindAllStringSubmatch(string(rawWorker), -1) {
		if m[1] != w.Assets.Binding {
			t.Errorf("docs-worker.js reads env.%s, which docs-wrangler.toml does not declare (binding=%q)", m[1], w.Assets.Binding)
		}
	}
}
