package transcript

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
)

// Conversation refers to a provider-owned file. Browsing never registers a task archive.
type Conversation struct {
	Provider, ID, Directory, Title string
	Updated                        time.Time
	file                           string
}

type Message struct{ Role, Text string }

func History() ([]Conversation, error) {
	var list []Conversation
	var warning error
	for _, app := range []string{"claude", "codex"} {
		dir, err := historyDir(app)
		if err != nil {
			return nil, err
		}
		root, err := os.OpenRoot(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			warning = err
			continue
		}
		err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				warning = err
				return nil
			}
			if d.IsDir() && d.Name() == "subagents" {
				return fs.SkipDir
			}
			if !d.Type().IsRegular() || !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(d.Name(), "agent-") {
				return nil
			}
			c := Conversation{Provider: app, file: name}
			if err := c.scan(root, nil); err != nil {
				warning = err
				return nil
			}
			if c.ID != "" && c.Title != "" {
				list = append(list, c)
			}
			return nil
		})
		cleanup.Close(root)
		if err != nil {
			warning = err
		}
	}
	slices.SortStableFunc(list, func(a, b Conversation) int { return b.Updated.Compare(a.Updated) })
	return list, warning
}

func (c Conversation) Messages() ([]Message, error) {
	dir, err := historyDir(c.Provider)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(root)
	var messages []Message
	err = c.scan(root, &messages)
	return messages, err
}

// Stop at the first human prompt when building the index. Only the selected
// conversation needs to be read through to the end.
func (c *Conversation) scan(root *os.Root, messages *[]Message) error {
	f, err := root.OpenFile(c.file, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer cleanup.Close(f)
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("not a regular transcript")
	}
	c.Updated = info.ModTime()
	reader := bufio.NewReader(io.LimitReader(f, info.Size()))
	for {
		line, err := readRecord(reader)
		var record historyRecord
		if len(line) > 0 && json.Unmarshal(line, &record) == nil {
			if record.background() {
				return nil
			}
			if c.Provider == "claude" {
				c.ID = cmp.Or(c.ID, record.Session, strings.TrimSuffix(filepath.Base(c.file), ".jsonl"))
				c.Directory = cmp.Or(c.Directory, record.Cwd)
			} else if record.Type == "session_meta" {
				c.ID, c.Directory = record.Payload.ID, record.Payload.Cwd
			}
			if m := record.message(); m.Text != "" {
				if messages != nil {
					*messages = append(*messages, m)
				} else if m.Role == "user" {
					title := []rune(strings.Join(strings.Fields(m.Text), " "))
					c.Title = string(title[:min(160, len(title))])
					return nil
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Skip oversized tool results without losing the rest of the conversation.
func readRecord(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		piece, err := r.ReadSlice('\n')
		if len(line)+len(piece) > 8<<20 {
			for err == bufio.ErrBufferFull {
				_, err = r.ReadSlice('\n')
			}
			return nil, err
		}
		if len(line) == 0 && err != bufio.ErrBufferFull {
			return piece, err
		}
		line = append(line, piece...)
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}

type historyRecord struct {
	Type, Cwd, Entrypoint string
	Session               string `json:"sessionId"`
	Meta                  bool   `json:"isMeta"`
	Sidechain             bool   `json:"isSidechain"`
	Message               struct{ Content json.RawMessage }
	Payload               struct {
		Type, ID, Cwd, Originator, Role string
		Source                          json.RawMessage
		Content                         json.RawMessage
	}
}

func (r historyRecord) background() bool {
	if r.Sidechain || strings.HasPrefix(r.Entrypoint, "sdk-") {
		return true
	}
	if r.Type != "session_meta" {
		return false
	}
	var source struct{ Subagent json.RawMessage }
	_ = json.Unmarshal(r.Payload.Source, &source)
	return r.Payload.Originator == "codex_exec" || len(source.Subagent) > 0
}

func (r historyRecord) message() Message {
	role, content := r.Type, r.Message.Content
	if r.Type == "response_item" && r.Payload.Type == "message" {
		role, content = r.Payload.Role, r.Payload.Content
	}
	if r.Meta || (role != "user" && role != "assistant") {
		return Message{}
	}
	var text string
	if bytes.HasPrefix(content, []byte("[")) {
		var parts []struct{ Type, Text string }
		if json.Unmarshal(content, &parts) != nil {
			return Message{}
		}
		var lines []string
		for _, part := range parts {
			switch part.Type {
			case "text", "input_text", "output_text":
				lines = append(lines, part.Text)
			}
		}
		text = strings.Join(lines, "\n")
	} else if json.Unmarshal(content, &text) != nil {
		return Message{}
	}
	text = strings.TrimSpace(text)
	if role == "user" && (strings.HasPrefix(text, "# AGENTS.md instructions for ") || strings.HasPrefix(text, "<environment_context>") || strings.HasPrefix(text, "<turn_aborted>")) {
		return Message{}
	}
	return Message{role, text}
}
