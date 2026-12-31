package ui

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

func TestTrafficTabs(t *testing.T) {
	screen := simulation(t)
	v := newView()
	v.update(fixture())
	text := render(t, screen, v, 100, 40)
	if !strings.Contains(text, "1 Main") {
		t.Fatal(text)
	}
	typeKeys(v, "2")
	text = render(t, screen, v, 100, 40)
	if !strings.Contains(text, "I/O/s▽") || !v.focus.host {
		t.Fatal(text)
	}
	press(v, tcell.KeyTab)
	typeKeys(v, "/123")
	if v.gpu.query != "123" {
		t.Fatal(v.gpu.query)
	}
	press(v, tcell.KeyEscape)
	for y, line := range strings.Split(text, "\n") {
		if x := strings.Index(line, "3 Network"); x >= 0 {
			if !sendMouse(v, x, y, tcell.Button1) || !strings.Contains(render(t, screen, v, 100, 40), "Interface") {
				t.Fatal("network tab click")
			}
			return
		}
	}
	t.Fatal(text)
}

func TestTrafficHelp(t *testing.T) {
	v := newView()
	typeKeys(v, "h")
	if text := render(t, simulation(t), v, 100, 40); !strings.Contains(text, "Network") || !strings.Contains(text, "I/O") {
		t.Fatal(text)
	}
}

func TestTrafficHeaders(t *testing.T) {
	screen := simulation(t)
	for _, v := range []*view{newView(), newMacView()} {
		v.update(fixture())
		typeKeys(v, "2")
		text := render(t, screen, v, 120, 42)
		for _, label := range []string{"PID", "USER", "READ/s", "WRITE/s", "I/O/s▽", "READ", "WRITE", "Command", "python 学習.py"} {
			if !strings.Contains(text, label) {
				t.Fatalf("missing %s\n%s", label, text)
			}
		}
		typeKeys(v, "3")
		press(v, tcell.KeyDown)
		if text := render(t, screen, v, 120, 42); !strings.Contains(text, "RX/s") || !strings.Contains(text, "TX/s") {
			t.Fatal(text)
		}
	}
}

func TestTrafficPlot(t *testing.T) {
	v := newView()
	s := fixture()
	v.update(s)
	typeKeys(v, "2")
	s.Time = s.Time.Add(time.Second)
	v.update(s)
	text := render(t, simulation(t), v, 140, 50)
	if !strings.Contains(text, "PROC READ") || !strings.Contains(text, "PROC WRITE") || !strings.Contains(text, "AVG GPU UTL") {
		t.Fatal(text)
	}
}

func TestTrafficProcessRows(t *testing.T) {
	screen := simulation(t)
	for _, v := range []*view{newView(), newMacView()} {
		s := fixture()
		s.IO = map[int]monitor.Transfer{310: {In: 1024}, 725: {}, 1: {}}
		typeKeys(v, "2")
		v.update(s)
		s.Time = s.Time.Add(2 * time.Second)
		s.IO = map[int]monitor.Transfer{310: {In: 3072, Out: 1024}, 725: {Out: 4096}, 1: {}}
		v.update(s)
		text := render(t, screen, v, 120, 42)
		y, header := findLine(t, text, "READ/s")
		if !strings.Contains(strings.Join(strings.Fields(text), " "), "725 alex 0B 2K 2K 0B 4K render image 310 mjun 1K 512B 1.5K 3K 1K bash") ||
			!strings.Contains(text, "PROC READ: 1K/s") {
			t.Fatal(text)
		}
		sendMouse(v, strings.Index(header, "READ/s"), y, tcell.Button1)
		lines := strings.Split(render(t, screen, v, 120, 42), "\n")[y:]
		if !strings.Contains(lines[1], "bash") || !strings.Contains(lines[4], "N/A") {
			t.Fatal(lines)
		}
		typeKeys(v, "I")
		lines = strings.Split(render(t, screen, v, 120, 42), "\n")[y:]
		if !strings.Contains(lines[3], "bash") || !strings.Contains(lines[4], "N/A") {
			t.Fatal(lines)
		}
	}
}

func TestTrafficInterfaceSelection(t *testing.T) {
	screen := simulation(t)
	v := newView()
	typeKeys(v, "3")
	s := fixture()
	update := func(a, b uint64) string {
		s.Time = s.Time.Add(time.Second)
		s.Interfaces = map[string]monitor.Interface{
			"en0": {Index: 1, Transfer: monitor.Transfer{In: a}, Up: true, Address: netip.MustParseAddr("192.0.2.1"), BitsPerSecond: 1e9},
			"en1": {Index: 2, Transfer: monitor.Transfer{In: b, Out: b}},
		}
		v.update(s)
		return render(t, screen, v, 120, 44)
	}
	update(0, 0)
	text := update(4096, 512)
	for _, want := range []string{"en0 RX: 4K/s", "1.0Gb/s", "192.0.2.1", "DOWN", "AVG GPU MEM"} {
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
	}
	press(v, tcell.KeyDown)
	if text = render(t, screen, v, 120, 44); !strings.Contains(text, "en1 TX: 512B/s") {
		t.Fatal(text)
	}
	if text = update(4200, 8704); !strings.Contains(text, "en1 RX: 8K/s") {
		t.Fatal(text)
	}
	typeKeys(v, ".")
	if text = render(t, screen, v, 120, 44); !strings.Contains(text, "TX/s▽") {
		t.Fatal(text)
	}
	typeKeys(v, "/en0")
	if text = render(t, screen, v, 120, 44); strings.Contains(text, "en1") || !strings.Contains(text, "en0 RX: 104B/s") {
		t.Fatal(text)
	}
	press(v, tcell.KeyEscape)
	s.Interfaces = map[string]monitor.Interface{}
	v.update(s)
	if text = render(t, screen, v, 120, 44); !strings.Contains(text, "No interfaces") || strings.Contains(text, "en0 RX:") {
		t.Fatal(text)
	}
}

func TestTrafficLayout(t *testing.T) {
	screen := simulation(t)
	v := newView()
	s := fixture()
	s.GPUs = nil
	s.Interfaces = map[string]monitor.Interface{"long-device-123": {Index: 1}}
	v.update(s)
	for _, mode := range []string{"2", "3", "1"} {
		typeKeys(v, mode)
		for _, w := range []int{1, 24, 40, 54, 79, 104, 320} {
			for _, h := range []int{6, 12, 24, 40} {
				text := render(t, screen, v, w, h)
				if w >= 40 && h == 40 && mode == "2" && !strings.Contains(text, "PROC READ") {
					t.Fatal(text)
				}
			}
		}
	}
}

func TestTrafficSamplingOptions(t *testing.T) {
	screen := simulation(t)
	v := newView()
	v.update(fixture())
	for _, view := range []monitor.HostView{monitor.MainView, monitor.IOView, monitor.NetworkView, monitor.MainView} {
		v.selectView(view)
		render(t, screen, v, 120, 42)
		opts := v.sampleOptions()
		if opts.View != view || opts.VisiblePIDs[310] != (view != monitor.NetworkView) || !opts.VisiblePIDs[725] {
			t.Fatalf("view %d requested PIDs %v", opts.View, opts.VisiblePIDs)
		}
	}
}
