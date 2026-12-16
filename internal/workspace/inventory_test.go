package workspace

import (
	"slices"
	"testing"

	"github.com/jasoncarey/jmux/internal/attention"
)

func TestWorkspaceOrder(t *testing.T) {
	items := []item{
		{name: "closed"},
		{name: "working", session: "working", runs: []attention.Run{{State: "working"}}},
		{name: "reply", session: "reply", runs: []attention.Run{{State: "reply"}}},
		{name: "visited", session: "visited", runs: []attention.Run{{State: "permission", Seen: 1}}},
		{name: "permission", session: "permission", runs: []attention.Run{{State: "permission", Changed: 1}}},
		{name: "failed", session: "failed", runs: []attention.Run{{State: "failed", Changed: 2}}},
		{name: "idle", session: "idle"},
	}
	slices.SortFunc(items, compareItems)
	var names []string
	for _, i := range items {
		names = append(names, i.name)
	}
	want := []string{"permission", "failed", "reply", "visited", "idle", "working", "closed"}
	if !slices.Equal(names, want) {
		t.Fatalf("got %v, want %v", names, want)
	}
}
