package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	doneGlobalFiles = map[string]bool{
		"go.mod": true, "go.sum": true, "Justfile": true, "mise.toml": true,
		"mise.lock": true, "flake.nix": true, "flake.lock": true, ".gitignore": true,
		".gitattributes": true, ".goreleaser.yaml": true, ".vantage.toml": true,
		"docs-worker.js": true, "docs-wrangler.toml": true,
	}
	doneGlobalPrefixes = []string{"vendor/", ".github/", "scripts/"}
	goEnvKeys          = []string{
		"GOVERSION", "GOOS", "GOARCH", "GOROOT", "GOFLAGS", "CGO_ENABLED",
		"GOEXPERIMENT", "GOAMD64", "GOARM64", "GOTOOLCHAIN", "GOWORK", "CC",
	}
)

type lintPass struct {
	goos string
	argv []string
}

var lintPasses = []lintPass{
	{goos: "linux", argv: []string{"go", "vet"}},
	{goos: "linux", argv: []string{"staticcheck"}},
	{goos: "darwin", argv: []string{"go", "vet"}},
	{goos: "darwin", argv: []string{"staticcheck", "-checks=inherit,-SA4023"}},
}

type doneStep struct {
	label string
	argv  []string
	env   map[string]string
	isFmt bool
}

type doneStepResult struct {
	Label   string   `json:"label"`
	Argv    []string `json:"argv"`
	RC      int      `json:"rc"`
	Seconds float64  `json:"seconds"`
	out     string
}

type doneRecord struct {
	Schema     int              `json:"schema"`
	Commit     string           `json:"commit"`
	Tree       string           `json:"tree"`
	Context    map[string]any   `json:"context"`
	Route      string           `json:"route"`
	Baseline   *string          `json:"baseline"`
	Origin     string           `json:"origin"`
	VerifiedAt string           `json:"verified_at"`
	Steps      []doneStepResult `json:"steps"`
}

type graphPkg struct {
	ImportPath   string   `json:"ImportPath"`
	Dir          string   `json:"Dir"`
	Deps         []string `json:"Deps"`
	Imports      []string `json:"Imports"`
	TestImports  []string `json:"TestImports"`
	XTestImports []string `json:"XTestImports"`
	DepsErrors   []any    `json:"DepsErrors"`
	Error        *struct {
		Err string `json:"Err"`
	} `json:"Error"`
	Rel string
}

func goGraph(root, goos string) map[string]graphPkg {
	patterns, err := packagePatterns(root, append(os.Environ(), "GOOS="+goos))
	if err != nil || len(patterns) == 0 {
		if err != nil {
			return nil
		}
		return map[string]graphPkg{}
	}
	args := append([]string{"list", "-e", "-json=ImportPath,Dir,Deps,Imports,TestImports,XTestImports,DepsErrors,Error"}, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS="+goos)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	pkgs := map[string]graphPkg{}
	for {
		var p graphPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil
		}
		if p.Error != nil && !strings.Contains(p.Error.Err, "build constraints exclude all Go files") && !strings.Contains(p.Error.Err, "no Go files") {
			return nil
		}
		if len(p.DepsErrors) > 0 {
			return nil
		}
		realDir, err := filepath.EvalSymlinks(p.Dir)
		if err != nil {
			realDir = p.Dir
		}
		rel, err := filepath.Rel(root, realDir)
		if err != nil {
			rel = p.Dir
		}
		p.Rel = filepath.ToSlash(rel)
		pkgs[p.ImportPath] = p
	}
	return pkgs
}

func affectedPackages(graph map[string]graphPkg, changed map[string]bool) map[string]bool {
	out := map[string]bool{}
	for ip, p := range graph {
		hit := changed[ip]
		if !hit {
			for _, d := range p.Deps {
				if changed[d] {
					hit = true
					break
				}
			}
		}
		if !hit {
			for _, t := range append(append([]string(nil), p.TestImports...), p.XTestImports...) {
				if changed[t] {
					hit = true
					break
				}
				for _, td := range graph[t].Deps {
					if changed[td] {
						hit = true
						break
					}
				}
				if hit {
					break
				}
			}
		}
		if hit {
			out[ip] = true
		}
	}
	return out
}

func ownerDir(path string, pkgDirs map[string]string) string {
	d := filepath.ToSlash(filepath.Dir(path))
	for d != "." && d != "" {
		if _, ok := pkgDirs[d]; ok {
			return d
		}
		d = filepath.ToSlash(filepath.Dir(d))
	}
	if _, ok := pkgDirs["."]; ok {
		return "."
	}
	return ""
}

func underGoDir(root, path string) bool {
	d := filepath.Dir(path)
	for d != "." && d != "" {
		entries, err := os.ReadDir(filepath.Join(root, d))
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
					return true
				}
			}
		}
		d = filepath.Dir(d)
	}
	return false
}

func gitTrimmed(root string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"--no-optional-locks", "-C", root}, args...)...)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func dirtyEntries(root string) ([]string, error) {
	cmd := exec.Command("git", "--no-optional-locks", "-C", root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var res []string
	for _, e := range bytes.Split(out, []byte{0}) {
		if len(e) > 0 {
			res = append(res, string(e))
		}
	}
	return res, nil
}

type changedEntry struct {
	status string
	path   string
	oldM   string
	newM   string
}

func diffEntries(root, base string) ([]changedEntry, error) {
	cmd := exec.Command("git", "--no-optional-locks", "-C", root, "diff-tree", "-r", "--no-commit-id", "--raw", "-z", base, "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	parts := bytes.Split(out, []byte{0})
	var entries []changedEntry
	for i := 0; i < len(parts); i++ {
		hdr := string(parts[i])
		if hdr == "" {
			continue
		}
		fields := strings.Fields(hdr)
		if len(fields) < 5 {
			continue
		}
		oldM := strings.TrimPrefix(fields[0], ":")
		newM := fields[1]
		st := fields[4]
		if i+1 >= len(parts) {
			break
		}
		i++
		p1 := string(parts[i])
		if strings.HasPrefix(st, "R") || strings.HasPrefix(st, "C") {
			if i+1 >= len(parts) {
				break
			}
			i++
			p2 := string(parts[i])
			if strings.HasPrefix(st, "R") {
				entries = append(entries, changedEntry{status: "D", path: p1, oldM: oldM, newM: "000000"})
			}
			entries = append(entries, changedEntry{status: "A", path: p2, oldM: "000000", newM: newM})
			continue
		}
		entries = append(entries, changedEntry{status: st[:1], path: p1, oldM: oldM, newM: newM})
	}
	return entries, nil
}

func buildDoneContext(root string) (map[string]any, error) {
	scPath, err := exec.LookPath("staticcheck")
	if err != nil {
		return nil, fmt.Errorf("`staticcheck` is not on PATH")
	}
	envOut, err := exec.Command("go", append([]string{"env", "-json"}, goEnvKeys...)...).Output()
	if err != nil {
		return nil, err
	}
	var goEnv map[string]any
	if err := json.Unmarshal(envOut, &goEnv); err != nil {
		return nil, err
	}
	scVer, err := exec.Command(scPath, "-version").Output()
	if err != nil {
		return nil, err
	}
	realSC, _ := filepath.EvalSymlinks(scPath)
	if realSC == "" {
		realSC = scPath
	}
	return map[string]any{
		"go": goEnv,
		"staticcheck": map[string]any{
			"path":    realSC,
			"version": strings.TrimSpace(string(scVer)),
		},
	}, nil
}

// docsOnlySteps plans the document checks for HEAD when no verified baseline exists, but only if
// HEAD changes nothing except Markdown. It returns false for any other change or when the parent
// commit cannot be read, so such a range still runs the full gate.
func docsOnlySteps(root string) ([]doneStep, bool) {
	parent, err := gitTrimmed(root, "rev-parse", "--verify", "HEAD~1^{commit}")
	if err != nil || parent == "" {
		return nil, false
	}
	entries, err := diffEntries(root, parent)
	if err != nil || len(entries) == 0 {
		return nil, false
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.path, ".md") || e.status == "D" {
			return nil, false
		}
	}
	steps, full := planSelectiveDone(root, entries)
	if len(full) > 0 {
		return nil, false
	}
	return steps, len(steps) > 0
}

func runDoneCmd(_ []string, outw, errw io.Writer) int {
	root, err := gitTrimmed(".", "rev-parse", "--show-toplevel")
	if err != nil {
		fmt.Fprintf(errw, "just done: %v\n", err)
		return 1
	}
	commonDir, err := gitTrimmed(root, "rev-parse", "--git-common-dir")
	if err != nil {
		fmt.Fprintf(errw, "just done: %v\n", err)
		return 1
	}
	gitDir, err := gitTrimmed(root, "rev-parse", "--git-dir")
	if err != nil {
		fmt.Fprintf(errw, "just done: %v\n", err)
		return 1
	}
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(root, commonDir)
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(root, gitDir)
	}
	verifiedDir := filepath.Join(commonDir, "yolo-completion", "verified")
	privateDir := filepath.Join(gitDir, "yolo-completion")
	_ = os.MkdirAll(privateDir, 0o755)

	lockFile, err := os.OpenFile(filepath.Join(privateDir, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		fmt.Fprintf(errw, "just done: lock: %v\n", err)
		return 1
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintln(errw, "just done: another `just done` is running in this worktree.")
		return 1
	}

	dirty, err := dirtyEntries(root)
	if err != nil {
		fmt.Fprintf(errw, "just done: %v\n", err)
		return 1
	}
	if len(dirty) > 0 {
		fmt.Fprintln(outw, "just done: the working tree is not clean; no check ran:")
		for _, d := range dirty {
			fmt.Fprintln(outw, "  "+d)
		}
		fmt.Fprintln(errw, "just done: commit the work (run `just format` first), then rerun `just done`.")
		return 1
	}

	commit, _ := gitTrimmed(root, "rev-parse", "--verify", "HEAD^{commit}")
	tree, _ := gitTrimmed(root, "rev-parse", "--verify", "HEAD^{tree}")
	ctx, err := buildDoneContext(root)
	if err != nil {
		fmt.Fprintf(errw, "just done: %v\n", err)
		return 1
	}
	ctxJSON, _ := json.Marshal(ctx)

	var baseRec *doneRecord
	revsOut, _ := gitTrimmed(root, "rev-list", "HEAD")
	for _, rev := range strings.Fields(revsOut) {
		raw, err := os.ReadFile(filepath.Join(verifiedDir, rev+".json"))
		if err != nil {
			continue
		}
		var rec doneRecord
		if json.Unmarshal(raw, &rec) != nil || rec.Schema != 1 || rec.Commit != rev {
			continue
		}
		recCtxJSON, _ := json.Marshal(rec.Context)
		if string(recCtxJSON) == string(ctxJSON) {
			baseRec = &rec
			break
		}
	}

	if baseRec != nil && baseRec.Commit == commit {
		fmt.Fprintf(outw, "just done: %s was already verified (%s, %s); nothing changed since.\n", commit[:12], baseRec.Route, baseRec.VerifiedAt)
		return 0
	}

	var fullReasons []string
	var steps []doneStep
	var entries []changedEntry
	docsOnly := false
	if baseRec == nil {
		if docsSteps, ok := docsOnlySteps(root); ok {
			steps, docsOnly = docsSteps, true
		} else {
			fullReasons = append(fullReasons, "no verified ancestor of HEAD with this toolchain")
		}
	} else {
		entries, err = diffEntries(root, baseRec.Commit)
		if err != nil {
			fullReasons = append(fullReasons, err.Error())
		} else if len(entries) > 0 {
			steps, fullReasons = planSelectiveDone(root, entries)
		}
	}

	var results []doneStepResult
	route := "selective"
	if docsOnly {
		route = "docs"
	}
	origin := commit
	logPath := filepath.Join(privateDir, "last.log")
	var logBuf bytes.Buffer

	if len(fullReasons) > 0 {
		route = "full"
		fmt.Fprintln(outw, "just done: running the full gate, because:")
		for _, r := range fullReasons {
			fmt.Fprintln(outw, "  - "+r)
		}
		start := time.Now()
		cmd := exec.Command("just", "check-ci")
		cmd.Dir = root
		cmd.Stdout = io.MultiWriter(outw, &logBuf)
		cmd.Stderr = io.MultiWriter(outw, &logBuf)
		rc := 0
		if err := cmd.Run(); err != nil {
			rc = 1
			if exitErr, ok := err.(*exec.ExitError); ok {
				rc = exitErr.ExitCode()
			}
		}
		results = append(results, doneStepResult{
			Label:   "just check-ci",
			Argv:    []string{"just", "check-ci"},
			RC:      rc,
			Seconds: time.Since(start).Seconds(),
		})
	} else {
		if len(steps) == 0 {
			route = "unchanged"
		}
		if baseRec != nil && baseRec.Origin != "" {
			origin = baseRec.Origin
		} else if baseRec != nil {
			origin = baseRec.Commit
		}
		if docsOnly {
			fmt.Fprintf(outw, "just done: no verified baseline; checking the document checks %s reaches:\n", commit[:12])
		} else {
			fmt.Fprintf(outw, "just done: %d path(s) changed since %s; checking only what they reach:\n", len(entries), baseRec.Commit[:12])
		}
		results = runDoneSteps(root, steps, outw, &logBuf)
	}
	_ = os.WriteFile(logPath, logBuf.Bytes(), 0o644)

	for _, r := range results {
		if r.RC != 0 {
			fmt.Fprintf(outw, "\njust done: FAILED (%s). Full output: %s\n", r.Label, logPath)
			return 1
		}
	}

	if docsOnly {
		fmt.Fprintf(outw, "just done: %s verified for documents only; no baseline recorded, so the next code change still runs the full gate.\n", commit[:12])
		return 0
	}

	_ = os.MkdirAll(verifiedDir, 0o755)
	var baseCommitPtr *string
	if baseRec != nil {
		baseCommitPtr = &baseRec.Commit
	}
	rec := doneRecord{
		Schema:     1,
		Commit:     commit,
		Tree:       tree,
		Context:    ctx,
		Route:      route,
		Baseline:   baseCommitPtr,
		Origin:     origin,
		VerifiedAt: time.Now().Format(time.RFC3339),
		Steps:      results,
	}
	if data, err := json.MarshalIndent(rec, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(verifiedDir, commit+".json"), data, 0o644)
	}
	fmt.Fprintf(outw, "just done: verified %s (%s); working tree clean.\n", commit[:12], route)
	return 0
}

func planSelectiveDone(root string, entries []changedEntry) ([]doneStep, []string) {
	var full []string
	var paths []string
	for _, e := range entries {
		if (e.oldM != "000000" && !strings.HasPrefix(e.oldM, "10")) || (e.newM != "000000" && !strings.HasPrefix(e.newM, "10")) {
			full = append(full, e.path+": not a regular file")
			continue
		}
		if doneGlobalFiles[e.path] {
			full = append(full, e.path+": a gate or build input for the whole tree")
			continue
		}
		for _, pref := range doneGlobalPrefixes {
			if strings.HasPrefix(e.path, pref) {
				full = append(full, e.path+": a gate or build input for the whole tree")
				break
			}
		}
		paths = append(paths, e.path)
	}
	if len(full) > 0 {
		return nil, full
	}

	needsGraph := false
	for _, p := range paths {
		if strings.HasSuffix(p, ".go") || underGoDir(root, p) {
			needsGraph = true
			break
		}
	}
	graphs := map[string]map[string]graphPkg{}
	pkgDirs := map[string]string{}
	if needsGraph {
		for _, goos := range []string{"linux", "darwin"} {
			g := goGraph(root, goos)
			if g == nil {
				return nil, []string{"GOOS=" + goos + " go list reports an error"}
			}
			graphs[goos] = g
			for ip, p := range g {
				pkgDirs[p.Rel] = ip
			}
		}
	}

	changedPkgs := map[string]bool{}
	var gofmtFiles []string
	var docs []string
	guide, changelog := false, false

	for _, e := range entries {
		if len(pkgDirs) > 0 {
			if dir := ownerDir(e.path, pkgDirs); dir != "" {
				changedPkgs[pkgDirs[dir]] = true
				if strings.HasSuffix(e.path, ".go") && e.status != "D" {
					gofmtFiles = append(gofmtFiles, e.path)
				}
				continue
			}
		}
		if strings.HasSuffix(e.path, ".go") {
			full = append(full, e.path+": a Go file in no package of this module")
			continue
		}
		if strings.HasPrefix(e.path, "userguide/") {
			guide = true
			continue
		}
		if e.path == "CHANGELOG.md" {
			changelog = true
		}
		if strings.HasSuffix(e.path, ".md") {
			if e.status != "D" {
				docs = append(docs, e.path)
			}
			continue
		}
		full = append(full, e.path+": no selective check covers it")
	}
	if len(full) > 0 {
		return nil, full
	}

	var steps []doneStep
	if len(changedPkgs) > 0 {
		for _, pass := range lintPasses {
			aff := affectedPackages(graphs[pass.goos], changedPkgs)
			var pkgs []string
			for ip := range aff {
				pkgs = append(pkgs, ip)
			}
			sort.Strings(pkgs)
			if len(pkgs) > 0 {
				steps = append(steps, doneStep{
					label: fmt.Sprintf("%s GOOS=%s (%d packages)", strings.Join(pass.argv, " "), pass.goos, len(pkgs)),
					argv:  append(append([]string(nil), pass.argv...), pkgs...),
					env:   map[string]string{"GOOS": pass.goos},
				})
			}
		}
		var tested []string
		for ip := range changedPkgs {
			if _, ok := graphs["linux"][ip]; ok {
				tested = append(tested, ip)
			}
		}
		sort.Strings(tested)
		if len(tested) > 0 {
			steps = append(steps, doneStep{
				label: fmt.Sprintf("go test -short (%d packages)", len(tested)),
				argv:  append([]string{"go", "test", "-short", "-trimpath", "-timeout=" + shortTestTimeout}, tested...),
			})
		}
	}
	if len(gofmtFiles) > 0 {
		sort.Strings(gofmtFiles)
		steps = append(steps, doneStep{
			label: fmt.Sprintf("gofmt -l (%d files)", len(gofmtFiles)),
			argv:  append([]string{"gofmt", "-l"}, gofmtFiles...),
			isFmt: true,
		})
	}
	if changelog {
		steps = append(steps, doneStep{
			label: "changelog section extraction tests",
			argv:  []string{"sh", "scripts/test-changelog-section.sh"},
		})
	}
	if guide {
		steps = append(steps,
			doneStep{label: "user guide closed tree", argv: []string{"go", "test", "-short", "-run", "^TestUserguideClosedTree$", "./tools/repo-checks"}},
			doneStep{label: "vantage-check userguide/", argv: []string{"scripts/vantage-check.sh", "userguide/"}},
		)
	}
	if len(docs) > 0 {
		sort.Strings(docs)
		steps = append(steps, doneStep{
			label: fmt.Sprintf("vantage-check (%d docs)", len(docs)),
			argv:  append([]string{"scripts/vantage-check.sh"}, docs...),
		})
	}
	return steps, nil
}

func runDoneSteps(root string, steps []doneStep, outw io.Writer, logBuf *bytes.Buffer) []doneStepResult {
	results := make([]doneStepResult, len(steps))
	var wg sync.WaitGroup
	for i, s := range steps {
		wg.Add(1)
		go func(idx int, st doneStep) {
			defer wg.Done()
			start := time.Now()
			cmd := exec.Command(st.argv[0], st.argv[1:]...)
			cmd.Dir = root
			env := os.Environ()
			for k, v := range st.env {
				env = append(env, k+"="+v)
			}
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			rc := 0
			if err != nil {
				rc = 1
				if exitErr, ok := err.(*exec.ExitError); ok {
					rc = exitErr.ExitCode()
				}
			}
			if st.isFmt && rc == 0 && strings.TrimSpace(string(out)) != "" {
				rc = 1
			}
			results[idx] = doneStepResult{
				Label:   st.label,
				Argv:    st.argv,
				RC:      rc,
				Seconds: time.Since(start).Seconds(),
				out:     string(out),
			}
		}(i, s)
	}
	wg.Wait()
	for _, r := range results {
		mark := "ok  "
		if r.RC != 0 {
			mark = "FAIL"
		}
		fmt.Fprintf(outw, "  [%s] %s  (%.1fs)\n", mark, r.Label, r.Seconds)
		logBuf.WriteString(fmt.Sprintf("$ %s\n%s\n[exit %d]\n\n", strings.Join(r.Argv, " "), r.out, r.RC))
		if r.RC != 0 && r.out != "" {
			fmt.Fprintln(outw, r.out)
		}
	}
	return results
}
