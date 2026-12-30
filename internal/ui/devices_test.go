package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

func TestReleaseVersionFitsHeader(t *testing.T) {
	original := Version
	t.Cleanup(func() { Version = original })
	Version = "v2026.12.31"
	screen := simulation(t)
	v := newView()
	v.update(fixture())
	for _, width := range []int{60, 150} {
		text := render(t, screen, v, width, 42)
		_, header := findLine(t, text, "Driver Version:")
		if !strings.Contains(header, "580.65.06") || strings.Contains(header, Version) != (width == 150) {
			t.Errorf("%d columns: %s", width, header)
		}
	}
}

func TestGPUDetailsLayout(t *testing.T) {
	screen := simulation(t)
	for _, tc := range []struct{ w, devices, cores int }{{148, 2, 32}, {165, 8, 256}, {181, 1, 32}, {181, 8, 256}} {
		v := newView()
		v.update(coreFixture(tc.cores, tc.devices))
		text := render(t, screen, v, tc.w, 82)
		top, host := splitProcesses(t, text)
		table, gpu, ok := strings.Cut(top, "GPU△")
		if !ok || !strings.Contains(gpu, "1290456") || !strings.Contains(host, "1290456") ||
			len(meterPattern.FindAllString(table, -1)) != tc.cores || v.gpu.page < tc.devices || v.host.page < 4 {
			t.Fatalf("missing meters or processes for %d GPUs\n%s", tc.devices, text)
		}
		compact := strings.Join(strings.Fields(table), " ")
		for _, want := range []string{"2190/10501/1650", "G4 x16", "TX 12345.6 MB/s", "RX 0.0 MB/s", "54% 12% 0% │ 17 │", "Default", "On", "1830 ", "/ 450W"} {
			if strings.Count(compact, want) != tc.devices {
				t.Fatalf("missing %q for %d GPUs\n%s", want, tc.devices, table)
			}
		}
		for _, want := range []string{"Driver Version: 580.65.06", "ioctl", "Persistence-M", "PCIe", "FB ENC DEC", "Compute M.", "MEM:", "UTL:",
			"Tasks:", "Load average:", "Uptime:", "Fan RPM", "Pwr:Usage/Cap", "368W / 450W", "Volatile Uncorr. ECC"} {
			if !strings.Contains(compact, want) {
				t.Fatalf("missing %q\n%s", want, table)
			}
		}
		y, line := findLine(t, table, "0000:01:00.0")
		prefix, _, _ := strings.Cut(line, "│ TX ")
		start := textWidth(prefix) + 2
		expectCells(t, screen, start, y, 2, red)
		expectCells(t, screen, start, y+1, 2, red)
		if tc.devices > 1 {
			y, _ = findLine(t, table, "0000:02:00.0")
			expectCells(t, screen, start, y, 2, green)
		}
	}
}

func TestGPUDetailsResize(t *testing.T) {
	screen := simulation(t)
	v := newView()
	v.update(coreFixture(256, 8))
	for _, size := range [][2]int{{181, 82}, {40, 24}, {40, 82}, {57, 46}, {60, 82}, {67, 82}, {74, 82},
		{78, 82}, {79, 82}, {80, 82}, {99, 82}, {100, 82}, {119, 82}, {120, 82}, {147, 82}, {148, 82}, {165, 82}} {
		w, h := size[0], size[1]
		text := render(t, screen, v, w, h)
		top, host := splitProcesses(t, text)
		devices, gpu, found := strings.Cut(top, "GPU△")
		if !found || !strings.Contains(gpu, "1290456") || !strings.Contains(host, "1290456") ||
			!strings.Contains(devices, "87%") || !strings.Contains(devices, "20.75G") && !strings.Contains(devices, "20.8G") {
			t.Fatalf("lost primary information at %dx%d\n%s", w, h, text)
		}
		if !strings.Contains(devices, "368W") || h > 24 && !strings.Contains(devices, "ioctl") {
			t.Fatalf("missing power or ioctl header at %dx%d\n%s", w, h, devices)
		}
		checkDeviceBorders(t, devices, w)
		if w >= 74 && (!strings.Contains(devices, "2190/10501/1650") || !strings.Contains(devices, "G4 x16") ||
			!strings.Contains(strings.Join(strings.Fields(devices), " "), "54% 12% 0%")) {
			t.Fatalf("lost clocks, link or engines at %dx%d\n%s", w, h, devices)
		}
		if v.sampleOptions().PCIeThroughput != (w >= 120) || strings.Contains(devices, "MB/s") != (w >= 120) {
			t.Fatalf("unexpected PCIe measurement at %dx%d", w, h)
		}
	}
}

func TestGPUZeroAndUnavailable(t *testing.T) {
	screen := simulation(t)
	v := newView()
	s := fixture()
	for i, m := range []monitor.Metric{monitor.Num(0), {}} {
		g := &s.GPUs[i]
		g.FanRPM, g.ECC, g.Power, g.Limit = m, m, m, m
	}
	v.update(s)
	for _, tc := range []struct {
		w    int
		want []string
	}{
		{165, []string{"│ 0 │ TX", "│ N/A │ TX", "│ 0 0W / 0W │ RX", "│ N/A N/A / N/A │ RX"}},
		{80, []string{"87% 0W / 0W │", "0% N/A / N/A │"}},
		{40, []string{"67C 0W / 0W │", "67C N/A/N/A │"}},
	} {
		text := strings.Join(strings.Fields(render(t, screen, v, tc.w, 82)), " ")
		for _, want := range tc.want {
			if !strings.Contains(text, want) {
				t.Fatalf("%d columns: missing %q", tc.w, want)
			}
		}
	}
}

func TestGPUHighPower(t *testing.T) {
	screen := simulation(t)
	v := newView()
	s := fixture()
	g := &s.GPUs[0]
	g.Power, g.Limit, g.FanRPM = monitor.Num(1000), monitor.Num(1200), monitor.Num(12345)
	v.update(s)
	for _, tc := range []struct {
		w, h int
		want string
	}{
		{40, 24, "│ 0 67C 1000W │"},
		{60, 24, "1000W / 1200W │"},
		{165, 82, "│ 12345 1000W / 1200W │ RX"},
	} {
		text := render(t, screen, v, tc.w, tc.h)
		if !strings.Contains(strings.Join(strings.Fields(text), " "), tc.want) {
			t.Fatalf("missing %q at %d columns\n%s", tc.want, tc.w, text)
		}
	}
}

func TestHeaderStats(t *testing.T) {
	screen := simulation(t)
	const tasks = "Tasks: 261, 1728 thr, 259 kthr; 5 running"
	const load = "Load average: 4.23 4.23 4.28"
	const up = "Uptime: 173 days(!), 23:51:49"
	n := monitor.Num
	for _, w := range []int{128, 148, 165} {
		s := coreFixture(32, 2)
		s.Host.Tasks, s.Host.Threads, s.Host.KernelThreads, s.Host.Running = 261, 1728, 259, n(5)
		s.Host.Load = [3]monitor.Metric{n(4.23), n(4.23), n(4.28)}
		s.Host.Uptime = n(173*86400 + 23*3600 + 51*60 + 49.9)
		v := newView()
		v.host.query, v.gpu.query = "no-match", "no-match"
		v.update(s)
		for _, h := range []int{82, 24} {
			text := render(t, screen, v, w, h)
			lines := strings.Split(text, "\n")
			y, _ := findLine(t, text, "Driver Version:")
			ly := y + 1
			if h == 82 {
				ly++
				if !strings.Contains(lines[ly], "GPU  Name") || !strings.Contains(lines[ly-1], "┤") {
					t.Fatal(text)
				}
			}
			if !strings.HasSuffix(lines[y], "│ "+tasks) || !strings.HasSuffix(lines[ly], " "+load) ||
				!strings.Contains(lines[ly+1], "Temp") || !strings.HasSuffix(lines[ly+1], "│ "+up) ||
				strings.Count(text, "4.23") != 2 || strings.Count(strings.ToLower(text), "uptime:") != 1 {
				t.Fatalf("misplaced or duplicate host stats\n%s", text)
			}
			x := textWidth(strings.TrimSuffix(lines[y], tasks))
			expectCells(t, screen, x, y, 7, cyan)
			expectCells(t, screen, x+7, y, 3, cyan.Bold(true))
			expectCells(t, screen, x+12, y, 4, green.Bold(true))
			expectCells(t, screen, x+16, y, 6, cyan)
			expectCells(t, screen, x+22, y, 3, green.Bold(true))
			expectCells(t, screen, x+25, y, 7, cyan)
			expectCells(t, screen, x+32, y, 1, green.Bold(true))
			expectCells(t, screen, x+33, y, 8, cyan)
			expectCells(t, screen, x, ly, 14, cyan)
			expectCells(t, screen, x+14, ly, 4, bold.Foreground(tcell.ColorSilver))
			expectCells(t, screen, x+19, ly, 4, cyan.Bold(true))
			expectCells(t, screen, x+24, ly, 4, cyan)
			expectCells(t, screen, x, ly+1, 8, cyan)
			expectCells(t, screen, x+8, ly+1, len(up)-8, cyan.Bold(true))
			if h == 82 {
				_, cpu := findLine(t, text, "│ CPU:")
				if !strings.Contains(cpu, "AVG GPU MEM:") {
					t.Fatal(cpu)
				}
			} else {
				_, cpu := findLine(t, text, "[ CPU:")
				if textWidth(cpu) != w || !strings.HasSuffix(cpu, " ]") {
					t.Fatal(cpu)
				}
			}
		}
	}
}

func TestHeaderStatsResize(t *testing.T) {
	screen := simulation(t)
	s := fixture()
	v := newView()
	s.Host.Tasks, s.Host.Threads, s.Host.KernelThreads = 12345, 678901, 2345
	s.Host.Running = monitor.Num(123)
	v.update(s)
	const tasks = "Tasks: 12345, 678901 thr, 2345 kthr; 123 running"
	const exact = 80 + len(tasks)
	for _, layout := range []rune{'a', 'c', 'f'} {
		v.layout = layout
		for _, h := range []int{82, 24} {
			start := -1
			for _, w := range []int{exact, exact - 1, 80, exact} {
				text := render(t, screen, v, w, h)
				y, _ := findLine(t, text, "GPU△")
				if start >= 0 && y != start {
					t.Fatalf("GPU table moved from %d to %d at %dx%d", start, y, w, h)
				}
				start = y
				if w == exact {
					if !strings.Contains(text, tasks) || !strings.Contains(text, "Uptime: ") ||
						!strings.Contains(text, "Load average: ") || strings.Count(text, "1.23") != 1 {
						t.Fatal(text)
					}
				} else if strings.Contains(text, "Tasks:") || strings.Contains(text, "Load average:") ||
					strings.Contains(text, "Uptime:") || !strings.Contains(text, "1.23") {
					t.Fatal(text)
				}
			}
		}
	}
	if text := render(t, screen, v, 181, 14); strings.Contains(text, "Tasks:") || !strings.Contains(text, " L 1.23") {
		t.Fatal(text)
	}
	// A new sample can cross the width boundary without a terminal resize.
	for _, threads := range []int{999999, 1000000, 0} {
		s.Host.Threads = threads
		v.update(s)
		text := render(t, screen, v, exact, 82)
		fits := threads < 1000000
		if strings.Contains(text, fmt.Sprintf("%d thr,", threads)) != fits ||
			strings.Contains(text, "Tasks:") != fits || strings.Contains(text, "Load Average:") == fits {
			t.Fatal(text)
		}
	}
	s.HostProcessError = "Cannot read /proc"
	s.Host.Uptime, s.Host.Load[0] = monitor.Metric{}, monitor.Metric{}
	v.update(s)
	text := render(t, screen, v, 181, 82)
	if !strings.Contains(text, "Tasks: N/A, N/A thr, N/A kthr; 123 running") ||
		!strings.Contains(text, "Load average: N/A 0.93 1.01") || !strings.Contains(text, "Uptime: N/A") {
		t.Fatal(text)
	}
}

func TestUptimeText(t *testing.T) {
	for days, want := range map[int]string{
		0: "00:00:00", 1: "1 day, 00:00:00", 100: "100 days, 00:00:00", 101: "101 days(!), 00:00:00",
	} {
		if got := uptimeText(monitor.Num(float64(days * 86400))); got != want {
			t.Errorf("uptime after %d days = %q, want %q", days, got, want)
		}
	}
}

func TestPCIeThroughputVisibility(t *testing.T) {
	screen := simulation(t)
	v := newView()
	s := coreFixture(32, 1)
	s.GPUs[0].Details = monitor.GPUDetails{}
	v.update(s)
	check := func(keys string, h int, want bool) string {
		t.Helper()
		typeKeys(v, keys)
		text := render(t, screen, v, 120, h)
		if v.sampleOptions().PCIeThroughput != want || strings.Contains(text, "│ TX ") != want || strings.Contains(text, "│ RX ") != want {
			t.Fatalf("rate fields and measurement must both be %t\n%s", want, text)
		}
		return strings.Join(strings.Fields(text), " ")
	}
	first := check("", 82, true)
	if !strings.Contains(first, "TX N/A MB/s") || !strings.Contains(first, "RX N/A MB/s") {
		t.Fatal("throughput fields missing on the first sample")
	}
	s.GPUs[0].Details = monitor.GPUDetails{RX: monitor.Num(0), FB: monitor.Num(0), Decoder: monitor.Num(100)}
	v.update(s)
	next := check("", 82, true)
	if !strings.Contains(next, "TX N/A MB/s") || !strings.Contains(next, "RX 0.0 MB/s") || !strings.Contains(next, "0% N/A 100%") {
		t.Fatal("zero and unavailable GPU readings must be distinguishable")
	}
	check("c", 82, false)
	check("a", 24, false)
	check("f", 24, true)
	check("h", 24, false)
	check("h", 24, true)
	check("a", 18, false)
	check("", 82, true)
	s.GPUs = nil
	v.update(s)
	check("", 82, false)
}
