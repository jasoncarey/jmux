// Package inspect discovers repository checks and reports local evidence without running the checks.
package inspect

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/jasoncarey/jmux/internal/check"
	"github.com/jasoncarey/jmux/internal/repo"
	"github.com/jasoncarey/jmux/internal/store"
)

type report struct {
	Root         string        `json:"root"`
	Instructions []string      `json:"instructions"`
	Checks       []recipeCheck `json:"checks"`
	Warnings     []string      `json:"warnings,omitempty"`
}

type recipeCheck struct {
	Command string   `json:"command"`
	Sources []string `json:"sources"`
	check.Evidence
}

func Run(db *store.DB, args []string) (int, error) {
	if len(args) > 1 || len(args) == 1 && args[0] != "--json" {
		return 2, errors.New("usage: jmux inspect [--json]")
	}
	root, err := repo.Root()
	if err != nil {
		return 1, err
	}
	result, err := Read(db, root)
	if err != nil {
		return 1, err
	}
	if len(args) == 1 {
		return 0, json.NewEncoder(os.Stdout).Encode(result)
	}
	result.print()
	return 0, nil
}

func Read(db *store.DB, root string) (report, error) {
	d, err := discover(root)
	if err != nil {
		return report{}, err
	}
	names := slices.Sorted(maps.Keys(d.sources))
	evidence, err := check.Latest(db, root, names)
	if err != nil {
		return report{}, err
	}
	result := report{Root: root, Instructions: d.instructions, Checks: []recipeCheck{}, Warnings: d.warnings}
	for _, name := range names {
		result.Checks = append(result.Checks, recipeCheck{name, d.sources[name], evidence[name]})
	}
	return result, nil
}

func display(path string) string {
	if strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return fmt.Sprintf("%q", path)
	}
	return path
}

func (r report) print() {
	for _, warning := range r.Warnings {
		fmt.Fprintln(os.Stderr, "jmux: warning:", display(warning))
	}
	fmt.Println(display(r.Root))
	if len(r.Instructions) > 0 {
		fmt.Println("Read  " + strings.Join(r.Instructions, "  "))
	}
	if len(r.Checks) == 0 {
		fmt.Println("No verification commands found")
		return
	}
	fmt.Println("Candidate checks from repository files")
	for _, c := range r.Checks {
		fmt.Printf("%-12s %s", c.Status, c.Command)
		if c.ID != "" {
			fmt.Printf("  ·  jmux log %.8s", c.ID)
			if c.Inputs != "" {
				fmt.Printf("  ·  %s", c.Inputs)
			}
			if c.Timeout > 0 {
				fmt.Printf("  ·  %ds of %ds", c.Elapsed, c.Timeout)
			}
		}
		fmt.Println()
		fmt.Println("             " + display(strings.Join(c.Sources, ", ")))
	}
}
