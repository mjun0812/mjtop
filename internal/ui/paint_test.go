package ui

import (
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestRedrawErasesGaps(t *testing.T) {
	screen, fresh := simulation(t), simulation(t)
	v := newView()
	f := coreFixture(32, 2)
	v.update(f)
	render(t, screen, v, 148, 82)
	press(v, tcell.KeyHome)
	render(t, screen, v, 148, 82)

	p := f.Processes[1290456]
	p.Command = "短"
	f.Processes[p.PID] = p
	v.update(f)
	for _, size := range [][2]int{{148, 82}, {40, 24}, {148, 82}} {
		w, h := size[0], size[1]
		for _, help := range []bool{false, true, false} {
			v.help = help
			render(t, screen, v, w, h)
			fresh.Clear()
			render(t, fresh, v, w, h)
			for y := range h {
				for x := 0; x < w; {
					char, style, width := screen.Get(x, y)
					want, wantStyle, wantWidth := fresh.Get(x, y)
					if char != want || style != wantStyle || width != wantWidth {
						t.Fatalf("%dx%d stale cell at (%d,%d): %q, want %q", w, h, x, y, char, want)
					}
					x += max(width, 1)
				}
			}
		}
	}
}
