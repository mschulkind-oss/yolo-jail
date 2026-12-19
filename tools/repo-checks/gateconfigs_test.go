package repochecks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type gateCheckDecl struct {
	ID      string   `json:"id"`
	Command []string `json:"command"`
	Reads   []string `json:"reads"`
}

func TestGateCheckDeclarations(t *testing.T) {
	root := filepath.Join("..", "..")

	var goBuild gateCheckDecl
	rawBuild, err := os.ReadFile(filepath.Join(root, "tools", "gate", "checks", "go-build.json"))
	if err != nil {
		t.Fatalf("read go-build.json: %v", err)
	}
	if err := json.Unmarshal(rawBuild, &goBuild); err != nil {
		t.Fatalf("parse go-build.json: %v", err)
	}
	if !strings.Contains(strings.Join(goBuild.Command, " "), "-trimpath") {
		t.Errorf("go-build.json command must include -trimpath: %v", goBuild.Command)
	}

	var gofmt gateCheckDecl
	rawFmt, err := os.ReadFile(filepath.Join(root, "tools", "gate", "checks", "gofmt.json"))
	if err != nil {
		t.Fatalf("read gofmt.json: %v", err)
	}
	if err := json.Unmarshal(rawFmt, &gofmt); err != nil {
		t.Fatalf("parse gofmt.json: %v", err)
	}
	if len(gofmt.Command) == 0 {
		t.Errorf("gofmt.json command is empty")
	}

	var vantage gateCheckDecl
	rawVantage, err := os.ReadFile(filepath.Join(root, "tools", "gate", "checks", "vantage-docs.json"))
	if err != nil {
		t.Fatalf("read vantage-docs.json: %v", err)
	}
	if err := json.Unmarshal(rawVantage, &vantage); err != nil {
		t.Fatalf("parse vantage-docs.json: %v", err)
	}
	if len(vantage.Command) < 2 || vantage.Command[1] != "scripts/vantage-docs-check.sh" {
		t.Errorf("vantage-docs.json command = %v, want [sh scripts/vantage-docs-check.sh]", vantage.Command)
	}

	wrapper, err := os.ReadFile(filepath.Join(root, "scripts", "vantage-check.sh"))
	if err != nil {
		t.Fatalf("read vantage-check.sh: %v", err)
	}
	if !strings.Contains(string(wrapper), "uvx vantage-check@latest ") {
		t.Errorf("vantage-check.sh must run uvx vantage-check@latest")
	}
	if !strings.Contains(string(wrapper), "UV_CACHE_DIR") {
		t.Errorf("vantage-check.sh must isolate UV_CACHE_DIR")
	}
}
