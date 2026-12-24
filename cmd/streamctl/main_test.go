package main

import (
	"errors"
	"testing"
)

// swm reads one line per command, so the rest of a longer one would be lost
// without a word.
func TestMultiLineCommand(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir()) // away from the swm this may run under
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	err := run("spawn", []string{"echo one\necho two"})
	if ue := (usageError{}); !errors.As(err, &ue) {
		t.Errorf("run = %v, want a usage error", err)
	}
}
