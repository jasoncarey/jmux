// Package prepare drafts commit and pull request text with check evidence and migration advisories.
package prepare

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/inspect"
	"github.com/jasoncarey/jmux/internal/repo"
	"github.com/jasoncarey/jmux/internal/store"
)

var migration = regexp.MustCompile(`(?i)(^|/)(migrations?|migrate)/|\.sql$`)

func Run(db *store.DB, args []string) (int, error) {
	base := ""
	switch {
	case len(args) == 1 && args[0] == "commit":
	case len(args) == 2 && args[0] == "pr" && args[1] != "":
		base = args[1]
	default:
		return 2, errors.New("usage: jmux prepare commit | pr BASE")
	}
	root, err := repo.Root()
	if err != nil {
		return 1, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	selected, err := selectedChanges(ctx, root, base)
	if err != nil {
		return 1, err
	}
	report, err := inspect.Read(db, root)
	if err != nil {
		return 1, err
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(os.Stderr, "jmux: inspection warning: %q\n", warning)
	}

	prefix := "# "
	if base == "" {
		fmt.Println("\n# Write the commit subject above. Explain why this change is needed.")
		fmt.Println("# Staged files")
	} else {
		prefix = ""
		fmt.Println("## Summary")
		fmt.Printf("\n<!-- Explain the change and its impact. -->\n\n## Commits against %q\n\n", base)
		for line := range strings.SplitSeq(selected.commits, "\n") {
			fmt.Printf("- %q\n", line)
		}
		fmt.Print("\n## Changed files\n\n")
	}
	advisory := false
	for path := range strings.SplitSeq(strings.TrimSuffix(selected.paths, "\x00"), "\x00") {
		fmt.Printf("%s- %q\n", prefix, path)
		advisory = advisory || migration.MatchString(path)
	}
	if advisory {
		fmt.Printf("\n%sMigration advisory — review rollout order, compatibility and rollback.\n", prefix)
	}
	fmt.Printf("\n%sVerification evidence for the whole checkout only\n", prefix)
	if selected.extra {
		fmt.Printf("%sThe checkout includes changes outside the selected diff.\n", prefix)
	}
	fmt.Printf("%sConfirm coverage of the selected changes before sharing.\n", prefix)
	if len(report.Checks) == 0 {
		fmt.Println(prefix + "No candidate checks found.")
	}
	for _, c := range report.Checks {
		fmt.Printf("%s- %s · %s\n", prefix, c.Command, c.Status)
	}
	return 0, nil
}

type changes struct {
	commits, paths string
	extra          bool
}

func selectedChanges(ctx context.Context, root, base string) (changes, error) {
	diff := []string{"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv"}
	var selected changes
	if base == "" {
		diff = append(diff, "--cached")
	} else {
		revs, err := repo.Resolve(ctx, root, base, "HEAD")
		if err != nil {
			return selected, err
		}
		diff = append(diff, revs.MergeBase, revs.Head)
		selected.commits, err = repo.Git(ctx, root, "log", "--format=%h %s", "--no-show-signature", revs.Base+".."+revs.Head, "--")
		if err != nil {
			return selected, err
		}
	}
	paths, err := repo.Git(ctx, root, append(diff, "--")...)
	if err != nil {
		return selected, err
	}
	if paths == "" {
		return selected, errors.New("no changes in the selected diff")
	}
	status, err := repo.Git(ctx, root, "status", "--porcelain=v1", "--no-renames", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return selected, err
	}
	selected.paths = paths
	for entry := range strings.SplitSeq(status, "\x00") {
		if len(entry) >= 2 && (base != "" || entry[1] != ' ') {
			selected.extra = true
			break
		}
	}
	return selected, nil
}
