package dummy

import (
	"testing"
)

func TestHello(t *testing.T) {
	t.Parallel()
	want := "Hello, world!"
	if got := Hello(); got != want {
		t.Errorf("Hello() = %q, want %q", got, want)
	}
}
