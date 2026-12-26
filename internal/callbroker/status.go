package callbroker

import (
	"context"
	"errors"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// AccessStatus is a call broker's workspace-only readout (schema yolo.access/1).
// It omits request argv, hook output, host paths, and configuration values.
type AccessStatus struct {
	Schema       string   `json:"schema"`
	Source       string   `json:"source"`
	State        string   `json:"state"`
	Read         string   `json:"read"`
	Next         string   `json:"next"`
	Repositories []string `json:"repositories"`
	// DefaultReadOnlyRoots lists user-derived roots that admit reads only (OQ-AR2).
	DefaultReadOnlyRoots []string           `json:"default_read_only_roots,omitempty"`
	ScopeGrants          []accessScopeGrant `json:"scope_grants"`
	Requests             []accessRequest    `json:"requests"`
	Grants               []accessGrant      `json:"grants"`
	WorkingSet           []accessWorking    `json:"working_set"`
	Limits               accessLimits       `json:"limits"`
}

type accessScopeGrant struct {
	Kind string `json:"kind"`
	Repo string `json:"repo"`
	Name string `json:"name,omitempty"`
}

type accessRequest struct {
	ID      string    `json:"id"`
	State   string    `json:"state"`
	Answer  string    `json:"answer,omitempty"`
	Filed   time.Time `json:"filed"`
	Expires time.Time `json:"expires"`
	Used    bool      `json:"used,omitempty"`
}

type accessGrant struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Set      string    `json:"set"`
	Repo     string    `json:"repo,omitempty"`
	Resource string    `json:"resource,omitempty"`
	Expires  time.Time `json:"expires"`
	Uses     int       `json:"uses"`
}

type accessWorking struct {
	ID       string    `json:"id"`
	Repo     string    `json:"repo"`
	Kind     string    `json:"kind"`
	Resource string    `json:"resource"`
	By       string    `json:"by"`
	Expires  time.Time `json:"expires,omitempty"`
}

type accessLimits struct {
	Pending       int       `json:"pending"`
	PendingCap    int       `json:"pending_cap"`
	CooldownUntil time.Time `json:"cooldown_until,omitempty"`
}

func (h *CLIHandler) accessStatus(ctx context.Context, jail string) (AccessStatus, error) {
	out := AccessStatus{
		Schema:       "yolo.access/1",
		Source:       h.input.Source,
		State:        "running",
		Read:         "not-granted",
		Repositories: []string{},
		ScopeGrants:  []accessScopeGrant{},
		Requests:     []accessRequest{},
		Grants:       []accessGrant{},
		WorkingSet:   []accessWorking{},
		Limits:       accessLimits{PendingCap: 3},
	}
	if h.store == nil {
		return out, errors.New("yolo cannot read its saved requests on the host. Restart the jail, then run the command again")
	}
	if err := h.live(); err != nil {
		return out, err
	}
	repos := h.input.Roots
	defaults := h.input.DefaultReadOnlyRoots
	if h.classifier.ReadGrant {
		out.Read = "granted"
	}
	if h.start != "" {
		sf, _, authErr := h.currentAuthority()
		if authErr == nil {
			repos = sf.Repos
			defaults = sf.DefaultReadOnlyRoots
			out.Read = "granted"
		} else {
			sfLive, liveErr := brokercore.Live(h.input.Source, h.scopePath, h.bound, h.start)
			if liveErr != nil {
				return out, liveErr
			}
			repos = sfLive.Repos
			defaults = sfLive.DefaultReadOnlyRoots
			out.Read = "not-granted"
			out.Next = termsafe.Visible(authErr.Error())
		}
	}
	for _, repo := range repos {
		out.Repositories = append(out.Repositories, termsafe.Visible(repo))
	}
	for _, root := range defaults {
		out.Repositories = append(out.Repositories, termsafe.Visible(root))
	}
	for _, root := range defaults {
		out.DefaultReadOnlyRoots = append(out.DefaultReadOnlyRoots, termsafe.Visible(root))
	}
	requests, grants, working, now, err := h.store.InspectContext(ctx)
	if err != nil {
		return out, err
	}
	owned := map[string]bool{}
	parents := map[string]brokerstore.Request{}
	for _, q := range requests {
		if !brokerstore.SameWorkspace(q.Workspace, h.workspace) {
			continue
		}
		if q.State == "pending" && q.Jail == jail && now.Before(q.Expires()) {
			out.Limits.Pending++
		}
		cooldownState, decided, requestState := q.State, q.Decided, q.State
		if q.State == "pending" && !now.Before(q.Expires()) {
			cooldownState, decided, requestState = "expired", q.Expires(), "expired"
		}
		if q.Jail == jail && (cooldownState == "denied" || cooldownState == "expired") && now.Before(decided.Add(10*time.Minute)) && decided.Add(10*time.Minute).After(out.Limits.CooldownUntil) {
			out.Limits.CooldownUntil = decided.Add(10 * time.Minute)
		}
		owned[q.ID] = true
		parents[q.ID] = q
		if q.Filed.Before(now.Add(-24*time.Hour)) && q.State != "pending" {
			continue
		}
		out.Requests = append(out.Requests, accessRequest{
			ID:      termsafe.Visible(q.ID),
			State:   termsafe.Visible(requestState),
			Answer:  termsafe.Visible(q.Answer),
			Filed:   q.Filed,
			Expires: q.Expires(),
			Used:    q.Spent,
		})
	}
	for _, g := range grants {
		if !owned[g.Request] || !brokerstore.SameWorkspace(g.Workspace, h.workspace) || !g.Ended.IsZero() || !now.Before(g.Expires) {
			continue
		}
		kind := "allow-once"
		if g.Digest == "" {
			kind = "timed"
		}
		parent := parents[g.Request]
		out.Grants = append(out.Grants, accessGrant{
			ID:       termsafe.Visible(g.ID),
			Kind:     kind,
			Set:      termsafe.Visible(g.Set),
			Repo:     termsafe.Visible(parent.Repo),
			Resource: termsafe.Visible(parent.About.Target),
			Expires:  g.Expires,
			Uses:     g.Uses,
		})
	}
	for _, w := range working {
		if !brokerstore.SameWorkspace(w.Workspace, h.workspace) || !w.LiveAt(now) {
			continue
		}
		out.WorkingSet = append(out.WorkingSet, accessWorking{
			ID:       termsafe.Visible(w.ID),
			Repo:     termsafe.Visible(w.Repo),
			Kind:     termsafe.Visible(w.Kind),
			Resource: termsafe.Visible(w.Resource),
			By:       termsafe.Visible(w.By),
			Expires:  w.Expires,
		})
	}
	return out, nil
}
