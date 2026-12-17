package command

import (
	"errors"
	"testing"
)

func TestOutputLimit(t *testing.T) {
	got, err := LimitedOutput(t.Context(), 4, "printf", "abc\n")
	if err != nil || got != "abc\n" {
		t.Fatalf("exact limit: %q, %v", got, err)
	}
	if _, err := LimitedOutput(t.Context(), 3, "printf", "abc\n"); !errors.Is(err, ErrOutputLimit) {
		t.Fatalf("overflow: %v", err)
	}
}
