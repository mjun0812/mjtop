package ui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

func coreFixture(n, gpus int) monitor.Snapshot {
	f := fixture()
	f.Host.Tctl = monitor.Num(41)
	for i := range n {
		f.Host.Cores = append(f.Host.Cores, monitor.Core{ID: i, Usage: monitor.Num(float64(i % 101)), MHz: monitor.Num(600)})
	}
	for i := len(f.GPUs); i < gpus; i++ {
		g := f.GPUs[0]
		g.Index = i
		g.Bus = fmt.Sprintf("00000000:%02X:00.0", i+1)
		f.GPUs = append(f.GPUs, g)
	}
	f.GPUs = f.GPUs[:gpus]
	return f
}

var meterPattern = regexp.MustCompile(`([0-9]+)\[([^]]*)\]`)

func TestCoreSensorWidth(t *testing.T) {
	c := canvas{Screen: simulation(t), w: 40, h: 3}
	h := coreFixture(1, 1).Host
	for _, tc := range []struct {
		width int
		want  monitor.CoreDetails
	}{
		{13, monitor.CoreDetails{}},
		{14, monitor.CoreDetails{Temperature: true}},
		{16, monitor.CoreDetails{Frequency: true}},
		{22, monitor.CoreDetails{Frequency: true, Temperature: true}},
	} {
		got := c.coreMeters(1, h, coreGrid{rows: 1, cols: 1, digits: 1, width: tc.width})
		if got != tc.want {
			t.Fatalf("meter width %d: got %+v, want %+v", tc.width, got, tc.want)
		}
	}
}

func TestCoreResize(t *testing.T) {
	for _, tc := range []struct{ w, cpus, gpus, rows int }{
		{148, 32, 2, 8},
		{165, 256, 8, 24},
	} {
		t.Run(fmt.Sprintf("%dCPUs", tc.cpus), func(t *testing.T) {
			s := simulation(t)
			v := newView()
			snap := coreFixture(tc.cpus, tc.gpus)
			v.update(snap)
			base := newView()
			snap.Host.Cores = nil
			base.update(snap)
			for _, h := range []int{24, 82, 36, 33, 32, 18, 82} {
				text := render(t, s, v, tc.w, h)
				original := render(t, s, base, tc.w, h)
				if h != 82 {
					if text != original || v.coreDetails != (monitor.CoreDetails{}) {
						t.Fatalf("short layout changed at %d rows\n%s", h, text)
					}
					continue
				}
				var lines []string
				seen := make(map[int]bool)
				for _, line := range strings.Split(text, "\n") {
					meters := meterPattern.FindAllStringSubmatch(line, -1)
					if len(meters) == 0 {
						continue
					}
					if textWidth(line) != tc.w || !strings.HasPrefix(line, "│ ") || !strings.HasSuffix(line, " │") {
						t.Fatalf("missing CPU border or padding: %q", line)
					}
					for col, m := range meters {
						id, _ := strconv.Atoi(m[1])
						want := col*tc.rows + len(lines) + 1
						if id != want || seen[id] || id > tc.cpus {
							t.Fatalf("CPU %d, want %d, line %q", id, want, line)
						}
						seen[id] = true
						usage := fmt.Sprintf("%d.0%%", (id-1)%101)
						if !strings.Contains(m[2], usage) || (id-1)%101 > 0 && !strings.Contains(m[2], "|") {
							t.Fatalf("CPU %d missing usage/bar: %q", id, m[2])
						}
					}
					lines = append(lines, line)
				}
				meters := strings.Join(lines, "\n")
				t.Log("\n" + meters)
				if len(seen) != tc.cpus || len(lines) != tc.rows {
					t.Fatalf("found %d CPU meters in %d rows", len(seen), len(lines))
				}
				details := tc.cpus == 32
				labels := 0
				if details {
					labels = tc.cpus
				}
				if v.coreDetails != (monitor.CoreDetails{Frequency: details, Temperature: details}) || strings.Count(meters, "MHz") != labels || strings.Count(meters, "41°C") != labels {
					t.Fatal("unexpected meter details")
				}
				if v.gpu.page < tc.gpus || v.host.page < 4 || strings.Count(text, "python 学習.py") != tc.gpus || !strings.Contains(text, "render image") {
					t.Fatal("process rows displaced")
				}
				above, below, ok := strings.Cut(text, meters)
				_, last := findLine(t, above, "AVG GPU UTL")
				left := textWidth(strings.Split(last, "│")[1])
				join := "╞" + strings.Repeat("═", left) + "╧" + strings.Repeat("═", tc.w-left-3) + "╡"
				bottom := "╘" + strings.Repeat("═", tc.w-2) + "╛"
				if !ok || !strings.HasSuffix(above, last+"\n"+join+"\n") || !strings.HasPrefix(below, "\n"+bottom+"\n\nGPU△") {
					t.Fatalf("expected joined history and CPU frame, one blank line, then GPU header\n%s", text)
				}
				gpu, host := splitProcesses(t, below)
				if strings.Count(gpu, "python 学習.py") != tc.gpus-1 || strings.Count(host, "python 学習.py") != 1 ||
					!strings.Contains(host, "q Quit") {
					t.Fatalf("expected GPU table, host table, then footer\n%s", text)
				}
			}
		})
	}
}

func TestCoreFrameWithoutHistory(t *testing.T) {
	s := simulation(t)
	rule := strings.Repeat("═", 148-2)
	for _, tc := range []struct {
		layout rune
		gpus   int
	}{{'c', 2}, {'a', 0}} {
		v := newView()
		v.layout = tc.layout
		v.update(coreFixture(32, tc.gpus))
		text := render(t, s, v, 148, 82)
		if !strings.Contains(text, "╒"+rule+"╕\n│  1[") || !strings.Contains(text, "╘"+rule+"╛\n\nGPU△") {
			t.Fatalf("expected standalone CPU frame with %d GPUs\n%s", tc.gpus, text)
		}
	}
}

func TestCoreMeterDetails(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := coreFixture(32, 2)
	f.Host.Tctl = monitor.Metric{}
	f.Host.Cores[0] = monitor.Core{ID: 0, Usage: monitor.Num(100), Nice: 25, System: 25, MHz: monitor.Num(4300)}
	f.Host.Cores[1].Usage = monitor.Metric{}
	v.update(f)
	text := render(t, s, v, 148, 82)
	if strings.Contains(text, "°C") || !strings.Contains(text, "100.0% 4300MHz]") || !strings.Contains(text, "N/A  600MHz]") {
		t.Fatal(text)
	}
	y, _ := findLine(t, text, "│  1[")
	expectCells(t, s, 5, y, 8, blue.Bold(true))
	expectCells(t, s, 13, y, 16, green)
	expectCells(t, s, 29, y, 7, red)
}

func TestCoreWidthAndProcessScroll(t *testing.T) {
	s := simulation(t)
	v := newView()
	f := coreFixture(256, 8)
	for i := range 256 {
		f.Processes[i+2000] = monitor.Process{PID: i + 2000, Command: "worker"}
	}
	v.update(f)
	press(v, tcell.KeyTab)
	press(v, tcell.KeyEnd)
	last := v.host.rows[v.host.cursor].PID
	for _, tc := range []struct{ w, h, want int }{
		{165, 82, 256}, {160, 82, 256}, {157, 81, 256}, {156, 81, 0}, {157, 80, 0},
		{78, 82, 0}, {40, 82, 0}, {165, 82, 256},
	} {
		text := render(t, s, v, tc.w, tc.h)
		if len(meterPattern.FindAllString(text, -1)) != tc.want || v.coreDetails != (monitor.CoreDetails{}) {
			t.Fatalf("wrong CPU count or excess sensor reads at %dx%d", tc.w, tc.h)
		}
		if !strings.Contains(text, " "+strconv.Itoa(last)+" ") || v.host.top+v.host.page != len(v.host.rows) || !strings.Contains(text, "q Quit") {
			t.Fatalf("last process or footer lost at %dx%d", tc.w, tc.h)
		}
	}
}
