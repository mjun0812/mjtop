package ui

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

type captureTTY struct {
	benchTTY
	out    bytes.Buffer
	notify func()
	input  chan string
}

func (d *captureTTY) Write(b []byte) (int, error) { return d.out.Write(b) }
func (d *captureTTY) NotifyResize(cb func())      { d.notify = cb }
func (d *captureTTY) Read(p []byte) (int, error) {
	select {
	case key := <-d.input:
		return copy(p, key), nil
	case <-d.done:
		return d.benchTTY.Read(p)
	}
}

func captureScreen(t *testing.T) (*captureTTY, InteractiveScreen) {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LC_ALL", "C.UTF-8")
	t.Setenv("NO_COLOR", "")
	d := &captureTTY{benchTTY: benchTTY{size: tcell.WindowSize{Width: 148, Height: 82}, done: make(chan struct{})}, input: make(chan string, 1)}
	s, err := newScreen(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*terminal); !ok {
		t.Fatal("missing compact screen")
	}
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fini)
	d.out.Reset()
	return d, s
}

// Replay just the xterm operations emitted by mjtop. Testing terminal bytes
// catches incorrect cursor moves and SGR changes that a grid comparison misses.
func replay(t *testing.T, s tcell.SimulationScreen, data string) {
	t.Helper()
	x, y := 0, 0
	style := plain
	for data != "" {
		if data[0] != '\x1b' {
			var w int
			data, w = s.Put(x, y, data, style)
			if w == 0 {
				t.Fatalf("invalid terminal write at %d,%d", x, y)
			}
			x += w
			continue
		}
		if strings.HasPrefix(data, "\x1b(B") {
			data = data[3:]
			continue
		}
		if !strings.HasPrefix(data, "\x1b[") {
			t.Fatalf("unexpected escape %q", data[:min(20, len(data))])
		}
		end := strings.IndexAny(data, "HhmlJ")
		if end < 2 {
			t.Fatal("incomplete CSI sequence")
		}
		arg, op := data[2:end], data[end]
		data = data[end+1:]
		switch op {
		case 'H':
			if _, err := fmt.Sscanf(arg, "%d;%d", &y, &x); err != nil {
				t.Fatal(err)
			}
			x--
			y--
		case 'J':
			if arg != "2" {
				t.Fatalf("erase %q", arg)
			}
			s.Clear()
		case 'h', 'l':
			if arg == "?25" {
				if op == 'h' {
					s.ShowCursor(x, y)
				} else {
					s.HideCursor()
				}
			} else if arg != "?2026" {
				t.Fatalf("mode %q", arg)
			}
		case 'm':
			n, err := strconv.Atoi(arg)
			switch {
			case arg == "" || arg == "0":
				style = plain
			case err != nil:
				t.Fatalf("SGR %q", arg)
			case n == 1:
				style = style.Bold(true)
			case n == 2:
				style = style.Dim(true)
			case n == 3:
				style = style.Italic(true)
			case n >= 30 && n <= 37:
				style = style.Foreground(tcell.ColorBlack + tcell.Color(n-30))
			case n >= 40 && n <= 47:
				style = style.Background(tcell.ColorBlack + tcell.Color(n-40))
			case n == 90:
				style = style.Foreground(tcell.ColorGray)
			default:
				t.Fatalf("unexpected SGR %d", n)
			}
		}
	}
	s.Show()
}

func TestTerminalMatchesTcell(t *testing.T) {
	d, screen := captureScreen(t)
	got, want := simulation(t), simulation(t)
	v, reference := newView(), newView()
	f := coreFixture(256, 8)
	p := f.Processes[1290456]
	p.Command = "python 実験/学習e\u0301 🧑‍💻 ⸻ --batch 10"
	f.Processes[p.PID] = p
	v.update(f)
	reference.update(f)
	for _, size := range [][2]int{{165, 82}, {40, 24}, {57, 46}, {148, 82}, {165, 82}} {
		w, h := size[0], size[1]
		d.size = tcell.WindowSize{Width: w, Height: h}
		d.notify()
		got.SetSize(w, h)
		want.SetSize(w, h)
		check := func() {
			t.Helper()
			v.draw(screen)
			screen.Show()
			replay(t, got, d.out.String())
			d.out.Reset()
			want.Clear()
			reference.draw(want)
			want.Show()
			gx, gy, gv := got.GetCursor()
			wx, wy, wv := want.GetCursor()
			if gv != wv || gv && (gx != wx || gy != wy) {
				t.Fatalf("cursor (%d,%d,%t) want (%d,%d,%t)", gx, gy, gv, wx, wy, wv)
			}
			for y := range h {
				for x := 0; x < w; {
					a, as, aw := got.Get(x, y)
					b, bs, bw := want.Get(x, y)
					if a != b || as != bs || aw != bw {
						t.Fatalf("%dx%d (%d,%d) got %q %+v %d, want %q %+v %d", w, h, x, y, a, as, aw, b, bs, bw)
					}
					x += bw
				}
			}
		}
		check()
		for _, key := range []tcell.Key{tcell.KeyHome, tcell.KeyTab, tcell.KeyEnd, tcell.KeyRight, tcell.KeyF6, tcell.KeyF3} {
			press(v, key)
			press(reference, key)
			check()
		}
		for _, query := range []string{"学習", "foo", "e\u0301"} {
			typeKeys(v, query)
			typeKeys(reference, query)
			check()
			press(v, tcell.KeyCtrlU)
			press(reference, tcell.KeyCtrlU)
		}
		press(v, tcell.KeyEscape)
		press(reference, tcell.KeyEscape)
		typeKeys(v, "th")
		typeKeys(reference, "th")
		check()
		press(v, tcell.KeyEscape)
		press(reference, tcell.KeyEscape)
		check()
		f.Time = f.Time.Add(time.Second)
		p.Command = "短"
		f.Processes[p.PID] = p
		v.update(f)
		reference.update(f)
		check()
	}
}

func TestTerminalEvents(t *testing.T) {
	d, s := captureScreen(t)
	events := s.Events()
	next := func() tcell.Event {
		select {
		case ev := <-events:
			return ev
		case <-time.After(2 * time.Second):
			t.Fatal("no terminal input")
			return nil
		}
	}
	if _, ok := next().(*tcell.EventResize); !ok {
		t.Fatal("no initial size")
	}
	d.size = tcell.WindowSize{Width: 40, Height: 24}
	d.notify()
	if w, h := next().(*tcell.EventResize).Size(); w != 40 || h != 24 {
		t.Fatal(w, h)
	}
	d.input <- "\x1b[<0;31;14M\x1b[<0;31;14m\x1b[<65;25;17M"
	checkMouse := func(x, y int, button tcell.ButtonMask) {
		t.Helper()
		e := next().(*tcell.EventMouse)
		if gotX, gotY := e.Position(); gotX != x || gotY != y || e.Buttons() != button {
			t.Fatalf("mouse at %d,%d with buttons %v", gotX, gotY, e.Buttons())
		}
	}
	checkMouse(30, 13, tcell.Button1)
	checkMouse(30, 13, tcell.ButtonNone)
	checkMouse(24, 16, tcell.WheelDown)
	d.size = tcell.WindowSize{Width: 165, Height: 82}
	d.notify()
	if w, h := next().(*tcell.EventResize).Size(); w != 165 || h != 82 {
		t.Fatal(w, h)
	}
	d.input <- "\x1b[<0;160;73M"
	checkMouse(159, 72, tcell.Button1)
	d.input <- "\t/\xe5"
	d.input <- "\xad\xa6\x1b[A"
	for _, k := range []tcell.Key{tcell.KeyTab, tcell.KeyRune, tcell.KeyRune, tcell.KeyUp} {
		if e := next().(*tcell.EventKey); e.Key() != k {
			t.Fatal(e)
		}
	}
}

func TestMouseReporting(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LC_ALL", "C.UTF-8")
	for _, noColor := range []string{"", "1"} {
		t.Setenv("NO_COLOR", noColor)
		d := &captureTTY{benchTTY: benchTTY{size: tcell.WindowSize{Width: 60, Height: 24}, done: make(chan struct{})}}
		s, err := newScreen(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Init(); err != nil {
			t.Fatal(err)
		}
		s.Fini()
		out := d.out.String()
		for _, mode := range []string{"1000", "1006"} {
			on, off := strings.Index(out, "\x1b[?"+mode+"h"), strings.LastIndex(out, "\x1b[?"+mode+"l")
			if on < 0 || off <= on {
				t.Fatalf("NO_COLOR=%q: mouse mode %s not enabled and restored", noColor, mode)
			}
		}
		if strings.Contains(out, "\x1b[?1003h") || strings.Contains(out, "\x1b[?1002h") {
			t.Fatal("unexpected motion reporting")
		}
	}
}

func TestOtherTerminalsUseTcell(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	for _, tc := range []struct{ locale, noColor string }{{"C", ""}, {"C.UTF-8", "1"}} {
		t.Setenv("LC_ALL", tc.locale)
		t.Setenv("NO_COLOR", tc.noColor)
		s, err := newScreen(&benchTTY{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := s.(*terminal); ok {
			t.Fatalf("expected tcell with LC_ALL=%s and NO_COLOR=%q", tc.locale, tc.noColor)
		}
	}
}

func TestTerminalWideGraphemes(t *testing.T) {
	d, s := captureScreen(t)
	s.Size()
	got := simulation(t)
	got.SetSize(148, 82)
	for _, tc := range []struct {
		glyph string
		width int
	}{{"⸺", 3}, {"⸻", 4}} {
		padding := strings.Repeat(" ", tc.width)
		for _, text := range []string{strings.Repeat("a", tc.width) + "y", tc.glyph + "z", padding + "z", tc.glyph + "a"} {
			s.PutStrStyled(0, 0, text, green)
			s.Show()
			replay(t, got, d.out.String())
			d.out.Reset()
			if ch, _, _ := got.Get(tc.width, 0); ch != text[len(text)-1:] {
				t.Fatalf("cursor moved after %q: got %q", text, ch)
			}
			if text == padding+"z" {
				for i := range tc.width {
					if ch, style, _ := got.Get(i, 0); ch != " " || style != green {
						t.Fatalf("continuation cell %d: %q %v", i, ch, style)
					}
				}
			}
		}
	}
}

func TestTerminalClipsAtGraphemeBoundary(t *testing.T) {
	d, s := captureScreen(t)
	w, h := s.Size()
	c := canvas{Screen: s, w: w, h: h}
	c.put(0, 0, 2, "e\u0301学", cyan)
	c.put(2, 0, 2, "🧑‍💻!", green)
	s.Show()
	got := simulation(t)
	got.SetSize(w, h)
	replay(t, got, d.out.String())
	for x, want := range map[int]string{0: "e\u0301", 1: " ", 2: "🧑‍💻", 4: " "} {
		if ch, _, _ := got.Get(x, 0); ch != want {
			t.Fatalf("cell %d = %q, want %q", x, ch, want)
		}
	}
}

func TestPlotWiderThanHistory(t *testing.T) {
	s := simulation(t)
	s.SetSize(340, maxChartHeight)
	c := canvas{Screen: s, w: 340, h: maxChartHeight}
	v := newView()
	v.snap.Time = time.Unix(1200, 0)
	for _, sec := range []int64{601, 1200} {
		p := &v.history[sec%int64(len(v.history))]
		p.second = sec
		p.values[cpu].Valid = true
		p.values[cpu].Value = 100
	}
	v.plot(c, 0, 0, c.w, c.h, cpu, false, cyan)
	s.Show()
	for x, want := range map[int]string{39: " ", 40: "⡇", 41: " ", 338: " ", 339: "⢸"} {
		for y := range c.h {
			if ch, _, _ := s.Get(x, y); ch != want {
				t.Fatalf("cell (%d,%d) = %q, want %q", x, y, ch, want)
			}
		}
	}
}
