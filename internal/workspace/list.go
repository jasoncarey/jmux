package workspace

import (
	"fmt"
	"strings"

	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/store"
)

func List(s attention.Snapshot, origin string) error {
	items, err := inventory(s, origin)
	if err != nil {
		return err
	}
	for _, i := range items {
		key, dot := "w:"+i.path, "○"
		if i.session != "" {
			key = "s:" + i.session
			dot = "●"
		}
		if clean(key) != key {
			continue
		}
		fmt.Printf("%s\t%s %-22s  %s  %s\n", key, dot, clean(i.name), i.badge(), clean(i.branch))
	}
	return nil
}

func Preview(s attention.Snapshot, session string) {
	for _, r := range s.Runs {
		if s.Panes[r.Pane].Name == strings.TrimPrefix(session, "s:") {
			fmt.Printf("%s  %s  %.0fs\n", r.Pane, r.Detail(), max(0, store.Now()-r.Changed))
			if r.Command != "" {
				fmt.Printf("  %s · jmux log %s\n", clean(r.Command), r.ID[:8])
			}
		}
	}
}
