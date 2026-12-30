package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"mjtop/internal/monitor"
)

func TestGPUTreeSiblingsAndFold(t *testing.T) {
	s := monitor.Snapshot{
		Processes: map[int]monitor.Process{
			10: {PID: 10},
			20: {PID: 20, PPID: 10, Start: 1},
			21: {PID: 21, PPID: 20},
			22: {PID: 22, PPID: 21, Command: "leaf"},
			30: {PID: 30, PPID: 10},
		},
		GPUs: []monitor.GPU{
			{Clients: map[int]monitor.Client{20: {}, 22: {}, 30: {}}},
			{Index: 1, Clients: map[int]monitor.Client{20: {}}},
		},
	}
	v := newView()
	v.gpu.tree, v.gpu.order = true, pidOrder
	check := func(want ...string) {
		t.Helper()
		v.update(s)
		var got []string
		for _, r := range v.gpu.rows {
			got = append(got, fmt.Sprintf("%d/%d:%s", r.PID, r.gpu, string(r.treePrefix(nil, 80))))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check("10/-1:▼ ", "20/0:├─▼ ", "21/-1:│ └─▼ ", "22/0:│   └─", "20/1:├─", "30/0:└─")
	v.gpu.cursor = 1
	typeKeys(v, " ")
	check("10/-1:▼ ", "20/0:├─▶ ", "20/1:├─▶ ", "30/0:└─")
	s.Processes[20] = monitor.Process{PID: 20, PPID: 10, Start: 2}
	v.gpu.query = "leaf"
	check("10/-1:▼ ", "20/0:├─▼ ", "21/-1:│ └─▼ ", "22/0:│   └─", "20/1:└─")
	delete(s.Processes, 20)
	check("21/-1:▼ ", "22/0:└─")
	// A PID visible only to the GPU driver can still own a subtree.
	v.gpu.query = ""
	check("10/-1:▼ ", "30/0:└─", "20/0:▼ ", "21/-1:└─▼ ", "22/0:  └─", "20/1:")
}

func TestTreePrefixPanAndSelection(t *testing.T) {
	screen := simulation(t)
	v := newView()
	f := fixture()
	p := f.Processes[1290456]
	p.Command = "日本語 " + strings.Repeat("a", 160)
	f.Processes[p.PID] = p
	v.update(f)
	press(v, tcell.KeyTab)
	typeKeys(v, "t")
	check := func(prefix string, style tcell.Style) {
		t.Helper()
		y, line := findLine(t, render(t, screen, v, 120, 36), prefix+"日本語")
		before, _, _ := strings.Cut(line, prefix+"日本語")
		expectCells(t, screen, uniseg.StringWidth(before), y, uniseg.StringWidth(prefix), style)
	}
	check("  ├─", cyan)
	v.host.pan = 2
	check("├─", cyan)
	v.host.cursor = 2
	check("├─", highlight)
}
