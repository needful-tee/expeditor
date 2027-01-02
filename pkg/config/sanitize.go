package config

import (
	"strings"
)

// MaxSanitizedLen is the maximum byte size of an untrusted input string after sanitization.
const MaxSanitizedLen = 80

// CodeQL's log injection query recognizes a sanitizer by its replacement of "\n" or "\r", so [Sanitize] replaces
// them explicitly. This is redundant, because [Sanitize] also removes everything that isn't printable ASCII.
// See https://codeql.github.com/codeql-query-help/go/go-log-injection/.
var lineBreaks = strings.NewReplacer("\n", "", "\r", "")

// Sanitize truncates and filters an untrusted input string, so it's safe to log and use as an opaque value.
//
// It keeps at most the first [MaxSanitizedLen] bytes, and then strips every byte that isn't a printable ASCII
// character, so the result can't forge or flood log records, and can't hide or manipulate text with special
// characters. Truncating first keeps the filtering cost independent of the string's size, which we do not
// fully control. The result is therefore shorter when any of the bytes within the limit are stripped.
//
// The result is clean, but not necessarily valid: it can still hold characters that have a special meaning in a path,
// a query, or a command, and removing bytes can turn different inputs into the same result. A caller that uses the
// result, and doesn't just log it, must still validate its format. Sanitize returns an input that is already clean
// as it is, so such a caller can start by rejecting any input that Sanitize changes.
func Sanitize(s string) string {
	s = lineBreaks.Replace(s[:min(len(s), MaxSanitizedLen)])
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, s)
}
