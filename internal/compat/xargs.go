package compat

import (
	"errors"
	"strings"
	"unicode"
)

var (
	// ErrUnmatchedQuote is returned when input contains an unclosed single or double quote.
	ErrUnmatchedQuote = errors.New("unmatched quote in xargs input")
	// ErrTrailingEscape is returned when input ends with an unescaped backslash.
	ErrTrailingEscape = errors.New("trailing backslash escape in xargs input")
)

// SplitXargs splits a string into arguments using xargs -n1 compatible quoting rules (NB-D11).
// It honors whitespace delimiters, single quotes, double quotes, and backslash escaping.
func SplitXargs(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inArg := false

	inSingle := false
	inDouble := false

	runes := []rune(s)
	n := len(runes)

	for i := 0; i < n; i++ {
		r := runes[i]

		if inSingle {
			if r == '\'' {
				inSingle = false
			} else {
				cur.WriteRune(r)
			}
			continue
		}

		if inDouble {
			if r == '"' {
				inDouble = false
			} else if r == '\\' {
				if i+1 >= n {
					return nil, ErrTrailingEscape
				}
				i++
				next := runes[i]
				// Inside double quotes, xargs escapes backslash, double-quote, or newline/whitespace.
				cur.WriteRune(next)
			} else {
				cur.WriteRune(r)
			}
			continue
		}

		// Outside quotes
		if r == '\\' {
			if i+1 >= n {
				return nil, ErrTrailingEscape
			}
			i++
			next := runes[i]
			cur.WriteRune(next)
			inArg = true
			continue
		}

		if r == '\'' {
			inSingle = true
			inArg = true
			continue
		}

		if r == '"' {
			inDouble = true
			inArg = true
			continue
		}

		if unicode.IsSpace(r) {
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
			continue
		}

		cur.WriteRune(r)
		inArg = true
	}

	if inSingle || inDouble {
		return nil, ErrUnmatchedQuote
	}

	if inArg {
		args = append(args, cur.String())
	}

	return args, nil
}
