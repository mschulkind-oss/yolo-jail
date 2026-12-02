package awsauthdaemon

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/awsauth"
	"github.com/mschulkind-oss/yolo-jail/internal/providerallowlist"
)

// allowlistResolver turns a launch's enforced model set into a composed STS session policy at
// mint time (docs/design/model-allowlist.md §5.3, MA-D1, MA-D5, MA-D8, MA-D10, MA-D12).
//
// Once resolved for a launch, the composed Config is held in memory for the daemon's lifetime
// so every re-mint keeps the set the jail launched with (MA-D12). A failed list fetch is NOT
// cached, so a host-side `aws sso login` unblocks the next mint without restarting the jail.
type allowlistResolver struct {
	allowlist   *providerallowlist.LaunchInput
	cachePath   string
	configPath  string
	lister      awsauth.ModelLister
	noCreateDir *bool
	log         io.Writer

	mu          sync.Mutex
	resolved    bool
	resolvedCfg awsauth.Config
}

func newAllowlistResolver(allowlist *providerallowlist.LaunchInput, statePath, configPath string,
	runner awsauth.Runner, awsBinary string, log io.Writer) *allowlistResolver {
	noCreate := false
	return &allowlistResolver{
		allowlist:   allowlist,
		cachePath:   awsauth.ModelCachePath(statePath),
		configPath:  configPath,
		lister:      awsauth.ModelLister{Run: runner, Binary: awsBinary},
		noCreateDir: &noCreate,
		log:         log,
	}
}

func (r *allowlistResolver) Cached() (awsauth.Config, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolvedCfg, r.resolved
}

func (r *allowlistResolver) Resolve(ctx context.Context, base awsauth.Config) (awsauth.Config, error) {
	r.mu.Lock()
	if r.resolved {
		cfg := r.resolvedCfg
		r.mu.Unlock()
		return cfg, nil
	}
	r.mu.Unlock()

	var list awsauth.ModelList
	if len(r.allowlist.Models) > 0 {
		region := r.allowlist.Region
		if region == "" {
			region = awsauth.ProfileRegion(r.configPath, base.Profile)
		}
		if region == "" {
			return awsauth.Config{}, &awsauth.MintError{
				Kind: awsauth.FailureUnavailable,
				Code: "MissingRegion",
				Message: fmt.Sprintf("cannot resolve Bedrock model ARNs for profile %q because no "+
					"AWS region is configured — set `providers.bedrock.region` or `region` for "+
					"profile %q in ~/.aws/config", base.Profile, base.Profile),
			}
		}
		cache, _ := awsauth.LoadModelCache(r.cachePath)
		cached, ok := cache.Lookup(base.Profile, region)
		if ok && cached.HasKindMetadata() {
			// §5.3: a stale list is good enough since a profile's backing model does not change.
			list = cached
		} else {
			fetched, err := r.lister.Fetch(ctx, base.Profile, region)
			if err != nil {
				// MA-D10: refuse the mint with the fetch's own failure and fix.
				return awsauth.Config{}, err
			}
			list = fetched
			create := true
			if r.noCreateDir != nil && *r.noCreateDir {
				create = false
			}
			if storeErr := awsauth.StoreModelList(r.cachePath, base.Profile, fetched, create); storeErr != nil && r.log != nil {
				fmt.Fprintf(r.log, "aws-auth: could not cache Bedrock model list: %v\n", storeErr)
			}
		}
	}

	res, err := awsauth.ComposeModelAllowlistPolicy(r.allowlist.Models, list, base.Narrowing.SessionPolicy)
	if err != nil {
		return awsauth.Config{}, err
	}
	if r.log != nil {
		if len(res.UnlistedIDs) > 0 {
			fmt.Fprintf(r.log, "aws-auth: model allowlist includes %d id(s) not listed by AWS in this region (%v); admitted literally\n",
				len(res.UnlistedIDs), res.UnlistedIDs)
		}
		if len(res.ApplicationProfileARNs) > 0 {
			fmt.Fprintf(r.log, "aws-auth: model allowlist includes %d application inference profile ARN(s) admitted literally without backing-model resolution\n",
				len(res.ApplicationProfileARNs))
		}
	}

	effective := base
	effective.Narrowing.Kind = awsauth.NarrowSessionPolicy
	effective.Narrowing.SessionPolicy = res.Policy

	r.mu.Lock()
	r.resolved = true
	r.resolvedCfg = effective
	r.mu.Unlock()
	return effective, nil
}
