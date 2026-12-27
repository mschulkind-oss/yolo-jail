package config

// effectiveconfig.go is the host-private effective-config record (ZRL-D12, design
// docs/design/zero-restart-live-operation.md §2.5). An attach renders its briefings and skills
// from it, so an applied live key shows up in the next session and an unapplied restart-only edit
// does not.
//
// WHERE: paths.AgentsDir()/<cname>/effective-config/record.json, 0600 in a 0700 directory. No jail
// mounts it. A fresh podman launch mints a random token, freezes it into the container as
// YOLO_EFFECTIVE_CONFIG_TOKEN, and stores it in the record. A record answers only for a jail whose
// inspected env carries the same token, so a record a previous container of the same name left
// behind is never read as this jail's.
//
// WHY NOT config-boot.json or config-assembled.json: config-boot.json holds the workspace config
// only, and config-assembled.json is frozen at launch. The jail can write both files, so the host
// must not render from them.
//
// Both maps are in canonical snapshot form (SnapshotJSON) with private env values redacted
// (RedactPrivateEnvValues). `workspace` is the workspace config the launch wrote to config-boot.json;
// `merged` is the merged config the launch used.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// EffectiveConfigTokenEnv is the container env variable that carries the record's token. Only the
// host reads it, off the container's inspected env; nothing in the jail reads it.
const EffectiveConfigTokenEnv = "YOLO_EFFECTIVE_CONFIG_TOKEN"

// effectiveConfigMergedKeepLaunch names the one path whose merged value stays at its launch value:
// the briefing reads providers only to list the host forwards opened at launch, and applying a
// providers change opens none (ZRL-D12, "Folding").
const effectiveConfigMergedKeepLaunch = "providers"

const (
	effectiveConfigDirLeaf  = "effective-config"
	effectiveConfigFileLeaf = "record.json"
)

// effectiveConfigRecord is the file's shape. Workspace and Merged hold canonical snapshot JSON
// objects; an empty Token is a record nobody may trust.
type effectiveConfigRecord struct {
	Token     string          `json:"token"`
	Workspace json.RawMessage `json:"workspace"`
	Merged    json.RawMessage `json:"merged"`
}

// EffectiveConfigRecordPath is the record's host path for the jail named cname.
func EffectiveConfigRecordPath(cname string) string {
	return filepath.Join(paths.AgentsDir(), cname, effectiveConfigDirLeaf, effectiveConfigFileLeaf)
}

// NewEffectiveConfigToken is a fresh launch's token: 128 random bits, hex.
func NewEffectiveConfigToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// WriteEffectiveConfigRecord writes the record for cname with a fresh launch's token. The maps are
// redacted before they are written.
func WriteEffectiveConfigRecord(cname, token string, workspace, merged *jsonx.OrderedMap) error {
	if token == "" {
		return errors.New("effective-config record needs a launch token")
	}
	ws, err := recordMapJSON(RedactPrivateEnvValues(orEmptyMap(workspace)))
	if err != nil {
		return err
	}
	mg, err := recordMapJSON(RedactPrivateEnvValues(orEmptyMap(merged)))
	if err != nil {
		return err
	}
	return writeEffectiveConfigFile(cname, effectiveConfigRecord{Token: token, Workspace: ws, Merged: mg})
}

// ReadEffectiveConfigRecord returns the record's two maps and true only when the record exists,
// parses, and carries exactly token (which must be non-empty). Any other answer is false: the
// jail's effective config is unknown, and the caller keeps today's rendering.
func ReadEffectiveConfigRecord(cname, token string) (workspace, merged *jsonx.OrderedMap, ok bool) {
	if token == "" {
		return nil, nil, false
	}
	rec, err := loadEffectiveConfigRecord(cname)
	if err != nil || rec.Token != token {
		return nil, nil, false
	}
	ws, err := decodeRecordMap(rec.Workspace)
	if err != nil {
		return nil, nil, false
	}
	mg, err := decodeRecordMap(rec.Merged)
	if err != nil {
		return nil, nil, false
	}
	return ws, mg, true
}

// FoldEffectiveConfigKey folds one applied canonical config path into cname's record (ZRL-D12,
// "Folding"): the workspace map takes current's value at key, and the merged map takes merged's
// value at key (removed when merged has none), except that providers keeps its launch value.
// current is the workspace config the apply read; merged is the merged config the gate proved.
//
// It writes nothing and reports false when the record is absent, unreadable, or carries another
// token: a jail without a trusted record is not an error (its apply still folds config-boot.json).
// A write failure is an error, and the caller must not fold config-boot.json for that key.
func FoldEffectiveConfigKey(cname, token, key string, current, merged *jsonx.OrderedMap) (bool, error) {
	parts, err := canonicalConfigPathParts(key)
	if err != nil {
		return false, err
	}
	ws, mg, ok := ReadEffectiveConfigRecord(cname, token)
	if !ok {
		return false, nil
	}
	if err := foldRecordPath(ws, parts, orEmptyMap(current), key); err != nil {
		return false, err
	}
	if key != effectiveConfigMergedKeepLaunch {
		if err := foldRecordPath(mg, parts, RedactPrivateEnvValues(orEmptyMap(merged)), key); err != nil {
			return false, err
		}
	}
	wsJSON, err := recordMapJSON(RedactPrivateEnvValues(ws))
	if err != nil {
		return false, err
	}
	mgJSON, err := recordMapJSON(RedactPrivateEnvValues(mg))
	if err != nil {
		return false, err
	}
	if err := writeEffectiveConfigFile(cname, effectiveConfigRecord{Token: token, Workspace: wsJSON, Merged: mgJSON}); err != nil {
		return false, err
	}
	return true, nil
}

// foldRecordPath sets parts in dst to src's value at key, or deletes parts when src has none.
func foldRecordPath(dst *jsonx.OrderedMap, parts []string, src *jsonx.OrderedMap, key string) error {
	value, present, err := ConfigValueAtPath(src, key)
	if err != nil {
		return err
	}
	if !present {
		deleteCanonicalConfigPath(dst, parts)
		return nil
	}
	return setCanonicalConfigPath(dst, parts, jsonx.DeepCopy(value))
}

func orEmptyMap(m *jsonx.OrderedMap) *jsonx.OrderedMap {
	if m == nil {
		return jsonx.NewOrderedMap()
	}
	return m
}

// recordMapJSON is one map's canonical snapshot form as raw JSON for the record file.
func recordMapJSON(m *jsonx.OrderedMap) (json.RawMessage, error) {
	s, err := SnapshotJSON(m)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(s), nil
}

func decodeRecordMap(raw json.RawMessage) (*jsonx.OrderedMap, error) {
	if len(raw) == 0 {
		return nil, errors.New("effective-config record map is missing")
	}
	v, err := jsonx.Decode(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return nil, errors.New("effective-config record map is not an object")
	}
	return m, nil
}

func loadEffectiveConfigRecord(cname string) (effectiveConfigRecord, error) {
	var rec effectiveConfigRecord
	data, err := os.ReadFile(EffectiveConfigRecordPath(cname))
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, fmt.Errorf("%s: %w", EffectiveConfigRecordPath(cname), err)
	}
	return rec, nil
}

// effectiveConfigWriteFault, when set by FailEffectiveConfigWritesForTest, makes every record write
// fail with it while reads keep working, so a test can exercise the write-failure path (ZRL-D12).
var effectiveConfigWriteFault error

// FailEffectiveConfigWritesForTest makes every effective-config record write fail with err until
// the returned restore runs. Reads are unaffected.
func FailEffectiveConfigWritesForTest(err error) (restore func()) {
	prev := effectiveConfigWriteFault
	effectiveConfigWriteFault = err
	return func() { effectiveConfigWriteFault = prev }
}

// writeEffectiveConfigFile writes the record 0600 in a 0700 directory, through a temporary file
// renamed into place, so a reader never sees a torn record.
func writeEffectiveConfigFile(cname string, rec effectiveConfigRecord) error {
	if effectiveConfigWriteFault != nil {
		return effectiveConfigWriteFault
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(EffectiveConfigRecordPath(cname))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("could not make %s private to you: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".record-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, EffectiveConfigRecordPath(cname))
}
