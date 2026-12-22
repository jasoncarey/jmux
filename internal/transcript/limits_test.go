package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexAccountSnapshot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const event = `{"timestamp":"2026-12-21T10:00:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"window_minutes":10080,"used_percent":84,"resets_at":1800000000}}}}` + "\n"
	older := strings.NewReplacer("10:00", "09:00", "84", "33").Replace(event)
	other := strings.Replace(event, "codex", "other", 1)
	for name, data := range map[string]string{
		"a": older,
		"b": strings.Repeat("x", 300<<10) + "\n" + event + other + `{"partial":`,
		"c": event + strings.Repeat("x", 300<<10),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !CodexLimits([]Conversation{{Provider: "codex", file: "c"}}).Seen.IsZero() {
		t.Fatal("read outside tail")
	}
	q := CodexLimits([]Conversation{{Provider: "codex", file: "a"}, {Provider: "codex", file: "b"}})
	if left, ok := q.Weekly.Remaining(q.Seen); !ok || left != 16 || q.FiveHour.Used != nil || q.Seen.Hour() != 10 {
		t.Fatalf("expected newer weekly-only snapshot, got %+v", q)
	}
}

func TestClaudeAccountSnapshot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if !ClaudeLimits().Seen.IsZero() {
		t.Fatal("missing cache")
	}
	file := filepath.Join(dir, "jmux-limits.json")
	const data = `{"five_hour":{"used_percentage":0,"resets_at":200},"seven_day":{"resets_at":500}}`
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	q := ClaudeLimits()
	if left, ok := q.FiveHour.Remaining(time.Unix(199, 0)); !ok || left != 100 || q.Seen.IsZero() {
		t.Fatal(q)
	}
	for _, w := range []Window{q.FiveHour, q.Weekly} {
		if _, ok := w.Remaining(time.Unix(200, 0)); ok {
			t.Fatal("expired or missing data should be unknown")
		}
	}
}
