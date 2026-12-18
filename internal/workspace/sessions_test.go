package workspace

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRecentSessions(t *testing.T) {
	m := &sessionPicker{from: "$1"}
	dir := t.TempDir()
	m.loadSessions("$1\t101\there\t"+dir+"\n$2\t2\told\t"+dir+"\n$3\t100\trecent\t"+dir+"\n$4\t100\tlast\t"+dir, "last")
	for i, name := range []string{"last", "recent", "old", "here"} {
		if m.filtered[i].name != name {
			t.Fatal(m.filtered)
		}
	}
	m.height = 10
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 20, Y: 9})
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if m.selected == nil || m.selected.name != "last" {
		t.Fatal(m.selected)
	}
}

func TestSessionPicker(t *testing.T) {
	m := &sessionPicker{from: "$1"}
	m.Update(tea.WindowSizeMsg{Width: 64, Height: 6})
	m.all = []item{
		{session: "$2", name: "api/payments", branch: "fix/refunds"},
		{session: "$3", name: "docs/会話"},
		{session: "$1", name: "home"},
	}
	m.filter()
	m.Update(tea.PasteMsg{Content: "DOC会"})
	if len(m.filtered) != 1 || m.current().session != "$3" {
		t.Fatal(m.filtered)
	}
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	screen := strings.Split(ansi.Strip(m.View().Content), "\n")
	if len(screen) != 6 || !strings.Contains(screen[2], "docs/会話") || !strings.Contains(screen[3], "● home") {
		t.Fatal(screen)
	}
	for _, line := range screen {
		if ansi.StringWidth(line) != m.width {
			t.Fatal(line)
		}
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, Y: 1})
	if m.selected != nil {
		t.Fatal("clicked the border")
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, Y: 2})
	if m.selected == nil || m.selected.session != "$3" {
		t.Fatal(m.selected)
	}
}
