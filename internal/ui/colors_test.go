package ui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"mjtop/internal/monitor"
)

func findLine(t *testing.T, text, needle string) (int, string) {
	t.Helper()
	for y, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return y, line
		}
	}
	t.Fatalf("missing line with %q\n%s", needle, text)
	return 0, ""
}

func expectCells(t *testing.T, s tcell.Screen, x, y, n int, want tcell.Style) {
	t.Helper()
	for i := x; i < x+n; i++ {
		ch, got, _ := s.Get(i, y)
		if got != want {
			fg, bg, attr := got.Decompose()
			wfg, wbg, wattr := want.Decompose()
			t.Fatalf("cell (%d,%d) %q: fg=%v bg=%v attributes=%v, want %v %v %v", i, y, ch, fg, bg, attr, wfg, wbg, wattr)
		}
	}
}

func TestTableColorsResize(t *testing.T) {
	s := simulation(t)
	v := newView()
	normal := tcell.StyleDefault
	gpuColor := normal.Foreground(tcell.ColorBlack).Background(tcell.ColorPurple)
	hostColor := normal.Foreground(tcell.ColorBlack).Background(tcell.ColorGreen)
	selection := normal.Foreground(tcell.ColorBlack).Background(tcell.ColorTeal)
	// Normalize the arrow and abbreviated Command without shifting any label.
	unsorted := strings.NewReplacer("Command△", "Command", "Cmd△", "Command", "△", " ", "▽", " ")
	for _, size := range [][2]int{
		{40, 24}, {57, 46}, {60, 24}, {63, 24}, {78, 24}, {79, 24}, {80, 24},
		{120, 24}, {148, 82}, {165, 82}, {40, 24},
	} {
		w, h := size[0], size[1]
		checkSelection := func(y int) {
			t.Helper()
			expectCells(t, s, 0, y, w, selection)
			if ch, _, _ := s.Get(w-1, y); ch != "x" {
				t.Fatalf("command did not reach the right edge at %dx%d: %q", w, h, ch)
			}
		}
		f := coreFixture(256, 8)
		if w == 148 {
			f = coreFixture(32, 2)
		}
		p := f.Processes[725]
		p.Command = "計算" + strings.Repeat("x", w)
		f.Processes[p.PID] = p
		v.update(f)
		text := render(t, s, v, w, h)
		gpuY, _ := findLine(t, text, "GPU△")
		hostY, _ := findLine(t, text, "CPU%▽")
		initial := strings.Split(text, "\n")
		checkHeader := func(y int, label string, style tcell.Style) {
			t.Helper()
			line := strings.Split(text, "\n")[y]
			if label == "Command△" && uniseg.StringWidth(initial[y]) == w {
				label = "Cmd△"
			}
			left, _, ok := strings.Cut(line, label)
			if !ok || unsorted.Replace(line) != unsorted.Replace(initial[y]) {
				t.Fatalf("%dx%d sorting by %s: initial %q, got %q", w, h, label, initial[y], line)
			}
			start, n := uniseg.StringWidth(left), uniseg.StringWidth(label)
			expectCells(t, s, 0, y, start, style)
			expectCells(t, s, start, y, n, selection)
			expectCells(t, s, start+n, y, w-start-n, style)
		}
		checkHeader(gpuY, "GPU△", gpuColor)
		checkHeader(hostY, "CPU%▽", hostColor)
		_, footer := findLine(t, text, "Tab All")
		tab := uniseg.StringWidth(strings.Split(footer, "Tab All")[0])
		expectCells(t, s, 0, h-1, tab, selection)
		expectCells(t, s, tab, h-1, 3, normal)
		expectCells(t, s, w-1, h-1, 1, selection)

		// Sort both tables by USER. Their first rows are copies of the same
		// process, but only the active copy is highlighted, including wide cells.
		typeKeys(v, "..")
		press(v, tcell.KeyHome)
		press(v, tcell.KeyTab)
		typeKeys(v, ".....")
		press(v, tcell.KeyHome)
		text = render(t, s, v, w, h)
		if strings.Count(text, "計算") != 2 || !strings.Contains(text, "▶ All") {
			t.Fatalf("focus or user sort at %dx%d\n%s", w, h, text)
		}
		checkHeader(gpuY, "USER△", gpuColor)
		checkHeader(hostY, "USER△", hostColor)
		checkSelection(hostY + 1)
		expectCells(t, s, 0, gpuY+1, 3, normal.Foreground(tcell.ColorGreen))
		expectCells(t, s, w-1, gpuY+1, 1, normal)
		press(v, tcell.KeyTab)
		text = render(t, s, v, w, h)
		checkSelection(gpuY + 1)
		expectCells(t, s, 0, hostY+1, 1, normal)
		expectCells(t, s, w-1, hostY+1, 1, normal)
		if !strings.Contains(text, "▶ GPU") {
			t.Fatal(text)
		}
		typeKeys(v, "I")
		text = render(t, s, v, w, h)
		checkHeader(gpuY, "USER▽", gpuColor)
		checkHeader(hostY, "USER△", hostColor)
		v.gpu.sortBy(v.snap, smOrder)
		text = render(t, s, v, w, h)
		checkHeader(gpuY, "%SM▽", gpuColor)
		for _, col := range []column{pidOrder, commandOrder} {
			v.gpu.sortBy(v.snap, col)
			v.host.sortBy(v.snap, col)
			text = render(t, s, v, w, h)
			label := string(col) + "△"
			checkHeader(gpuY, label, gpuColor)
			checkHeader(hostY, label, hostColor)
		}
		v.gpu.sortBy(v.snap, gpuOrder)
		v.host.sortBy(v.snap, cpuOrder)
	}
}

func TestSharedProcessFields(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := fixture()
	p := f.Processes[1290456]
	p.Elevated, p.LibDeleted = true, true
	p.Command, p.RAM = "train --test", monitor.Num(0)
	f.Processes[p.PID] = p
	v.update(f)
	normal := tcell.StyleDefault
	for _, tc := range []struct {
		w, h     int
		cpu, mem string
	}{
		{40, 24, "355.6", " 0.0"}, {57, 46, "355.6", " 0.0"},
		{148, 82, " 355.6", "  0.0"}, {165, 82, " 355.6", "  0.0"},
	} {
		text := render(t, s, v, tc.w, tc.h)
		gpuY, _ := findLine(t, text, "GPU△")
		hostY, _ := findLine(t, text, "CPU%▽")
		lines := strings.Split(text, "\n")
		expectCells(t, s, 0, gpuY+1, 3, normal.Foreground(tcell.ColorMaroon))
		for _, y := range []int{gpuY + 1, hostY + 1} {
			line := lines[y]
			check := func(part string, style tcell.Style) {
				t.Helper()
				x := strings.Index(line, part) // This row is all ASCII.
				if x < 0 {
					t.Fatalf("missing %q in %q", part, line)
				}
				expectCells(t, s, x, y, len(part), style)
			}
			check("1290456 ", normal)
			check("mjun", normal.Foreground(tcell.ColorPurple))
			check("train", normal.Foreground(tcell.ColorOlive).Bold(true))
			check(" --", normal)
			if y == gpuY+1 && tc.w == 40 {
				continue
			}
			check(tc.cpu, normal.Foreground(tcell.ColorTeal))
			check(tc.mem, normal.Foreground(tcell.ColorGray).Bold(true))
		}
	}
}

func TestHostProcessColors(t *testing.T) {
	s := simulation(t)
	v := newView()
	n := monitor.Num
	f := fixture()
	f.Processes = map[int]monitor.Process{
		1: {PID: 1, User: "mjun", Nice: -5, Priority: 15, Virtual: n(4440 << 20), Resident: n(10956 << 10), Shared: n(3800 << 10),
			State: "R", CPU: n(125), RAM: n(.4), CPUTime: n(7*86400 + 7*3600 + 45*60), Command: "/opt/学習/train --入力 ファイル"},
		2: {PID: 2, User: "root", Priority: 20, Virtual: n(0), Resident: n(0), Shared: n(0),
			State: "I", CPU: n(.01), RAM: n(0), CPUTime: n(0), Command: "[kworker]", KernelThread: true},
		3: {PID: 3, User: "other", Nice: 5, Priority: 25, Virtual: n(12.5 * (1 << 30)), Resident: n(800 << 20), Shared: n(960 << 10),
			State: "Z", CPU: n(12), RAM: n(0), CPUTime: n(12*86400 + 4*3600), ProcessDetails: monitor.ProcessDetails{Elevated: true}, Command: "[zsh]"},
	}
	v.update(f)
	text := render(t, s, v, 148, 82)
	normal := tcell.StyleDefault
	teal := normal.Foreground(tcell.ColorTeal)
	low := normal.Foreground(tcell.ColorGray).Bold(true)
	high := normal.Foreground(tcell.ColorGreen)
	warn := normal.Foreground(tcell.ColorMaroon)
	check := func(key, part string, want tcell.Style) {
		t.Helper()
		y, line := findLine(t, text, key)
		prefix, _, ok := strings.Cut(line, part)
		if !ok {
			t.Fatalf("missing %q in %q", part, line)
		}
		expectCells(t, s, uniseg.StringWidth(prefix), y, uniseg.StringWidth(part), want)
	}
	check("train", "mjun", normal)
	check("train", "15", normal)
	check("train", "-5", warn)
	check("train", "440M", teal)
	check("train", "10", teal)
	check("train", "956", normal)
	check("train", "800", normal)
	check("train", "R", high)
	check("train", "125.0", teal)
	check("train", "0.4", normal)
	check("train", "7d", high)
	check("train", "07h", teal)
	check("train", "45m", normal)
	check("train", "/opt/学習/train --入力 ファイル", normal)
	y, line := findLine(t, text, "train")
	expectCells(t, s, uniseg.StringWidth(strings.Split(line, "4440M")[0]), y, 1, high)
	check("[kworker]", "root", low)
	check("[kworker]", "20", normal)
	check("[kworker]", "I", low)
	check("[kworker]", "0.0", low)
	check("[kworker]", "0:00.00", normal)
	check("[kworker]", "[kworker]", high)
	check("[zsh]", "other", normal.Foreground(tcell.ColorPurple))
	check("[zsh]", "12d", high)
	check("[zsh]", "04h", teal)
	check("[zsh]", ".5", teal)
	check("[zsh]", "G", high)
	check("[zsh]", "800M", teal)
	check("[zsh]", "960", normal)
	check("[zsh]", "Z", warn.Bold(true))
	check("[zsh]", "[zsh]", normal)
}

func TestCoreReadoutColors(t *testing.T) {
	s := simulation(t)
	f := coreFixture(256, 8)
	f.Host.Cores[0] = monitor.Core{Usage: monitor.Num(100), System: 25}
	f.Host.Cores[1] = monitor.Core{ID: 1, Usage: monitor.Num(70)}
	f.Host.Cores[2] = monitor.Core{ID: 2, Usage: monitor.Num(0)}
	f.Host.Cores[3] = monitor.Core{ID: 3, Usage: monitor.Num(100), Nice: 100}
	v := newView()
	v.update(f)
	text := render(t, s, v, 165, 82)
	normal := tcell.StyleDefault
	shadow := normal.Foreground(tcell.ColorGray).Bold(true)
	busy := normal.Foreground(tcell.ColorGreen)
	y, _ := findLine(t, text, "│   1[||100.0%]")
	expectCells(t, s, 2, y, 3, normal.Foreground(tcell.ColorTeal))
	expectCells(t, s, 5, y, 1, normal.Bold(true))
	expectCells(t, s, 6, y, 6, busy)
	expectCells(t, s, 12, y, 2, normal.Foreground(tcell.ColorMaroon))
	expectCells(t, s, 14, y, 1, normal.Bold(true))
	expectCells(t, s, 10, y+1, 2, busy)
	expectCells(t, s, 12, y+1, 2, shadow)
	expectCells(t, s, 8, y+2, 6, shadow)
	expectCells(t, s, 6, y+3, 8, normal.Foreground(tcell.ColorNavy).Bold(true))
}

func TestCommandColorsPan(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := fixture()
	p := monitor.Process{PID: 17, User: "mjun", Command: "/実験/日本語 --入力 長いファイル名", ProcessDetails: monitor.ProcessDetails{LibDeleted: true}}
	f.Processes = map[int]monitor.Process{17: p}
	v.update(f)
	press(v, tcell.KeyTab)
	normal := tcell.StyleDefault
	deleted := normal.Foreground(tcell.ColorOlive).Bold(true)
	check := func(w int, needle string, style tcell.Style) {
		t.Helper()
		text := render(t, s, v, w, 24)
		y, line := findLine(t, text, needle)
		before, _, _ := strings.Cut(line, needle)
		// tcell stores a wide glyph's foreground on its leading cell.
		x := uniseg.StringWidth(before)
		for g := uniseg.NewGraphemes(needle); g.Next(); {
			expectCells(t, s, x, y, 1, style)
			x += g.Width()
		}
	}
	check(148, "/実験/", normal)
	check(148, "日本語", deleted)
	check(148, "--入力", normal)
	check(40, "日本語", deleted)
	press(v, tcell.KeyRight)
	check(40, "語", deleted)
	check(40, "--入", normal)
	press(v, tcell.KeyRight)
	check(40, "--入力", normal)
	p.LibDeleted, p.ExeDeleted = false, true
	f.Processes[17] = p
	v.update(f)
	press(v, tcell.KeyLeft)
	press(v, tcell.KeyLeft)
	check(148, "日本語", normal.Foreground(tcell.ColorMaroon).Bold(true))
	check(148, "--入力", normal)
	press(v, tcell.KeyHome)
	check(148, p.Command, normal.Foreground(tcell.ColorBlack).Background(tcell.ColorTeal))
}

func TestHtopMemoryUnits(t *testing.T) {
	for _, tc := range []struct {
		kib  int
		text string
	}{
		{0, "0"}, {99999, "99999"}, {100000, "97.6M"}, {100 * 1024, "100M"}, {9999 * 1024, "9999M"},
		{10000 * 1024, "9.76G"}, {(12 << 20) + 610000, "12.5G"}, {1 << 30, "1024G"}, {10 << 30, "10.0T"},
	} {
		if got := string(appendProcessMemory(nil, monitor.Num(float64(tc.kib)*1024))); got != tc.text {
			t.Errorf("%d KiB = %s, want %s", tc.kib, got, tc.text)
		}
	}
}
