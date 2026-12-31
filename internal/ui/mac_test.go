package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

func macFixture() monitor.Snapshot {
	n := monitor.Num
	const mib, gib = 1 << 20, 1 << 30
	s := monitor.Snapshot{
		Time: time.Date(2026, 12, 31, 2, 37, 39, 0, time.UTC),
		User: "mjun", Hostname: "artemis", Driver: "macOS 27.2.1",
		Host: monitor.Host{
			CPU: n(85.5), Uptime: n(9*86400 + 15*3600 + 41*60 + 11), Tasks: 1146, Threads: 6332,
			RAM:  monitor.Memory{Used: n(24.93 * gib), Total: n(32 * gib)},
			Swap: monitor.Memory{Used: n(.86 * gib), Total: n(2 * gib)},
			Load: [3]monitor.Metric{n(76.13), n(48.76), n(25.44)},
		},
		GPUs: []monitor.GPU{{
			Name: "Apple M5", Cores: 10, Util: n(29.6), Power: n(.43), Temp: n(64.9),
			Memory:  monitor.Memory{Used: n(986 * mib), Total: n(32 * gib)},
			Details: monitor.GPUDetails{GraphicsMHz: n(496.2)},
			Clients: map[int]monitor.Client{
				411:   {Memory: n(697.8 * mib), SM: n(28.52)},
				55568: {Memory: n(1.78 * mib), SM: n(1.04)},
				3118:  {Memory: n(80 << 10), SM: n(0)},
			},
		}},
		Processes: map[int]monitor.Process{
			1:     {PID: 1, User: "root", Command: "/sbin/launchd", CPU: n(.4), RAM: n(.1), Resident: n(26 * mib), CPUTime: n(900), Age: n(835000)},
			411:   {PID: 411, PPID: 1, User: "_windowserver", Command: "WindowServer", CPU: n(30.4), RAM: n(.5), Resident: n(176 * mib), CPUTime: n(244860), Age: n(834000)},
			3118:  {PID: 3118, PPID: 1, User: "root", Command: "/usr/libexec/TouchBarServer", CPU: n(0), RAM: n(0), Resident: n(9 * mib), CPUTime: n(3), Age: n(834000)},
			55568: {PID: 55568, PPID: 1, User: "mjun", Command: "ControlCenter", CPU: n(.8), RAM: n(.1), Resident: n(40 * mib), CPUTime: n(80), Age: n(31920)},
			93210: {PID: 93210, PPID: 1, User: "mjun", Nice: 5, Command: "rustc --crate-name serde", CPU: n(75.3), RAM: n(.7), Resident: n(223 * mib), CPUTime: n(4.23), Age: n(6)},
		},
	}
	for i := range 10 {
		s.Host.Cores = append(s.Host.Cores, monitor.Core{ID: i, Usage: n(50), MHz: n(2349)})
	}
	return s
}

func macView(s monitor.Snapshot) *view {
	v := newMacView()
	v.update(s)
	return v
}

// macTables splits the screen at the headers of the GPU table and the host table.
func macTables(t *testing.T, text string) (gpu, host []string) {
	t.Helper()
	lines := strings.Split(text, "\n")
	var headers []int
	for i, line := range lines {
		if strings.HasPrefix(line, "   PID") {
			headers = append(headers, i)
		}
	}
	if len(headers) != 2 {
		t.Fatalf("%d process tables, want 2\n%s", len(headers), text)
	}
	return lines[headers[0]:headers[1]], lines[headers[1]:]
}

func TestMacScreen(t *testing.T) {
	version := Version
	Version = "v0.2.0"
	defer func() { Version = version }()
	s := simulation(t)
	for _, tc := range []struct {
		w, h int
		want string
	}{
		{120, 44, `
╒═════════════════════════════════════════════════════════════════════════════╕
│ MJTOP  v0.2.0                                                  macOS 27.2.1 │ Tasks: 1146, 6332 thr
├─────────────────────────────────────────────────────────────────────────────┤
│ Apple M5  10-core GPU                                  496 MHz  0.4 W  65°C │ Load average: 76.13 48.76 25.44
│ UTL ███████████▎                                                      29.6% │ Uptime: 9 days, 15:41:11
│ MEM █▏                                           986.0MiB / 32.00GiB   3.0% │
╞═════════════════════════════════════════════════════════════════════════════╪════════════════════════════════════════╕
`},
		{60, 30, `
╒══════════════════════════════════════════════════════════╕
│ MJTOP  v0.2.0                               macOS 27.2.1 │
├──────────────────────────────────────────────────────────┤
│ Apple M5  10-core GPU               496 MHz  0.4 W  65°C │
│ UTL █████▋                                         29.6% │
│ MEM ▋                         986.0MiB / 32.00GiB   3.0% │
╘══════════════════════════════════════════════════════════╛
`},
	} {
		text := render(t, s, macView(macFixture()), tc.w, tc.h)
		if !strings.Contains(text, tc.want) {
			t.Errorf("%dx%d: want this panel%s\ngot\n%s", tc.w, tc.h, tc.want, text)
		}
		for _, label := range []string{"NVIDIA", "Driver", "Persistence", "Pwr", "Cap", "Bus-Id", "ECC", "Compute", "Perf", "ioctl", "GPU  Name"} {
			if strings.Contains(text, label) {
				t.Errorf("%dx%d: label %q is for NVIDIA GPUs\n%s", tc.w, tc.h, label, text)
			}
		}
	}
}

// checkFrames requires every arm of a box character to meet an arm of its neighbor.
func checkFrames(t *testing.T, text string) {
	t.Helper()
	const up, down, left, right = 1, 2, 4, 8
	arms := map[rune]int{
		'│': up | down, '─': left | right, '═': left | right, '╴': left, '╶': right,
		'╒': down | right, '╕': down | left, '╘': up | right, '╛': up | left,
		'├': up | down | right, '╞': up | down | right, '┤': up | down | left, '╡': up | down | left,
		'┬': down | left | right, '╤': down | left | right, '╧': up | left | right,
		'┼': up | down | left | right, '╪': up | down | left | right,
	}
	// The ticks of a time axis only continue to the right.
	var grid [][]rune
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "s├", "s╶"), "\n") {
		grid = append(grid, []rune(line))
	}
	for y, line := range grid {
		for x, r := range line {
			for _, side := range []struct{ arm, dx, dy, opposite int }{{up, 0, -1, down}, {down, 0, 1, up}, {left, -1, 0, right}, {right, 1, 0, left}} {
				nx, ny := x+side.dx, y+side.dy
				if arms[r]&side.arm != 0 && (ny < 0 || ny >= len(grid) || nx < 0 || nx >= len(grid[ny]) || arms[grid[ny][nx]]&side.opposite == 0) {
					t.Fatalf("the %c in row %d, column %d leads nowhere\n%s", r, y, x, text)
				}
			}
		}
	}
}

func TestMacResize(t *testing.T) {
	s := simulation(t)
	ultra := macFixture()
	ultra.GPUs[0].Name, ultra.GPUs[0].Cores, ultra.GPUs[0].FanRPM = "Apple M3 Ultra", 80, monitor.Num(1693)
	ultra.GPUs[0].Power, ultra.GPUs[0].Details.GraphicsMHz = monitor.Num(123.4), monitor.Num(1398)
	ultra.GPUs[0].Memory = monitor.Memory{Used: monitor.Num(1023 << 20), Total: monitor.Num(512 << 30)}
	ultra.GPUs[0].Clients[411] = monitor.Client{Memory: monitor.Num(1 << 30), SM: monitor.Num(100)}
	views := []struct {
		*view
		memory, values []string
		full           int // The narrowest screen with room for the core count and the fan.
	}{
		{macView(macFixture()), []string{"986.0MiB / 32.00GiB", "986M/32.0G"}, []string{"Apple M5", "29.6%", "3.0%", "496 MHz", "0.4 W", "65°C"}, 48},
		{macView(ultra), []string{"1023MiB / 512.0GiB", "1023M/512G"}, []string{"M3 Ultra", "29.6%", "0.2%", "1398 MHz", "123.4 W", "65°C", " 100.0 "}, 69},
	}
	check := func(w, h int) {
		t.Helper()
		for _, v := range views {
			text := render(t, s, v.view, w, h)
			checkFrames(t, text)
			for _, want := range v.values {
				if !strings.Contains(text, want) {
					t.Fatalf("no %q at %dx%d\n%s", want, w, h, text)
				}
			}
			if !strings.Contains(text, v.memory[0]) && !strings.Contains(text, v.memory[1]) {
				t.Fatalf("no GPU memory at %dx%d\n%s", w, h, text)
			}
			g := v.snap.GPUs[0]
			if got := strings.Contains(text, fmt.Sprintf("%s  %d-core GPU ", g.Name, g.Cores)); got != (w >= v.full) {
				t.Fatalf("core count shown: %v at %dx%d\n%s", got, w, h, text)
			}
			if w >= v.full && strings.Contains(text, "Fan") != g.FanRPM.Valid {
				t.Fatalf("want a fan: %v at %dx%d\n%s", g.FanRPM.Valid, w, h, text)
			}
			macTables(t, text)
		}
	}
	// The height only decides whether there are charts and CPU cores.
	for w := 40; w <= 181; w++ {
		check(w, 44)
	}
	for h := 20; h <= 82; h++ {
		check(40, h)
		check(120, h)
	}
}

func TestMacUnavailableValues(t *testing.T) {
	s := simulation(t)
	f := macFixture()
	if text := render(t, s, macView(f), 120, 44); strings.Contains(text, "Fan") {
		t.Errorf("a Mac without a fan shows one\n%s", text)
	}
	f.GPUs[0].FanRPM = monitor.Num(1693)
	if text := render(t, s, macView(f), 120, 44); !strings.Contains(text, " 496 MHz  0.4 W  65°C  Fan 1693 RPM │") {
		t.Errorf("fan speed missing\n%s", text)
	}

	g := &f.GPUs[0]
	g.Util, g.Power, g.Temp, g.FanRPM, g.Details.GraphicsMHz = monitor.Metric{}, monitor.Metric{}, monitor.Metric{}, monitor.Metric{}, monitor.Metric{}
	g.Memory.Used = monitor.Metric{}
	g.Clients = map[int]monitor.Client{411: {Memory: monitor.Num(697 << 20)}}
	text := render(t, s, macView(f), 120, 44)
	if !strings.Contains(text, " N/A MHz  N/A W  N/A │") {
		t.Errorf("missing values should read N/A\n%s", text)
	}
	for label, want := range map[string]string{"│ UTL": "UTL N/A", "│ MEM": "MEM N/A / 32.00GiB N/A"} {
		_, line := findLine(t, text, label)
		if panel := strings.Split(line, "│")[1]; strings.Join(strings.Fields(panel), " ") != want {
			t.Errorf("a bar without a value: %q", panel)
		}
	}
	if gpu, _ := macTables(t, text); !strings.Contains(strings.Join(strings.Fields(gpu[1]), " "), "411 _windowser 697.0MiB N/A 30.4") {
		t.Errorf("GPU process without a share: %q", gpu[1])
	}
}

func TestMacShortScreen(t *testing.T) {
	s := simulation(t)
	for _, size := range [][2]int{{120, 19}, {120, 12}, {39, 44}, {30, 24}, {24, 11}} {
		w, h := size[0], size[1]
		text := render(t, s, macView(macFixture()), w, h)
		_, line := findLine(t, text, "GPU  30%")
		if !strings.HasPrefix(line, "GPU  30%  986M/32.0G") || w >= 44 && line != "GPU  30%  986M/32.0G  65°C  0.4 W  496 MHz" {
			t.Errorf("%dx%d: GPU line %q", w, h, line)
		}
		if strings.ContainsAny(text, "│═") || strings.Contains(line, "N/A") {
			t.Errorf("%dx%d: want one line for the GPU\n%s", w, h, text)
		}
	}
	for w := 1; w < 60; w++ {
		for h := 1; h < 20; h++ {
			render(t, s, macView(macFixture()), w, h)
		}
	}
}

func TestMacTables(t *testing.T) {
	s := simulation(t)
	v := macView(macFixture())
	gpu, host := macTables(t, render(t, s, v, 120, 44))
	fields := func(line string) string { return strings.Join(strings.Fields(line), " ") }
	for _, tc := range []struct {
		name string
		rows []string
		want []string
	}{
		{"GPU", gpu, []string{
			"PID USER GPU-MEM GPU%▽ CPU% MEM% TIME Command",
			"411 _windowser 697.8MiB 28.5 30.4 0.5 9d15h WindowServer",
			"55568 mjun 1.78MiB 1.0 0.8 0.1 8h52m ControlCenter",
			"3118 root 80KiB 0.0 0.0 0.0 9d15h /usr/libexec/TouchBarServer",
			"1 Main 2 I/O 3 Network",
		}},
		{"host", host[:6], []string{
			"PID USER NI RES CPU%▽ MEM% TIME+ Command",
			"93210 mjun 5 223M 75.3 0.7 0:04.23 rustc --crate-name serde",
			"411 _windowser 0 176M 30.4 0.5 2d20h01m WindowServer",
			"55568 mjun 0 40960 0.8 0.1 1:20.00 ControlCenter",
			"1 root 0 26624 0.4 0.1 15:00.00 /sbin/launchd",
			"3118 root 0 9216 0.0 0.0 0:03.00 /usr/libexec/TouchBarServer",
		}},
	} {
		got := make([]string, len(tc.rows))
		for i, row := range tc.rows {
			got[i] = fields(row)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s table:\n%s\nwant\n%s", tc.name, strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
		}
	}
}

func TestMacSortCycle(t *testing.T) {
	s := simulation(t)
	v := macView(macFixture())
	// The arrow marks the column that a table is sorted by.
	sorted := func(rows []string) string {
		for _, label := range strings.Fields(rows[0]) {
			if strings.ContainsAny(label, "▽△") {
				return label
			}
		}
		return ""
	}
	for i, want := range [][]string{
		{"GPU%▽", "CPU%▽", "MEM%▽", "TIME▽", "Command△", "PID△", "USER△", "GPU-MEM▽", "GPU%▽"},
		{"CPU%▽", "MEM%▽", "TIME+▽", "Command△", "PID△", "USER△", "NI△", "RES▽", "CPU%▽"},
	} {
		for _, key := range []string{".", ","} {
			for step, label := range want {
				if step > 0 {
					typeKeys(v, key)
				}
				gpu, host := macTables(t, render(t, s, v, 120, 44))
				if got := sorted([][]string{gpu, host}[i]); got != label {
					t.Errorf("table %d after %d × %q: sorted by %q, want %q", i, step, key, got, label)
				}
			}
			slices.Reverse(want)
		}
		press(v, tcell.KeyTab)
	}
}

func TestMacGPUTableShare(t *testing.T) {
	s := simulation(t)
	f := macFixture()
	for pid := 1000; pid < 1040; pid++ {
		f.Processes[pid] = monitor.Process{PID: pid, User: "mjun", Command: "worker"}
		f.GPUs[0].Clients[pid] = monitor.Client{Memory: monitor.Num(1 << 20), SM: monitor.Num(1)}
	}
	linux := newView()
	linux.update(f)
	for _, h := range []int{24, 30, 44, 82} {
		gpu, host := macTables(t, render(t, s, macView(f), 120, h))
		// Leave out the headers, tabs and footer.
		gpuRows, room := len(gpu)-2, len(gpu)-2+len(host)-2
		if gpuRows != room/3 {
			t.Errorf("height %d: %d of %d rows for GPU processes, want a third", h, gpuRows, room)
		}
		render(t, s, linux, 120, h)
		if room := linux.gpu.page + linux.host.page; linux.gpu.page != room*2/3 {
			t.Errorf("height %d on Linux: %d of %d rows for GPU processes, want two thirds", h, linux.gpu.page, room)
		}
	}
}

func TestMacWithoutGPU(t *testing.T) {
	s := simulation(t)
	f := macFixture()
	f.GPUs, f.GPUError = nil, "No Apple GPU found"
	text := render(t, s, macView(f), 120, 44)
	if !strings.Contains(text, f.GPUError) || !strings.Contains(text, "rustc --crate-name serde") || !strings.Contains(text, "2349MHz") {
		t.Errorf("want the error, processes and CPU cores\n%s", text)
	}
}
