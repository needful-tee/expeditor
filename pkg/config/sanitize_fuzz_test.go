package config_test

import (
	"strings"
	"testing"

	"needful-t.ee/expeditor/pkg/config"
)

func FuzzSanitize(f *testing.F) {
	for _, seed := range []string{
		"",
		"application/json",
		"line 1\r\nline 2\tend\x00",
		"\u00e9t\u00e9 \u20ac \U0001f31e \u202e",
		"a\xffb\xc0\x80c\xc3",
		strings.Repeat("~", 2*config.MaxSanitizedLen),
		strings.Repeat("a", config.MaxSanitizedLen-1) + "\U0001f31e" + "a",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, s string) {
		var want []byte
		for i := range min(len(s), config.MaxSanitizedLen) {
			if ' ' <= s[i] && s[i] <= '~' {
				want = append(want, s[i])
			}
		}

		if got := config.Sanitize(s); got != string(want) {
			t.Errorf("Sanitize(%q) = %q, want %q", s, got, want)
		}
	})
}
