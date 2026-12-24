// Package note edits and validates private Markdown notes.
package note

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/command"
)

func Preserve(state, body string, cause error) error {
	f, err := os.CreateTemp(state, "unsaved-*.md")
	if err == nil {
		_, writeErr := fmt.Fprintln(f, body)
		err = errors.Join(writeErr, f.Close())
	}
	if err != nil {
		return fmt.Errorf("%w (could not save draft: %v)", cause, err)
	}
	return fmt.Errorf("%w (draft saved to %s)", cause, f.Name())
}

func Read(r io.Reader, allowEmpty bool) (string, error) {
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit || !utf8.Valid(data) {
		return "", errors.New("expected up to 1 MiB of UTF-8 text")
	}
	body := strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n"))
	if body == "" && !allowEmpty {
		return "", errors.New("empty note")
	}
	for _, r := range body {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return "", errors.New("invalid control character in note")
		}
	}
	return body, nil
}

func Edit(state, initial string, allowEmpty bool) (string, error) {
	dir, err := os.MkdirTemp(state, "draft-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			cleanup.RemoveAll(dir)
		}
	}()
	path := filepath.Join(dir, "note.md")
	if initial != "" {
		initial += "\n"
	}
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		return "", err
	}
	editor := cmp.Or(os.Getenv("VISUAL"), os.Getenv("EDITOR"), "nvim")
	if err := command.Interactive(editor, path); err != nil {
		return "", err
	}
	f, err := os.OpenInRoot(dir, "note.md")
	if err != nil {
		return "", err
	}
	defer cleanup.Close(f)
	body, err := Read(f, allowEmpty)
	if err != nil {
		keep = true
		return "", fmt.Errorf("%w (draft saved to %s)", err, path)
	}
	return body, nil
}
