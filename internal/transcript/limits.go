package transcript

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
)

// Limits is a provider-reported account snapshot. A missing window is unknown.
type Limits struct {
	Seen             time.Time
	FiveHour, Weekly Window
}

type Window struct {
	Used  *float64 `json:"used_percentage"`
	Reset int64    `json:"resets_at"`
}

func (w Window) Remaining(now time.Time) (float64, bool) {
	if w.Used == nil || *w.Used < 0 || *w.Used > 100 || w.Reset <= now.Unix() {
		return 0, false
	}
	return 100 - *w.Used, true
}

// ClaudeLimits reads only the rate_limits fields saved by a Claude status line.
func ClaudeLimits() Limits {
	dir, err := historyDir("claude")
	if err != nil {
		return Limits{}
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(dir), "jmux-limits.json"), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Limits{}
	}
	defer cleanup.Close(f)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return Limits{}
	}
	var data struct {
		Five Window `json:"five_hour"`
		Week Window `json:"seven_day"`
	}
	if json.NewDecoder(io.LimitReader(f, 4096)).Decode(&data) != nil {
		return Limits{}
	}
	return Limits{Seen: info.ModTime(), FiveHour: data.Five, Weekly: data.Week}
}

// CodexLimits checks bounded tails of recent threads across all projects.
// History is newest first, but a later file edit needn't mean a newer snapshot.
func CodexLimits(history []Conversation) Limits {
	dir, err := historyDir("codex")
	if err != nil {
		return Limits{}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Limits{}
	}
	defer cleanup.Close(root)
	var latest Limits
	buf := make([]byte, 256<<10)
	left := 8
	for _, c := range history {
		if c.Provider != "codex" {
			continue
		}
		if snapshot := codexTail(root, c.file, buf); snapshot.Seen.After(latest.Seen) {
			latest = snapshot
		}
		left--
		if left == 0 {
			break
		}
	}
	return latest
}

type codexWindow struct {
	Used    *float64 `json:"used_percent"`
	Minutes int      `json:"window_minutes"`
	Reset   int64    `json:"resets_at"`
}

func codexTail(root *os.Root, name string, buf []byte) Limits {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Limits{}
	}
	defer cleanup.Close(f)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Limits{}
	}
	n, err := f.ReadAt(buf, max(0, info.Size()-int64(len(buf))))
	if err != nil && err != io.EOF {
		return Limits{}
	}
	for data := buf[:n]; len(data) > 0; {
		start := bytes.LastIndexByte(data, '\n')
		line := data[start+1:]
		data = data[:max(0, start)]
		if !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		var event struct {
			Type      string
			Timestamp time.Time
			Payload   struct {
				Type   string
				Limits struct {
					ID                 string `json:"limit_id"`
					Primary, Secondary codexWindow
				} `json:"rate_limits"`
			}
		}
		if json.Unmarshal(line, &event) != nil || event.Type != "event_msg" || event.Payload.Type != "token_count" || event.Timestamp.IsZero() {
			continue
		}
		q := event.Payload.Limits
		if q.ID != "codex" {
			continue
		}
		result := Limits{Seen: event.Timestamp}
		for _, w := range []codexWindow{q.Primary, q.Secondary} {
			switch w.Minutes {
			case 300:
				result.FiveHour = Window{w.Used, w.Reset}
			case 10080:
				result.Weekly = Window{w.Used, w.Reset}
			}
		}
		if result.FiveHour.Used != nil || result.Weekly.Used != nil {
			return result
		}
	}
	return Limits{}
}
