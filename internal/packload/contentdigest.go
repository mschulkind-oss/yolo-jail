package packload

// contentdigest.go is the one digest of a pack's staged directory. The attach diff compares a
// running jail's tree against a fresh resolution with it, and config.ResolvePack takes the same
// digest of a `local` clone's snapshot before the snapshot is removed, so both sides agree
// byte for byte.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

// DigestFilter is the only/exclude/symlink selection a pack's staged copy applied, so an unstaged
// tree digests the same as that copy.
type DigestFilter struct {
	Only, Exclude  []string
	FollowSymlinks bool
}

// ContentDigest hashes one pack's staged directory: every entry's path, its type, a file's
// execute bit and its bytes. Two packs with the same digest render the same jail.
func ContentDigest(root string) (string, error) {
	d, _, err := ContentDigests(root, nil)
	return d, err
}

// sourceDigest is one source directory's treedigest stream; h is nil once it cannot be answered.
type sourceDigest struct {
	h    hash.Hash
	seen bool
}

func (s *sourceDigest) write(format string, args ...any) {
	if s.h != nil {
		fmt.Fprintf(s.h, format, args...)
	}
}

// ContentDigests is ContentDigest and, from the same single read of root, PackTreeDigest of each of
// its directories named in sources (slash-separated, relative to root), keyed as sources names them.
// One this pass cannot answer for is left out: a path that is absent, is not a directory or is
// reached through a link, or one holding a `.git` directory, which ContentDigest does not read.
func ContentDigests(root string, sources []string) (string, map[string]string, error) {
	trees := map[string]*sourceDigest{}
	for _, s := range sources {
		trees[s] = &sourceDigest{h: sha256.New()}
	}
	h := sha256.New()
	// each calls fn for every source directory holding rel, with rel's path inside it.
	each := func(rel string, fn func(s *sourceDigest, sub string)) {
		for dir, s := range trees {
			sub := rel
			if d := path.Clean(dir); d != "." {
				if rel != d && !strings.HasPrefix(rel, d+"/") {
					continue
				}
				if sub = strings.TrimPrefix(rel[len(d):], "/"); sub == "" {
					sub = "."
				}
			}
			first, _, _ := strings.Cut(sub, "/")
			if !packTreeDigestSkip[first] {
				fn(s, sub)
			}
		}
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.IsDir():
			if d.Name() == ".git" && rel != "." {
				each(rel, func(s *sourceDigest, _ string) { s.h = nil })
				return filepath.SkipDir
			}
			fmt.Fprintf(h, "d %s\n", rel)
			each(rel, func(s *sourceDigest, sub string) {
				s.seen = s.seen || sub == "."
				s.write("d %s\n", sub)
			})
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "l %s %s\n", rel, target)
			each(rel, func(s *sourceDigest, sub string) { s.write("l %s %s\n", sub, target) })
		default:
			info, err := d.Info()
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "f %s %t %d\n", rel, info.Mode().Perm()&0o111 != 0, info.Size())
			to := []io.Writer{h}
			each(rel, func(s *sourceDigest, sub string) {
				s.write("f %s %o\n", sub, info.Mode().Perm()&0o111)
				if s.h != nil {
					to = append(to, s.h)
				}
			})
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(io.MultiWriter(to...), f)
			_ = f.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	var digests map[string]string
	for dir, s := range trees {
		if s.seen && s.h != nil {
			if digests == nil {
				digests = map[string]string{}
			}
			digests[dir] = hex.EncodeToString(s.h.Sum(nil))
		}
	}
	return hex.EncodeToString(h.Sum(nil)), digests, nil
}

// StagedContentDigest computes the same digest as ContentDigest on a staged copy of
// root, skipping .git and node_modules and applying only/exclude/followSymlinks so an unstaged
// declaration-mode pack compares identically to a staged pack tree.
func StagedContentDigest(root string, f DigestFilter) (string, error) {
	if len(f.Only) == 0 && len(f.Exclude) == 0 && !f.FollowSymlinks {
		// Fast check: if no .git or node_modules exist, packContentDigest is exact and avoids
		// buffering paths. If .git or node_modules exist, fall through to the filtered walk.
		hasIgnored := false
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if (name == ".git" || name == "node_modules") && (d.IsDir() || d.Type()&fs.ModeSymlink != 0) {
				hasIgnored = true
				return filepath.SkipAll
			}
			return nil
		})
		if !hasIgnored {
			return ContentDigest(root)
		}
	}
	type fileEntry struct {
		rel      string
		execBit  bool
		size     int64
		readPath string
	}
	var files []fileEntry
	dirs := map[string]bool{".": true}
	var walkDir func(dir, prefix string) error
	walkDir = func(dir, prefix string) error {
		return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			sub, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			if sub == "." {
				return nil
			}
			rel := filepath.ToSlash(sub)
			if prefix != "" {
				rel = prefix + "/" + rel
			}
			name := d.Name()
			if d.IsDir() && name == ".git" {
				return filepath.SkipDir
			}
			if name == "node_modules" && (d.IsDir() || d.Type()&fs.ModeSymlink != 0) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			var info fs.FileInfo
			if d.Type()&fs.ModeSymlink != 0 {
				if f.FollowSymlinks {
					st, err := os.Stat(p)
					if err != nil {
						return err
					}
					if st.IsDir() {
						return walkDir(p, rel)
					}
					info = st
				} else {
					st, err := os.Stat(p)
					if err != nil {
						return err
					}
					info = st
				}
			} else {
				info, err = d.Info()
				if err != nil {
					return err
				}
			}
			if !packstage.Matches(rel, f.Only, f.Exclude) {
				return nil
			}
			files = append(files, fileEntry{
				rel:      rel,
				execBit:  info.Mode().Perm()&0o111 != 0,
				size:     info.Size(),
				readPath: p,
			})
			for cur := filepath.ToSlash(filepath.Dir(rel)); cur != "." && cur != ""; cur = filepath.ToSlash(filepath.Dir(cur)) {
				dirs[cur] = true
			}
			return nil
		})
	}
	if err := walkDir(root, ""); err != nil {
		return "", err
	}
	type node struct {
		rel   string
		isDir bool
		file  fileEntry
	}
	nodes := make([]node, 0, len(dirs)+len(files))
	for d := range dirs {
		nodes = append(nodes, node{rel: d, isDir: true})
	}
	for _, f := range files {
		nodes = append(nodes, node{rel: f.rel, file: f})
	}
	sort.Slice(nodes, func(i, j int) bool {
		return compareRelPaths(nodes[i].rel, nodes[j].rel)
	})
	h := sha256.New()
	for _, n := range nodes {
		if n.isDir {
			fmt.Fprintf(h, "d %s\n", n.rel)
			continue
		}
		fmt.Fprintf(h, "f %s %t %d\n", n.file.rel, n.file.execBit, n.file.size)
		f, err := os.Open(n.file.readPath)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(h, f)
		_ = f.Close()
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func compareRelPaths(a, b string) bool {
	if a == "." {
		return b != "."
	}
	if b == "." {
		return false
	}
	sa := strings.Split(a, "/")
	sb := strings.Split(b, "/")
	for i := 0; i < len(sa) && i < len(sb); i++ {
		if sa[i] != sb[i] {
			return sa[i] < sb[i]
		}
	}
	return len(sa) < len(sb)
}
