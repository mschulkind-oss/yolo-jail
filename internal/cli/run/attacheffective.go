package run

// attacheffective.go decides what config an attach's briefing and skills are rendered from
// (ZRL-D12, docs/design/zero-restart-live-operation.md §2.5 "What an attach renders"): the
// host-private record of what the running jail has, not the config on disk. An applied change
// shows in the next session's briefing, and a restart-only edit nobody applied does not.

import (
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/repoinstr"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// userTextBriefingKeys take today's user config composed with the workspace config the jail has: a
// user edit arrives at the next session, and a workspace edit nobody approved does not.
var userTextBriefingKeys = []string{
	"agents_md_extra", "briefing_provenance", "skill_imports", "workspace_skill_imports",
}

// sessionBriefingKeys are the session inputs a briefing describes. They follow the attach's session
// channel, so the briefing matches what the session gets.
var sessionBriefingKeys = []string{"security", "lsp_servers", "repo_instructions"}

// attachBriefingConfig is the config one attach's briefing is rendered from. merged is the record's
// merged map. userText is today's user config composed with the record's workspace map, or nil when
// that composition failed. session is the config the session channel was composed from, or nil when
// this attach delivers none or the jail cannot take one. A nil source leaves its keys at the
// record's values. It reads no file and changes none of its inputs.
func attachBriefingConfig(merged, userText, session *jsonx.OrderedMap) *jsonx.OrderedMap {
	out := jsonx.NewOrderedMap()
	if merged != nil {
		out = jsonx.DeepCopyMap(merged)
	}
	take := func(src *jsonx.OrderedMap, keys []string) {
		if src == nil {
			return
		}
		for _, key := range keys {
			if value, present := src.Get(key); present {
				out.Set(key, jsonx.DeepCopy(value))
			} else {
				out.Delete(key)
			}
		}
	}
	take(userText, userTextBriefingKeys)
	take(session, sessionBriefingKeys)
	return out
}

// attachEffective is a running jail's effective config as its trusted record gives it.
type attachEffective struct {
	// cfg is attachBriefingConfig's map; workspace is the record's workspace map.
	cfg, workspace *jsonx.OrderedMap
	// repoInstr is cfg's repo_instructions, resolved; nil when repoErr says why it could not be.
	repoInstr *repoinstr.Resolved
	// composeErr is why today's user config could not be composed.
	composeErr, repoErr error
}

// briefingExtra is the user block's text: agents_md_extra, then the repo_instructions replacement.
func (e *attachEffective) briefingExtra() string {
	return e.repoInstr.WithExtra(cfgStr(e.cfg, "agents_md_extra"))
}

// readAttachEffective builds the effective config of the jail envLines was inspected from, or nil
// when that jail has no trusted record. session is the config its next session's channel carries,
// nil for none; a jail without the session-inputs tag takes none either way.
func (o *Options) readAttachEffective(cname string, envLines []string, session *jsonx.OrderedMap) *attachEffective {
	workspace, merged, ok := config.ReadEffectiveConfigRecord(cname, envLineValue(envLines, config.EffectiveConfigTokenEnv))
	if !ok {
		return nil
	}
	if !jailTakesSessionInputs(envLines) {
		session = nil
	}
	e := &attachEffective{workspace: workspace}
	userText, err := config.ComposeWithWorkspaceReadAndTrial(o.Workspace, jsonx.DeepCopyMap(workspace), o.TrialLayer)
	if err != nil {
		userText, e.composeErr = nil, err
	}
	e.cfg = attachBriefingConfig(merged, userText, session)
	if e.repoInstr, err = repoinstr.Resolve(e.cfg, o.Workspace); err != nil {
		e.repoInstr, e.repoErr = nil, err
	}
	return e
}

// briefingConfigForAttach is the config attachExisting renders the briefing and skills from, called
// after the attach's own apply step has folded what it applied. It sets o.attachEffective for the
// refresh, which the caller clears. With no trusted record it returns cfg, today's rendering, and
// says so in one line when the workspace config differs from what the jail has.
func (o *Options) briefingConfigForAttach(cname string, cfg *jsonx.OrderedMap, envLines []string, deliversChannel bool) *jsonx.OrderedMap {
	out := o.pr(o.Stderr)
	session := cfg
	if !deliversChannel {
		session = nil
	}
	e := o.readAttachEffective(cname, envLines, session)
	o.attachEffective = e
	if e == nil {
		if _, drifted, _, err := config.WorkspaceConfigDrift(o.Workspace, o.setupName()); err == nil && drifted {
			out.print("[yellow]This session's briefing may describe changes this jail does not have; run `yolo stop`, then `yolo`, to start a jail that has them.[/yellow]")
		}
		return cfg
	}
	if e.composeErr != nil {
		out.printf("[yellow]Warning: could not read today's user config for this session's briefing: %s; its text and skill imports are the ones this jail already has. Fix the config, then run `yolo` again.[/yellow]",
			richtext.Escape(e.composeErr.Error()))
	}
	if e.repoErr != nil {
		out.printf("[yellow]Warning: this session's briefing leaves out the text that replaces the repository's instructions: %s[/yellow]",
			richtext.Escape(e.repoErr.Error()))
	}
	return e.cfg
}
