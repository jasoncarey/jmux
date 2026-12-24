package note

import (
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	for _, body := range []string{" \t\n", "broken\xff", "bad\x1b[1m", strings.Repeat("x", 1<<20+1)} {
		if _, err := Read(strings.NewReader(body), false); err == nil {
			t.Error("invalid note accepted")
		}
	}
	body, err := Read(strings.NewReader("first\r\n    code\r\n"), false)
	if err != nil || body != "first\n    code" {
		t.Fatalf("%q: %v", body, err)
	}
}
