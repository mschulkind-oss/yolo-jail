package config

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

type explicitRawScope struct {
	value *jsonx.OrderedMap
	scope SchemaScope
}

func validateExplicitRawReadableScopes(ctx *editValidationContext) error {
	for _, source := range []explicitRawScope{
		{value: ctx.rawUser, scope: SchemaScopeUserOnly},
		{value: ctx.rawWorkspace, scope: SchemaScopeWorkspaceOnly},
	} {
		if source.value == nil {
			continue
		}
		for _, root := range []string{"active_provider", "allow", "http_proxy", "repos", "requests", "pack_sources", "scopes", "contexts"} {
			value, present := source.value.Get(root)
			if present {
				if err := validateRawReadableScopePath(value, []string{root}, source); err != nil {
					return err
				}
			}
		}
		providersValue, present := source.value.Get(providersKey)
		providers, ok := asMap(providersValue)
		if !present || !ok {
			continue
		}
		for _, name := range providers.Keys() {
			entryValue, _ := providers.Get(name)
			entry, ok := asMap(entryValue)
			if !ok {
				continue
			}
			for _, key := range entry.Keys() {
				// These names belong to the recognized legacy providers table. Its
				// historical scope and facts are validated by the legacy validator.
				if _, legacy := knownProviderKeys[key]; legacy {
					continue
				}
				fieldValue, _ := entry.Get(key)
				if err := validateRawReadableScopePath(fieldValue, []string{providersKey, name, key}, source); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateRawReadableScopePath(value any, path []string, source explicitRawScope) error {
	if rule, ok := readableSchemaRule(path); ok {
		if source.scope == SchemaScopeWorkspaceOnly && rule.Scope == SchemaScopeUserOnly {
			return fmt.Errorf("config.%s: %s", strings.Join(path, "."), userOnlyRefusal(strings.Join(path, "."), "<value>"))
		}
		if source.scope == SchemaScopeUserOnly && rule.Scope == SchemaScopeWorkspaceOnly {
			if len(path) > 0 && path[0] == "requests" {
				return fmt.Errorf("config.%s: a project asks for access, so only a workspace config holds it. Run `yolo request <source> <capability>` in the project instead", strings.Join(path, "."))
			}
			return fmt.Errorf("config.%s: only a workspace config holds this key, and this file is your user config. Remove it from this file", strings.Join(path, "."))
		}
	}
	switch current := value.(type) {
	case *jsonx.OrderedMap:
		for _, key := range current.Keys() {
			child, _ := current.Get(key)
			if err := validateRawReadableScopePath(child, append(append([]string(nil), path...), key), source); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range current {
			if err := validateRawReadableScopePath(child, append(append([]string(nil), path...), "*"), source); err != nil {
				return err
			}
		}
	}
	return nil
}

func reportUnknownKeysWithReadableFG(config *jsonx.OrderedMap, errs *[]string) {
	allowed := make(map[string]struct{}, len(knownTopLevelConfigKeys)+5)
	for key := range knownTopLevelConfigKeys {
		allowed[key] = struct{}{}
	}
	for _, root := range []string{"active_provider", "allow", "repos", "requests", "pack_sources", "scopes", "contexts"} {
		if _, recognized := readableSchemaRule([]string{root}); recognized {
			allowed[root] = struct{}{}
		}
	}
	reportUnknownKeys(config, allowed, "config", errs)
}

func validateProvidersForExplicit(config, readableEffective *jsonx.OrderedMap, ctx *editValidationContext, errs, warns *[]string) {
	validateProviderCredentialScopeConfig(ctx.rawWorkspace, errs)
	legacy := legacyProviderValidationProjection(config)
	validateProviderEntries(legacy, errs, warns, nil)
	semantic, err := BuildReadableSemanticInputs(ReadableSemanticInputSource{
		Config: readableEffective, User: ctx.rawUser, Workspace: ctx.rawWorkspace,
		UserOrigins:      readableUserOrigins(ctx.rawUser, ctx.userOrigins),
		WorkspaceOrigins: readableWorkspaceOrigins(ctx.rawWorkspace, ctx.workspaceOrigins),
		Packs:            ctx.packs, Catalog: ctx.catalog,
		ReportModelGaps: true,
	})
	if err != nil {
		add(errs, annotateScopedBrokerConflict(err, ctx.userOrigins, ctx.workspaceOrigins).Error())
		return
	}
	ctx.semantic = &semantic
	for _, gap := range semantic.ModelGaps {
		add(errs, modelGapProblem(gap, ctx))
	}
}

// modelGapProblem is the edit problem for a selected model with no maker or an incomplete price:
// where the model is declared, the fix, and that a launch runs without it. A launch composes the
// model with the fact unsaid (docs/reference/config/rulings.md#RC-D29 (6)), so an edit is refused
// only for a gap it introduces; one the config already had is a warning
// (ValidatedExplicitEditResult.Preexisting).
func modelGapProblem(gap ProviderModelGap, ctx *editValidationContext) string {
	return modelGapProblemFromSources(gap, ctx.userOrigins, ctx.workspaceOrigins)
}

// modelGapProblemFromSources names the provider that defines the model: the gap's own provider
// when it declares the model, else its parent (an inherited model is the parent's row). The fix
// points there, at the file:line the model is declared in when a layer states it.
func modelGapProblemFromSources(gap ProviderModelGap, userOrigins, workspaceOrigins *Sources) string {
	providers := []string{gap.Provider}
	if gap.Inherits != "" {
		providers = append(providers, gap.Inherits)
	}
	for _, provider := range providers {
		message := fmt.Sprintf("provider %s model %q: %s", provider, gap.Model, gap.Problem)
		for _, sources := range []*Sources{workspaceOrigins, userOrigins} {
			if where := modelDeclaredAt(sources, provider, gap.Model); where != "" {
				return where + ": " + message + ". Add it to that model's table there. A launch still works without it, " +
					"but an edit that writes such a model is refused."
			}
		}
	}
	definer := gap.Provider
	if gap.Inherits != "" {
		definer = gap.Inherits
	}
	return fmt.Sprintf("provider %s model %q: %s", definer, gap.Model, gap.Problem) +
		". Add it under [providers." + definer + ".models] in your user config. " +
		"A launch still works without it, but an edit that writes such a model is refused."
}

// ReadableModelGapWarnings returns one warning per selected provider model whose maker or price
// no layer states, formatted with its declaration location and fix. This runs the same model-gap
// check as explicit edit validation (ReportModelGaps) so `yolo config check` and `configedit`
// account for the same pre-existing model gaps.
func ReadableModelGapWarnings(merged, rawUser, rawWorkspace *jsonx.OrderedMap, userOrigins, workspaceOrigins *Sources, packs []*packload.Pack) ([]string, error) {
	catalog, err := providerCatalogForPacks(merged, rawUser, packs)
	if err != nil {
		return nil, err
	}
	semantic, err := BuildReadableSemanticInputs(ReadableSemanticInputSource{
		Config:           merged,
		User:             rawUser,
		Workspace:        rawWorkspace,
		UserOrigins:      readableUserOrigins(rawUser, userOrigins),
		WorkspaceOrigins: readableWorkspaceOrigins(rawWorkspace, workspaceOrigins),
		Packs:            packs,
		Catalog:          catalog,
		ReportModelGaps:  true,
	})
	if err != nil {
		return nil, annotateScopedBrokerConflict(err, userOrigins, workspaceOrigins)
	}
	warnings := make([]string, 0, len(semantic.ModelGaps))
	for _, gap := range semantic.ModelGaps {
		warnings = append(warnings, modelGapProblemFromSources(gap, userOrigins, workspaceOrigins))
	}
	return warnings, nil
}

// modelDeclaredAt is where providers.<provider>.models.<model> is written in sources, the
// highest-precedence writer, or "" when sources does not write that exact model.
func modelDeclaredAt(sources *Sources, provider, model string) string {
	node := sources.node()
	for _, key := range []string{providersKey, provider, "models", model} {
		if node == nil {
			return ""
		}
		node = node.key(key)
	}
	if node == nil {
		return ""
	}
	if locations := node.locations(); len(locations) != 0 {
		return locations[0]
	}
	return ""
}

func legacyProviderValidationProjection(config *jsonx.OrderedMap) *jsonx.OrderedMap {
	projected := cloneValidationMap(config)
	if projected == nil {
		return projected
	}
	value, present := projected.Get(providersKey)
	providers, ok := asMap(value)
	if !present || !ok {
		return projected
	}
	decoded, err := packdecl.DecodeProviderTable(config)
	if err != nil {
		return projected
	}
	legacyModels := map[string]map[string]bool{}
	for _, declaration := range decoded.Declarations {
		if len(declaration.Models) == 0 {
			continue
		}
		legacyModels[declaration.Name] = map[string]bool{}
		for id := range declaration.Models {
			legacyModels[declaration.Name][id] = true
		}
	}
	for _, name := range decoded.Disabled {
		providers.Delete(name)
	}
	canonicalOnly := readableOnlyProviderKeys()
	for _, name := range providers.Keys() {
		raw, _ := providers.Get(name)
		entry, ok := asMap(raw)
		if !ok {
			continue
		}
		for key := range canonicalOnly {
			entry.Delete(key)
		}
		if modelsValue, present := entry.Get("models"); present {
			models, ok := asMap(modelsValue)
			if ok {
				for _, id := range models.Keys() {
					if !legacyModels[name][id] {
						models.Delete(id)
					}
				}
			}
		}
		providers.Set(name, entry)
	}
	projected.Set(providersKey, providers)
	return projected
}

// readableOnlyProviderKeys are the provider-level keys only the readable vocabulary spells (its
// schema's providers.*.<key> rows that the legacy knownProviderKeys lacks): a provider's starting
// `model`, `alias`, `via`, `variants` and `every_model` (docs/reference/config/user-config.md#which-provider-each-agent-runs-on). The legacy shape check
// reads an entry without them; their shapes are the readable schema's and the provider
// declaration decoder's to check.
func readableOnlyProviderKeys() map[string]bool {
	out := map[string]bool{}
	for _, key := range ReadableSchemaKeys() {
		parts := strings.Split(key.Path, ".")
		if len(parts) < 3 || parts[0] != providersKey || parts[1] != "*" {
			continue
		}
		if _, legacyKey := knownProviderKeys[parts[2]]; !legacyKey {
			out[parts[2]] = true
		}
	}
	return out
}
