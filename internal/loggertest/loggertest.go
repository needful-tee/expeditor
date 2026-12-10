// Package loggertest provides a [slog.Logger] for use in tests.
package loggertest

import (
	"log/slog"
	"testing"

	"github.com/lmittmann/tint"
)

// New returns a new debug-level [slog.Logger] which writes to the output stream of the given
// test (see [testing.TB.Output]). This attributes log lines to the test that emitted them, even
// when tests run in parallel, and shows them only when that test fails or in verbose mode.
//
// Don't use the returned logger after the test function and all its parents
// have returned, because writing to a completed test's output stream panics.
func New(tb testing.TB) *slog.Logger {
	tb.Helper()

	opts := &tint.Options{AddSource: true, Level: slog.LevelDebug, TimeFormat: "15:04:05.000", NoColor: true}
	return slog.New(tint.NewTextHandler(tb.Output(), opts))
}
