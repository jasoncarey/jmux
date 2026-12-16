package workspace

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPicker(t *testing.T) {
	m := model{width: 54, height: 12, all: []item{{name: "api/feature", branch: "fix/currency"}, {name: "docs"}}}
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
