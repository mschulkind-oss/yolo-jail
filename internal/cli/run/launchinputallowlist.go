package run

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/providerallowlist"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// freezeLaunchInputAllowlists computes the per-launch provider model allowlist snapshot for
// every selected loophole whose host_daemon declares `launch_input = "provider-model-allowlist"`
// (docs/reference/model-allowlist.md#MA-D4). Core names no cloud or provider brand here.
func freezeLaunchInputAllowlists(cfg *jsonx.OrderedMap, packs []*packload.Pack, ch *packChannel) map[string]*providerallowlist.LaunchInput {
	if ch == nil || len(packs) == 0 {
		return nil
	}
	discovered := loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).All()
	activeSets := packload.ProfileSets(ch.profiles)
	var out map[string]*providerallowlist.LaunchInput
	for _, lp := range discovered {
		if lp == nil || lp.HostDaemon == nil || lp.HostDaemon.LaunchInput != providerallowlist.ProducerName {
			continue
		}
		snap := providerallowlist.Compute(providerallowlist.Input{
			Service:       lp.Name,
			Packs:         packs,
			Providers:     ch.providers,
			UserProviders: cfgMap(cfg, "providers"),
			Resolved:      ch.resolvedProfiles,
			ActiveSets:    activeSets,
		})
		if out == nil {
			out = map[string]*providerallowlist.LaunchInput{}
		}
		out[lp.Name] = snap
	}
	return out
}

func cloneLaunchInputAllowlists(in map[string]*providerallowlist.LaunchInput) map[string]*providerallowlist.LaunchInput {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]*providerallowlist.LaunchInput, len(in))
	for k, v := range in {
		if v == nil {
			continue
		}
		cp := *v
		if v.Models != nil {
			cp.Models = append([]string(nil), v.Models...)
		}
		if v.Providers != nil {
			cp.Providers = append([]string(nil), v.Providers...)
		}
		if v.Sources != nil {
			cp.Sources = append([]string(nil), v.Sources...)
		}
		if v.UnlistedBackgroundAgents != nil {
			cp.UnlistedBackgroundAgents = append([]string(nil), v.UnlistedBackgroundAgents...)
		}
		if v.LiftedBy != nil {
			lb := *v.LiftedBy
			cp.LiftedBy = &lb
		}
		out[k] = &cp
	}
	return out
}

func produceProviderModelAllowlist(ctx LaunchInputContext) ([]byte, error) {
	snap := ctx.ProviderAllowlist
	if snap == nil {
		snap = &providerallowlist.LaunchInput{
			Version: providerallowlist.Version,
			Service: ctx.LoopholeName,
		}
	}
	if snap.Version == "" {
		snap.Version = providerallowlist.Version
	}
	if snap.Service == "" {
		snap.Service = ctx.LoopholeName
	}
	return json.Marshal(snap)
}

func snapshotSettingBool(snap *ownedSettingsSnapshot, key string) bool {
	if snap == nil || snap.path == "" {
		return false
	}
	raw, err := os.ReadFile(snap.path)
	if err != nil {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func (o *Options) reportProviderModelAllowlist(ctx LaunchInputContext, data []byte) {
	snap, err := providerallowlist.Decode(data)
	if err != nil || !snap.Reached {
		return
	}
	if !snap.Enforced {
		if snap.LiftedBy != nil && snap.LiftedBy.Reason == "enforce_models_off" {
			o.pr(o.Stderr).print(fmt.Sprintf("%s: the credential admits every model — %s's profile %s has enforce_models off (turn enforce_models on or pick a narrowed profile to enforce the list)",
				richtext.Escape(snap.Service), richtext.Escape(snap.LiftedBy.Agent), richtext.Escape(snap.LiftedBy.Profile)))
		}
		return
	}
	if ctx.UnnarrowedService {
		// MA-D14: unsuppressible warning on every launch under unnarrowed.
		o.pr(o.Stderr).print(fmt.Sprintf("[yellow]Warning: %s: the model list is enforced by menus and the wire bridge, but the provider does not enforce it because allow.%s.unnarrowed = true skips AssumeRole. Run `yolo config set allow.%s.role_arn <arn> --user` and unset allow.%s.unnarrowed to enforce the list on the credential.[/yellow]",
			richtext.Escape(snap.Service), richtext.Escape(snap.Service), richtext.Escape(snap.Service), richtext.Escape(snap.Service)))
	} else if len(snap.Models) == 0 {
		// MA-D7: empty enforced set denies every model.
		prov := "bedrock"
		if len(snap.Providers) > 0 {
			prov = snap.Providers[0]
		}
		o.pr(o.Stderr).print(fmt.Sprintf("[yellow]Warning: %s: the enforced model list is empty, so every model call will be refused by the credential. Widen the list with `yolo config set providers.%s.models.<alias> <id>` or remove the narrowing `only`.[/yellow]",
			richtext.Escape(snap.Service), richtext.Escape(prov)))
	} else {
		preview := strings.Join(snap.Models, ", ")
		if len(snap.Models) > 4 {
			preview = strings.Join(snap.Models[:4], ", ") + ", …"
		}
		src := strings.Join(snap.Sources, ", ")
		if src == "" {
			src = "the configured model list"
		}
		o.pr(o.Stderr).print(fmt.Sprintf("%s: the credential admits %d model(s) (%s), from %s (change with `yolo config set` or `yolo pack`)",
			richtext.Escape(snap.Service), len(snap.Models), richtext.Escape(preview), richtext.Escape(src)))
	}
	if len(snap.UnlistedBackgroundAgents) > 0 {
		// MA-D15: warn naming the agent(s) and both fixes.
		o.pr(o.Stderr).print(fmt.Sprintf("[yellow]Note: %s: %s declares unlisted_background_models; off-list background requests will be refused by the provider credential. Add the background model(s) to the list, or turn enforce_models off on that agent's variant / run it in its own jail.[/yellow]",
			richtext.Escape(snap.Service), richtext.Escape(strings.Join(snap.UnlistedBackgroundAgents, ", "))))
	}
}
