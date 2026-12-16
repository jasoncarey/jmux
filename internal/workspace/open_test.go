package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdapterArguments(t *testing.T) {
	dir := t.TempDir()
	adapter := filepath.Join(dir, "setup")
	out := filepath.Join(dir, "result")
	t.Setenv("JMUX_WORKTREE", adapter)
	t.Setenv("OUT", out)
	if err := os.WriteFile(adapter, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$OUT\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := Open("some path", "fix/$example", "client"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "some path\nfix/$example\nclient\n" {
		t.Fatal(string(got), err)
	}
}
