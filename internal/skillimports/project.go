package skillimports

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	maxImportSkillBytes   = 32 << 20
	maxImportSkillEntries = 4096
	maxTreeListingBytes   = 8 << 20
	maxLinkTargetBytes    = 4096
)

// ProjectedSkill is one selected immediate-child skill materialized from immutable Git objects.
// Root is that skill's own directory, deliberately forming the confinement root for its links.
type ProjectedSkill struct {
	Handle string
	Name   string
	Root   string
}

// Projection is a temporary, read-only input to the confined workspace-skill staging path.
type Projection struct {
	Root    string
	Skills  []ProjectedSkill
	Missing []string
	Refused []ProjectionRefusal
}

// ProjectionBudget shares the bounded object-to-filesystem projection across imports in one
// launch. Its counters are private so callers can pass one budget without changing its policy.
type ProjectionBudget struct {
	bytes   int64
	entries int
}

// Inspection is the host-only, read-only summary used by `yolo skills list`.
type Inspection struct {
	CurrentAccess string
	Allowed       bool
	Resolution    Resolution
	HasResolution bool
	CommitStored  bool
	Skills        []string
	Refused       []ProjectionRefusal
	Unimported    []string
}

// Inspect reports what a valid current record would project without creating scratch files,
// changing records, or contacting a remote.
func (s *Store) Inspect(entry config.SkillImport, authority Authority) (Inspection, error) {
	return s.InspectWithBudget(entry, authority, &ProjectionBudget{})
}

// InspectWithBudget inventories the same shared import budget as a launch without staging.
func (s *Store) InspectWithBudget(entry config.SkillImport, authority Authority, budget *ProjectionBudget) (Inspection, error) {
	return s.inspectWith(entry, authority, budget, nil)
}

// InspectSelected is InspectWithBudget for a launch's own selection: the record and the access
// decision come from that selection, so the store is not asked again.
func (s *Store) InspectSelected(entry config.SkillImport, sel LaunchSelection, budget *ProjectionBudget) (Inspection, error) {
	return s.inspectWith(entry, Authority{}, budget, &sel)
}

func (s *Store) inspectWith(entry config.SkillImport, authority Authority, budget *ProjectionBudget, sel *LaunchSelection) (Inspection, error) {
	if budget == nil {
		budget = &ProjectionBudget{}
	}
	var out Inspection
	if err := validateEntry(entry); err != nil {
		return out, err
	}
	if !validProjectionPath(entry.Path) {
		return out, errors.New("the configured skill path is invalid")
	}
	if _, err := gitbroker.TrustedImportGit(s.workspace); err != nil {
		return out, err
	}
	access, allowed, err := s.decideAccess(entry, authority, sel)
	if err != nil {
		return out, err
	}
	out.CurrentAccess, out.Allowed = access, allowed
	record, ok := s.selectedRecord(entry, sel)
	if !ok {
		return out, nil
	}
	out.Resolution, out.HasResolution = record, true
	out.CommitStored = s.HasCommit(record.Commit)
	if !allowed || !out.CommitStored || !cacheAccessAllows(record.AccessClass, access) {
		return out, nil
	}
	refusalPath := "skill_imports." + entry.Handle + "/" + entry.Path
	treeID, err := s.gitOutput("rev-parse", "--verify", record.Commit+":"+entry.Path)
	if err != nil || !validObjectID(strings.TrimSpace(treeID)) {
		out.Refused = append(out.Refused, ProjectionRefusal{Path: refusalPath, Reason: "the configured path is absent or is not a Git tree"})
		return out, nil
	}
	listing, err := s.gitLimited(maxTreeListingBytes, "ls-tree", "-z", strings.TrimSpace(treeID))
	if err != nil {
		out.Refused = append(out.Refused, ProjectionRefusal{Path: refusalPath, Reason: "the selected Git tree could not be read safely within the projection bound"})
		return out, nil
	}
	directories, _, err := immediateSkillTrees(listing)
	if err != nil {
		out.Refused = append(out.Refused, ProjectionRefusal{Path: refusalPath, Reason: "the selected Git tree contains malformed entries"})
		return out, nil
	}
	entries := map[string]bool{}
	for _, raw := range bytes.Split(listing, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		item, ok := parseTreeEntry(string(raw))
		if !ok {
			return out, nil
		}
		entries[safeProjectionName(item.name)] = true
	}
	selected := map[string]bool{}
	if entry.OnlySet {
		for _, name := range entry.Only {
			if _, ok := directories[name]; ok {
				selected[name] = true
			}
		}
	} else {
		for name := range directories {
			selected[name] = true
		}
	}
	names := make([]string, 0, len(selected))
	for name := range selected {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := s.materializeSkill(directories[name], "", budget); err != nil {
			out.Refused = append(out.Refused, ProjectionRefusal{Path: "skill_imports." + entry.Handle + "/" + name, Reason: projectionReason(err)})
			delete(selected, name)
			continue
		}
		out.Skills = append(out.Skills, name)
	}
	sort.Strings(out.Skills)
	for name := range entries {
		if !selected[name] {
			out.Unimported = append(out.Unimported, name)
		}
	}
	sort.Strings(out.Unimported)
	return out, nil
}

// ProjectionRefusal is a fixed reason and safe source label suitable for a launch disclosure.
type ProjectionRefusal struct {
	Path   string
	Reason string
}

// Close removes this call's private projection scratch tree.
func (p *Projection) Close() {
	if p != nil && p.Root != "" {
		_ = os.RemoveAll(p.Root)
		p.Root = ""
	}
}

// Project reads only the selected commit's configured skill directory from the existing bare
// object store. It never fetches, checks out, interprets pack metadata or mutates the resolution
// record. Current authority is checked before any stored object is used.
func (s *Store) Project(entry config.SkillImport, authority Authority) (*Projection, error) {
	return s.ProjectWithBudget(entry, authority, &ProjectionBudget{})
}

// ProjectWithBudget is Project with one caller-owned budget shared across the other workspace
// imports projected during this launch.
func (s *Store) ProjectWithBudget(entry config.SkillImport, authority Authority, budget *ProjectionBudget) (*Projection, error) {
	return s.projectWith(entry, authority, budget, nil)
}

// ProjectSelected is ProjectWithBudget for a launch's own selection: it projects the record that
// selection resolved under the access decision it made, and never asks the store again.
func (s *Store) ProjectSelected(entry config.SkillImport, sel LaunchSelection, budget *ProjectionBudget) (*Projection, error) {
	return s.projectWith(entry, Authority{}, budget, &sel)
}

func (s *Store) projectWith(entry config.SkillImport, authority Authority, budget *ProjectionBudget, sel *LaunchSelection) (*Projection, error) {
	projection := &Projection{}
	if budget == nil {
		budget = &ProjectionBudget{}
	}
	if !validProjectionPath(entry.Path) {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle, Reason: "the configured skill path is invalid",
		})
		return projection, nil
	}
	access, allowed, err := s.decideAccess(entry, authority, sel)
	if err != nil || !allowed {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle, Reason: "the current Git broker decision does not allow this import",
		})
		return projection, nil
	}
	if _, err := gitbroker.TrustedImportGit(s.workspace); err != nil {
		projection.Refused = append(projection.Refused, ProjectionRefusal{Path: "skill_imports." + entry.Handle, Reason: err.Error()})
		return projection, nil
	}
	record, ok := s.selectedRecord(entry, sel)
	if !ok || !s.HasCommit(record.Commit) {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle, Reason: "no valid resolution and stored commit are available",
		})
		return projection, nil
	}
	if !cacheAccessAllows(record.AccessClass, access) {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle, Reason: "the stored commit was obtained with a higher access class than is currently allowed",
		})
		return projection, nil
	}
	if err := os.MkdirAll(paths.GlobalStorage(), 0o700); err != nil {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle, Reason: "host projection storage is unavailable",
		})
		return projection, nil
	}
	root, err := os.MkdirTemp(paths.GlobalStorage(), "skill-import-projection-")
	if err != nil {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle, Reason: "host projection storage is unavailable",
		})
		return projection, nil
	}
	projection.Root = root
	pathTree, err := s.gitOutput("rev-parse", "--verify", record.Commit+":"+entry.Path)
	if err != nil {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle + "/" + entry.Path, Reason: "the configured path is absent or is not a Git tree",
		})
		return projection, nil
	}
	pathTree = strings.TrimSpace(pathTree)
	if !validObjectID(pathTree) {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle + "/" + entry.Path, Reason: "the configured path is not a Git tree",
		})
		return projection, nil
	}
	listing, err := s.gitLimited(maxTreeListingBytes, "ls-tree", "-z", pathTree)
	if err != nil {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle + "/" + entry.Path, Reason: "the selected Git tree could not be read safely",
		})
		return projection, nil
	}
	directories, invalidNames, err := immediateSkillTrees(listing)
	if err != nil {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path: "skill_imports." + entry.Handle + "/" + entry.Path, Reason: "the selected Git tree contains malformed entries",
		})
		return projection, nil
	}
	for _, name := range invalidNames {
		projection.Refused = append(projection.Refused, ProjectionRefusal{
			Path:   "skill_imports." + entry.Handle + "/" + entry.Path + "/" + name,
			Reason: "the Git tree has an invalid skill directory name",
		})
	}
	selected := make([]string, 0, len(directories))
	if entry.OnlySet {
		for _, name := range entry.Only {
			if _, ok := directories[name]; !ok {
				projection.Missing = append(projection.Missing, name)
				continue
			}
			selected = append(selected, name)
		}
	} else {
		for name := range directories {
			selected = append(selected, name)
		}
	}
	sort.Strings(selected)
	for _, name := range selected {
		skillRoot := filepath.Join(root, name)
		if err := os.Mkdir(skillRoot, 0o700); err != nil {
			projection.Refused = append(projection.Refused, ProjectionRefusal{
				Path: "skill_imports." + entry.Handle + "/" + name, Reason: "the selected skill could not be projected safely",
			})
			continue
		}
		err := s.materializeSkill(directories[name], skillRoot, budget)
		if err != nil {
			_ = os.RemoveAll(skillRoot)
			projection.Refused = append(projection.Refused, ProjectionRefusal{
				Path: "skill_imports." + entry.Handle + "/" + name, Reason: projectionReason(err),
			})
			continue
		}
		projection.Skills = append(projection.Skills, ProjectedSkill{Handle: entry.Handle, Name: name, Root: skillRoot})
	}
	sort.Strings(projection.Missing)
	return projection, nil
}

type treeEntry struct {
	mode     string
	typeName string
	object   string
	name     string
}

func immediateSkillTrees(listing []byte) (map[string]string, []string, error) {
	directories := map[string]string{}
	var invalid []string
	for _, raw := range bytes.Split(listing, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		entry, ok := parseTreeEntry(string(raw))
		if !ok {
			return nil, nil, errors.New("malformed tree entry")
		}
		if entry.mode != "040000" || entry.typeName != "tree" {
			continue
		}
		if !validProjectionName(entry.name) {
			invalid = append(invalid, safeProjectionName(entry.name))
			continue
		}
		directories[entry.name] = entry.object
	}
	sort.Strings(invalid)
	return directories, invalid, nil
}

func parseTreeEntry(raw string) (treeEntry, bool) {
	meta, name, ok := strings.Cut(raw, "\t")
	if !ok {
		return treeEntry{}, false
	}
	fields := strings.Split(meta, " ")
	if len(fields) != 3 || !validObjectID(fields[2]) || name == "" {
		return treeEntry{}, false
	}
	return treeEntry{mode: fields[0], typeName: fields[1], object: fields[2], name: name}, true
}

// materializeSkill is also the read-only object validator: an empty root inventories the
// same marker, modes, links and bounds without creating files or reading regular blob bodies.
// Budget counters monotonically charge attempted work, including discarded partial skills.
func (s *Store) materializeSkill(treeID, root string, budget *ProjectionBudget) error {
	listing, err := s.gitLimited(maxTreeListingBytes, "ls-tree", "-r", "-z", treeID)
	if err != nil {
		return errors.New("tree listing is unreadable or exceeds the projection bound")
	}
	var entries []treeEntry
	directories := map[string]bool{"": true}
	objects := map[string]treeEntry{}
	if budget.entries >= maxImportSkillEntries {
		return errors.New("skill exceeds the projection entry bound")
	}
	budget.entries++
	for _, raw := range bytes.Split(listing, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		if budget.entries >= maxImportSkillEntries {
			return errors.New("skill exceeds the projection entry bound")
		}
		budget.entries++
		entry, ok := parseTreeEntry(string(raw))
		if !ok || !validTreePath(entry.name) {
			return errors.New("tree contains an invalid path entry")
		}
		if entry.mode == "160000" || entry.typeName == "commit" {
			return errors.New("skill contains a submodule entry")
		}
		if entry.typeName != "blob" || (entry.mode != "100644" && entry.mode != "100755" && entry.mode != "120000") {
			return errors.New("skill contains an unsupported Git object mode")
		}
		entries = append(entries, entry)
		objects[entry.name] = entry
		components := strings.Split(entry.name, "/")
		for i := 1; i < len(components); i++ {
			dir := strings.Join(components[:i], "/")
			if !directories[dir] {
				if budget.entries >= maxImportSkillEntries {
					return errors.New("skill exceeds the projection entry bound")
				}
				budget.entries++
				directories[dir] = true
			}
		}
	}
	if _, ok := objects["SKILL.md"]; !ok {
		return errors.New("skill has no confined SKILL.md marker")
	}
	links := map[string]string{}
	for _, entry := range entries {
		sizeOutput, err := s.gitOutput("cat-file", "-s", entry.object)
		if err != nil {
			return errors.New("skill blob could not be read")
		}
		size, err := strconv.ParseInt(strings.TrimSpace(sizeOutput), 10, 64)
		if err != nil || size < 0 {
			return errors.New("skill blob has an invalid size")
		}
		if size > int64(maxImportSkillBytes)-budget.bytes || (entry.mode == "120000" && size > maxLinkTargetBytes) {
			return errors.New("skill exceeds the projection byte or link bound")
		}
		budget.bytes += size // charge before reading/writing; refusal never refunds attempted work
		if root == "" && entry.mode != "120000" {
			continue
		}
		data, err := s.gitLimited(int(size)+1, "cat-file", "blob", entry.object)
		if err != nil || int64(len(data)) != size {
			return errors.New("skill blob could not be read within its declared size")
		}
		if entry.mode == "120000" {
			if bytes.IndexByte(data, 0) >= 0 {
				return errors.New("skill symlink target contains a NUL byte")
			}
			links[entry.name] = string(data)
			continue
		}
		name := filepath.Join(root, filepath.FromSlash(entry.name))
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return errors.New("skill directory could not be created")
		}
		mode := os.FileMode(0644)
		if entry.mode == "100755" {
			mode = 0755
		}
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, mode)
		if err != nil {
			return errors.New("skill file could not be created safely")
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			return errors.New("skill file could not be written safely")
		}
	}
	for name := range links {
		if _, err := confinedObjectPath(name, objects, directories, links); err != nil {
			return err
		}
	}
	marker, err := confinedObjectPath("SKILL.md", objects, directories, links)
	if err != nil {
		return errors.New("skill has no confined SKILL.md marker")
	}
	if _, ok := objects[marker]; !ok {
		return errors.New("skill has no regular SKILL.md marker")
	}
	if root != "" {
		for name, target := range links {
			full := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				return errors.New("skill symlink parent could not be created")
			}
			if err := os.Symlink(target, full); err != nil {
				return errors.New("skill symlink could not be created safely")
			}
		}
	}
	return nil
}

// Resolve Git-object links component by component, before creating filesystem links. A link
// may stay inside this skill only; sibling skills, absolute targets and cycles are refused.
func confinedObjectPath(name string, objects map[string]treeEntry, dirs map[string]bool, links map[string]string) (string, error) {
	pending := strings.Split(name, "/")
	var resolved []string
	hops := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if len(resolved) == 0 {
				return "", errors.New("skill symlink escapes its skill directory")
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		current := strings.Join(append(append([]string(nil), resolved...), part), "/")
		if target, ok := links[current]; ok {
			hops++
			if hops > 40 {
				return "", errors.New("skill contains a symlink cycle")
			}
			if strings.HasPrefix(target, "/") || strings.Contains(target, "\\") {
				return "", errors.New("skill symlink escapes its skill directory")
			}
			pending = append(strings.Split(target, "/"), pending...)
			continue
		}
		if !dirs[current] {
			if _, ok := objects[current]; !ok || len(pending) > 0 {
				return "", errors.New("skill symlink target is absent or not a directory")
			}
		}
		resolved = append(resolved, part)
	}
	return strings.Join(resolved, "/"), nil
}

func validProjectionPath(value string) bool {
	if value == "" || value == "." || strings.HasPrefix(value, "/") || strings.Contains(value, `\\`) || path.Clean(value) != value {
		return false
	}
	for _, component := range strings.Split(value, "/") {
		if component == ".." || component == ".git" {
			return false
		}
	}
	return true
}

func validTreePath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	for _, component := range strings.Split(name, "/") {
		if component == "" || component == "." || component == ".." || component == ".git" {
			return false
		}
	}
	return len(name) <= 512
}

func validProjectionName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\\`)
}

func safeProjectionName(name string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
}

func projectionReason(err error) string {
	if err == nil {
		return "the selected skill could not be projected safely"
	}
	return err.Error()
}

func (s *Store) gitOutput(args ...string) (string, error) {
	data, err := s.gitLimited(1<<20, args...)
	return string(data), err
}

func (s *Store) gitLimited(maxBytes int, args ...string) ([]byte, error) {
	if maxBytes < 0 {
		return nil, errors.New("invalid Git output bound")
	}
	git, err := gitbroker.TrustedImportGit(s.workspace)
	if err != nil {
		return nil, err
	}
	fullArgs := append([]string{"--git-dir", s.ObjectDirectory()}, args...)
	cmd := exec.Command(git, fullArgs...)
	cmd.Env = isolatedGitEnv()
	cmd.Dir = s.directory
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, int64(maxBytes)+1))
	if len(data) > maxBytes {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if len(data) > maxBytes {
		return nil, errors.New("git output exceeds the projection bound")
	}
	if waitErr != nil {
		return nil, fmt.Errorf("git %v: %w: %s", args, waitErr, strings.TrimSpace(stderr.String()))
	}
	return data, nil
}

// decideAccess is the access decision an inspection or projection acts on: the launch's own
// decision when it was handed one, otherwise a fresh decision.
func (s *Store) decideAccess(entry config.SkillImport, authority Authority, sel *LaunchSelection) (string, bool, error) {
	if sel != nil {
		return sel.Access, sel.Allowed, nil
	}
	return gitbroker.DecideImportAccessForWorkspace(s.importAccessRequest(entry.Git, authority))
}

// selectedRecord is the record an inspection or projection reads: the launch's selected record
// when it was handed one (none when that resolution failed), otherwise the stored record.
func (s *Store) selectedRecord(entry config.SkillImport, sel *LaunchSelection) (Resolution, bool) {
	if sel != nil {
		return sel.Resolution, sel.Err == nil && sel.Resolution.Commit != ""
	}
	return s.Resolution(entry.Handle, entry)
}
