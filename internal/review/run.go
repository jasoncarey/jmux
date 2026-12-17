// Package review runs reviewers against the same snapshot and merges findings with freshness checks.
package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/repo"
)

type result struct {
	Reviewer  string `json:"reviewer"`
	Freshness string `json:"freshness"`
	Error     string `json:"error,omitempty"`
	findings  []finding
}

type issue struct {
	finding
	Reviewers []string `json:"reviewers"`
}

type report struct {
	Snapshot        string   `json:"snapshot"`
	Base            string   `json:"base,omitempty"`
	Head            string   `json:"head"`
	Reviews         []result `json:"reviews"`
	Findings        []issue  `json:"findings"`
	DirtySubmodules []string `json:"dirty_submodules,omitempty"`
}

func Run(args []string) (int, error) {
	flags := flag.NewFlagSet("review", flag.ContinueOnError)
	var t target
	flags.StringVar(&t.base, "base", "", "PR base ref")
	flags.StringVar(&t.head, "head", "", "PR head ref (default HEAD)")
	timeout := flags.Int("timeout", 300, "review deadline in seconds")
	asJSON := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args); err != nil {
		return 2, err
	}
	names := flags.Args()
	if len(names) < 2 || *timeout <= 0 || t.base == "" && t.head != "" {
		return 2, errors.New("usage: jmux review [--json] [--timeout SEC] [--base REF [--head REF]] -- REVIEWER REVIEWER [REVIEWER...]")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || !printable(name) {
			return 2, errors.New("expected distinct reviewer names")
		}
		seen[name] = true
	}
	if t.head == "" {
		t.head = "HEAD"
	}
	var err error
	t.root, err = repo.Root()
	if err != nil {
		return 1, err
	}
	root, err := os.OpenRoot(t.root)
	if err != nil {
		return 1, err
	}
	defer cleanup.Close(root)
	s, data, err := t.capture()
	if err != nil {
		return 1, err
	}
	if s.empty() {
		return 1, errors.New("no changes to review")
	}
	r := report{Snapshot: fmt.Sprintf("%x", sha256.Sum256(data)), Base: s.Base, Head: s.Head}
	if s.localChanges != nil {
		r.DirtySubmodules = s.DirtySubmodules
	}
	tree := reviewTree{root: root}
	if s.Base != "" {
		tree.head = s.Head
	}
	r.Reviews = tree.collect(names, data, time.Duration(*timeout)*time.Second)
	freshness := t.recheck(data, r.DirtySubmodules)
	r.merge(freshness)
	code := r.exitCode()
	if *asJSON {
		return code, json.NewEncoder(os.Stdout).Encode(r)
	}
	r.print(root, freshness)
	return code, nil
}

func (t target) recheck(data []byte, dirtySubmodules []string) string {
	_, current, err := t.capture()
	if err != nil {
		fmt.Fprintln(os.Stderr, "jmux: cannot recheck review inputs:", err)
		return "unknown"
	}
	if !bytes.Equal(data, current) {
		return "stale"
	}
	if len(dirtySubmodules) > 0 {
		return "unknown"
	}
	return "current"
}

func (r report) exitCode() int {
	for _, review := range r.Reviews {
		if review.Error != "" || review.Freshness != "current" {
			return 1
		}
	}
	return 0
}

func (r report) print(root *os.Root, freshness string) {
	fmt.Fprintf(os.Stderr, "jmux: snapshot %.12s · %s · %d findings\n", r.Snapshot, freshness, len(r.Findings))
	for _, path := range r.DirtySubmodules {
		fmt.Fprintf(os.Stderr, "jmux: changes inside submodule %q require separate review\n", path)
	}
	if r.Base != "" {
		fmt.Fprintf(os.Stderr, "jmux: PR locations refer to %.12s. Editor links open the current checkout.\n", r.Head)
	}
	for _, f := range r.Findings {
		message := fmt.Sprintf("[%s, %s] %s", freshness, strings.Join(f.Reviewers, ", "), f.Message)
		if r.Base != "" && !localPath(root, f.Path) {
			fmt.Fprintf(os.Stderr, "jmux: %.12s %q line %d %s\n", r.Head, f.Path, f.Line, message)
			continue
		}
		fmt.Printf("%s:%d:1: %s\n", filepath.Join(root.Name(), f.Path), f.Line, message)
	}
}

func (t reviewTree) collect(names []string, data []byte, timeout time.Duration) []result {
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	results := make([]result, len(names))
	var group sync.WaitGroup
	for i, name := range names {
		group.Go(func() {
			findings, err := t.invoke(ctx, name, data)
			r := result{Reviewer: name, findings: findings}
			if err != nil {
				r.Error = err.Error()
				fmt.Fprintf(os.Stderr, "jmux: %s failed: %s\n", name, err)
			} else {
				fmt.Fprintf(os.Stderr, "jmux: %s replied\n", name)
			}
			results[i] = r
		})
	}
	group.Wait()
	return results
}

func (r *report) merge(freshness string) {
	r.Findings = []issue{}
	positions := map[finding]int{}
	for i, review := range r.Reviews {
		r.Reviews[i].Freshness = freshness
		for _, f := range review.findings {
			index, ok := positions[f]
			if !ok {
				index = len(r.Findings)
				positions[f] = index
				r.Findings = append(r.Findings, issue{finding: f})
			}
			names := r.Findings[index].Reviewers
			if len(names) == 0 || names[len(names)-1] != review.Reviewer {
				r.Findings[index].Reviewers = append(names, review.Reviewer)
			}
		}
	}
}
