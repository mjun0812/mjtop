package ui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

func sendMouse(v *view, x, y int, button tcell.ButtonMask) bool {
	return v.mouse(tcell.NewEventMouse(x, y, button, 0))
}

func TestMouseHeadersResize(t *testing.T) {
	screen := simulation(t)
	v := newView()
	v.update(coreFixture(256, 8))
	for _, size := range [][2]int{{165, 82}, {40, 24}, {57, 46}, {60, 24}, {63, 24}, {32, 12}, {78, 24}, {148, 82}} {
		w, h := size[0], size[1]
		text := render(t, screen, v, w, h)
		headers := 0
		for y, line := range strings.Split(text, "\n") {
			if !strings.Contains(line, "PID") {
				continue
			}
			headers++
			table := &v.host
			if strings.HasPrefix(line, "GPU") {
				table = &v.gpu
			}
			// Derive click coordinates from the cells on screen, not widths().
			x := 0
			for _, label := range strings.Fields(line) {
				pad, rest, _ := strings.Cut(line, label)
				x += textWidth(pad)
				line = rest
				col := column(strings.TrimRight(label, "△▽"))
				if col == "Cmd" {
					col = commandOrder
				} else if col == "VRAM" {
					col = vramOrder
				}
				reverse := table.order == col && !table.reverse
				if !sendMouse(v, x, y, tcell.Button1) || v.focus != table || table.order != col || table.reverse != reverse {
					t.Fatalf("%dx%d click %q at (%d,%d) sorted %s (reverse %t)", w, h, label, x, y, table.order, table.reverse)
				}
				header := strings.Split(render(t, screen, v, w, h), "\n")[y]
				left, _, ok := strings.Cut(header, table.direction())
				arrow := textWidth(left)
				if !ok || !sendMouse(v, arrow, y, tcell.Button1) || table.order != col || table.reverse == reverse {
					t.Fatalf("%dx%d arrow on %s did not reverse sort: %q", w, h, col, header)
				}
				if col == commandOrder && w-x < 8 {
					desc := strings.Split(render(t, screen, v, w, h), "\n")[y]
					if !strings.HasSuffix(header, "Cmd△") || !strings.HasSuffix(desc, "Cmd▽") ||
						!sendMouse(v, arrow, y, tcell.Button1) || table.reverse || table.order != commandOrder {
						t.Fatalf("%dx%d short command arrows: %q, %q", w, h, header, desc)
					}
				}
				x += textWidth(label)
			}
			if !sendMouse(v, w-1, y, tcell.Button1) || table.order != commandOrder {
				t.Fatal("the last cell belongs to Command")
			}
		}
		if headers != 2 {
			t.Fatal(text)
		}
	}
}

func TestMouseScrollAndSelect(t *testing.T) {
	screen := simulation(t)
	v := newView()
	f := fixture()
	for pid := 100; pid < 117; pid++ {
		f.Processes[pid] = monitor.Process{PID: pid, CPU: monitor.Num(float64(pid)), Command: "worker"}
		f.GPUs[0].Clients[pid] = monitor.Client{}
	}
	v.update(f)
	draw := func() string { return render(t, screen, v, 40, 27) }
	text := draw()
	gpuY, _ := findLine(t, text, "GPU△")
	hostY, _ := findLine(t, text, "CPU%▽")
	wheel := func(y int, button tcell.ButtonMask, target *table, want int) {
		t.Helper()
		if !sendMouse(v, 39, y, button) || v.focus != target {
			t.Fatalf("wheel at row %d did not focus its table", y)
		}
		draw()
		if target.top != want {
			t.Fatalf("scroll at row %d: top = %d, want %d", y, target.top, want)
		}
	}
	if !sendMouse(v, 0, gpuY+5, tcell.Button1) || v.gpu.cursor != 4 {
		t.Fatal("GPU row click did not select the fifth row")
	}
	pid := v.gpu.rows[v.gpu.cursor].PID
	wheel(gpuY+1, tcell.WheelDown, &v.gpu, 3)
	if v.gpu.rows[v.gpu.cursor].PID != pid || v.host.top != 0 || v.host.cursor != -1 {
		t.Fatal("scroll lost the visible selection or moved the other table")
	}
	expectCells(t, screen, 0, gpuY+2, 40, highlight)
	wheel(hostY, tcell.WheelDown, &v.host, 3)
	sendMouse(v, 39, hostY+2, tcell.Button1)
	draw()
	expectCells(t, screen, 0, hostY+2, 40, highlight)
	if v.host.cursor != 4 || v.gpu.top != 3 || v.gpu.cursor != 4 {
		t.Fatal("row click did not account for scroll position")
	}
	press(v, tcell.KeyDown)
	if v.host.cursor != 5 {
		t.Fatal("keyboard did not follow mouse focus")
	}
	last := len(v.gpu.rows) - v.gpu.page
	for top := 3; top < last; top += 3 {
		wheel(gpuY+1, tcell.WheelDown, &v.gpu, min(last, top+3))
	}
	wheel(gpuY+1, tcell.WheelDown, &v.gpu, last)
	for top := last; top > 0; top -= 3 {
		wheel(gpuY, tcell.WheelUp, &v.gpu, max(0, top-3))
	}
	wheel(gpuY, tcell.WheelUp, &v.gpu, 0)
	if v.host.top != 3 || v.host.cursor != 5 {
		t.Fatal("GPU scrolling changed the host table")
	}
}

func TestMouseBoundsAndHelp(t *testing.T) {
	screen := simulation(t)
	v := newView()
	f := fixture()
	f.GPUProcessError = "incomplete GPU list"
	v.update(f)
	text := render(t, screen, v, 40, 24)
	gpuY, _ := findLine(t, text, "GPU△")
	hostY, _ := findLine(t, text, "CPU%▽")
	warning, _ := findLine(t, text, "! incomplete")
	ignore := func(x, y int) {
		t.Helper()
		for _, b := range []tcell.ButtonMask{tcell.Button1, tcell.WheelUp, tcell.WheelDown} {
			if sendMouse(v, x, y, b) {
				t.Fatalf("unexpected action at (%d,%d) for button %v", x, y, b)
			}
		}
	}
	ignore(39, hostY-1) // Beyond the last tab.
	for _, y := range []int{0, gpuY - 1, warning, hostY + 1 + len(v.host.rows), 23} {
		ignore(0, y)
	}
	ignore(-1, hostY)
	ignore(40, hostY)
	for _, b := range []tcell.ButtonMask{tcell.ButtonNone, tcell.Button2, tcell.Button3, tcell.WheelLeft} {
		if sendMouse(v, 0, hostY, b) || v.focus != &v.gpu || v.host.order != cpuOrder {
			t.Fatal("release or unsupported button changed the table")
		}
	}
	typeKeys(v, "h")
	help := render(t, screen, v, 40, 24)
	ignore(0, gpuY)
	ignore(0, hostY+1)
	if !v.help || !strings.Contains(help, "Click") || !strings.Contains(help, "Wheel") {
		t.Fatal(help)
	}
	press(v, tcell.KeyEscape)
	typeKeys(v, "t/python")
	text = render(t, screen, v, 40, 24)
	hostY, _ = findLine(t, text, "CPU%▽")
	sendMouse(v, 0, hostY+1, tcell.Button1)
	if v.focus != &v.host || !v.gpu.tree || !v.gpu.searching || v.gpu.query != "python" {
		t.Fatal("mouse focus lost an active filter or tree")
	}
	press(v, tcell.KeyTab)
	typeKeys(v, "x")
	text = render(t, screen, v, 40, 24)
	empty, _ := findLine(t, text, "incomplete GPU list")
	ignore(0, empty)
}
