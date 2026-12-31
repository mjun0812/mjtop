package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

const (
	cpu = iota
	ram
	swap
	vram
	gpu
)

type point struct {
	second int64
	values [5]monitor.Metric
}

// Index by wall time so manual refreshes don't stretch the time axis.
type history [600]point

const maxChartHeight = 5

func (h *history) add(s monitor.Snapshot) {
	sec := s.Time.Unix()
	p := point{second: sec, values: [5]monitor.Metric{s.Host.CPU, s.Host.RAM.Percent(), s.Host.Swap.Percent()}}
	var total, used, util, count float64
	for _, g := range s.GPUs {
		if g.Memory.Percent().Valid {
			used += g.Memory.Used.Value
			total += g.Memory.Total.Value
		}
		if g.Util.Valid {
			util += g.Util.Value
			count++
		}
	}
	if total > 0 {
		p.values[vram] = monitor.Num(100 * used / total)
	}
	if count > 0 {
		p.values[gpu] = monitor.Num(util / count)
	}
	h[sec%int64(len(h))] = p
}

func (v *view) chart(c canvas, y, height int, hostInHeader, withCores bool) int {
	s := v.snap.Host
	left := c.w - 3 - max(16, c.w/3)
	if c.w >= 100 {
		left = 77
	} else if c.w >= 79 {
		left = c.w - 25
	} else if c.w >= 67 {
		left = 31
	}
	right := c.w - 3 - left
	mid := left + 1
	latest := v.history[v.snap.Time.Unix()%int64(len(v.history))].values
	memColor := intensity(monitor.Metric{}, latest[vram])
	gpuColor := intensity(latest[gpu], monitor.Metric{})
	join := "╪"
	if c.w < 67 || v.mac && c.w < 100 {
		join = "╤" // The devices have no column border here.
	}
	c.put(mid, y-1, 1, join, plain)
	axis, last := y+height, y+2*height
	for i := y; i <= last; i++ {
		c.put(0, i, 1, "│", plain)
		c.put(mid, i, 1, "│", plain)
		c.put(c.w-1, i, 1, "│", plain)
	}
	if v.host.kind == monitor.MainView {
		v.plot(c, 1, y, left, height, cpu, false, cyan)
		v.plot(c, 1, axis+1, left, height-1, ram, true, magenta)
		v.plot(c, 1, last, left, 1, swap, false, blue)
	} else {
		v.trafficPlot(c, y, left, height)
	}
	v.plot(c, mid+1, y, right, height, vram, false, memColor)
	v.plot(c, mid+1, axis+1, right, height, gpu, true, gpuColor)
	c.rule(axis, "├─┼┤", left, right)
	c.axis(1, axis, left)
	c.axis(mid+1, axis, right)
	if withCores {
		c.rule(last+1, "╞═╧╡", left, right)
	} else {
		c.rule(last+1, "╘═╧╛", left, right)
	}
	if v.host.kind == monitor.MainView {
		cpuRow := y
		if !hostInHeader {
			c.put(1, y, left, " "+loadLabel(s, left-2)+" ", plain)
			cpuRow++
		}
		c.put(1, cpuRow, left, " CPU: "+value(s.CPU, "%.1f%%")+" ", plain)
		c.put(1, last-1, left, " "+memoryLabel("MEM", s.RAM, left)+" ", plain)
		c.put(1, last, left, " "+memoryLabel("SWP", s.Swap, left)+" ", plain)
	}
	memLabel, gpuLabel := "AVG GPU MEM", "AVG GPU UTL"
	if right < 23 {
		memLabel, gpuLabel = "AVG MEM", "AVG GPU"
	}
	c.put(mid+1, y, right, " "+memLabel+": "+value(latest[vram], "%.1f%%")+" ", plain)
	c.put(mid+1, last, right, " "+gpuLabel+": "+value(latest[gpu], "%.1f%%")+" ", plain)
	return last + 2
}

func (c canvas) axis(x, y, w int) {
	for _, sec := range []int{30, 60, 120, 180, 240, 300, 360, 420, 480, 540} {
		tick := fmt.Sprintf("╴%ds├", sec)
		n := len([]rune(tick))
		if sec/2+n > w {
			break
		}
		c.put(x+w-sec/2-n, y, n, tick, dim)
	}
}

func (v *view) plot(c canvas, x, y, w, height, series int, invert bool, style tcell.Style) {
	v.plotValues(c, x, y, w, height, invert, style, func(sec int64) monitor.Metric {
		p := &v.history[sec%int64(len(v.history))]
		if p.second != sec {
			return monitor.Metric{}
		}
		return p.values[series]
	})
}

func (v *view) plotValues(c canvas, x, y, w, height int, invert bool, style tcell.Style, sample func(int64) monitor.Metric) {
	if w <= 0 {
		return
	}
	// Two one-second samples per braille cell, four dots per column.
	dots := [2][4]byte{{1, 2, 4, 64}, {8, 16, 32, 128}}
	// Only the rightmost 300 columns can have samples.
	columns := min(w, len(v.history)/2)
	x += w - columns
	var pixels [maxChartHeight * (len(v.history) / 2)]byte
	now := v.snap.Time.Unix()
	for i := range 2 * columns {
		sec := now - int64(i)
		if sec < 0 {
			break
		}
		m := sample(sec)
		if !m.Valid {
			continue
		}
		level := min(height*4, max(1, int(math.Round(m.Value*float64(height)*.04))))
		for j := range level {
			dot := j
			if !invert {
				dot = height*4 - 1 - j
			}
			pixels[dot/4*columns+columns-1-i/2] |= dots[1-i%2][dot%4]
		}
	}
	for i, p := range pixels[:columns*height] {
		if p != 0 {
			c.fill(x+i%columns, y+i/columns, 1, 0x2800+rune(p), style)
		}
	}
}

func (v *view) compactHost(c canvas, y int, hostInHeader bool) int {
	h := v.snap.Host
	if c.w >= 60 {
		cpuWidth, swapWidth := c.w, (c.w-2)/2
		up := ""
		if !hostInHeader {
			load := "( " + loadLabel(h, c.w-36) + " )"
			swapWidth = len(load)
			cpuWidth = c.w - swapWidth - 2
			uptime := h.Uptime
			uptime.Value /= 86400
			up = "UPTIME: " + value(uptime, "%.1f days")
			c.put(cpuWidth+2, y, swapWidth, load, bold)
		}
		c.put(0, y, cpuWidth, hostBar("CPU", h.CPU, up, cpuWidth), cyan)
		w := c.w - swapWidth - 2
		c.put(0, y+1, w, hostBar("MEM", h.RAM.Percent(), "USED: "+hostSize(h.RAM), w), magenta)
		c.put(w+2, y+1, swapWidth, hostBar("SWP", h.Swap.Percent(), hostSize(h.Swap), swapWidth), blue)
	} else {
		w := (c.w - 1) / 2
		c.put(0, y, w, hostBar("CPU", h.CPU, "", w), cyan)
		c.put(w+1, y, c.w-w-1, hostBar("SWP", h.Swap.Percent(), "", c.w-w-1), blue)
		c.put(0, y+1, w, hostBar("MEM", h.RAM.Percent(), "", w), magenta)
		c.put(w+1, y+1, c.w-w-1, loadLabel(h, c.w-w-1), bold)
	}
	mid := c.w / 2
	latest := v.history[v.snap.Time.Unix()%int64(len(v.history))].values
	c.put(0, y+2, mid, " GPU", green)
	v.plot(c, 5, y+2, mid-6, 1, gpu, false, intensity(latest[gpu], monitor.Metric{}))
	c.put(mid, y+2, c.w-mid, " VRAM", green)
	v.plot(c, mid+6, y+2, c.w-mid-7, 1, vram, false, intensity(monitor.Metric{}, latest[vram]))
	return y + 3
}

func hostBar(label string, m monitor.Metric, extra string, w int) string {
	pct := value(m, "%.1f%%")
	n := w - len(label) - len(pct) - 7
	if len(extra)+4 > n {
		extra = ""
	}
	if extra != "" {
		n -= len(extra) + 1
	}
	b := bar(m, n)
	if b != "" {
		b += " "
	}
	text := label + ": " + b + pct
	if extra != "" {
		text = sides(text, extra, w-4)
	}
	return "[ " + text + strings.Repeat(" ", max(0, w-4-len([]rune(text)))) + " ]"
}

func loadLabel(h monitor.Host, w int) string {
	var fields [3]string
	for _, format := range []string{"%.2f", "%.1f", "%.0f"} {
		for i, m := range h.Load {
			fields[i] = value(m, format)
		}
		if format == "%.2f" {
			for _, label := range []string{"Load Average:  ", "Load "} {
				if text := label + strings.Join(fields[:], "  "); len(text) <= w {
					return text
				}
			}
		}
		if text := "L " + strings.Join(fields[:], " "); len(text) <= w {
			return text
		}
	}
	return "L " + fields[0]
}

func memoryLabel(name string, m monitor.Memory, w int) string {
	if w < 26 {
		return name + ": " + bytesText(m.Used, true) + " " + value(m.Percent(), "%.1f%%")
	}
	return name + ": " + hostSize(m) + " (" + value(m.Percent(), "%.1f%%") + ")"
}

func hostSize(m monitor.Memory) string {
	if !m.Used.Valid {
		return "N/A"
	}
	return fmt.Sprintf("%.2fGiB", m.Used.Value/(1<<30))
}

func (c canvas) summary(y int, h monitor.Host, hostInHeader bool) {
	if !hostInHeader {
		c.put(0, y, c.w, "CPU "+value(h.CPU, "%.0f%%")+" RAM "+value(h.RAM.Percent(), "%.0f%%")+" SWP "+value(h.Swap.Percent(), "%.0f%%")+" L "+value(h.Load[0], "%.2f"), cyan)
		return
	}
	w := (c.w - 4) / 3
	c.put(0, y, w, hostBar("CPU", h.CPU, "", w), cyan)
	c.put(w+2, y, w, hostBar("MEM", h.RAM.Percent(), "", w), magenta)
	sw := c.w - 2*w - 4
	c.put(2*w+4, y, sw, hostBar("SWP", h.Swap.Percent(), "", sw), blue)
}
