package assetcatalog

import (
	"errors"
	"fmt"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
)

var (
	// ErrCatalogHostGrantMissing is returned when user-scope host grants do not permit the catalog.
	ErrCatalogHostGrantMissing = errors.New("catalog host grant missing")
	// ErrCatalogWorkspaceRequestMissing is returned when workspace config does not request the catalog.
	ErrCatalogWorkspaceRequestMissing = errors.New("catalog workspace request missing")
	// ErrCatalogGenerationNotAllowed is returned when the requested generation violates grant or pin bounds.
	ErrCatalogGenerationNotAllowed = errors.New("catalog generation not allowed")
)

// HostGrant represents an explicit user-scope host grant for one named asset catalog.
type HostGrant struct {
	Catalog            string   `json:"catalog"`
	Mode               string   `json:"mode"` // "always" or "on_request"
	AllowedGenerations []string `json:"allowed_generations,omitempty"`
}

// WorkspaceRequest represents an explicit workspace-scope request for one named asset catalog.
type WorkspaceRequest struct {
	Catalog          string `json:"catalog"`
	PinnedGeneration string `json:"pinned_generation,omitempty"`
	MountDest        string `json:"mount_dest,omitempty"`
}

// GitGrants represents Git/GitHub broker grants. Passed to Authorize solely to prove by
// construction and test that Git authority never confers or substitutes for catalog authority.
type GitGrants struct {
	Repos     []string `json:"repos,omitempty"`
	Always    []string `json:"always,omitempty"`
	OnRequest []string `json:"on_request,omitempty"`
}

// Authorize enforces explicit separation between host catalog grants, workspace catalog
// requests, and Git grants:
//   - Git grants never confer catalog authority.
//   - Both an explicit host grant and an explicit workspace request for `catalog` are required.
//   - Any generation restriction on the host grant or pin on the workspace request must match `generationID`.
func Authorize(catalog, generationID string, hostGrants []HostGrant, wsRequests []WorkspaceRequest, _ *GitGrants) error {
	if err := validateSegment("catalog", catalog); err != nil {
		return err
	}
	if generationID != "" {
		if err := validateSegment("generation", generationID); err != nil {
			return err
		}
	}

	var matchedGrant *HostGrant
	for i := range hostGrants {
		if hostGrants[i].Catalog == catalog {
			matchedGrant = &hostGrants[i]
			break
		}
	}
	if matchedGrant == nil || (matchedGrant.Mode != "always" && matchedGrant.Mode != "on_request") {
		return fmt.Errorf("%w: catalog %q has no explicit host grant (Git grants do not grant catalog access)", ErrCatalogHostGrantMissing, catalog)
	}

	var matchedReq *WorkspaceRequest
	for i := range wsRequests {
		if wsRequests[i].Catalog == catalog {
			matchedReq = &wsRequests[i]
			break
		}
	}
	if matchedReq == nil {
		return fmt.Errorf("%w: catalog %q has no explicit workspace request", ErrCatalogWorkspaceRequestMissing, catalog)
	}

	if len(matchedGrant.AllowedGenerations) > 0 && generationID != "" {
		if !slices.Contains(matchedGrant.AllowedGenerations, generationID) {
			return fmt.Errorf("%w: generation %q is not in host grant's allowed generations for %q", ErrCatalogGenerationNotAllowed, generationID, catalog)
		}
	}
	if matchedReq.PinnedGeneration != "" && generationID != "" && matchedReq.PinnedGeneration != generationID {
		return fmt.Errorf("%w: generation %q does not match workspace pinned generation %q for %q", ErrCatalogGenerationNotAllowed, generationID, matchedReq.PinnedGeneration, catalog)
	}
	return nil
}

// RemoveWorkspaceRequest removes one named catalog request (`[requests.catalogs.<catalog>]`)
// from `workspaceConfigPath` (TOML) without touching sibling workspace requests or any host
// grant file. Returns true if the file was modified.
func RemoveWorkspaceRequest(workspaceConfigPath, catalog string) (bool, error) {
	if err := validateSegment("catalog", catalog); err != nil {
		return false, err
	}
	mutation := configedit.Mutation{
		Action: configedit.Remove,
		Path: []configdoc.Step{
			{Key: "requests"},
			{Key: "catalogs"},
			{Key: catalog},
		},
		PruneEmptiedTable: true,
	}
	plan, err := configedit.Apply(workspaceConfigPath, configdoc.TOML, mutation, configedit.ApplyOptions{})
	if err != nil {
		return false, err
	}
	return !plan.Noop, nil
}
