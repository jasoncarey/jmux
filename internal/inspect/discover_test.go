package inspect

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".github/workflows"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"AGENTS.md":                 "Run `make verify` and `make verify` again.\n",
		"README.md":                 "```sh\n$ go test ./...\nmake deploy\n```\n",
		"Makefile":                  ".PHONY: verify\ntest := a variable\nverify lint: prep\n\t@make test\n",
		".github/workflows/ci.yml":  "steps:\n  - run: 'make verify'\n  - run: |\n      go test ./...\n      go vet ./...\n  - run: make check && echo ok\n",
		".github/workflows/ui.yaml": "- run: npm test\n- run: make ${{ matrix.target }}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "unavailable"), filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	got, err := discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.instructions, []string{"AGENTS.md", "README.md"}) {
		t.Fatal(got.instructions)
	}
	want := map[string][]string{
		"make verify":   {"AGENTS.md:1", "Makefile:3", ".github/workflows/ci.yml:2"},
		"make lint":     {"Makefile:3"},
		"go test ./...": {"README.md:2", ".github/workflows/ci.yml:4"},
		"go vet ./...":  {".github/workflows/ci.yml:5"},
		"npm test":      {".github/workflows/ui.yaml:1"},
	}
	if !reflect.DeepEqual(got.sources, want) {
		t.Fatalf("got %v, want %v", got.sources, want)
	}
}

func TestLinkedSources(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	for name, body := range map[string]string{
		filepath.Join(dir, "AGENTS.md"):  "make verify\n",
		filepath.Join(dir, "targets.mk"): "test:\n",
		filepath.Join(outside, "notes"):  "make lint\n",
	} {
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{
		"CLAUDE.md": "AGENTS.md",
		"Makefile":  filepath.Join(dir, "targets.mk"),
		"README.md": filepath.Join(outside, "notes"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	d, err := discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.instructions, []string{"AGENTS.md", "CLAUDE.md"}) {
		t.Error(d.instructions)
	}
	want := map[string][]string{"make verify": {"AGENTS.md:1", "CLAUDE.md:1"}, "make test": {"Makefile:1"}}
	if !reflect.DeepEqual(d.sources, want) {
		t.Fatalf("got %v, want %v", d.sources, want)
	}
}

func TestOutsideWorkflows(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	if err := os.Mkdir(filepath.Join(other, "workflows"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "workflows/outside.yml"), []byte("run: make lint"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, ".github")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("test:"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := discover(dir)
	if err != nil || len(d.warnings) != 1 || len(d.sources) != 1 || len(d.sources["make test"]) != 1 {
		t.Fatal(d, err)
	}
}

func TestWorkflowBlockHeaders(t *testing.T) {
	for _, marker := range []string{"|", "|-", ">", ">-", "|+", "|2", ">2-", "| # note", ">+2 # note"} {
		d := discovery{sources: map[string][]string{}}
		parse := d.workflow()
		parse("  - run: "+marker, "ci.yml:1")
		parse("      go test ./...", "ci.yml:2")
		parse("  - name: next", "ci.yml:3")
		parse("      make lint", "ci.yml:4")
		if len(d.sources) != 1 || !slices.Equal(d.sources["go test ./..."], []string{"ci.yml:2"}) {
			t.Errorf("%s: %v", marker, d.sources)
		}
	}
}
