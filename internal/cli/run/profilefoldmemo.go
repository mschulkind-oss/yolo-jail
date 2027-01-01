package run

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// profileFoldMemo holds the profileFold results of one process. The early config check and the
// main launch compose the same environment twice (earlyconfigapproval.go validates on a copy of
// the Options), and the fold is pure in its inputs, so the second call reuses the first's answer.
// The memo is a pointer on Options, so the disposable copy the early check makes shares it.
type profileFoldMemo struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]config.ProfileFold
	// computes counts the folds actually run, so a test can tell a hit from a miss.
	computes int
}

// profileFoldKeyPack is one pack's share of the memo key: its name, the derive.lua source that
// decides its provider surfaces (packload.DeriveScript reads it from the pack's own copy), and its
// whole declaration. The name alone is never enough: early check and launch may read different
// pack copies of the same name.
type profileFoldKeyPack struct {
	Name   string `json:"name"`
	Derive string `json:"derive"`
	// Decl is canonicalDump of the whole declaration. It is not json.Marshal: the manifest hides
	// fields from JSON (`json:"-"`), and a change to one of them must still miss.
	Decl string `json:"decl"`
}

// profileFoldKeyInput is everything profileFold reads, in the form the key hashes.
type profileFoldKeyInput struct {
	Runtime string                  `json:"runtime"`
	Config  string                  `json:"config"`
	Flags   config.ProfileSelection `json:"flags"`
	Packs   []profileFoldKeyPack    `json:"packs"`
}

// ensureProfileMemo gives o a memo if it has none. The early check calls it before copying o, so
// the copy and the launch share one memo.
func (o *Options) ensureProfileMemo() {
	if o.profileMemo == nil {
		o.profileMemo = &profileFoldMemo{entries: map[[sha256.Size]byte]config.ProfileFold{}}
	}
}

// profileFoldKey is the memo key for one call, or false when an input cannot be encoded (the
// call then folds without the memo).
func (o *Options) profileFoldKey(cfg *jsonx.OrderedMap, packs []*packload.Pack) ([sha256.Size]byte, bool) {
	var zero [sha256.Size]byte
	cfgText, err := jsonx.DumpsCompact(cfg)
	if err != nil {
		return zero, false
	}
	in := profileFoldKeyInput{Runtime: o.runtime, Config: cfgText, Flags: o.ProfileFlags()}
	for _, p := range packs {
		decl, err := canonicalDump(reflect.ValueOf(p.Decl), 0)
		if err != nil {
			return zero, false
		}
		in.Packs = append(in.Packs, profileFoldKeyPack{Name: p.Name, Derive: packload.DeriveScript(p), Decl: decl})
	}
	b, err := json.Marshal(in)
	if err != nil {
		return zero, false
	}
	return sha256.Sum256(b), true
}

// copyProfileFold is a ProfileFold sharing no mutable state with f, so a caller may change what it
// gets back without changing the memo.
func copyProfileFold(f config.ProfileFold) config.ProfileFold {
	out := f
	out.Table = jsonx.DeepCopyMap(f.Table)
	out.BareList = slices.Clone(f.BareList)
	out.Whole = slices.Clone(f.Whole)
	out.Narrowed = slices.Clone(f.Narrowed)
	if f.Origins != nil {
		out.Origins = make(map[string]config.ProfileOrigin, len(f.Origins))
		for k, v := range f.Origins {
			out.Origins[k] = v
		}
	}
	return out
}

// foldProfilesUncached is the fold itself, with no memo.
func (o *Options) foldProfilesUncached(cfg *jsonx.OrderedMap, packs []*packload.Pack) config.ProfileFold {
	return config.FoldProfiles(config.ReceiversOf(packs), config.ConfigActiveSelection(cfg),
		o.ProfileFlags())
}

// memoProfileFold is profileFold's memoized path: a hit returns a copy of the stored fold, a miss
// folds and stores a copy. A call whose inputs cannot be keyed, or an Options with no memo, folds
// without one.
func (o *Options) memoProfileFold(cfg *jsonx.OrderedMap, packs []*packload.Pack) config.ProfileFold {
	m := o.profileMemo
	key, ok := o.profileFoldKey(cfg, packs)
	if m == nil || !ok {
		return o.foldProfilesUncached(cfg, packs)
	}
	m.mu.Lock()
	stored, hit := m.entries[key]
	m.mu.Unlock()
	if hit {
		return copyProfileFold(stored)
	}
	fold := o.foldProfilesUncached(cfg, packs)
	m.mu.Lock()
	m.computes++
	m.entries[key] = copyProfileFold(fold)
	m.mu.Unlock()
	return fold
}

// canonicalDump writes every value reachable from v, unexported and `json:"-"` fields included,
// in a fixed order (map keys sorted), so equal values give equal text and a changed field never
// does. A value it cannot write (a func, a channel, a cycle) is an error: the call then folds
// without the memo.
func canonicalDump(v reflect.Value, depth int) (string, error) {
	var b strings.Builder
	if err := writeCanonical(&b, v, depth); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeCanonical(b *strings.Builder, v reflect.Value, depth int) error {
	const maxDepth = 64
	if depth > maxDepth {
		return errors.New("declaration nests too deep to key")
	}
	if !v.IsValid() {
		b.WriteString("nil;")
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			b.WriteString("nil;")
			return nil
		}
		if v.Kind() == reflect.Interface {
			b.WriteString(v.Elem().Type().String() + ":")
		}
		return writeCanonical(b, v.Elem(), depth+1)
	case reflect.Struct:
		b.WriteString("{")
		for i := 0; i < v.NumField(); i++ {
			b.WriteString(v.Type().Field(i).Name + "=")
			if err := writeCanonical(b, v.Field(i), depth+1); err != nil {
				return err
			}
		}
		b.WriteString("}")
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			b.WriteString("nil;")
			return nil
		}
		b.WriteString("[")
		for i := 0; i < v.Len(); i++ {
			if err := writeCanonical(b, v.Index(i), depth+1); err != nil {
				return err
			}
		}
		b.WriteString("]")
	case reflect.Map:
		if v.IsNil() {
			b.WriteString("nil;")
			return nil
		}
		type kv struct{ k, v string }
		var entries []kv
		iter := v.MapRange()
		for iter.Next() {
			var kb, vb strings.Builder
			if err := writeCanonical(&kb, iter.Key(), depth+1); err != nil {
				return err
			}
			if err := writeCanonical(&vb, iter.Value(), depth+1); err != nil {
				return err
			}
			entries = append(entries, kv{kb.String(), vb.String()})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].k < entries[j].k })
		b.WriteString("map{")
		for _, e := range entries {
			b.WriteString(e.k + "=>" + e.v + ";")
		}
		b.WriteString("}")
	case reflect.String:
		b.WriteString(strconv.Quote(v.String()) + ";")
	case reflect.Bool:
		b.WriteString(strconv.FormatBool(v.Bool()) + ";")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		b.WriteString(strconv.FormatInt(v.Int(), 10) + ";")
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		b.WriteString(strconv.FormatUint(v.Uint(), 10) + ";")
	case reflect.Float32, reflect.Float64:
		b.WriteString(strconv.FormatFloat(v.Float(), 'g', -1, 64) + ";")
	default:
		return fmt.Errorf("declaration holds a %s, which has no canonical form", v.Kind())
	}
	return nil
}
