package check

// envoverrides.go predicts the launch's ENV-OVERRIDE refusal: a jail that would carry a
// selected pack's env contribution beside something that pack declares OVERRIDES it
// (packdecl.EnvOverride — packs/aws-auth's pointer beside a bearer or a static key pair) is
// refused before it starts, and one beside something the pack declares only MAY override it
// (`certain: false` — aws-auth's ~/.aws grant) is warned about and launches
// (internal/cli/run/envoverrides.go; docs/reference/agent-credentials.md, OQ-SSO8).
//
// It shipped there and only there once already, so without this file a config `yolo check`
// called clean was still refused at launch — the one thing `check` exists to prevent, and
// the same defect capabilities.go and protocols.go were each written to close.
//
// ⚠ IT FOLLOWS protocols.go, NOT capabilities.go, AND THE DIFFERENCE IS THE POINT.
// capabilities.go is a deliberate SECOND COPY of the launch's census, because reaching the
// real gate would mean exporting a method on `run.Options` and dragging its printer in.
// Nothing of the kind applies here: packload.EnvOverrideRefusal is a free function over
// inputs a caller assembles, so this file calls the same function the launch calls, through
// the same origin phrases (packload.From*). Two copies of the rule could disagree; there is
// only one.
//
// WHAT IS DUPLICATED IS THE INPUT ASSEMBLY, and that is the honest residue — the same
// residue protocols.go names. Composing the delivered environment the way the launch does
// is this file's own code, and getting one source wrong makes the prediction wrong in a
// way no shared function can catch. The rendered host_files destinations are NOT
// duplicated: both sides ask config.RenderedHostFilePaths.
//
// ⚠ TWO OF THE FOUR CHANNELS THAT DELIVER INTO A JAIL ARE VISIBLE FROM HERE — env_sources
// and the pack env fold — and the prediction is deliberately NARROWER than the launch rather
// than wider. A prediction that is wrong in places the launch is not would refuse a config
// that launches fine, which is worse than missing one — so the two it cannot see are stated
// rather than guessed at:
//
//   - packload.FromContainerArgv. The assembled `-e` argv carries every pack-shipped
//     loophole's `jail_env`, which reaches the jail nowhere else. `check` assembles no
//     argv, and inventing one would mean predicting a mount plan rather than reading a
//     config.
//   - packload.FromProfileEnv. Composing the provider environment runs the env-derive
//     runner (`packload.AgentEnv`), which executes each agent pack's derive. `check` reads
//     configuration; running a pack's code to answer a read-only question is a different
//     act, and protocols.go declines it for its own gate too.
//
// ⚠ THE ENVIRONMENT `check` RUNS IN IS NOT A CHANNEL AT ALL, and reading it was a false
// positive this file shipped with. No backend forwards the invoking shell into a jail under
// the variable's own name (run.jailOriginLookup has the account), so a key pair exported in
// the shell `yolo` is typed into overrides nothing — and an AWS_PROFILE exported there does
// not make a pair delivered through env_sources step aside either. The launch drops that
// answer; so does this.
//
// ⚠ NOR CAN IT SEE THE BACKEND, for the cost the launch pays to learn it: a directory
// `host_files` grant renders only where directories are delivered (run.hostFileDirsDeliver),
// and on macOS that takes the runtime probe — Apple Container below its read-only-bind floor
// declines one, while podman binds it and macos-user copies it. So a directory grant is counted
// only off macOS, where the launch's one backend is podman, which binds it. On macOS that is
// a false negative for podman, macos-user and a current Apple Container, never a false positive.
//
// ⚠ AND IT CANNOT SEE `-p`, exactly as protocols.go cannot: a `-p <name>` is an argument to
// a launch that has not happened. So a clean prediction means "the `profile` selection
// delivers nothing a pack declares overridden", never "any launch from this config does".
// `packs/aws-auth`'s pointer is gated on the `bedrock` profile, so `-p bedrock` is precisely
// the flag that turns a clean config into the refused one.
//
// ⚠ THE `~/.aws` GRANT IS PREDICTED HERE NOW, and not in Merged Configuration. It was a
// config.ValidateConfig error until the conflict moved into the pack's declaration
// (OQ-SSO8), so it is part of the same refusal as the variables and is predicted with them.
// It is also narrower than it was: it fires only while the contribution it overrides is
// delivered, and only for a grant that renders something. And it is a WARN, not a FAIL,
// since 2026-09-25: packs/aws-auth declares the entry `certain: false`, because a ~/.aws
// with no credentials for the resolved profile leaves the pointer serving, and the launch
// warns and continues on it — so the prediction does the same.

import (
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// overrideGapFinding is one tripped override as a report line: the verdict is the line's
// message and the rest of the finding is its note, so one problem reads as ONE graded line
// with its facts beneath it. It was one FAIL per LINE of the refusal until 2026-09-25, so a
// single bearer beside the pointer counted as four failures, three of them fragments.
type overrideGapFinding struct {
	msg, note string
}

// envOverrideGap reports what the Packs block should say about the override gate, as
// (errors, warnings) in this section's own vocabulary.
//
// Three outcomes, mirroring capabilityGap and protocolPairingGap so a reader does not have
// to learn another report vocabulary:
//
//   - Nothing tripped → NOTHING, not a PASS line. It matches the launch, which never
//     announces a gate it did not trip, and it keeps the golden that pins section ordering
//     and the pass/warn/fail counts from needing a bump for a line saying nothing happened.
//   - A CERTAIN override tripped → a FAIL carrying the launch's own refusal text verbatim,
//     the verdict as the message and the facts, the pack's reason and the remedy as the
//     note. The launch refusal is fatal and has NO ESCAPE HATCH.
//   - An UNCERTAIN override tripped (`certain: false`) → a WARN in the same shape, carrying
//     the launch's own warning text: the launch continues and prints it, so `check` exits 0
//     on it too.
//
// configWarn receives the env_sources loader's own findings, GRADED and COUNTED rather than
// printed beside the verdict — the sink rule protocols.go states, and what
// TestEveryConfigWarnSinkIsGraded enforces.
//
// dirsDeliver is whether this platform's launch delivers a directory `host_files` grant; see
// the backend note above.
//
// served is what the configured runtime's launch serves (predictedServed): a pointer it does
// not deliver there has nothing to be overridden, as at launch.
func envOverrideGap(packs []*packload.Pack, merged *jsonx.OrderedMap, served packload.ServedDaemons,
	workspace string, dirsDeliver bool, configWarn func(string),
	userProfiles func() (map[string]packload.UserProfile, error), selected ...setup.Setup) (errs, warns []overrideGapFinding, scope *packload.CredentialScope) {
	// A login service with no profile serves nothing, as at launch (ServedDaemons.WithoutUnconfiguredLogins).
	served = served.WithoutUnconfiguredLogins(packs, loopholes.ConfiguredSetting(merged))
	var hydrated *config.HydratedEnv
	scope, hydrated = overrideScope(packs, merged, served, workspace, configWarn, userProfiles, selected...)
	findings := packload.EnvOverrideFindings(packs, scope.Selection(), func(name string) (string, bool) {
		// THE LAUNCH'S OWN ANSWER (run/profilechannel.go's deliverySource, read through
		// jailOriginLookup), minus the two channels named above: the winner of the one ordered
		// composition in some process of the launch (CredentialScope.Delivered, packload's
		// envcompose.go), so the prediction names the source that wins there — env_sources over
		// the pack env fold, a null removing the fold's value. An EMPTY value is unset, exactly as
		// there: the launch drops an empty value rather than composing an empty token. It is the
		// winner the launch's shadow line names too (packload's envshadow.go), since both read this
		// composition.
		if e, ok := scope.Delivered(name); ok {
			if e.Origin == packload.FromEnvSources {
				return envOverrideEnvOrigin(hydrated, name), true
			}
			return e.Origin, true
		}
		return "", false
	}, config.RenderedHostFilePaths(merged, dirsDeliver), &served)
	for _, f := range findings {
		g := overrideGapFinding{msg: f.Lines[0], note: overrideNote(f.Lines[1:])}
		if f.Certain {
			errs = append(errs, g)
		} else {
			warns = append(warns, g)
		}
	}
	return errs, warns, scope
}

// overrideScope is the credential gate's answer the prediction reads, composed as the launch
// composes it minus the derives (the FromProfileEnv note above): the one ordered composition
// (packload's envcompose.go) the launch's delivery lookup and its shadow disclosure read.
//
// `yolo check` PRINTS NO SHADOW LINE (docs/plans/notch-convergence.md NC-D76). OQ-NC12's
// disclosure belongs to a launch (a tier-4 line, docs/reference/report-tiers.md), and this
// composition holds two of its three sources: no shape var, since check runs no derive, and no
// `-p`, so the profile's half, where most shadows come from, is invisible here. What check
// predicts agrees with the line by construction instead: the override finding names the source
// this composition's winner came from, which is the winner the line names.
func overrideScope(packs []*packload.Pack, merged *jsonx.OrderedMap, served packload.ServedDaemons,
	workspace string, configWarn func(string),
	userProfiles func() (map[string]packload.UserProfile, error), selected ...setup.Setup) (*packload.CredentialScope, *config.HydratedEnv) {
	// The hydrated secret channel. A dotenv file that cannot be read degrades to "delivered
	// nothing" with a warning on configWarn, which is the loader's own contract; it never
	// changes the verdict, because an unreadable source delivers no variable at launch either.
	// Its removals too (an inline null), which the composition below ranks with env_sources, as
	// the launch does: a null takes a pack env value of its name out of every process.
	// Both sets (docs/reference/providers.md#the-two-env-sets-public-and-private), with the set bit the gate reads.
	target := setup.Setup{}
	if len(selected) > 0 {
		target = selected[0]
	}
	hydrated := config.ResolveEnvForSetup(workspace, merged, target, configWarn)
	// The CONFIG's profile table — the `profile` selection, which is the only one a
	// launch-less command has. See the `-p` note above.
	profiles := config.ConfigProfileTable(merged, packs)

	// "DELIVERED" IS THE CREDENTIAL GATE'S ANSWER, as it is at launch
	// (docs/reference/providers.md, OQ-CN2): a variable reaches the jail when
	// it reaches SOME process of it — the shared set or one agent's — so a credential the
	// gate withholds from every agent overrides nothing, and a gated env fires only for an
	// agent that selected its profile. The same packload.ScopeCredentials the launch calls,
	// over the same inputs protocols.go composes, with NoDerives set: this verb runs no
	// pack's code (the FromProfileEnv note above). A table that does not compose, or
	// profiles that do not resolve, degrade to a gate with no provider claims — the launch
	// refuses those first and says why. No adapter-address overrides are read: they move
	// where an adapted endpoint answers, never which variable a provider claims, and
	// protocols.go's read of them is the one this section grades.
	providers, _, err := packload.ComposeProvidersAt(subMap(merged, "providers"), packs, nil, served)
	if err != nil {
		providers = nil
	}
	var resolved map[string]packload.ResolvedProfile
	if declared, derr := userProfiles(); derr == nil {
		resolved, _ = packload.ResolveProfiles(packs, declared, providers)
	}
	scope, _ := packload.ScopeCredentials(packload.ScopeInput{
		Packs: packs, Providers: providers, Profiles: profiles, Resolved: resolved,
		// Each agent's whole active set, as the launch hands the gate (docs/reference/providers.md §4.5).
		Sets:       packload.ProfileSets(config.ConfigProfileSets(merged, packs)),
		EnvSources: hydrated.Values(), EnvSourceRemovals: hydrated.Removals(), NoDerives: true, Served: &served,
		Private: hydrated.Private(),
		// An MCP server's requires_env claims a private name for the agents rendering it (SE-D13).
		MCPClaims:        packload.MCPEnvClaims(packload.ComposeMCPServers(subMap(merged, "mcp_servers"), packs, "")),
		MCPAgents:        packload.MCPAgents(packs),
		UnselectedClaims: packload.UnselectedProviderClaims(packs),
	})
	return scope, hydrated
}

func envOverrideEnvOrigin(h *config.HydratedEnv, name string) string {
	if h == nil {
		return packload.FromConfiguredEnv
	}
	places := h.Places(name)
	for _, place := range places {
		if place.Private && h.IsPrivate(name) {
			switch place.Key {
			case "env_sources":
				return packload.FromLegacyEnvSources
			case "env.secrets.files":
				return packload.FromEnvSecretsFiles
			case "env.secrets.set":
				return packload.FromEnvSecretsSet
			default:
				return packload.FromEnvSecrets
			}
		}
	}
	for _, place := range places {
		if place.Key == "env_sources" {
			return packload.FromLegacyEnvSources
		}
	}
	return packload.FromConfiguredEnv
}

// overrideNote joins a finding's detail lines into one note. The launch indents them under
// its verdict; the reporter indents a note itself (NoteLines), so the launch's two leading
// spaces are dropped here rather than doubled.
func overrideNote(lines []string) string {
	trimmed := make([]string, 0, len(lines))
	for _, l := range lines {
		trimmed = append(trimmed, strings.TrimSpace(l))
	}
	return strings.Join(trimmed, "\n")
}
