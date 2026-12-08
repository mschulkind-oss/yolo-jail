package config

// Architecture and invariants: docs/reference/toml-scoped-pack-imports/README.md

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

func validateScopedPackEntry(entry PackEntry) error {
	if entry.Subdir != "" {
		if err := packsrc.ScopedPath(entry.Subdir, false); err != nil {
			return err
		}
	}
	if entry.Skills != nil {
		if err := entry.Skills.Validate(); err != nil {
			return fmt.Errorf("%s: %w", entry.ConfigOrigin, err)
		}
	}
	if entry.Embedded() && (entry.Subdir != "" || entry.Skills != nil && entry.Skills.Dir != "") {
		return fmt.Errorf("shipped packs allow typed selectors only; remove subdir and skills.dir")
	}
	if entry.Implicit && (entry.Subdir != "" || entry.Skills != nil) {
		return fmt.Errorf("the conventional local pack cannot be scoped; select a local/name pack explicitly")
	}
	if entry.Skills != nil && (len(entry.Only) > 0 || len(entry.Exclude) > 0) {
		return fmt.Errorf("modern selection cannot use legacy file filters; remove only/exclude")
	}
	return nil
}

type packRootKind int

const (
	rootMissing packRootKind = iota
	rootSymlink
	rootFile
	rootUnreadable
)

// packRootError is a git pack's subdir or skills.dir that the staged copy cannot honor: a component of it is
// missing (the copy that was staged predates the directory), is a link or a file (a git root is confined to
// real directories), or cannot be read. withCopy names the copy and the next step; the one caller that knows
// which copy was staged adds them.
type packRootError struct {
	rel, component string
	kind           packRootKind
	cause          error
	copy, fix      string
}

func (e *packRootError) Error() string {
	in := e.copy
	if in == "" {
		in = "the copy staged"
	}
	var what string
	switch e.kind {
	case rootMissing:
		what = fmt.Sprintf("%s has no directory %q (needed by %q)", in, e.component, e.rel)
	case rootSymlink:
		what = fmt.Sprintf("%q in %s is a symlink, not a real directory (needed by %q)", e.component, in, e.rel)
	case rootFile:
		what = fmt.Sprintf("%q in %s is a file, not a directory (needed by %q)", e.component, in, e.rel)
	default:
		what = fmt.Sprintf("%q in %s cannot be read (%v; needed by %q)", e.component, in, e.cause, e.rel)
	}
	fix := e.fix
	if fix == "" {
		fix = "repair subdir/skills.dir"
	}
	return "git root: " + what + " — " + fix
}

// withCopy names the staged copy and the fix on a packRootError; any other error passes through.
func withCopy(err error, copy, fix string) error {
	var pe *packRootError
	if errors.As(err, &pe) {
		c := *pe
		c.copy, c.fix = copy, fix
		return &c
	}
	return err
}

// confinedPackRoot resolves modern roots before whole-pack checks/discovery.
func confinedPackRoot(base, rel string, local bool) (string, error) {
	if rel == "" || rel == "." {
		return base, nil
	}
	root := filepath.Join(base, filepath.FromSlash(rel))
	if local {
		physicalBase, err := filepath.EvalSymlinks(base)
		if err != nil {
			return "", err
		}
		physical, err := filepath.EvalSymlinks(root)
		if err != nil {
			return "", err
		}
		inside, err := filepath.Rel(physicalBase, physical)
		if err != nil || !filepath.IsLocal(inside) {
			return "", fmt.Errorf("root %q escapes source root %s; choose a directory inside the source", rel, base)
		}
		info, err := os.Stat(physical)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("root %q is not a directory; repair subdir/skills.dir", rel)
		}
		return physical, nil
	}
	current := base
	for _, component := range strings.Split(rel, "/") {
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", &packRootError{rel: rel, component: component, kind: rootMissing}
		case err != nil:
			return "", &packRootError{rel: rel, component: component, kind: rootUnreadable, cause: err}
		case info.Mode()&os.ModeSymlink != 0:
			return "", &packRootError{rel: rel, component: component, kind: rootSymlink}
		case !info.IsDir():
			return "", &packRootError{rel: rel, component: component, kind: rootFile}
		}
	}
	return root, nil
}

func projectPackSkills(entry PackEntry, spec ResolvePackSpec, root, commit string, source fs.FS) (ResolvedPack, error) {
	name := entry.Name
	if entry.EmbeddedName != "" {
		name = entry.EmbeddedName
	}
	original := &packload.Pack{Name: name, Root: root, Official: entry.Embedded(), Local: entry.IsLocal()}
	if entry.Skills.Dir == "" {
		p, problems, err := packload.ReadSkillsProjectionSource(source, root, name)
		if err != nil {
			return ResolvedPack{}, err
		}
		if len(problems) != 0 {
			return ResolvedPack{}, fmt.Errorf("%s: invalid typed declaration: %s; repair the pack manifest", entry.ConfigOrigin, strings.Join(problems, "; "))
		}
		original = p
		original.Official, original.Local = entry.Embedded(), entry.IsLocal()
	}
	rootName := path.Base(entry.Name)
	if entry.Subdir != "" {
		rootName = path.Base(entry.Subdir)
	}
	p, err := packload.ProjectSkills(original, source, packload.SkillProjectionSpec{Selection: *entry.Skills, Subdir: entry.Subdir, Origin: entry.ConfigOrigin, ImportIdentity: entry.ImportIdentity(), Source: entry.Source, Commit: commit, RootName: rootName, Namespace: entry.Namespace, NamespaceOwner: entry.NamespaceOwner})
	if err != nil {
		if commit != "" {
			return ResolvedPack{}, fmt.Errorf("scoped source resolved to commit %s: %w; edit the selectors or select a known-good ref with yolo config set", commit, err)
		}
		return ResolvedPack{}, err
	}
	for _, row := range p.Projection.Rows {
		if row.Sourced || entry.Embedded() {
			continue
		}
		if _, err := confinedPackRoot(root, row.Path, entry.IsLocal()); err != nil {
			return ResolvedPack{}, err
		}
	}
	p.Namespace, p.NamespaceOwner, p.Landing = entry.Namespace, entry.NamespaceOwner, entry.Landing
	p.ImportIdentity = entry.ImportIdentity()
	p.KeepNamesStep, p.AcceptNamesStep, p.BareStep, p.NamespaceStep = entry.KeepNamesStep, entry.AcceptNamesStep, entry.BareStep, entry.NamespaceStep
	if spec.Dest != "" {
		if err := materializeProjectedCarrier(p, entry, spec.Dest); err != nil {
			return ResolvedPack{}, err
		}
		finalRoot := spec.Dest + "-" + p.Projection.Digest[:12]
		if err := os.Rename(spec.Dest, finalRoot); err != nil {
			return ResolvedPack{}, err
		}
		p.Root = finalRoot
		if p.Projection.CopiedContentDigest != "" {
			if err := packload.BindProjectedLocalCarrier(p, filepath.Join(finalRoot, packload.ScopedCarrierDir)); err != nil {
				return ResolvedPack{}, err
			}
		}
	}
	return ResolvedPack{Pack: p}, nil
}

// stagedCopy names the copy a git pack was staged from and the next step when its subdir or skills.dir is not
// in that copy: the `local` clone's working tree (update the clone), origin's commit (repair the config or
// pick a ref that has it), else nothing (the generic wording).
func stagedCopy(entry PackEntry, out *ResolvedPack, commit string) (copy, fix string) {
	switch {
	case out.WorkingTree != nil && entry.Local != "":
		ref := "<ref>"
		if a, err := packsrc.Parse(entry.Source); err == nil && a.Ref != "" {
			ref = strings.TrimPrefix(a.Ref, "refs/heads/")
		}
		return "the clone's working tree at " + entry.Local,
			"update the clone with git -C " + entry.Local + " pull, or reset it to origin with git -C " +
				entry.Local + " fetch && git -C " + entry.Local + " reset --hard origin/" + ref
	case commit != "":
		return "origin's copy at commit " + commit[:min(len(commit), 12)],
			"repair subdir/skills.dir, or select a ref that has the directory with yolo config set"
	}
	return "", ""
}
