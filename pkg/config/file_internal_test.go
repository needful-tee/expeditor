package config

import (
	"errors"
	"testing"
	"testing/fstest"

	"needful-t.ee/expeditor/internal/fakefs"
)

func TestParseFileStatFailure(t *testing.T) {
	t.Parallel()

	errStat := errors.New("simulated stat failure")
	fsys := fakefs.StatError(fstest.MapFS{"expo.toml": {}}, errStat)

	got, err := parseFile(fsys.Open, "expo.toml", true)
	if !errors.Is(err, errStat) {
		t.Errorf("parseFile() error = %v, want %v", err, errStat)
	}
	if got != nil {
		t.Errorf("parseFile() = %+v, want nil", got)
	}
}
