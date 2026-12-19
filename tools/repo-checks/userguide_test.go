package repochecks

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	mdLinkRe = regexp.MustCompile(`\]\(\s*(<[^>]+>|[^\s)]+)`)
	mdRefRe  = regexp.MustCompile(`(?m)^\s*\[[^]]+\]:\s*(<[^>]+>|\S+)`)
	fenceRe  = regexp.MustCompile(`^\s*(` + "`" + `{3,}|~{3,})`)
)

func extractMarkdownTargets(text string) []string {
	var visible []string
	var fenceChar byte
	var fenceLen int
	for _, line := range strings.Split(text, "\n") {
		if m := fenceRe.FindStringSubmatch(line); m != nil {
			marker := m[1]
			if fenceLen == 0 {
				fenceChar = marker[0]
				fenceLen = len(marker)
			} else if marker[0] == fenceChar && len(marker) >= fenceLen {
				fenceLen = 0
			}
			visible = append(visible, "")
			continue
		}
		if fenceLen > 0 {
			visible = append(visible, "")
		} else {
			visible = append(visible, line)
		}
	}
	joined := strings.Join(visible, "\n")
	var out []string
	for _, m := range mdLinkRe.FindAllStringSubmatch(joined, -1) {
		out = append(out, strings.Trim(m[1], "<>"))
	}
	for _, m := range mdRefRe.FindAllStringSubmatch(joined, -1) {
		out = append(out, strings.Trim(m[1], "<>"))
	}
	return out
}

func checkClosedTree(root string) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var problems []string
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, target := range extractMarkdownTargets(string(data)) {
			u, err := url.Parse(target)
			if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" {
				continue
			}
			unescaped, err := url.PathUnescape(u.Path)
			if err != nil {
				unescaped = u.Path
			}
			dest := filepath.Clean(filepath.Join(filepath.Dir(path), unescaped))
			rel, err := filepath.Rel(absRoot, dest)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				problems = append(problems, path+": relative link "+target+" leaves "+absRoot)
			}
		}
		return nil
	})
	return problems, err
}

func TestUserguideClosedTree(t *testing.T) {
	guideDir := filepath.Join("..", "..", "userguide")
	problems, err := checkClosedTree(guideDir)
	if err != nil {
		t.Fatalf("checkClosedTree(%s): %v", guideDir, err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}
