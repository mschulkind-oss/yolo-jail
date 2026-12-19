package repochecks

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	usesLineRe = regexp.MustCompile(`^\s*(?:-\s+)?uses:\s*([^\s#]+)\s*(?:#\s*(.*?))?\s*$`)
	shaPinRe   = regexp.MustCompile(`^[^@]+@[0-9a-f]{40}$`)
)

func checkWorkflowActionPins(name, text string) []string {
	var out []string
	for idx, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			continue
		}
		m := usesLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ref := strings.Trim(m[1], `"'`)
		comment := strings.TrimSpace(m[2])
		if strings.HasPrefix(ref, "./") {
			continue
		}
		lineNo := idx + 1
		if !shaPinRe.MatchString(ref) {
			out = append(out, filepath.ToSlash(name)+":"+itoa(lineNo)+": `uses: "+ref+"` is not pinned to a 40-character commit SHA")
		} else if comment == "" {
			out = append(out, filepath.ToSlash(name)+":"+itoa(lineNo)+": `uses: "+ref+"` has no `# vX.Y.Z` comment naming what the SHA is")
		}
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestWorkflowActionPins(t *testing.T) {
	wfDir := filepath.Join("..", "..", ".github", "workflows")
	entries, err := os.ReadDir(wfDir)
	if err != nil {
		t.Fatalf("read workflows dir: %v", err)
	}
	checked := 0
	for _, e := range entries {
		if e.IsDir() || (!strings.HasSuffix(e.Name(), ".yml") && !strings.HasSuffix(e.Name(), ".yaml")) {
			continue
		}
		checked++
		p := filepath.Join(wfDir, e.Name())
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		for _, finding := range checkWorkflowActionPins(filepath.Join(".github", "workflows", e.Name()), string(data)) {
			t.Error(finding)
		}
	}
	if checked == 0 {
		t.Fatalf("no workflow files found in %s", wfDir)
	}
}

func TestCheckWorkflowActionPinsRules(t *testing.T) {
	good := "steps:\n  - uses: actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683 # v4.2.2\n  - uses: ./local-action\n"
	if got := checkWorkflowActionPins("wf.yml", good); len(got) != 0 {
		t.Fatalf("unexpected findings on valid workflow: %v", got)
	}
	badTag := "steps:\n  - uses: actions/checkout@v4\n"
	if got := checkWorkflowActionPins("wf.yml", badTag); len(got) != 1 {
		t.Fatalf("expected 1 finding for tag ref, got %v", got)
	}
	noComment := "steps:\n  - uses: actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683\n"
	if got := checkWorkflowActionPins("wf.yml", noComment); len(got) != 1 {
		t.Fatalf("expected 1 finding for missing comment, got %v", got)
	}
}
