package check

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestCaptureInputs(t *testing.T) {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Chdir(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]string{}
	distinct := func(label string) {
		t.Helper()
		got := captureInputs().fingerprint
		if got == "" {
			t.Fatalf("%s: missing fingerprint", label)
		}
		if prior, ok := seen[got]; ok {
			t.Fatalf("%s matches %s", label, prior)
		}
		seen[got] = label
	}

	git("init", "-q", "-b", "main")
	if captureInputs().fingerprint != "" {
		t.Fatal("unborn HEAD reported as comparable")
	}
	write(".gitignore", "ignored\n")
	write("source", "original")
	git("add", ".")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	distinct("clean")
	write("ignored", "log")
	if seen[captureInputs().fingerprint] != "clean" {
		t.Fatal("ignored file changed inputs")
	}
	write("source", "first")
	distinct("unstaged")
	write("source", "other")
	distinct("unstaged with same length")
	git("add", "source")
	distinct("staged")
	write("source", "working")
	distinct("staged and unstaged")
	write("source", "first")
	git("add", "source")
	write("source", "working")
	distinct("different index with identical working tree")
	if err := os.Remove("source"); err != nil {
		t.Fatal(err)
	}
	distinct("deleted")
	write("new\nname", "one")
	distinct("untracked")
	write("new\nname", "two")
	distinct("edited untracked")
	if err := os.Symlink("missing", "link"); err != nil {
		t.Fatal(err)
	}
	distinct("dangling symlink")
}
