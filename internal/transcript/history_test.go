package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeHistory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	write := func(name, body string) {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const claude = `{"type":"user","cwd":"/api","sessionId":"a","message":{"content":"Fix totals"}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"secret"}]}}
{"type":"assistant","message":{"content":[{"type":"thinking","text":"hidden"},{"type":"text","text":"Done"}]}}
`
	const codex = `{"type":"session_meta","payload":{"id":"b","cwd":"/web","originator":"codex-tui"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>info"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Review totals"}]}}
`
	write("projects/-api/a.jsonl", claude)
	write("projects/-api/a/subagents/agent-child.jsonl", claude)
	write("projects/-api/run.jsonl", strings.Replace(claude, `"cwd"`, `"entrypoint":"sdk-cli","cwd"`, 1))
	write("sessions/2026/12/rollout-b.jsonl", codex+strings.Repeat("x", 9<<20)+"\n"+`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Looks good"}]}}
{"partial":`)
	write("sessions/child.jsonl", strings.Replace(codex, `"id":"b"`, `"id":"c","source":{"subagent":{}}`, 1))
	write("sessions/exec.jsonl", strings.Replace(codex, "codex-tui", "codex_exec", 1))
	if err := os.Symlink(filepath.Join(home, "projects/-api/a.jsonl"), filepath.Join(home, "projects/link.jsonl")); err != nil {
		t.Fatal(err)
	}
	list, err := History()
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	for _, c := range list {
		if live, ok := Live(c.Provider, c.ID, Conversation{}); !ok || live != c {
			t.Fatalf("wanted %+v, got %+v", c, live)
		}
		thread, err := c.Read()
		msgs := thread.Messages
		if err != nil || len(msgs) != 2 || msgs[0].Text != c.Title || msgs[1].Role != "assistant" {
			t.Fatal(msgs, err)
		}
		switch c.Provider {
		case "codex":
			if c.ID != "b" || c.Directory != "/web" || c.Title != "Review totals" || msgs[1].Text != "Looks good" {
				t.Fatal(c, msgs)
			}
		case "claude":
			if c.ID != "a" || c.Directory != "/api" || c.Title != "Fix totals" || msgs[1].Text != "Done" {
				t.Fatal(c, msgs)
			}
		default:
			t.Fatal(c)
		}
	}
	write("sessions/rollout-other.jsonl", codex)
	if _, ok := Live("codex", "other", Conversation{}); ok {
		t.Fatal("trusted a filename over its conversation ID")
	}
}

func TestThreadUsage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	for _, tc := range []struct {
		app, folder, data string
		want              Usage
	}{
		{"codex", "sessions", `{"type":"turn_context","payload":{"model":"demo"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100}}}}
{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":300,"cached_input_tokens":50,"output_tokens":24}}}}
{"type":"event_msg","payload":{"type":"token_count","info":null}}
`, Usage{Input: 300, Cached: 50, Output: 24}},
		{"claude", "projects", `{"type":"assistant","message":{"id":"one","model":"demo","usage":{"input_tokens":4,"output_tokens":1}}}
{"type":"assistant","message":{"id":"one","model":"demo","usage":{"input_tokens":4,"cache_read_input_tokens":40,"cache_creation_input_tokens":5,"output_tokens":7}}}
{"type":"assistant","message":{"id":"two","model":"demo","usage":{"input_tokens":2,"output_tokens":5}}}
`, Usage{Input: 51, Cached: 40, Output: 12}},
	} {
		folder := filepath.Join(dir, tc.folder)
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		c := Conversation{Provider: tc.app, file: "demo.jsonl"}
		if err := os.WriteFile(filepath.Join(folder, c.file), []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		thread, err := c.Read()
		if err != nil || thread.Model != "demo" || thread.Usage != tc.want {
			t.Fatal(tc.app, thread, err)
		}
	}
}
