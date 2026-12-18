package workspace

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPicker(t *testing.T) {
	var m model
	m.width, m.height = 54, 12
	m.all = []item{{name: "api/feature", branch: "fix/currency"}, {name: "docs"}}
	m.query = "APft"
	m.filter()
	if len(m.filtered) != 1 || !strings.Contains(m.View().Content, "api/feature") {
		t.Fatal(m.View().Content)
	}
	m.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if m.mode != "new" {
		t.Fatal(m.mode)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.mode != "" || m.selected != nil {
		t.Fatal("escape should cancel branch creation")
	}
	if strings.Contains(clean("a\x1b[31mb"), "\x1b") {
		t.Fatal("unexpected control code")
	}
}

func TestInvalidName(t *testing.T) {
	if !matches("�", "a\xff") || !matches("�z", "a\xffz") {
		t.Fatal("replacement rune skipped the following character")
	}
}

func TestPickerActions(t *testing.T) {
	main := item{path: "/repo", root: "/repo"}
	linked := item{path: "/topic", root: "/repo"}
	session := item{path: "/repo", root: "/repo", session: "api"}
	for _, test := range []struct {
		row  item
		key  rune
		mode string
	}{
		{main, 'd', ""}, {linked, 'd', "remove"}, {session, 'd', ""},
		{main, 'r', ""}, {session, 'r', "rename"},
		{linked, 'x', ""}, {session, 'x', "close"},
	} {
		var m model
		m.filtered = []item{test.row}
		m.Update(tea.KeyPressMsg{Code: test.key, Mod: tea.ModCtrl})
		if m.mode != test.mode {
			t.Fatalf("ctrl+%c on %+v: got %q, want %q", test.key, test.row, m.mode, test.mode)
		}
		if m.mode == "" {
			continue
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.selected != nil {
			t.Fatal("empty input accepted")
		}
		m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.selected != &m.filtered[0] || m.text != "y" {
			t.Fatal("lost selection or input")
		}
	}
}
