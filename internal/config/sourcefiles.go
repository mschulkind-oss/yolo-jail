package config

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
)

// SourceFile is one config file a load read: its path and the SHA-256 of the bytes it read.
type SourceFile struct{ Path, SHA256 string }

// Files lists every file s's load read, once each, sorted by path. A file that holds no keys is
// listed, because its root node names it. A nil Sources lists nothing.
func (s *Sources) Files() []SourceFile {
	if s == nil {
		return nil
	}
	nodes := map[*srcNode]bool{}
	files := map[SourceFile]bool{}
	var walk func(n *srcNode)
	walk = func(n *srcNode) {
		if n == nil || nodes[n] {
			return
		}
		nodes[n] = true
		for _, w := range n.writers {
			if w.file != nil {
				sum := sha256.Sum256(w.file.data)
				files[SourceFile{Path: w.file.path, SHA256: hex.EncodeToString(sum[:])}] = true
			}
		}
		for _, k := range n.keys {
			walk(k)
		}
		for _, e := range n.elems {
			walk(e)
		}
	}
	walk(s.root)
	out := make([]SourceFile, 0, len(files))
	for f := range files {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path || out[i].Path == out[j].Path && out[i].SHA256 < out[j].SHA256
	})
	return out
}
