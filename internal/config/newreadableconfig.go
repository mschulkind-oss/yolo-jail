package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const readableConfigFormat = 2

// ConfigReadInput substitutes planned bytes for one explicitly named physical file during a single
// standard config read. The standard reader must still open the path successfully and applies
// its normal scope checks to these bytes. Construct with NewConfigReadInput; the target must be an
// absolute physical path, not a provenance label or an inferred source.
type ConfigReadInput struct {
	target      string
	bytes       []byte
	witness     *editReadWitness
	roleAudit   *[]editTargetReadObservation
	prospective *prospectiveRead
}

// NewConfigReadInput makes an immutable invocation input. Both the physical path and bytes are copied
// into private storage so later caller mutation cannot affect a read.
func NewConfigReadInput(physicalTarget string, data []byte) (ConfigReadInput, error) {
	if !filepath.IsAbs(physicalTarget) {
		return ConfigReadInput{}, fmt.Errorf("read input target must be an absolute physical path: %q", physicalTarget)
	}
	return ConfigReadInput{target: filepath.Clean(physicalTarget), bytes: append([]byte(nil), data...)}, nil
}

func (input ConfigReadInput) clone() *ConfigReadInput {
	return &ConfigReadInput{
		target: input.target, bytes: append([]byte(nil), input.bytes...), witness: input.witness,
		roleAudit: input.roleAudit, prospective: cloneProspectiveRead(input.prospective),
	}
}

// configFormatOf is the format a config file at path is read in, by its extension: the one rule
// loadConfigFile dispatches on, and so also the format of a host file a launch copy names by its
// label (srcOrigin.format), which carries the same extension.
func configFormatOf(path string) configdoc.Format {
	if strings.EqualFold(filepath.Ext(path), ".toml") {
		return configdoc.TOML
	}
	return configdoc.JSONC
}

// loadConfigFile dispatches by the selected filename. Legacy JSONC/JSON reads stay on their
// existing decoder and error path; TOML goes through the shared positioned document contract.
func loadConfigFile(path, label string, strict bool, warn Warn, record bool, scope SchemaScope, at readAt) (*jsonx.OrderedMap, *srcFile, *srcNode, error) {
	if configFormatOf(path) == configdoc.TOML {
		return loadTOMLConfigFile(path, label, strict, warn, record, scope, at)
	}
	return loadJSONCFile(path, label, strict, warn, record, at)
}

func loadTOMLConfigFile(path, label string, strict bool, warn Warn, record bool, scope SchemaScope, at readAt) (*jsonx.OrderedMap, *srcFile, *srcNode, error) {
	if warn == nil {
		warn = defaultWarn
	}
	data, rel, err := at.ws.readWithInput(path, at.input, at.inputUsed, at.role, at.witness, configdoc.TOML)
	if err != nil {
		if os.IsNotExist(err) {
			return jsonx.NewOrderedMap(), nil, nil, nil
		}
		m, parseErr := handleParseFailure(label, err, strict, warn)
		return m, nil, nil, parseErr
	}
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		m, parseErr := handleParseFailure(label, err, strict, warn)
		return m, nil, nil, parseErr
	}
	if err := normalizeTOMLNumbers(doc.Values); err != nil {
		return nil, nil, nil, err
	}
	if err := consumeReadableFormat(doc.Values, label, path); err != nil {
		return nil, nil, nil, err
	}
	forwardCompat := scope == SchemaScopeUserOnly && liveUserConfigFallbackEnabled()
	if err := validateReadableTOMLWithOptions(doc.Values, scope, label, doc.Index, forwardCompat, warn, at.via); err != nil {
		return nil, nil, nil, err
	}
	file := &srcFile{path: path, data: data, format: configdoc.TOML, document: doc,
		contained: rel != "", rel: rel, via: at.via, seq: at.ws.nextSeq(), role: at.role}
	if !record {
		node := readableResetTree(doc.Values, nil)
		respellFormerReadable(doc.Values, node)
		return doc.Values, file, node, nil
	}
	node := fileTree(file, doc.Values)
	if rel == "" && isGeneratedUserScope(path) {
		if origins := generatedOrigins(data); origins != nil {
			node := launchCopyTree(file, doc.Values, origins)
			respellFormerReadable(doc.Values, node)
			return doc.Values, file, node, nil
		}
	}
	markReadableRemovalValues(node, doc.Values, nil)
	respellFormerReadable(doc.Values, node)
	return doc.Values, file, node, nil
}

func loadProspectiveTOMLConfigFile(path, label string, strict bool, warn Warn, record bool, scope SchemaScope, at readAt) (*jsonx.OrderedMap, *srcFile, *srcNode, error) {
	input := at.input
	if input == nil || input.prospective == nil || !input.prospective.decodeCandidate || input.prospective.selected == nil ||
		!sameProspectiveSelection(input.prospective.bound, input.prospective.selected) {
		return nil, nil, nil, fmt.Errorf("prospective TOML config read lacks a selected absence receipt")
	}
	if err := verifyProspectiveSelection(input.prospective.selected); err != nil {
		return nil, nil, nil, err
	}
	if filepath.Clean(path) != input.prospective.selected.logical || at.role != input.prospective.selected.role || at.via != "" {
		return nil, nil, nil, fmt.Errorf("prospective TOML config candidate does not match the selected top-level role")
	}
	data := append([]byte(nil), input.prospective.candidate...)
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		m, parseErr := handleParseFailure(label, err, strict, warn)
		return m, nil, nil, parseErr
	}
	if err := normalizeTOMLNumbers(doc.Values); err != nil {
		return nil, nil, nil, err
	}
	if err := consumeReadableFormat(doc.Values, label, path); err != nil {
		return nil, nil, nil, err
	}
	if err := validateReadableTOML(doc.Values, scope, label, doc.Index, at.via); err != nil {
		return nil, nil, nil, err
	}
	rel := ""
	if at.ws != nil {
		rel, _ = at.ws.rel(path)
	}
	file := &srcFile{path: path, data: data, format: configdoc.TOML, document: doc,
		contained: rel != "", rel: rel, via: at.via, seq: at.ws.nextSeq(), role: at.role}
	if !record {
		node := readableResetTree(doc.Values, nil)
		respellFormerReadable(doc.Values, node)
		return doc.Values, file, node, nil
	}
	node := fileTree(file, doc.Values)
	markReadableRemovalValues(node, doc.Values, nil)
	respellFormerReadable(doc.Values, node)
	return doc.Values, file, node, nil
}

func normalizeTOMLNumbers(value any) error {
	switch current := value.(type) {
	case *jsonx.OrderedMap:
		for _, key := range current.Keys() {
			v, _ := current.Get(key)
			normalized, err := normalizeTOMLNumber(v)
			if err != nil {
				return err
			}
			current.Set(key, normalized)
		}
	case []any:
		for i, v := range current {
			normalized, err := normalizeTOMLNumber(v)
			if err != nil {
				return err
			}
			current[i] = normalized
		}
	}
	return nil
}

func normalizeTOMLNumber(value any) (any, error) {
	switch current := value.(type) {
	case int64:
		normalized, ok := jsonx.IntLiteral(strconv.FormatInt(current, 10))
		if !ok {
			return nil, fmt.Errorf("invalid TOML integer %d", current)
		}
		return normalized, nil
	case *jsonx.OrderedMap, []any:
		if err := normalizeTOMLNumbers(current); err != nil {
			return nil, err
		}
		return current, nil
	default:
		return value, nil
	}
}

func consumeReadableFormat(values *jsonx.OrderedMap, label, path string) error {
	visibleLabel := termsafe.Visible(label)
	version, present := values.Get("format")
	if !present {
		return nil
	}
	n, ok := jsonx.AsInt(version)
	if !ok {
		return configErr("%s: the first line must be format = 2 (got %s)", visibleLabel, reprAny(version))
	}
	if n > readableConfigFormat {
		return configErr("%s is written for a newer yolo (format %d), and this yolo reads format 2. Upgrade with `yolo update`. Nothing was started.", visibleLabel, n)
	}
	if n != readableConfigFormat {
		backup := termsafe.Visible(shquote.Join([]string{"cp", "-p", path, path + ".backup"}))
		return configErr("%s: TOML config files must say `format = 2`, and this one says format %d. Changing the number does not convert the file.\nIf the file holds old JSONC content, rename it back to its .jsonc name and run:\n    yolo config migrate\nOtherwise, back it up with:\n    %s\nThen rewrite the file by hand. `yolo config-ref` lists every key.", visibleLabel, n, backup)
	}
	values.Delete("format")
	return nil
}

// readableSiblingCollisionError is the refusal for a TOML config beside a legacy one in the same
// place (RC-D19: formats are never merged). It names the files and the easiest safe step, each
// command alone on its own line (the happy-path principle). The common case, a legacy file that
// came back after `yolo config migrate` converted it (a dotfiles or link manager re-created a
// link migrate moved aside), is said as exactly that, with its one removal (RC-D70).
func readableSiblingCollisionError(files []string) error {
	// The one collision yolo makes itself: a migration stopped between placing a converted file
	// and moving its original aside. Finishing it is the step, never choosing by hand.
	for _, file := range files {
		if j := interruptedMigrationBeside(file); j != "" {
			return configErr("config siblings %s exist. %s", strings.Join(files, ", "), InterruptedMigrationRefusal(j))
		}
	}
	absolute := make([]string, len(files))
	for i, file := range files {
		if fullPath, err := filepath.Abs(file); err == nil {
			file = fullPath
		}
		absolute[i] = file
	}
	files = absolute
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = filepath.Base(file)
	}
	var fact string
	var lines []string
	if kept, ok := cameBackAfterMigration(files[1]); ok && len(files) == 2 && strings.HasSuffix(files[0], ".toml") {
		legacy := files[1]
		fact = legacy + " came back after you migrated to " + names[0] + ": it is the same file yolo config migrate kept as " + kept +
			", and yolo reads only one config format"
		lines = []string{names[0] + " is your config now. Remove the old name:", "    rm " + shquote.Quote(legacy)}
		if target, err := os.Readlink(legacy); err == nil {
			lines = append(lines, names[1]+" is a symbolic link to "+target+"; rm removes only the link, and "+target+" is untouched. "+
				"Something re-created the link after the migration (a dotfiles or link manager, for example); "+
				"stop it restoring "+names[1]+", or the link will come back.")
		} else {
			lines = append(lines, "Its contents are kept in "+kept+".")
		}
	} else {
		fact = filepath.Dir(files[0]) + " has both " + joinNames(names) + ", and yolo reads only one config format"
		lines = []string{"Move aside the files you do not want to keep (mv -n never replaces an existing file)."}
		for i, keep := range names {
			lines = append(lines, "To keep "+keep+":")
			for j, other := range files {
				if i != j {
					lines = append(lines, "    mv -n "+shquote.Quote(other)+" "+shquote.Quote(freeBackupName(other)))
				}
			}
		}
		for i, file := range files {
			if target, err := os.Readlink(file); err == nil {
				lines = append(lines, names[i]+" is a symbolic link to "+target+"; moving it leaves "+target+" untouched.")
			}
		}
	}
	step := strings.Join(lines, "\n")
	return &ConfigError{Msg: fact + ".\n" + step + "\nThen rerun the command.", Fact: fact, Step: step}
}

// cameBackAfterMigration is whether legacy is the same file `yolo config migrate` already
// converted and kept as <name>.pre-migrate beside it or under <workspace>/.yolo/pre-migrate/:
// both links with the same text, both resolving to the same file, or the same bytes.
func cameBackAfterMigration(legacy string) (string, bool) {
	beside := legacy + ".pre-migrate"
	if matchesBackup(legacy, beside) {
		return filepath.Base(beside), true
	}
	dir := filepath.Dir(legacy)
	for {
		rel, err := filepath.Rel(dir, legacy)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			candidate := filepath.Join(dir, ".yolo", "pre-migrate", rel+".pre-migrate")
			if matchesBackup(legacy, candidate) {
				return filepath.Join(".yolo", "pre-migrate", rel+".pre-migrate"), true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

func matchesBackup(legacy, kept string) bool {
	if _, err := os.Lstat(kept); err != nil {
		return false
	}
	a, aErr := os.Readlink(legacy)
	b, bErr := os.Readlink(kept)
	if aErr == nil && bErr == nil && a == b {
		return true
	}
	ra, aErr := filepath.EvalSymlinks(legacy)
	rb, bErr := filepath.EvalSymlinks(kept)
	if aErr == nil && bErr == nil && ra == rb {
		return true
	}
	da, aErr := os.ReadFile(legacy)
	db, bErr := os.ReadFile(kept)
	return aErr == nil && bErr == nil && bytes.Equal(da, db)
}

// freeBackupName is path.backup, or path.backup-<n> for the first n from 2 whose name is free,
// so the step offered never meets a backup already there.
func freeBackupName(path string) string {
	candidate := path + ".backup"
	for n := 2; ; n++ {
		if _, err := os.Lstat(candidate); err != nil {
			return candidate
		}
		candidate = fmt.Sprintf("%s.backup-%d", path, n)
	}
}

func joinNames(names []string) string {
	if len(names) <= 2 {
		return strings.Join(names, " and ")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// SiblingCollisionError is the refusal for config files of both formats in one place, for a
// reader outside this package (`yolo config migrate`'s discovery) to say it the same way.
func SiblingCollisionError(files []string) error { return readableSiblingCollisionError(files) }

// UserConfigFile is the user config file the format-aware reader reads: `config.toml`, else
// the legacy `config.jsonc` or `config.json`, and `config.toml` when none exists (the file a
// first write creates). toml says whether it is the TOML file. paths.UserConfigPath knows only
// the legacy names, so a reporter naming the user config uses this. On a TOML-beside-legacy
// collision, which the reader refuses, it answers the TOML file.
func UserConfigFile() (path string, toml bool) {
	legacy := paths.UserConfigPath()
	p, _, isTOML, err := resolveUserConfigPath(legacy)
	if err != nil {
		return filepath.Join(filepath.Dir(legacy), paths.UserConfigTOMLName), true
	}
	return p, isTOML
}

func resolveUserConfigPath(legacyPath string) (path, label string, toml bool, err error) {
	dir := filepath.Dir(legacyPath)
	candidates := []string{paths.UserConfigTOMLName, paths.UserConfigLegacyJSONCName, paths.UserConfigLegacyJSONName}
	var found []string
	for _, candidate := range candidates {
		p := filepath.Join(dir, candidate)
		if !configNamePresent(p) {
			continue
		}
		if refusal := configNameRefusal(p, ""); refusal != nil {
			return "", "", false, refusal
		}
		found = append(found, candidate)
	}
	if len(found) > 1 && found[0] == paths.UserConfigTOMLName {
		conflicts := make([]string, len(found))
		for i, name := range found {
			conflicts[i] = filepath.Join(dir, name)
		}
		return "", "", false, readableSiblingCollisionError(conflicts)
	}
	name := paths.UserConfigTOMLName
	if len(found) > 0 {
		name = found[0]
	}
	return filepath.Join(dir, name), filepath.Join(dir, name), name == paths.UserConfigTOMLName, nil
}

func loadUserConfigFragmentsWithInputUse(base *jsonx.OrderedMap, baseNode *srcNode, dir string, strict bool, warn Warn, seen map[string]struct{}, record bool, input *ConfigReadInput, inputUsed *bool) (*jsonx.OrderedMap, *srcNode, error) {
	fragmentDir := filepath.Join(dir, "config.d")
	entries, err := os.ReadDir(fragmentDir)
	if err != nil {
		if os.IsNotExist(err) {
			if base == nil {
				base = jsonx.NewOrderedMap()
			}
			return base, baseNode, nil
		}
		_, parseErr := handleParseFailure(fragmentDir, err, strict, warn)
		if parseErr != nil {
			return nil, nil, parseErr
		}
		if base == nil {
			base = jsonx.NewOrderedMap()
		}
		return base, baseNode, nil
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".toml") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	merged := base
	if merged == nil {
		merged = jsonx.NewOrderedMap()
	}
	mergedNode := baseNode
	for _, name := range names {
		path := filepath.Join(fragmentDir, name)
		// A fragment that is a link that cannot be followed is refused, never skipped (RC-D59);
		// a directory named *.toml is still not a fragment.
		switch kind, target, reason := configNameState(path); kind {
		case nameDangling, nameLoop, nameUnreadable:
			return nil, nil, configNameError(path, "config.d/"+name, kind, target, reason)
		}
		info, statErr := os.Stat(path) // Follow conventional symlinked fragments.
		if statErr != nil {
			_, parseErr := handleParseFailure(path, statErr, strict, warn)
			if parseErr != nil {
				return nil, nil, parseErr
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		fragment, node, loadErr := loadWithIncludesScope(path, path, strict, warn, seen, record, SchemaScopeUserOnly, readAt{input: input, inputUsed: inputUsed, role: editRoleUser, witness: currentEditWitness(input)})
		if loadErr != nil {
			return nil, nil, loadErr
		}
		merged, mergedNode = mergeReadableConfig(merged, fragment, mergedNode, node, nil)
	}
	return merged, mergedNode, nil
}

func mergeUserConfigFragmentsWithInputUse(base *jsonx.OrderedMap, baseNode *srcNode, dir string, strict bool, warn Warn, seen map[string]struct{}, record bool, input *ConfigReadInput, inputUsed *bool) (*jsonx.OrderedMap, *srcNode, error) {
	fragments, fragmentNode, err := loadUserConfigFragmentsWithInputUse(base, baseNode, dir, strict, warn, seen, record, input, inputUsed)
	if err != nil {
		return nil, nil, err
	}
	return fragments, fragmentNode, nil
}
