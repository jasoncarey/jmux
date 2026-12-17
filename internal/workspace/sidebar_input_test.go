package workspace

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSidebarMultiline(t *testing.T) {
	for _, mode := range []string{"bug fix", "instruction"} {
		m := sampleSidebar()
		m.popup, m.mode, m.width, m.height = true, mode, 44, 20
		m.Update(tea.PasteMsg{Content: "Bulk processing exceeds memory when many users change.\r\n\r\nKeep changes atomic."})
		m.key(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
		m.typeText("Include a test.")
		want := "Bulk processing exceeds memory when many users change.\n\nKeep changes atomic.\nInclude a test."
		if m.input != want {
			t.Fatalf("%s input %q", mode, m.input)
		}
		view := m.View()
		body := ansi.Strip(view.Content)
		if view.Cursor == nil || !strings.Contains(body, "Bulk processing") || !strings.Contains(body, "many users change.") || !strings.Contains(body, "Include a test.") || !strings.Contains(body, "Ctrl+J") {
			t.Fatal(body)
		}
		m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.instruction != want || !strings.Contains(strings.Join(m.panelRows(), "\n"), "\n\nKeep changes atomic.\nInclude a test.") {
			t.Fatal(m.mode, m.instruction, m.panelRows())
		}
		m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
		if m.mode != mode || m.input != want {
			t.Fatal(m.mode, m.input)
		}
		m.key(tea.KeyPressMsg{Code: tea.KeyBackspace})
		if m.input != strings.TrimSuffix(want, ".") {
			t.Fatal(m.input)
		}
	}
}

func TestSidebarMultilineEdit(t *testing.T) {
	m := sampleSidebar()
	m.popup, m.mode, m.width, m.height = true, "bug fix", 36, 18
	m.typeText("one")
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m.typeText("two")
	m.key(tea.KeyPressMsg{Code: tea.KeyUp})
	m.typeText("!")
	m.key(tea.KeyPressMsg{Code: tea.KeyDown})
	m.key(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.typeText("横")
	if m.input != "one!\ntw横o" {
		t.Fatal(m.input)
	}
	m.Update(tea.PasteMsg{Content: strings.Repeat("long paragraph with 横 text\n", 40) + "end here"})
	for _, m.width = range []int{18, 36, 70} {
		v := m.View()
		if v.Cursor == nil || v.Cursor.Y >= m.height || v.Cursor.X >= m.width || !strings.Contains(ansi.Strip(v.Content), "end here") {
			t.Fatal(m.width, v.Cursor, ansi.Strip(v.Content))
		}
	}
	m.key(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.mode = "fix branch"
	m.Update(tea.PasteMsg{Content: "fix/one\ntwo"})
	if strings.Contains(m.input, "\n") {
		t.Fatal("branch became multiline")
	}
}

func TestSidebarMultilineScrollAndClick(t *testing.T) {
	m := sampleSidebar()
	m.popup, m.mode, m.width, m.height = true, "bug fix", 24, 16
	m.typeText("one two three 4 横text\n" + strings.Repeat("line\n", 10) + "last")
	if strings.Contains(ansi.Strip(m.View().Content), "three") {
		t.Fatal("did not scroll to the end")
	}
	for range 15 {
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	}
	v := m.View()
	if v.Cursor != nil || !strings.Contains(ansi.Strip(v.Content), "one two three 4") {
		t.Fatal(ansi.Strip(v.Content))
	}
	m.Update(tea.MouseClickMsg{X: 6, Y: m.descriptionLayout().top + 1, Button: tea.MouseLeft})
	m.typeText("!")
	if !strings.HasPrefix(m.input, "one two three 4 横!text") || m.View().Cursor == nil {
		t.Fatal(m.input)
	}
}
