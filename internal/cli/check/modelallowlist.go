package check

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/awsauth"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/providerallowlist"
)

// providerModelAllowlistReport reports the credential-level model allowlist state for every
// selected loophole whose host_daemon declares `launch_input = "provider-model-allowlist"`
// (docs/reference/model-allowlist.md#configuration-disclosures-and-yolo-check).
func providerModelAllowlistReport(r *reporter, prediction protocolPrediction, merged *jsonx.OrderedMap) {
	if !prediction.Ready || merged == nil {
		return
	}
	launchBlock := loopholes.LaunchBlock(merged)
	for _, lp := range loopholes.NewHostSet(launchBlock).All() {
		if lp == nil || lp.HostDaemon == nil || lp.HostDaemon.LaunchInput != providerallowlist.ProducerName ||
			(lp.Name == "aws-auth" && offSwitchedByLaunch(merged, lp.Name)) {
			continue
		}
		snap := providerallowlist.Compute(providerallowlist.Input{
			Service:       lp.Name,
			Packs:         prediction.Packs,
			Providers:     prediction.Providers,
			UserProviders: subMap(merged, "providers"),
			Resolved:      prediction.Resolved,
			ActiveSets:    prediction.Sets,
		})
		if !snap.Reached {
			continue
		}
		if !snap.Enforced {
			if snap.LiftedBy != nil && snap.LiftedBy.Reason == "enforce_models_off" {
				r.dim(fmt.Sprintf("Credential model allowlist (%s): admits every model — %s's profile %s has enforce_models off",
					snap.Service, snap.LiftedBy.Agent, snap.LiftedBy.Profile))
			}
			continue
		}
		settings := loopholes.SettingsFromConfig(launchBlock, snap.Service)
		var unnarrowed bool
		var profile, userPolicy string
		if settings != nil {
			if v, ok := settings.Get("unnarrowed"); ok {
				unnarrowed, _ = v.(bool)
			}
			if v, ok := settings.Get("profile"); ok {
				profile, _ = v.(string)
			}
			if v, ok := settings.Get("policy"); ok {
				userPolicy, _ = v.(string)
			}
		}
		if unnarrowed {
			r.warn(
				fmt.Sprintf("Credential model allowlist (%s): not enforced on the provider because allow.%s.unnarrowed = true skips AssumeRole", snap.Service, snap.Service),
				fmt.Sprintf("Run `yolo config set allow.%s.role_arn <arn> --user` and unset `allow.%s.unnarrowed` to enforce the list on the credential.", snap.Service, snap.Service),
			)
		} else if len(snap.Models) == 0 {
			prov := "bedrock"
			if len(snap.Providers) > 0 {
				prov = snap.Providers[0]
			}
			r.warn(
				fmt.Sprintf("Credential model allowlist (%s): enforced model list is empty — every model call will be refused by the credential", snap.Service),
				fmt.Sprintf("Widen the list with `yolo config set providers.%s.models.<alias> <id>` or remove the narrowing `only`.", prov),
			)
		} else {
			src := strings.Join(snap.Sources, ", ")
			if src == "" {
				src = "the configured model list"
			}
			msg := fmt.Sprintf("Credential model allowlist (%s): admits %d model(s) (%s), from %s",
				snap.Service, len(snap.Models), strings.Join(snap.Models, ", "), src)
			if snap.Service == "aws-auth" {
				var cached awsauth.ModelList
				if profile != "" {
					if region := awsauth.ProfileRegion(awsauth.DefaultConfigPath(), profile); region != "" {
						cachePath := awsauth.ModelCachePath(filepath.Join(loopholes.StateDirFor("aws-auth"), "credentials.json"))
						if c, err := awsauth.LoadModelCache(cachePath); err == nil {
							if l, ok := c.Lookup(profile, region); ok && l.HasKindMetadata() {
								cached = l
							}
						}
					}
				}
				res, err := awsauth.ComposeModelAllowlistPolicy(snap.Models, cached, userPolicy)
				if err != nil {
					var me *awsauth.MintError
					if errors.As(err, &me) && me.Code == "policy_too_large" {
						r.fail(msg, err.Error())
					} else {
						r.warn(msg, err.Error())
					}
				} else {
					r.ok(fmt.Sprintf("%s [policy %d/%d bytes]", msg, len(res.Policy), awsauth.MaxSessionPolicyBytes))
				}
			} else {
				r.ok(msg)
			}
			for _, id := range snap.Models {
				if strings.HasPrefix(id, "arn:") && strings.Contains(id, ":application-inference-profile/") {
					r.note(fmt.Sprintf("%s: application inference profile %s is admitted literally without backing-model resolution; ensure its backing foundation model is also in the list if required.", snap.Service, id))
				}
			}
		}
		if len(snap.UnlistedBackgroundAgents) > 0 {
			r.warn(
				fmt.Sprintf("Credential model allowlist (%s): %s declares unlisted_background_models; off-list background requests will be refused by the credential",
					snap.Service, strings.Join(snap.UnlistedBackgroundAgents, ", ")),
				"Add the background model(s) to the list, or turn enforce_models off on that agent's variant / run it in its own jail.",
			)
		}
	}
}
