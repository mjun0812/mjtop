package ui

import (
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"mjtop/internal/monitor"
)

func fixture() monitor.Snapshot {
	n := monitor.Num
	const gib = 1 << 30
	s := monitor.Snapshot{
		Time: time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC),
		User: "mjun", Hostname: "amagi", Driver: "580.65.06",
		Host: monitor.Host{CPU: n(43.2), Uptime: n(2.53e6), RAM: monitor.Memory{Used: n(8.93 * gib), Total: n(186 * gib)}, Swap: monitor.Memory{Used: n(.33 * gib), Total: n(8 * gib)}, Load: [3]monitor.Metric{n(1.23), n(.93), n(1.01)}},
		Processes: map[int]monitor.Process{
			1:       {PID: 1, User: "root", Command: "init", CPU: n(.2)},
			310:     {PID: 310, PPID: 1, User: "mjun", Command: "bash", CPU: n(0)},
			1290456: {PID: 1290456, PPID: 310, User: "mjun", Command: "python 学習.py --batch 10", CPU: n(355.6), RAM: n(3.4), Age: n(356), State: "R", Priority: 15, Nice: -5, CPUTime: n(123.45), Virtual: n(4131 << 20), Resident: n(941 << 20), Shared: n(7896 << 10)},
			725:     {PID: 725, PPID: 310, User: "alex", Command: "render image", CPU: n(0), RAM: n(.1), Age: n(98765)},
		},
	}
	for i := range 2 {
		g := monitor.GPU{Index: i, Name: "GeForce RTX 4090", Bus: fmt.Sprintf("00000000:%02X:00.0", i+1), Persistence: "On", Mode: "Default",
			Util: n(87), FanRPM: n(1830), Temp: n(67), PState: n(2), Power: n(368), Limit: n(450), ECC: n(17),
			Memory: monitor.Memory{Used: n(20.75 * gib), Total: n(23.99 * gib)},
			Details: monitor.GPUDetails{
				GraphicsMHz: n(2190), MemoryMHz: n(10501), VideoMHz: n(1650),
				LinkGen: n(4), LinkWidth: n(16), TX: n(12345.6), RX: n(0),
				FB: n(54), Encoder: n(12), Decoder: n(0),
			},
			Clients: map[int]monitor.Client{1290456: {Memory: n(12 * gib), SM: n(81), Bandwidth: n(23)}}}
		if i == 1 {
			g.Util = n(0)
			g.Power = monitor.Metric{}
			g.Memory.Used = n(960 * 1024)
			g.Clients = map[int]monitor.Client{725: {Memory: n(0)}}
		}
		s.GPUs = append(s.GPUs, g)
	}
	return s
}

func simulation(t *testing.T) tcell.SimulationScreen {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fini)
	return s
}

func render(t *testing.T, s tcell.SimulationScreen, v *view, w, h int) string {
	t.Helper()
	s.SetSize(w, h)
	v.draw(s)
	s.Show()
	var lines []string
	for y := range h {
		var b strings.Builder
		for x := 0; x < w; {
			ch, _, width := s.Get(x, y)
			if ch == "" {
				ch = " "
			}
			b.WriteString(ch)
			x += max(1, width)
		}
		line := strings.TrimRight(b.String(), " ")
		if uniseg.StringWidth(line) > w {
			t.Fatalf("overflow %dx%d line %d: %q", w, h, y, line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func splitProcesses(t *testing.T, text string) (string, string) {
	t.Helper()
	i := strings.Index(text, "\n   PID  USER")
	if i < 0 {
		t.Fatalf("missing host header\n%s", text)
	}
	return text[:i], text[i+1:]
}

func checkDeviceBorders(t *testing.T, text string, w int) {
	t.Helper()
	var headerWidth int
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "╒") {
			headerWidth = textWidth(line)
		}
		if !strings.HasPrefix(line, "│") || textWidth(line) == w && strings.HasSuffix(line, "│") {
			continue
		}
		frame, width := fitText(line, headerWidth)
		right := line[len(frame):]
		if w >= 100 && width == headerWidth && strings.HasSuffix(frame, "│") &&
			(right == "" || strings.HasPrefix(right, " Tasks: ") || strings.HasPrefix(right, " Load average: ") || strings.HasPrefix(right, " Uptime: ")) {
			continue
		}
		t.Fatalf("broken border at width %d: %q", w, line)
	}
}

func TestResize(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	for i := range 160 {
		f.Time = f.Time.Add(time.Second)
		f.Host.CPU = monitor.Num(float64(i % 70))
		v.update(f)
	}
	for _, h := range []int{24, 36} {
		for _, w := range []int{40, 60, 78, 79, 80, 120, 40} {
			t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
				output := render(t, s, v, w, h)
				t.Log("\n" + output)
				for _, needle := range []string{"MJTOP", "GPU", "87%", "0%", "960K", "23.99G", "CPU", "MEM", "SWP", "1.23", "PID", "USER", "%SM", "Command", "1290456", "mjun", "python", "725", "alex", "render", "N/A", "q Quit", "h Help"} {
					if !strings.Contains(output, needle) {
						t.Errorf("missing %q", needle)
					}
				}
				checkDeviceBorders(t, output, w)
				if w >= 60 {
					for _, needle := range []string{"CPU%", "MEM%", "TIME", "355.6", "05:56", "368W"} {
						if !strings.Contains(output, needle) {
							t.Errorf("missing %q", needle)
						}
					}
				}
				if h == 36 && !strings.ContainsAny(output, "⣿⣀⠉⣶") {
					t.Error("no history")
				}
			})
		}
	}
}

func TestFramelessTablesResize(t *testing.T) {
	s := simulation(t)
	v := newView()
	for _, tc := range []struct{ w, h, gpus, cpus, meterRows int }{
		{40, 24, 2, 32, 0}, {57, 46, 8, 256, 0}, {148, 82, 2, 32, 8}, {165, 82, 8, 256, 24},
		{40, 24, 8, 256, 0}, {165, 82, 8, 256, 24},
	} {
		f := coreFixture(tc.cpus, tc.gpus)
		for _, idle := range []bool{false, true} {
			if idle {
				for i := range f.GPUs {
					f.GPUs[i].Clients = nil
				}
			}
			v.update(f)
			press(v, tcell.KeyHome)
			text := render(t, s, v, tc.w, tc.h)
			lines := strings.Split(text, "\n")
			y, header := findLine(t, text, "GPU△")
			if !strings.HasPrefix(header, "GPU△   PID  USER") || !strings.HasSuffix(header, "Command") ||
				strings.Contains(text, "Processes:") || strings.Contains(text, "All Processes") ||
				strings.ContainsAny(strings.Join(lines[y:], ""), "│─═╒╕╞╡╘╛") {
				t.Fatalf("unexpected process title, border or header at %dx%d\n%s", tc.w, tc.h, text)
			}
			if tc.w >= 57 && !strings.Contains(strings.Join(strings.Fields(header), " "), "CPU% MEM% TIME Command") {
				t.Fatalf("missing common columns or elapsed time: %q", header)
			}
			if idle {
				if v.gpu.page != 1 || lines[y+1] != "No running processes found" {
					t.Fatalf("wrong idle GPU row: %q", lines[y+1])
				}
				expectCells(t, s, 4, y, tc.w-4, tcell.StyleDefault.Foreground(tcell.ColorBlack).Background(tcell.ColorPurple))
			} else if !strings.Contains(lines[y+1], "1290456") {
				t.Fatalf("wrong first GPU row: %q", lines[y+1])
			}
			if (lines[y-1] == "") != (tc.meterRows > 0) {
				t.Fatalf("expected a gap above the GPU table only with CPU meters at %dx%d\n%s", tc.w, tc.h, text)
			}
			end := y - 2 // Bottom border and one blank row.
			for i, line := range lines {
				if meterPattern.MatchString(line) != (i >= end-tc.meterRows && i < end) {
					t.Fatalf("expected %d meter rows before the gap at %dx%d\n%s", tc.meterRows, tc.w, tc.h, text)
				}
			}
			host := y + 1 + v.gpu.page + 1
			if lines[host-2] == "" || lines[host-1] != " 1 Main  2 I/O  3 Network" ||
				!strings.HasPrefix(lines[host], "   PID  USER") || !strings.HasPrefix(lines[host+1], "1290456 ") {
				t.Fatalf("expected tabs, host header and first process at %dx%d\n%s", tc.w, tc.h, text)
			}
		}
	}
}

func TestShortAndManyGPUs(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	for i := 2; i < 12; i++ {
		g := f.GPUs[0]
		g.Index = i
		g.Clients = nil
		f.GPUs = append(f.GPUs, g)
	}
	v.update(f)
	for _, w := range []int{1, 10, 32, 40, 54, 55, 60, 66, 78, 80, 100, 120} {
		for _, h := range []int{1, 6, 12, 16, 20, 24, 32, 60, 80} {
			text := render(t, s, v, w, h)
			if w >= 40 && h >= 12 && (!strings.Contains(text, "1290456") || !strings.Contains(text, "87%") || !strings.Contains(text, "q Quit")) {
				t.Fatalf("short %dx%d:\n%s", w, h, text)
			}
		}
	}
}

func TestEmptyAndUnavailable(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	for i := range f.GPUs {
		f.GPUs[i].Clients = nil
	}
	v.update(f)
	for _, w := range []int{40, 60, 78, 79, 80, 120, 148} {
		text := render(t, s, v, w, 24)
		above, below := splitProcesses(t, text)
		if !strings.Contains(above, "GPU△") || !strings.Contains(above, "No running processes found") ||
			!strings.Contains(below, "1290456") || !strings.Contains(below, "python") || !strings.Contains(below, "init") {
			t.Fatalf("idle GPU at width %d\n%s", w, text)
		}
	}
	f.GPUs = nil
	f.GPUError = "GPU driver unavailable"
	v.update(f)
	text := render(t, s, v, 40, 24)
	if !strings.Contains(text, f.GPUError) || !strings.Contains(text, "python") {
		t.Fatal("GPU driver error")
	}
	f.HostProcessError = "Cannot read /proc"
	f.Processes = nil
	v.update(f)
	text = render(t, s, v, 40, 24)
	if !strings.Contains(text, f.HostProcessError) || !strings.Contains(text, "GPU list unavailable") {
		t.Fatal(text)
	}
}

func TestGPUProcessError(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := fixture()
	f.GPUProcessError = "GPU 1: process list incomplete"
	f.GPUs[1].Clients = nil
	for _, partial := range []bool{true, false} {
		if !partial {
			f.GPUs[0].Clients = nil
		}
		v.update(f)
		text := render(t, s, v, 40, 24)
		gpu, host := splitProcesses(t, text)
		if strings.Count(gpu, f.GPUProcessError) != 1 || !strings.HasSuffix(gpu, f.GPUProcessError+"\n 1 Main  2 I/O  3 Network") || strings.Contains(gpu, "No running") ||
			strings.Contains(gpu, "1290456") != partial || !strings.Contains(host, "1290456") {
			t.Fatal(text)
		}
	}
}

func TestProcessGapShortScreens(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := fixture()
	for _, warning := range []string{"", "incomplete GPU list"} {
		f.GPUProcessError = warning
		v.update(f)
		for _, h := range []int{8, 7, 6, 5, 8} {
			text := render(t, s, v, 40, h)
			gpu, host := splitProcesses(t, text)
			wantGap := h >= 7 && (warning == "" || h >= 8)
			if strings.HasSuffix(gpu, "\n 1 Main  2 I/O  3 Network") != wantGap || strings.HasSuffix(gpu, "\n") ||
				!strings.Contains(gpu, "1290456") || !strings.Contains(host, "1290456") || !strings.HasSuffix(host, "q Quit") ||
				(warning != "" && h >= 6 && !strings.Contains(gpu, warning)) {
				t.Fatalf("expected gap=%t, one process per table and footer at %d rows\n%s", wantGap, h, text)
			}
		}
	}
}

func TestVisiblePIDsAcrossTables(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := fixture()
	f.GPUs[1].Clients[1290456] = monitor.Client{}
	for pid := 2000000; pid < 2000010; pid++ {
		f.Processes[pid] = monitor.Process{PID: pid, Command: "worker"}
		f.GPUs[1].Clients[pid] = monitor.Client{}
	}
	v.update(f)
	check := func(pids ...int) {
		t.Helper()
		text := render(t, s, v, 40, 24)
		want := make(map[int]bool)
		for _, pid := range pids {
			want[pid] = true
		}
		if got := v.sampleOptions().VisiblePIDs; !maps.Equal(got, want) {
			t.Fatalf("visible PIDs %v, want %v\n%s", got, want, text)
		}
	}
	// 1290456 appears on both GPUs and in the host table. Only 725 is
	// visible exclusively on the GPU side among the original four PIDs.
	check(1, 310, 1290456, 725, 2000000)
	press(v, tcell.KeyEnd)
	check(1, 310, 1290456, 2000006, 2000007, 2000008, 2000009)
	press(v, tcell.KeyTab)
	press(v, tcell.KeyEnd)
	check(2000006, 2000007, 2000008, 2000009)
}

func press(v *view, k tcell.Key) bool { return v.key(tcell.NewEventKey(k, 0, 0)) }

func typeKeys(v *view, text string) {
	for _, r := range text {
		v.key(tcell.NewEventKey(tcell.KeyRune, r, 0))
	}
}

func TestInteraction(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	v.update(f)
	if len(v.focus.rows) != 2 || v.focus.rows[0].gpu != 0 {
		t.Fatal(v.focus.rows)
	}
	press(v, tcell.KeyTab)
	if v.focus != &v.host || len(v.focus.rows) != 4 || v.focus.rows[0].PID != 1290456 {
		t.Fatal(v.focus.rows)
	}
	typeKeys(v, "I")
	if v.snap.Processes[v.focus.rows[0].PID].CPU != monitor.Num(0) {
		t.Fatal(v.focus.rows)
	}
	typeKeys(v, "./学習")
	press(v, tcell.KeyEnter)
	if len(v.focus.rows) != 1 || v.focus.rows[0].PID != 1290456 {
		t.Fatal(v.focus.rows)
	}
	typeKeys(v, "t")
	if len(v.focus.rows) != 3 || v.focus.rows[0].PID != 1 || !strings.Contains(render(t, s, v, 120, 36), "└─python 学習.py") {
		t.Fatal(v.focus.rows)
	}
	press(v, tcell.KeyEscape)
	press(v, tcell.KeyHome)
	typeKeys(v, " ")
	if len(v.focus.rows) != 1 || !v.focus.rows[0].closed {
		t.Fatal(v.focus.rows)
	}
	typeKeys(v, " ")
	if len(v.focus.rows) != 4 {
		t.Fatal("unfold")
	}
	typeKeys(v, "t")
	press(v, tcell.KeyEnd)
	selected := v.focus.rows[v.focus.cursor].PID
	delete(f.Processes, 1)
	v.update(f)
	if v.focus.rows[v.focus.cursor].PID != selected {
		t.Fatal("selection moved")
	}
	typeKeys(v, "h")
	help := render(t, s, v, 40, 24)
	if !strings.Contains(help, "CPU cores → GPU → All processes") || !strings.Contains(help, "Tree with ancestors") {
		t.Fatal(help)
	}
	press(v, tcell.KeyEscape)
	if !press(v, tcell.KeyCtrlC) || !v.key(tcell.NewEventKey(tcell.KeyRune, 'q', 0)) {
		t.Fatal("quit")
	}
}

func TestMultiGPU(t *testing.T) {
	f := fixture()
	f.GPUs[1].Clients[1290456] = monitor.Client{Memory: monitor.Num(64 << 20)}
	v := newView()
	v.update(f)
	if len(v.focus.rows) != 3 || v.focus.rows[0].gpu != 0 || v.focus.rows[2].gpu != 1 || v.focus.rows[2].PID != 1290456 {
		t.Fatal(v.focus.rows)
	}
	typeKeys(v, "....")
	if v.focus.order != smOrder || v.focus.rows[0].SM != monitor.Num(81) {
		t.Fatal(v.focus.rows)
	}
	typeKeys(v, "I")
	if !v.focus.rows[0].SM.Valid || v.focus.rows[1].SM.Valid {
		t.Fatal("unknown samples should sort last")
	}
	typeKeys(v, "/1290456")
	press(v, tcell.KeyEnter)
	if len(v.focus.rows) != 2 {
		t.Fatal("missing device for shared PID")
	}
	typeKeys(v, "t")
	press(v, tcell.KeyHome)
	typeKeys(v, " ")
	if len(v.focus.rows) != 1 {
		t.Fatal("cannot fold filtered tree")
	}
	press(v, tcell.KeyEscape)
	typeKeys(v, "/alex")
	if len(v.focus.rows) != 3 {
		t.Fatal("parent still folded in new search")
	}
	press(v, tcell.KeyEscape)
	typeKeys(v, "t")
	if len(v.focus.rows) != 3 {
		t.Fatal("filter not cleared")
	}
}

func TestHighLoadAndCommand(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	n := monitor.Num
	f.Host.Load = [3]monitor.Metric{n(185.5), n(125.1), n(104.3)}
	f.Host.CPU = n(100)
	f.GPUs[0].Util = n(100)
	p := f.Processes[1290456]
	p.Command = "/opt/venv/bin/python 日本語.py"
	f.Processes[p.PID] = p
	v.update(f)
	text := render(t, s, v, 40, 24)
	for _, needle := range []string{"100%", "100.0%", "185.5 125.1 104.3", "python", "368W", "23.99G"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %q\n%s", needle, text)
		}
	}
	press(v, tcell.KeyRight)
	press(v, tcell.KeyRight)
	text = render(t, s, v, 40, 24)
	if !strings.Contains(text, "本語.py") {
		t.Fatal(text)
	}
	typeKeys(v, "f")
	if !strings.Contains(render(t, s, v, 60, 24), "RTX 4090") {
		t.Fatal("full layout")
	}
	typeKeys(v, "c")
	if strings.Contains(render(t, s, v, 120, 40), "RTX 4090") {
		t.Fatal("compact layout")
	}
}

func TestHistoryAndColors(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	v.update(f)
	f.Time = f.Time.Add(2 * time.Second)
	f.GPUs[0].Util = monitor.Metric{}
	v.update(f)
	f.GPUs[1].Util = monitor.Num(70)
	v.update(f)
	now := f.Time.Unix() % int64(len(v.history))
	if v.history[now].values[gpu] != monitor.Num(70) || v.history[now-1].values[gpu].Valid {
		t.Fatal("missing samples or refresh changed history")
	}
	render(t, s, v, 80, 24)
	if _, style, _ := s.Get(4, 6); style != red {
		t.Fatal("high memory usage should be red")
	}
	if _, style, _ := s.Get(4, 8); style != yellow {
		t.Fatal("moderate GPU usage should be yellow")
	}
	if intensity(monitor.Num(0), monitor.Num(0)) != green || intensity(monitor.Metric{}, monitor.Metric{}) != dim {
		t.Fatal("missing intensity")
	}
}

func TestNarrowTree(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	for i := 2; i <= 5; i++ {
		f.Processes[i] = monitor.Process{PID: i, PPID: i - 1, Command: "parent"}
	}
	f.Processes[2353090] = monitor.Process{PID: 2353090, PPID: 5, Command: "./mjtop"}
	v.update(f)
	press(v, tcell.KeyTab)
	typeKeys(v, "t/2353090")
	press(v, tcell.KeyEnter)
	press(v, tcell.KeyEnd)
	text := render(t, s, v, 40, 24)
	if !strings.Contains(text, "/2353090") || !strings.Contains(text, "└─mjtop") {
		t.Fatal(text)
	}
}

func TestSimultaneousProcesses(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := fixture()
	f.GPUs[1].Clients[1290456] = monitor.Client{Memory: monitor.Num(64 << 20)}
	// A PID visible only to the GPU driver must not become a host process.
	f.GPUs[1].Clients[4000000] = monitor.Client{Memory: monitor.Num(3 << 20)}
	v.update(f)
	text := render(t, s, v, 148, 82)
	upper, lower := splitProcesses(t, text)
	if !strings.Contains(strings.Join(strings.Fields(upper), " "), "GPU△ PID USER GPU-MEM %SM %GMBW CPU% MEM% TIME Command") || !strings.Contains(lower, "▶ GPU (4)  Tab All (4)") {
		t.Fatal(text)
	}
	if strings.Count(upper, "1290456") != 2 || strings.Count(lower, "1290456") != 1 ||
		!strings.Contains(upper, "4000000") || strings.Contains(lower, "4000000") {
		t.Fatal("GPU and host PIDs mixed up\n" + text)
	}
	for _, item := range []string{"12288MiB", "64.00MiB", "05:56"} {
		if !strings.Contains(upper, item) || strings.Contains(lower, item) {
			t.Fatalf("expected %q only above\n%s", item, text)
		}
	}
	for _, item := range []string{"PID USER PRI NI VIRT RES SHR S CPU%▽ MEM% TIME+ Command", "1290456 mjun 15 -5 4131M 941M 7896 R 355.6 3.4 2:03.45 python"} {
		if !strings.Contains(strings.Join(strings.Fields(lower), " "), item) || strings.Contains(upper, item) {
			t.Fatalf("missing host fields %q\n%s", item, text)
		}
	}
	if strings.Index(lower, "python") > strings.Index(lower, "init") || strings.Index(lower, "init") > strings.Index(lower, "bash") {
		t.Fatal("host table not sorted by CPU")
	}
}

func TestIndependentTables(t *testing.T) {
	v := newView()
	s := simulation(t)
	f := fixture()
	v.update(f)
	typeKeys(v, "...I/python")
	press(v, tcell.KeyEnter)
	typeKeys(v, "t")
	press(v, tcell.KeyHome)
	typeKeys(v, " ")
	press(v, tcell.KeyRight)
	press(v, tcell.KeyTab)
	typeKeys(v, "../alex")
	press(v, tcell.KeyEnter)
	press(v, tcell.KeyHome)
	v.update(f)
	text := render(t, s, v, 148, 82)
	if !strings.Contains(text, "▶ All (1) /alex  Tab GPU (1) Tree /python") || !strings.Contains(text, "TIME+▽") || !strings.Contains(text, "GPU-MEM△") ||
		!strings.Contains(text, "render image") || v.gpu.pan != 4 || !v.gpu.rows[0].closed || v.gpu.cursor != 0 {
		t.Fatal(text)
	}
	press(v, tcell.KeyTab)
	typeKeys(v, " ")
	press(v, tcell.KeyEnd)
	text = render(t, s, v, 148, 82)
	if !strings.Contains(text, "▶ GPU (3) Tree /python") || v.host.query != "alex" || v.host.tree ||
		v.host.pan != 0 || v.host.cursor != 0 || v.host.rows[0].PID != 725 || v.host.order != cpuTimeOrder {
		t.Fatal(text)
	}
	press(v, tcell.KeyTab)
	press(v, tcell.KeyEscape)
	typeKeys(v, "/nomatch")
	press(v, tcell.KeyTab)
	if !v.host.searching || v.focus != &v.gpu || v.gpu.rows[v.gpu.cursor].PID != 1290456 {
		t.Fatal("tab lost an active filter or selection")
	}
	text = render(t, s, v, 78, 24)
	if !strings.Contains(text, "No matching processes") || !strings.Contains(text, "1290456") {
		t.Fatal(text)
	}
}

func TestProcessStatusResize(t *testing.T) {
	s := simulation(t)
	v := newView()
	v.update(fixture())
	press(v, tcell.KeyTab)
	typeKeys(v, "I")
	text := render(t, s, v, 40, 24)
	if !strings.Contains(text, "CPU%△") {
		t.Fatal(text)
	}
	typeKeys(v, ",")
	text = render(t, s, v, 40, 24)
	if !strings.Contains(text, "S△ CPU%") {
		t.Fatal(text)
	}
	typeKeys(v, ",/学習")
	text = render(t, s, v, 40, 24)
	if !strings.Contains(text, "▶ All Find: 学習") {
		t.Fatal(text)
	}
	press(v, tcell.KeyEnter)
	text = render(t, s, v, 40, 24)
	if !strings.Contains(text, "▶ All SHR▽ /学習") || !strings.Contains(text, "Tab GPU") || !strings.Contains(text, "q Quit") {
		t.Fatal(text)
	}
	text = render(t, s, v, 148, 82)
	if strings.Count(text, "SHR▽") != 1 || !strings.Contains(text, "SHR▽ S") || !strings.Contains(text, "▶ All (1) /学習") {
		t.Fatal(text)
	}
}

func TestBusyTablesResize(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := coreFixture(256, 8)
	for i := range f.GPUs {
		f.GPUs[i].Clients = make(map[int]monitor.Client)
	}
	for i := range 96 {
		pid := 2200000 + i
		f.Processes[pid] = monitor.Process{PID: pid, CPU: monitor.Num(float64(i + 1)), State: "R", Command: "worker"}
		f.GPUs[i%8].Clients[pid] = monitor.Client{Memory: monitor.Num(1 << 30)}
	}
	v.update(f)
	text := render(t, s, v, 165, 82)
	gpu, host := splitProcesses(t, text)
	if v.gpu.page != 8 || v.host.page != 5 || strings.Count(gpu, "worker") != 8 ||
		strings.Count(host, "worker") != 4 || !strings.Contains(host, "python") {
		t.Fatal(text)
	}
	t.Log("\n" + strings.Join(strings.Split(text, "\n")[66:], "\n"))
	press(v, tcell.KeyEnd)
	press(v, tcell.KeyTab)
	press(v, tcell.KeyEnd)
	for _, size := range [][2]int{{165, 82}, {40, 24}, {57, 46}, {60, 24}, {78, 24}, {79, 24}, {80, 24}, {120, 24}, {165, 82}} {
		w, h := size[0], size[1]
		v.update(f)
		text = render(t, s, v, w, h)
		upper, lower := splitProcesses(t, text)
		if v.gpu.top == 0 || v.host.top == 0 ||
			v.gpu.top+v.gpu.page != len(v.gpu.rows) || v.host.top+v.host.page != len(v.host.rows) ||
			!strings.Contains(upper, "2200095") || !strings.Contains(lower, "725") ||
			!strings.Contains(lower, "q Quit") {
			t.Fatalf("lost end of a table at %dx%d\n%s", w, h, text)
		}
		if h == 82 && len(meterPattern.FindAllString(text, -1)) != 256 {
			t.Fatal("lost CPU bars on busy GPUs")
		}
	}
	press(v, tcell.KeyPgUp)
	press(v, tcell.KeyTab)
	press(v, tcell.KeyHome)
	render(t, s, v, 165, 82)
	if v.gpu.top != 0 || v.host.cursor != len(v.host.rows)-1-v.host.page || v.host.top == 0 {
		t.Fatal("table scroll positions are linked")
	}
}

func TestSampleMetadataRequirements(t *testing.T) {
	v := newView()
	v.update(fixture())
	const user, search, shared = monitor.ProcessUser, monitor.ProcessUser | monitor.ProcessCommand, monitor.ProcessShared
	check := func(host, gpu, tree monitor.ProcessFields) {
		t.Helper()
		opts := v.sampleOptions()
		if opts.HostFields != host || opts.GPUFields != gpu || opts.GPUAncestorFields != tree || opts.Force {
			t.Fatalf("got host=%b gpu=%b tree=%b force=%t, want %b %b %b", opts.HostFields, opts.GPUFields, opts.GPUAncestorFields, opts.Force, host, gpu, tree)
		}
	}
	check(0, 0, 0)
	v.gpu.query = "train"
	v.gpu.tree = true
	check(0, search, 0)
	v.gpu.order = userOrder
	check(0, search, user)
	v.gpu.query = ""
	check(0, user, user)
	v.gpu.tree = false
	v.host.order = shrOrder
	check(shared, user, 0)
	v.host.query = "alice"
	check(search|shared, user, 0)
	v.gpu.order = gpuOrder
	v.host.order = userOrder
	check(search, 0, 0)
	v.host.query = ""
	check(user, 0, 0)
	v.gpu.order, v.gpu.tree = commandOrder, true
	check(user, monitor.ProcessCommand, monitor.ProcessCommand)
	v.host.order = commandOrder
	check(monitor.ProcessCommand, monitor.ProcessCommand, monitor.ProcessCommand)
}

func TestGPUFilterMatchesClientsBeforeAddingAncestors(t *testing.T) {
	v := newView()
	v.update(fixture())
	typeKeys(v, "t/bash")
	if len(v.gpu.rows) != 0 {
		t.Fatal("a match on a non-GPU ancestor included its children")
	}
	press(v, tcell.KeyCtrlU)
	typeKeys(v, "MJUN PYTHON")
	if rows := v.gpu.rows; len(rows) != 3 || rows[0].PID != 1 || rows[1].PID != 310 || rows[2].PID != 1290456 {
		t.Fatal("expected the matching GPU process and both ancestors")
	}
}

func TestRebuildSortKeysAndClients(t *testing.T) {
	n := monitor.Num
	s := monitor.Snapshot{
		Processes: map[int]monitor.Process{
			1: {PID: 1, User: "z", Command: "z", Priority: 20, Nice: 1, State: "S", CPU: n(0), RAM: n(0), CPUTime: n(0), Virtual: n(0), Resident: n(0), Shared: n(0)},
			2: {PID: 2, User: "a", Command: "a", Priority: 10, Nice: -1, State: "R", CPU: n(1), RAM: n(1), CPUTime: n(1), Virtual: n(1), Resident: n(1), Shared: n(1)},
		},
		GPUs: []monitor.GPU{
			{Index: 0, Clients: map[int]monitor.Client{1: {Memory: n(1)}, 2: {Memory: n(2)}}},
			{Index: 1, Clients: map[int]monitor.Client{1: {Memory: n(3)}, 3: {}}},
		},
	}
	v := newView()
	for _, col := range v.host.columns() {
		v.host.order = col
		for _, reverse := range []bool{false, true} {
			v.host.reverse = reverse
			v.update(s)
			want := 2
			if (col == pidOrder) != reverse {
				want = 1
			}
			if v.host.rows[0].PID != want {
				t.Fatalf("%s reverse=%t: first PID %d, want %d", col, reverse, v.host.rows[0].PID, want)
			}
		}
	}
	v.gpu.order = vramOrder
	v.update(s)
	v.gpu.cursor = 0
	s.GPUs[1].Clients[1] = monitor.Client{Memory: n(0)}
	delete(s.GPUs[0].Clients, 2)
	v.update(s)
	if len(v.gpu.rows) != 3 || v.gpu.cursor != 1 || v.gpu.rows[0].Memory != n(1) ||
		v.gpu.rows[1].gpu != 1 || v.gpu.rows[1].Memory != n(0) || v.gpu.rows[2].PID != 3 {
		t.Fatal("GPU client memory, identity or missing-PID ordering changed")
	}
}
