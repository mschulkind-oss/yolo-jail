package run

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"reflect"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
)

// briefingGateName is the briefing gate's record: one file directly under the jail's staging dir,
// beside the skills gate's record (jailcontent's stagingRecordName), never inside a destination.
const briefingGateName = ".briefing-gate.json"

// briefingGateFormat is bumped whenever the digest or the record changes shape; a record of
// another format is not a match.
const briefingGateFormat = 1

// briefingGateRecord maps each destination's staged file name to the input digest the last
// composition of it used, and the hash of the bytes that composition wrote.
type briefingGateRecord struct {
	Format  int                          `json:"format"`
	Entries map[string]briefingGateEntry `json:"entries"`
}

type briefingGateEntry struct {
	Digest  string `json:"digest"`
	Content string `json:"content"`
}

// briefingGateParts is the part of a destination's composition the gate digests: every
// BriefingParts field except Base, whose input is the BriefingInput the gate digests as well.
type briefingGateParts struct {
	HostFile   string
	Extra      string
	Sections   []jailcontent.BriefingSection
	Provenance bool
	Stamp      *jailcontent.BriefingStamp
}

// briefingGateDigest digests every input a destination's composed briefing depends on: the
// running executable (the composer), the destination's identity and staged path, the full
// BriefingInput, and the BriefingParts other than Base. The json:"-" fields of BriefingInput
// (InlineTopics and MechanicsSkillPath) are not part of its JSON encoding, so they are written
// explicitly. ok is false when an input cannot be encoded or the executable cannot be read, and
// the destination then composes as it always did.
func briefingGateDigest(in jailcontent.BriefingInput, parts jailcontent.BriefingParts,
	d briefingDest, stagingPath string) (string, bool) {
	exe, size, modTime, inode, ok := jailcontent.ExecutableIdentity()
	if !ok {
		return "", false
	}
	inJSON, err := json.Marshal(in)
	if err != nil {
		return "", false
	}
	partsJSON, err := json.Marshal(briefingGateParts{HostFile: parts.HostFile, Extra: parts.Extra,
		Sections: parts.Sections, Provenance: parts.Provenance, Stamp: parts.Stamp})
	if err != nil {
		return "", false
	}
	h := sha256.New()
	w := gateWriter{h}
	w.str("format")
	w.str(fmt.Sprint(briefingGateFormat))
	w.str("composer")
	w.str(exe)
	w.str(fmt.Sprint(size, modTime, inode))
	w.str("dest")
	w.str(d.Into)
	w.str(d.After)
	w.str(d.Agent)
	w.str(stagingPath)
	w.str("input")
	w.str(string(inJSON))
	w.str("inline-topics")
	w.str(fmt.Sprint(in.InlineTopics))
	w.str("mechanics-path")
	w.str(in.MechanicsSkillPath)
	w.str("parts")
	w.str(string(partsJSON))
	return fmt.Sprintf("%x", h.Sum(nil)), true
}

// gateWriter writes length-prefixed fields, so no two different inputs digest alike.
type gateWriter struct{ h hash.Hash }

func (g gateWriter) str(s string) { fmt.Fprintf(g.h, "%d:%s;", len(s), s) }

// briefingContentHash is the hash of a composed briefing's bytes, as the record keeps it.
func briefingContentHash(content string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
}

// readBriefingGate returns the record the last composition left, or an empty one when it is
// missing, unreadable or of another format. A missing record is a rebuild, never an error.
func readBriefingGate(staging string) map[string]briefingGateEntry {
	data, err := os.ReadFile(filepath.Join(staging, briefingGateName))
	if err != nil {
		return nil
	}
	var rec briefingGateRecord
	if json.Unmarshal(data, &rec) != nil || rec.Format != briefingGateFormat {
		return nil
	}
	return rec.Entries
}

// writeBriefingGate records a complete publish by rename, so a reader sees the old record or the
// new one. The caller ignores an error: a missing record costs one recomposition, never a failed
// entry.
func writeBriefingGate(staging string, prior, entries map[string]briefingGateEntry) error {
	// An unchanged record is left in place: a rename would give a live bind of it a new inode.
	if reflect.DeepEqual(prior, entries) {
		return nil
	}
	data, err := json.Marshal(briefingGateRecord{Format: briefingGateFormat, Entries: entries})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(staging, briefingGateName+".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(staging, briefingGateName)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// reusableBriefing returns the staged bytes of one destination when the gate matches: the record
// has this destination with the same input digest, and the staged file still holds the bytes that
// composition wrote. Any other state is not a match, so the destination composes.
func reusableBriefing(prior map[string]briefingGateEntry, name, digest, stagingPath string) (string, bool) {
	entry, ok := prior[name]
	if !ok || entry.Digest != digest {
		return "", false
	}
	data, err := os.ReadFile(stagingPath)
	if err != nil {
		return "", false
	}
	if briefingContentHash(string(data)) != entry.Content {
		return "", false
	}
	return string(data), true
}

// withBase is the composer's input: the destination's parts with its base body.
func withBase(p jailcontent.BriefingParts, base string) jailcontent.BriefingParts {
	p.Base = base
	return p
}

// composeBriefingFileSeam is the composer a destination's briefing goes through when the gate does
// not reuse it; tests swap it to count compositions.
var composeBriefingFileSeam = jailcontent.ComposeBriefingFile
