package shquote

import (
	"fmt"
	"strings"
	"testing"
)

// FuzzQuoteJoin keeps Quote and Join infallible (FZ-D3 in docs/reference/tcb-fuzzing.md):
// neither returns an error or panics on any input. For NUL-free arguments an independent
// POSIX tokenizer, written here and sharing nothing with the package, parses Join(args) back
// to args byte for byte. For arguments holding a NUL the shell cannot carry the byte, so the
// target asserts only no panic and single-quote wrapping. In both cases no byte of the output
// outside a quoted region is anything but a safe character or the separating space.
func FuzzQuoteJoin(f *testing.F) {
	for _, s := range []string{
		"", "plain", "a b", "it's", "$HOME", "`id`", "a;b|c&d", "\"q\"", "back\\slash",
		"new\nline\x1ftab\t", "'", "''", "'\"'\"'", "ünï", "a\x00b", "\x00", "*?[x]{y}~#!",
		"a\x1fb\x1f\x1f", "-n", "=x", "x=y z",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		args := strings.Split(s, "\x1f")
		hasNUL := strings.Contains(s, "\x00")

		joined := Join(args)
		for _, a := range args {
			q := Quote(a)
			if q == "" {
				t.Fatalf("Quote(%q) is empty", a)
			}
			if q != a && (!strings.HasPrefix(q, "'") || !strings.HasSuffix(q, "'") || len(q) < 2) {
				t.Fatalf("Quote(%q) = %q: a changed word is not single-quote wrapped", a, q)
			}
			if strings.ContainsRune(a, 0) && q == a {
				t.Fatalf("Quote(%q) left a NUL unquoted", a)
			}
		}
		if err := onlyQuotedOrSafe(joined); err != nil {
			t.Fatalf("Join(%q) = %q: %v", args, joined, err)
		}
		if hasNUL {
			return
		}
		got, err := posixSplit(joined)
		if err != nil {
			t.Fatalf("Join(%q) = %q does not tokenize: %v", args, joined, err)
		}
		if len(got) != len(args) {
			t.Fatalf("Join(%q) = %q tokenizes to %q", args, joined, got)
		}
		for i := range args {
			if got[i] != args[i] {
				t.Fatalf("Join(%q) = %q: word %d is %q, want %q", args, joined, i, got[i], args[i])
			}
		}
	})
}

// posixSplit is a small independent POSIX word splitter: unquoted blanks separate words,
// single quotes are literal, double quotes honor backslash before $ ` " \ and newline, and an
// unquoted backslash escapes the next byte. Unquoted metacharacters are an error rather than
// being interpreted, so a Join that leaves one bare fails the target.
func posixSplit(s string) ([]string, error) {
	var words []string
	var cur []byte
	inWord := false
	flush := func() {
		if inWord {
			words = append(words, string(cur))
		}
		cur, inWord = nil, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			flush()
		case c == '\'':
			inWord = true
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, fmt.Errorf("unterminated single quote at %d", i)
			}
			cur = append(cur, s[i+1:i+1+j]...)
			i += j + 1
		case c == '"':
			inWord = true
			i++
			for ; ; i++ {
				if i >= len(s) {
					return nil, fmt.Errorf("unterminated double quote")
				}
				if s[i] == '"' {
					break
				}
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
					i++
				}
				cur = append(cur, s[i])
			}
		case c == '\\':
			if i+1 >= len(s) {
				return nil, fmt.Errorf("trailing backslash")
			}
			inWord = true
			i++
			cur = append(cur, s[i])
		case strings.IndexByte("|&;<>()$`*?[]#~!{}=%", c) >= 0 && !isSafe(rune(c)):
			return nil, fmt.Errorf("unquoted metacharacter %q at %d", c, i)
		default:
			if !isSafe(rune(c)) {
				return nil, fmt.Errorf("unquoted unsafe byte %q at %d", c, i)
			}
			inWord = true
			cur = append(cur, c)
		}
	}
	flush()
	return words, nil
}

// onlyQuotedOrSafe checks that every byte outside a quoted region is a safe character or the
// single space Join puts between words.
func onlyQuotedOrSafe(s string) error {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return fmt.Errorf("unterminated single quote at %d", i)
			}
			i += j + 1
		case '"':
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
			if i >= len(s) {
				return fmt.Errorf("unterminated double quote")
			}
		case ' ':
		default:
			if c >= 0x80 || !isSafe(rune(c)) {
				return fmt.Errorf("byte %q at %d is unquoted and unsafe", c, i)
			}
		}
	}
	return nil
}
