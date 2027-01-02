package config_test

import (
	"strings"
	"testing"

	"needful-t.ee/expeditor/pkg/config"
)

func TestSanitize(t *testing.T) {
	t.Parallel()

	const limit = config.MaxSanitizedLen
	a := strings.Repeat("a", 2*limit)

	// All the printable ASCII characters (95, more than the limit), and all the ASCII control characters.
	var printable, controls strings.Builder
	for c := byte(' '); c <= '~'; c++ {
		printable.WriteByte(c)
	}
	for c := range byte(' ') {
		controls.WriteByte(c)
	}
	controls.WriteByte(0x7f)
	ascii := printable.String()

	tests := []struct {
		name string
		s    string
		want string
	}{
		// Printable ASCII characters stay as they are.
		{name: "empty"},
		{name: "first_printable_characters", s: ascii[:limit], want: ascii[:limit]},
		{name: "last_printable_characters", s: ascii[len(ascii)-limit:], want: ascii[len(ascii)-limit:]},

		// Everything else is removed. The first and last printable characters are next to control characters.
		{name: "all_control_characters", s: controls.String()},
		{name: "neighbors_of_printable_characters", s: "\x1f ~\x7f", want: " ~"},
		{name: "line_breaks", s: "line 1\r\nline 2\u2028line 3", want: "line 1line 2line 3"},
		{name: "c1_control_character", s: "a\u009bb", want: "ab"},
		{name: "non_ascii_characters", s: "\u00e9t\u00e9 \u20ac \U0001f31e", want: "t  "},
		{name: "invisible_characters", s: "a\u200bb\u202ec\ufeff", want: "abc"}, // Zero width, and right-to-left override.
		{name: "invalid_utf8", s: "a\xffb\xc0\x80c\xc3", want: "abc"},           // The middle one is an overlong null.

		// The size limit is in bytes, and applies first: what is removed within it shortens the result.
		{name: "longest_whole", s: a[:limit], want: a[:limit]},
		{name: "one_byte_too_long", s: a[:limit+1], want: a[:limit]},
		{name: "removed_character_within_limit", s: a[:limit-2] + "\u00e9" + a, want: a[:limit-2]},
		{name: "character_split_by_limit", s: a[:limit-1] + "\U0001f31e" + a, want: a[:limit-1]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := config.Sanitize(tt.s); got != tt.want {
				t.Errorf("Sanitize() = %q (%d bytes), want %q (%d bytes)", got, len(got), tt.want, len(tt.want))
			}
		})
	}
}
