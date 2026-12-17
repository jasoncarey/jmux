package inspect

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jasoncarey/jmux/internal/cleanup"
)

type discovery struct {
	instructions []string
	sources      map[string][]string
	warnings     []string
}

func discover(path string) (discovery, error) {
	d := discovery{instructions: []string{}, sources: map[string][]string{}}
	root, err := os.OpenRoot(path)
	if err != nil {
		return d, err
	}
	defer cleanup.Close(root)
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return d, err
	}
	reader := bufio.NewReaderSize(nil, 1<<20)
	read := func(name string) {
		if err := d.read(root, name, reader); err != nil {
			d.warnings = append(d.warnings, fmt.Sprintf("%s: %v", name, err))
		}
	}
	for _, file := range files {
		switch file.Name() {
		case "AGENTS.md", "CLAUDE.md", "CONTRIBUTING.md", "README.md", "GNUmakefile", "makefile", "Makefile":
			read(file.Name())
		}
	}
	const dir = ".github/workflows"
	info, err := root.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil || !info.IsDir() {
		d.warnings = append(d.warnings, dir+": unavailable or not a directory")
		return d, nil
	}
	workflows, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		d.warnings = append(d.warnings, err.Error())
	}
	for _, file := range workflows {
		if ext := filepath.Ext(file.Name()); ext == ".yml" || ext == ".yaml" {
			read(dir + "/" + file.Name())
		}
	}
	return d, nil
}

func (d *discovery) add(command, source string) {
	command = strings.Join(strings.Fields(command), " ")
	if !recipe.MatchString(command) || slices.Contains(d.sources[command], source) {
		return
	}
	d.sources[command] = append(d.sources[command], source)
}

const target = "(verify|validate|check|test|tests|integration|lint|typecheck|ci|fmt-check)"

var recipe = regexp.MustCompile("^(make " + target + "|go (test|vet)( [a-zA-Z0-9_./=-]+)*|cargo (test|check|clippy)|pytest|(npm|pnpm|yarn) (run )?" + target + ")$")
var blockHeader = regexp.MustCompile(`^[|>][-+0-9]*([ \t]+#.*)?$`)

func openSource(root *os.Root, name string) (*os.File, error) {
	path := name
	if target, err := root.Readlink(name); err == nil && filepath.IsAbs(target) {
		path, err = filepath.Rel(root.Name(), target)
		if err != nil || !filepath.IsLocal(path) {
			return nil, errors.New("link points outside the worktree")
		}
	}
	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	return root.Open(path)
}

func (d *discovery) read(root *os.Root, name string, reader *bufio.Reader) error {
	f, err := openSource(root, name)
	if err != nil {
		return err
	}
	defer cleanup.Close(f)
	parse := d.makeTargets
	switch filepath.Ext(name) {
	case ".md":
		d.instructions = append(d.instructions, name)
		parse = d.markdown()
	case ".yml", ".yaml":
		parse = d.workflow()
	}
	reader.Reset(f)
	for line := 1; ; line++ {
		data, more, err := reader.ReadLine()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		source := fmt.Sprintf("%s:%d", name, line)
		if more {
			d.warnings = append(d.warnings, source+": skipped oversized line")
			for more {
				_, more, err = reader.ReadLine()
				if err != nil && err != io.EOF {
					return err
				}
			}
			continue
		}
		parse(string(data), source)
	}
}

func (d *discovery) makeTargets(raw, source string) {
	if strings.HasPrefix(raw, "\t") {
		return
	}
	targets, rest, ok := strings.Cut(strings.TrimSpace(raw), ":")
	if !ok || strings.HasPrefix(strings.TrimLeft(rest, ":"), "=") || strings.ContainsAny(targets, "#$=%") {
		return
	}
	for name := range strings.FieldsSeq(targets) {
		d.add("make "+name, source)
	}
}

func (d *discovery) markdown() func(string, string) {
	fenced := false
	return func(raw, source string) {
		text := strings.TrimSpace(raw)
		if strings.HasPrefix(text, "```") {
			fenced = !fenced
			return
		}
		if fenced {
			d.add(strings.TrimPrefix(text, "$ "), source)
			return
		}
		d.add(text, source)
		parts := strings.Split(text, "`")
		for i := 1; i < len(parts)-1; i += 2 {
			d.add(parts[i], source)
		}
	}
}

func (d *discovery) workflow() func(string, string) {
	block := -1
	return func(raw, source string) {
		text := strings.TrimSpace(raw)
		if text == "" || strings.HasPrefix(text, "#") {
			return
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		if block >= 0 && indent > block {
			d.add(text, source)
			return
		}
		block = -1
		value, ok := strings.CutPrefix(strings.TrimPrefix(text, "- "), "run:")
		if !ok {
			return
		}
		value = strings.TrimSpace(value)
		if blockHeader.MatchString(value) {
			block = strings.Index(raw, "run:")
			return
		}
		d.add(strings.Trim(value, "'\""), source)
	}
}
