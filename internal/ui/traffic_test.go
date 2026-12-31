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
	text := render(t, simulation(t), v, 100, 40)
	for _, want := range []string{"Network", "I/O", "Bytes per second; K/M/G are binary", "Need two samples on the tab"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s\n%s", want, text)
		}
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
	screen := simulation(t)
	v := newView()
	s := fixture()
	check := func(label string, incoming, outgoing bool) {
		t.Helper()
		text := render(t, screen, v, 140, 50)
		start, _ := findLine(t, text, label)
		if label == "PROC READ" {
			findLine(t, text, "PROC WRITE")
		}
		end, _ := findLine(t, text, "AVG GPU UTL")
		axis := (start + end) / 2
		lines := strings.Split(text, "\n")
		for _, i := range []int{axis - 1, axis + 1} {
			plot := strings.Split(lines[i], "│")[1]
			hasDot := strings.ContainsFunc(plot, func(r rune) bool { return r > 0x2800 && r <= 0x28ff })
			if hasDot != (i < axis && incoming || i > axis && outgoing) {
				t.Fatalf("unexpected plot at row %d\n%s", i, text)
			}
		}
	}
	typeKeys(v, "2")
	s.IO = map[int]monitor.Transfer{310: {}}
	v.update(s)
	s.Time = s.Time.Add(time.Second)
	s.IO = map[int]monitor.Transfer{310: {In: 100, Out: 200}}
	v.update(s)
	check("PROC READ", true, true)
	typeKeys(v, "3")
	s.IO = nil
	s.Time = s.Time.Add(time.Second)
	s.Interfaces = map[string]monitor.Interface{"eth0": {}, "eth1": {}}
	v.update(s)
	s.Time = s.Time.Add(time.Second)
	s.Interfaces = map[string]monitor.Interface{"eth0": {Transfer: monitor.Transfer{In: 100}}, "eth1": {Transfer: monitor.Transfer{Out: 200}}}
	v.update(s)
	check("eth0 RX", true, false)
	press(v, tcell.KeyDown)
	check("eth1 RX", false, true)
	typeKeys(v, "2")
	check("PROC READ", false, false)
	typeKeys(v, "3")
	check("eth0 RX", false, false)
}

func TestTrafficAddressWidth(t *testing.T) {
	screen := simulation(t)
	v := newView()
	typeKeys(v, "3")
	s := fixture()
	s.Interfaces = map[string]monitor.Interface{
		"eth0": {Address: netip.MustParseAddr("10.0.0.1")},
		"eth1": {Address: netip.MustParseAddr("192.0.2.123")},
		"eth2": {Address: netip.MustParseAddr("198.254.255.255")},
	}
	v.update(s)
	for w := 27; w <= 100; w++ {
		text := render(t, screen, v, w, 24)
		for name, nic := range s.Interfaces {
			addr := nic.Address.String()
			_, line := findLine(t, text, name)
			if strings.HasSuffix(line, addr) {
				continue
			}
			if w >= 48 || !(strings.HasSuffix(line, "…") || w == 27 && strings.HasSuffix(line, "N/A")) {
				t.Errorf("width %d: expected full %s or explicit omission, got %q", w, addr, line)
			}
		}
	}
}

func TestTrafficColumnOrder(t *testing.T) {
	screen := simulation(t)
	v := newView()
	s := fixture()
	for _, tab := range []string{"2", "3"} {
		typeKeys(v, tab)
		s.IO = nil
		s.Interfaces = nil
		load := func(a, b, c monitor.Transfer) {
			s.Time = s.Time.Add(time.Second)
			if tab == "2" {
				s.IO = map[int]monitor.Transfer{1: a, 310: b, 725: c}
			} else {
				s.Interfaces = map[string]monitor.Interface{"eth1": {Transfer: a}, "eth310": {Transfer: b}, "eth725": {Transfer: c}}
			}
			v.update(s)
		}
		load(monitor.Transfer{In: 19, Out: 5}, monitor.Transfer{In: 28, Out: 29}, monitor.Transfer{In: 5, Out: 18})
		load(monitor.Transfer{In: 20, Out: 10}, monitor.Transfer{In: 30, Out: 30}, monitor.Transfer{In: 10, Out: 20})
		want := []string{"eth1 DOWN 1B 5B 20B 10B", "eth310 DOWN 2B 1B 30B 30B", "eth725 DOWN 5B 2B 10B 20B"}
		if tab == "2" {
			want = []string{"1 root 1B 5B 6B 20B 10B", "310 mjun 2B 1B 3B 30B 30B", "725 alex 5B 2B 7B 10B 20B"}
		}
		text := strings.Join(strings.Fields(render(t, screen, v, 120, 42)), " ")
		for _, row := range want {
			if !strings.Contains(text, row) {
				t.Fatalf("missing %s in %s", row, text)
			}
		}
		for _, tc := range []struct {
			io, network column
			order       string
		}{
			{writeOrder, txOrder, "1 725 310"},
			{readOrder, rxOrder, "725 310 1"},
			{readTotal, rxTotal, "310 1 725"},
			{writeTotal, txTotal, "310 725 1"},
			{ioOrder, "", "725 1 310"},
		} {
			col := tc.io
			if tab == "3" {
				col = tc.network
				if col == "" {
					continue
				}
			}
			v.host.sortBy(v.snap, col)
			order := strings.Fields(tc.order)
			for _, reverse := range []bool{false, true} {
				lines := strings.Split(render(t, screen, v, 120, 42), "\n")[v.host.headerY+1:]
				for i := range 3 {
					if strings.TrimPrefix(strings.Fields(lines[i])[0], "eth") != order[i] {
						t.Fatalf("%s reverse=%v: %v", col, reverse, lines[:3])
					}
				}
				typeKeys(v, "I")
				order[0], order[2] = order[2], order[0]
			}
		}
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
