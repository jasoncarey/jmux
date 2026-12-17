package diagnostic

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEvents(t *testing.T) {
	original := logger
	t.Cleanup(func() { logger = original })
	root := t.TempDir()
	t.Setenv("JMUX_STATE_DIR", root)
	Start([]string{"view", "private prompt"})
	Record("view.end", time.Now(), fmt.Errorf("private text: %w", context.DeadlineExceeded), "view", "editor")
	file := filepath.Join(root, "events.jsonl")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private") {
		t.Fatal("logged sensitive data")
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var event map[string]any
	if len(lines) != 2 || json.Unmarshal([]byte(lines[1]), &event) != nil || event["error"] != "timeout" || event["level"] != "ERROR" || event["cmd"] != "view" || event["duration_ms"] == nil {
		t.Fatalf("bad events %s", data)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe journal permissions")
	}
}

func TestRotation(t *testing.T) {
	j := journal{filepath.Join(t.TempDir(), "events.jsonl"), 6}
	for _, text := range []string{"first\n", "next\n", "last\n"} {
		if _, err := j.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	for suffix, want := range map[string]string{"": "last\n", ".1": "next\n"} {
		data, err := os.ReadFile(j.path + suffix)
		if err != nil || string(data) != want {
			t.Fatal(err, string(data))
		}
	}
}
