package cli

// gobuildbatch.go is the PURE planning half of batched Go fork-builds
// (docs/design/batched-go-fork-builds.md, BGB-D1..BGB-D3, BGB-D6). It parses
// single-package `go build` lines conservatively, computes cmd/go's default
// executable names, validates output targets, groups compatible members into
// batches, and renders/attributes the batched build script. It performs no
// build, no locking and no admission; the effectful runner lives elsewhere.

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// goBuildKindPackTree and goBuildKindPlainSource name the two batchable build kinds.
const (
	goBuildKindPackTree    = "pack-tree"
	goBuildKindPlainSource = "plain-source"
)

// goBuildSpec is the proven shape of one safe single-package `go build` line.
type goBuildSpec struct {
	ModuleRoot string   // "." or a cleaned relative module directory
	Env        []string // sorted canonical KEY=VALUE pairs
	Flags      []string // canonical batch-shared flags, order preserved, excluding -o and -C
	Pkg        string   // cleaned "./<subpath>" package argument
	OutPath    string   // literal -o value, or "" when -o is omitted
	OutBase    string   // cmd/go's default executable name for Pkg
}

// goBuildCandidate is one pending program offered to the planner.
type goBuildCandidate struct {
	Index       int // declaration index
	Kind        string
	Pack        string
	Source      string
	Revision    string
	Platform    string
	Runtime     string
	SealPacks   string
	NodeFloor   string
	BuildCaches int
	PackCommit  string
	SrcDir      string
	LockPath    string
	Produces    []string
	Spec        goBuildSpec
	Parsed      bool // Spec is valid (parseGoBuildCommand returned ok)
}

// goBuildChecks are the read-only source predicates injected into the planner.
type goBuildChecks struct {
	HasGoMod       func(srcDir, moduleRoot, pkg string) bool
	IsMainPackage  func(srcDir, moduleRoot, pkg string) bool
	OutputExcluded func(srcDir, rel string) bool
}

// goBuildUnit is one planner output: a batch of two or more members, or one singleton.
type goBuildUnit struct {
	Batch   bool
	Members []goBuildCandidate
}

// parseGoBuildCommand proves that build is a safe single-package `go build`
// line. It fails closed: any construct outside the grammar returns ok=false.
func parseGoBuildCommand(build string) (goBuildSpec, bool) {
	var none goBuildSpec
	if strings.ContainsAny(build, "\r\n") {
		return none, false
	}
	toks, ok := tokenizeGoBuild(build)
	if !ok {
		return none, false
	}
	idx := 0
	moduleRoot := ""
	cdUsed := false
	if len(toks) >= 3 && isPlainWord(toks[0], "cd") && !toks[1].op && !toks[1].expand && toks[2].op {
		if !validRelDir(toks[1].text) {
			return none, false
		}
		moduleRoot = path.Clean(toks[1].text)
		cdUsed = true
		idx = 3
	}
	env := map[string]string{}
	for idx < len(toks) && !toks[idx].op && isEnvAssignment(toks[idx].text) {
		if toks[idx].expand {
			return none, false
		}
		key, val, _ := strings.Cut(toks[idx].text, "=")
		if _, dup := env[key]; dup {
			return none, false
		}
		switch key {
		case "HOME", "GOFLAGS", "GOENV":
			return none, false
		case "GO111MODULE":
			if val == "off" {
				return none, false
			}
		case "GOOS":
			if val == "windows" {
				return none, false
			}
		}
		env[key] = val
		idx++
	}
	if idx >= len(toks) || !isPlainWord(toks[idx], "go") {
		return none, false
	}
	idx++
	cFlagSet := false
	if idx < len(toks) && !toks[idx].op && (toks[idx].text == "-C" || strings.HasPrefix(toks[idx].text, "-C=")) {
		if cdUsed || toks[idx].expand {
			return none, false
		}
		var v string
		if toks[idx].text == "-C" {
			idx++
			if idx >= len(toks) || toks[idx].op || toks[idx].expand {
				return none, false
			}
			v = toks[idx].text
			idx++
		} else {
			v = strings.TrimPrefix(toks[idx].text, "-C=")
			idx++
		}
		if !validRelDir(v) {
			return none, false
		}
		moduleRoot = path.Clean(v)
		cFlagSet = true
	}
	if idx >= len(toks) || !isPlainWord(toks[idx], "build") {
		return none, false
	}
	idx++
	flagStart := idx

	var flags []string
	outPath := ""
	outSet := false
	endFlags := false
	for idx < len(toks) {
		t := toks[idx]
		if t.op {
			return none, false
		}
		if !endFlags && t.text == "--" {
			endFlags = true
			idx++
			continue
		}
		if endFlags || !strings.HasPrefix(t.text, "-") || t.text == "-" {
			break
		}
		raw := t.text
		if strings.HasPrefix(raw, "--") {
			raw = raw[1:]
		}
		name, val, hasEq := strings.Cut(raw[1:], "=")
		idx++
		// takeValue returns the flag value and whether its token carried an expansion,
		// consuming the next token when the value is not inline.
		takeValue := func() (string, bool, bool) {
			if hasEq {
				return val, t.expand, true
			}
			if idx >= len(toks) || toks[idx].op {
				return "", false, false
			}
			v := toks[idx]
			idx++
			return v.text, v.expand, true
		}
		if t.expand && name != "o" {
			return none, false
		}
		switch name {
		case "C":
			if cFlagSet || cdUsed || idx-1 != flagStart || t.expand {
				return none, false
			}
			v, exp, ok := takeValue()
			if !ok || exp || !validRelDir(v) {
				return none, false
			}
			moduleRoot = path.Clean(v)
			cFlagSet = true
		case "o":
			if outSet {
				return none, false
			}
			v, exp, ok := takeValue()
			if !ok || v == "" || strings.HasSuffix(v, "/") {
				return none, false
			}
			if exp && !isHomeOutputValue(v) {
				return none, false
			}
			outPath = v
			outSet = true
		case "a", "race", "msan", "asan", "cover", "v", "work", "x", "linkshared", "trimpath", "buildvcs":
			canon, ok := canonicalBoolFlag(name, val, hasEq)
			if !ok {
				return none, false
			}
			flags = append(flags, canon)
		case "p", "asmflags", "buildmode", "compiler", "gccgoflags", "gcflags", "installsuffix",
			"ldflags", "mod", "modfile", "pkgdir", "tags", "covermode", "coverpkg", "pgo":
			v, exp, ok := takeValue()
			if !ok || exp {
				return none, false
			}
			if name == "buildmode" && v != "default" && v != "exe" && v != "pie" {
				return none, false
			}
			flags = append(flags, "-"+name+"="+v)
		default:
			// Rejects -n (all forms), -i, -json, -toolexec, -overlay and every unknown flag.
			return none, false
		}
	}
	if idx+1 != len(toks) {
		return none, false
	}
	pkgTok := toks[idx]
	if pkgTok.op || pkgTok.expand {
		return none, false
	}
	clean, ok := validGoPkgArg(pkgTok.text)
	if !ok {
		return none, false
	}
	outBase := ""
	if clean == "." {
		if !outSet {
			return none, false
		}
	} else {
		outBase, ok = defaultGoExecName(pkgTok.text)
		if !ok {
			return none, false
		}
	}
	if moduleRoot == "" {
		moduleRoot = "."
	}
	var envPairs []string
	for k, v := range env {
		envPairs = append(envPairs, k+"="+v)
	}
	sort.Strings(envPairs)
	return goBuildSpec{
		ModuleRoot: moduleRoot,
		Env:        envPairs,
		Flags:      flags,
		Pkg:        clean,
		OutPath:    outPath,
		OutBase:    outBase,
	}, true
}

// goTok is one shell word or the `&&` operator.
type goTok struct {
	text   string
	op     bool // true for `&&`
	expand bool // true when an unquoted or double-quoted `$` or `~` appears
}

// tokenizeGoBuild implements the strict POSIX-subset tokenizer of BGB-D1.
func tokenizeGoBuild(s string) ([]goTok, bool) {
	var toks []goTok
	var sb strings.Builder
	hasWord, expand := false, false
	flush := func() {
		if hasWord {
			toks = append(toks, goTok{text: sb.String(), expand: expand})
		}
		sb.Reset()
		hasWord, expand = false, false
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case ' ', '\t':
			flush()
			i++
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			sb.WriteString(s[i+1 : i+1+end])
			hasWord = true
			i += end + 2
		case '"':
			j := i + 1
			closed := false
			for j < len(s) {
				d := s[j]
				if d == '"' {
					closed = true
					break
				}
				if d == '`' {
					return nil, false
				}
				if d == '\\' && j+1 < len(s) && strings.IndexByte("$`\"\\", s[j+1]) >= 0 {
					if s[j+1] == '`' {
						return nil, false
					}
					sb.WriteByte(s[j+1])
					j += 2
					continue
				}
				if d == '$' {
					expand = true
				}
				sb.WriteByte(d)
				j++
			}
			if !closed {
				return nil, false
			}
			hasWord = true
			i = j + 1
		case '\\':
			if i+1 >= len(s) {
				return nil, false
			}
			sb.WriteByte(s[i+1])
			hasWord = true
			i += 2
		case '&':
			if i+1 < len(s) && s[i+1] == '&' {
				flush()
				toks = append(toks, goTok{text: "&&", op: true})
				i += 2
				continue
			}
			return nil, false
		case '|', ';', '<', '>', '`', '(', ')', '{', '}', '*', '?', '[', ']', '#', '!':
			return nil, false
		case '$', '~':
			expand = true
			sb.WriteByte(c)
			hasWord = true
			i++
		default:
			sb.WriteByte(c)
			hasWord = true
			i++
		}
	}
	flush()
	return toks, true
}

func isPlainWord(t goTok, want string) bool {
	return !t.op && !t.expand && t.text == want
}

func isEnvAssignment(s string) bool {
	key, _, ok := strings.Cut(s, "=")
	if !ok || key == "" {
		return false
	}
	for i, r := range key {
		isAlpha := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_'
		isDigit := r >= '0' && r <= '9'
		if !isAlpha && (i == 0 || !isDigit) {
			return false
		}
	}
	return true
}

// validRelDir accepts a non-empty relative directory that does not climb out of the source tree.
func validRelDir(d string) bool {
	if d == "" || strings.HasPrefix(d, "-") || strings.HasPrefix(d, "/") {
		return false
	}
	clean := path.Clean(d)
	return clean != ".." && !strings.HasPrefix(clean, "../")
}

// isHomeOutputValue recognises the only expansion allowed in -o: a $HOME/, ${HOME}/ or ~/ prefix.
func isHomeOutputValue(v string) bool {
	rest := ""
	switch {
	case strings.HasPrefix(v, "$HOME/"):
		rest = v[len("$HOME/"):]
	case strings.HasPrefix(v, "${HOME}/"):
		rest = v[len("${HOME}/"):]
	case strings.HasPrefix(v, "~/"):
		rest = v[len("~/"):]
	default:
		return false
	}
	return rest != "" && !strings.ContainsAny(rest, "$~")
}

func canonicalBoolFlag(name, val string, hasEq bool) (string, bool) {
	if !hasEq {
		return "-" + name, true
	}
	switch {
	case val == "true":
		return "-" + name, true
	case val == "false":
		return "-" + name + "=false", true
	case name == "buildvcs" && val == "auto":
		return "-buildvcs=auto", true
	}
	return "", false
}

// validGoPkgArg proves pkg is "." or one concrete module-relative subpackage "./<subpath>".
func validGoPkgArg(pkg string) (string, bool) {
	if pkg == "." || pkg == "./" {
		return ".", true
	}
	if !strings.HasPrefix(pkg, "./") || strings.Contains(pkg, "...") || strings.HasSuffix(pkg, ".go") {
		return "", false
	}
	if strings.ContainsAny(pkg, "*?[]\\") {
		return "", false
	}
	clean := path.Clean(pkg)
	if clean == "." || strings.HasPrefix(clean, "..") || path.IsAbs(clean) {
		return "", false
	}
	return "./" + clean, true
}

// defaultGoExecName reproduces cmd/go's exeFromImportPath for a module-relative
// subpackage: a terminal major-version element (v2, v10, ...) is stripped in favour
// of its parent. Single-segment version packages depend on go.mod and are rejected.
func defaultGoExecName(pkg string) (string, bool) {
	clean, ok := validGoPkgArg(pkg)
	if !ok {
		return "", false
	}
	rel := strings.TrimPrefix(clean, "./")
	if rel == "." {
		return "", false
	}
	base := path.Base(rel)
	if !isGoVersionElement(base) {
		return base, true
	}
	if !strings.Contains(rel, "/") {
		return "", false
	}
	return path.Base(path.Dir(rel)), true
}

// isGoVersionElement mirrors cmd/go's isVersionElement exactly.
func isGoVersionElement(s string) bool {
	if len(s) < 2 || s[0] != 'v' || s[1] == '0' || s[1] == '1' && len(s) == 2 {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || '9' < s[i] {
			return false
		}
	}
	return true
}

// validateBatchOutputTarget returns the resolved source-relative output path for a
// member, or ok=false. outputExcluded reports existing directories and uncertain
// inspections; it is consulted for pack-tree members only.
func validateBatchOutputTarget(spec goBuildSpec, kind string, produces []string, outputExcluded func(rel string) bool) (string, bool) {
	switch kind {
	case goBuildKindPackTree:
		if spec.OutPath != "" && (strings.ContainsAny(spec.OutPath, "$~") || path.IsAbs(spec.OutPath)) {
			return "", false
		}
		out := spec.OutPath
		if out == "" {
			out = spec.OutBase
		}
		resolved := path.Clean(path.Join(spec.ModuleRoot, out))
		if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") || path.IsAbs(resolved) {
			return "", false
		}
		if outputExcluded != nil && outputExcluded(resolved) {
			return "", false
		}
		return resolved, true
	case goBuildKindPlainSource:
		if len(produces) != 1 || spec.OutPath == "" {
			return "", false
		}
		rest := ""
		switch {
		case strings.HasPrefix(spec.OutPath, "$HOME/"):
			rest = spec.OutPath[len("$HOME/"):]
		case strings.HasPrefix(spec.OutPath, "${HOME}/"):
			rest = spec.OutPath[len("${HOME}/"):]
		case strings.HasPrefix(spec.OutPath, "~/"):
			rest = spec.OutPath[len("~/"):]
		default:
			return "", false
		}
		if rest == "" || strings.ContainsAny(rest, "$~") {
			return "", false
		}
		resolved := path.Clean(rest)
		if resolved != path.Clean(produces[0]) {
			return "", false
		}
		return resolved, true
	}
	return "", false
}

// goBuildBatchKey is the canonical grouping key of BGB-D2. ModuleRoot, Env, and Flags are
// handled per sub-invocation inside one shared build jail.
func goBuildBatchKey(c goBuildCandidate) string {
	return strings.Join([]string{
		c.Kind, c.Pack, c.Source, c.Revision, c.Platform, c.Runtime,
		c.SealPacks, c.NodeFloor, c.PackCommit,
	}, "\x00")
}

// planGoBuildBatches groups eligible candidates into batches and singletons.
// Every candidate appears in exactly one unit; units are ordered by first declaration index.
func planGoBuildBatches(cands []goBuildCandidate, checks goBuildChecks) []goBuildUnit {
	var units []goBuildUnit
	var groupOrder []string
	groups := map[string][]goBuildCandidate{}
	for _, c := range cands {
		if !eligibleForGoBuildBatch(c, checks) {
			units = append(units, goBuildUnit{Members: []goBuildCandidate{c}})
			continue
		}
		key := goBuildBatchKey(c)
		if _, seen := groups[key]; !seen {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], c)
	}
	for _, key := range groupOrder {
		for _, sub := range partitionGoBuildGroup(groups[key]) {
			if len(sub) == 1 {
				units = append(units, goBuildUnit{Members: sub})
			} else {
				units = append(units, goBuildUnit{Batch: true, Members: sub})
			}
		}
	}
	sort.SliceStable(units, func(i, j int) bool {
		return units[i].Members[0].Index < units[j].Members[0].Index
	})
	return units
}

// eligibleForGoBuildBatch applies the per-member guards; pack-tree source guards run now,
// plain-source guards are deferred until after checkout by the runner.
func eligibleForGoBuildBatch(c goBuildCandidate, checks goBuildChecks) bool {
	if !c.Parsed || c.BuildCaches != 0 || c.LockPath == "" {
		return false
	}
	if c.Kind != goBuildKindPackTree && c.Kind != goBuildKindPlainSource {
		return false
	}
	if c.Kind == goBuildKindPackTree {
		if checks.HasGoMod == nil || !checks.HasGoMod(c.SrcDir, c.Spec.ModuleRoot, c.Spec.Pkg) {
			return false
		}
		if checks.IsMainPackage == nil || !checks.IsMainPackage(c.SrcDir, c.Spec.ModuleRoot, c.Spec.Pkg) {
			return false
		}
	}
	outputExcluded := func(rel string) bool {
		return checks.OutputExcluded == nil || checks.OutputExcluded(c.SrcDir, rel)
	}
	if c.Kind == goBuildKindPackTree {
		_, ok := validateBatchOutputTarget(c.Spec, c.Kind, c.Produces, outputExcluded)
		return ok
	}
	_, ok := validateBatchOutputTarget(c.Spec, c.Kind, c.Produces, nil)
	return ok
}

// partitionGoBuildGroup greedily splits one key group so that no sub-batch repeats a lock path.
// Cross-module or outBase collisions share the same build jail via isolated per-invocation output dirs.
func partitionGoBuildGroup(members []goBuildCandidate) [][]goBuildCandidate {
	type bucket struct {
		members []goBuildCandidate
		locks   map[string]bool
	}
	var buckets []*bucket
	for _, m := range members {
		placed := false
		for _, b := range buckets {
			if b.locks[m.LockPath] {
				continue
			}
			b.members = append(b.members, m)
			b.locks[m.LockPath] = true
			placed = true
			break
		}
		if !placed {
			b := &bucket{locks: map[string]bool{m.LockPath: true}}
			b.members = []goBuildCandidate{m}
			buckets = append(buckets, b)
		}
	}
	out := make([][]goBuildCandidate, 0, len(buckets))
	for _, b := range buckets {
		out = append(out, b.members)
	}
	return out
}

type goBatchInvocation struct {
	Index      int
	ModuleRoot string
	Env        []string
	Flags      []string
	SingleFile bool
	Pkgs       []string
}

// planGoBatchInvocations groups batch members into sub-invocations inside one build jail.
// Members building "." get an isolated single-file output directory; subpackage members sharing
// (ModuleRoot, Env, Flags) with distinct case-insensitive OutBase share one `go build` call.
func planGoBatchInvocations(specs []goBuildSpec) ([]goBatchInvocation, []string) {
	var invs []goBatchInvocation
	outRels := make([]string, len(specs))
	type bucket struct {
		inv   int
		key   string
		bases map[string]bool
	}
	var buckets []*bucket
	for i, s := range specs {
		if s.Pkg == "." {
			idx := len(invs)
			invs = append(invs, goBatchInvocation{
				Index:      idx,
				ModuleRoot: s.ModuleRoot,
				Env:        s.Env,
				Flags:      s.Flags,
				SingleFile: true,
				Pkgs:       []string{"."},
			})
			outRels[i] = path.Join(".local/lib/yolo-go-batch", strconv.Itoa(idx), "bin")
			continue
		}
		key := strings.Join([]string{
			s.ModuleRoot,
			strings.Join(s.Env, "\x1f"),
			strings.Join(s.Flags, "\x1f"),
		}, "\x00")
		base := strings.ToLower(s.OutBase)
		var target *bucket
		for _, b := range buckets {
			if b.key == key && !b.bases[base] {
				target = b
				break
			}
		}
		if target == nil {
			idx := len(invs)
			invs = append(invs, goBatchInvocation{
				Index:      idx,
				ModuleRoot: s.ModuleRoot,
				Env:        s.Env,
				Flags:      s.Flags,
			})
			target = &bucket{inv: idx, key: key, bases: map[string]bool{}}
			buckets = append(buckets, target)
		}
		target.bases[base] = true
		invs[target.inv].Pkgs = append(invs[target.inv].Pkgs, s.Pkg)
		outRels[i] = path.Join(".local/lib/yolo-go-batch", strconv.Itoa(target.inv), s.OutBase)
	}
	return invs, outRels
}

// renderMultiGoBatchScript renders a sequence of isolated subshell `go build` invocations
// inside a single build jail, sharing one source tree and one warm GOCACHE.
func renderMultiGoBatchScript(invocations []goBatchInvocation, packCommit string) string {
	var sb strings.Builder
	if packCommit != "" {
		sb.WriteString("export YOLO_PACK_COMMIT=" + shquote.Quote(packCommit) + " && ")
	}
	sb.WriteString(`_yolo_bo="$HOME/.local/lib/yolo-go-batch"`)
	for _, inv := range invocations {
		dirExpr := `"$_yolo_bo/` + strconv.Itoa(inv.Index) + `"`
		sb.WriteString(" && (mkdir -p " + dirExpr + " && ")
		if inv.ModuleRoot != "" && inv.ModuleRoot != "." {
			sb.WriteString("cd " + shquote.Quote(inv.ModuleRoot) + " && ")
		}
		for _, kv := range inv.Env {
			k, v, _ := strings.Cut(kv, "=")
			sb.WriteString(k + "=" + shquote.Quote(v) + " ")
		}
		sb.WriteString("go build")
		for _, f := range batchFlagsWithTrimpath(inv.Flags) {
			sb.WriteString(" " + shquote.Quote(f))
		}
		if inv.SingleFile {
			sb.WriteString(" -o " + dirExpr + "/bin .")
		} else {
			sb.WriteString(" -o " + dirExpr + "/")
			for _, p := range inv.Pkgs {
				sb.WriteString(" " + shquote.Quote(p))
			}
		}
		sb.WriteString(")")
	}
	return sb.String()
}

// batchFlagsWithTrimpath prepends -trimpath unless the author wrote any -trimpath form.
// -trimpath keeps the build cache key independent of the temporary staging directory, so
// fresh fork staging trees reuse the shared host GOCACHE. An explicit -trimpath=false wins.
func batchFlagsWithTrimpath(flags []string) []string {
	for _, f := range flags {
		if f == "-trimpath" || f == "-trimpath=true" || f == "-trimpath=false" {
			return flags
		}
	}
	return append([]string{"-trimpath"}, flags...)
}

// renderBatchGoBuildScript renders the single batched go build line of BGB-D3.
// Every value is passed through shquote.Quote; env values are quoted individually.
func renderBatchGoBuildScript(moduleRoot string, env, flags, pkgs []string, packCommit string) string {
	var sb strings.Builder
	if packCommit != "" {
		sb.WriteString("export YOLO_PACK_COMMIT=" + shquote.Quote(packCommit) + " && ")
	}
	sb.WriteString(`_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && `)
	if moduleRoot != "" && moduleRoot != "." {
		sb.WriteString("cd " + shquote.Quote(moduleRoot) + " && ")
	}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		sb.WriteString(k + "=" + shquote.Quote(v) + " ")
	}
	sb.WriteString("go build")
	for _, f := range batchFlagsWithTrimpath(flags) {
		sb.WriteString(" " + shquote.Quote(f))
	}
	sb.WriteString(` -o "$_yolo_bo/"`)
	for _, p := range pkgs {
		sb.WriteString(" " + shquote.Quote(p))
	}
	return sb.String()
}

// parseGoBuildFailurePackages extracts the `# <import-path>` package headers that
// go build prints before each package's compiler output, in first-seen order.
func parseGoBuildFailurePackages(output string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "# ") {
			continue
		}
		pkg := strings.TrimSpace(line[2:])
		if pkg == "" || strings.ContainsAny(pkg, " \t") || seen[pkg] {
			continue
		}
		seen[pkg] = true
		out = append(out, pkg)
	}
	return out
}

// noFollowStat stats root/rel component by component with Lstat. It reports ok=false
// on any symlink, on a non-directory parent, or on an unexpected error; exists=false
// (with ok=true) when a component is missing.
func noFollowStat(root, rel string) (fi fs.FileInfo, exists bool, ok bool) {
	rel = path.Clean(rel)
	if rel == "." {
		fi, err := os.Lstat(root)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return nil, false, false
		}
		return fi, true, true
	}
	parts := strings.Split(rel, "/")
	cur := root
	for i, p := range parts {
		cur = filepath.Join(cur, p)
		info, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, true
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, false, false
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, false, false
		}
		fi = info
	}
	return fi, true, true
}

// hasGoModBoundary reports whether moduleRoot holds a regular go.mod and no directory
// from moduleRoot down to pkg holds a nested go.mod.
func hasGoModBoundary(srcDir, moduleRoot, pkg string) bool {
	gm, exists, ok := noFollowStat(srcDir, path.Join(moduleRoot, "go.mod"))
	if !ok || !exists || !gm.Mode().IsRegular() {
		return false
	}
	if path.Clean(pkg) == "." {
		return true
	}
	rel := strings.TrimPrefix(path.Clean(pkg), "./")
	dir := path.Clean(moduleRoot)
	for _, seg := range strings.Split(rel, "/") {
		dir = path.Join(dir, seg)
		_, exists, ok := noFollowStat(srcDir, path.Join(dir, "go.mod"))
		if !ok || exists {
			return false
		}
	}
	return true
}

// isMainPackage proves every non-test .go file directly in pkg's directory declares
// package main. Unknown, symlinked, non-regular, unreadable or unparsable input is false.
func isMainPackage(srcDir, moduleRoot, pkg string) bool {
	rel := strings.TrimPrefix(path.Join(moduleRoot, pkg), "./")
	fi, exists, ok := noFollowStat(srcDir, rel)
	if !ok || !exists || !fi.IsDir() {
		return false
	}
	dir := filepath.Join(srcDir, rel)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	files := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		p := filepath.Join(dir, name)
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return false
		}
		file, perr := parser.ParseFile(token.NewFileSet(), p, f, parser.PackageClauseOnly)
		f.Close()
		if perr != nil || file.Name.Name != "main" {
			return false
		}
		files++
	}
	return files > 0
}

// outputTargetExcluded reports an existing directory, a symlink, an unsafe parent, or an
// uncertain inspection at srcDir/rel. A missing destination is a valid new file target.
func outputTargetExcluded(srcDir, rel string) bool {
	fi, exists, ok := noFollowStat(srcDir, rel)
	if !ok {
		return true
	}
	if !exists {
		return false
	}
	return !fi.Mode().IsRegular()
}
