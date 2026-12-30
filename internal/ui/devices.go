package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

// Version is set from the release tag at link time.
var Version = "dev"

func (v *view) devices(c canvas, y int, small, full, graph bool) (int, bool) {
	s := v.snap
	gpus := s.GPUs
	if len(gpus) == 0 {
		message := "No NVIDIA GPUs found"
		if s.GPUError != "" {
			message = s.GPUError
		}
		c.put(0, y, c.w, "MJTOP  "+message, yellow)
		return y + 1, false
	}
	if v.mac {
		return v.macDevice(c, y, small, graph)
	}
	if small {
		count := min(len(gpus), max(1, c.h-y-10))
		v.gpuTop = min(max(0, v.gpuTop), len(gpus)-count)
		width := c.w
		if count < len(gpus) {
			width -= 4 // Leave room for the paging keys.
		}
		for i := range count {
			g := &gpus[v.gpuTop+i]
			msg := fmt.Sprintf("GPU %d %4s  %s/%s  %s", g.Index, value(g.Util, "%.0f%%"),
				bytesText(g.Memory.Used, true), bytesText(g.Memory.Total, true), value(g.Temp, "%.0fC"))
			room := width - len(msg) - 1
			if power := powerText(g.Power, g.Limit, room); len(power) <= room {
				msg += " " + power
			}
			if len(msg)+4 <= width {
				msg += " " + value(g.PState, "P%.0f")
			}
			if count < len(gpus) {
				msg = sides(msg, "[ ]", c.w)
			}
			c.put(0, y, c.w, msg, intensity(g.Util, g.Memory.Percent()))
			y++
		}
		return y, false
	}
	v.gpuTop = 0
	widths := deviceWidths(c.w)
	header := widths
	w, meters := c.w, 0
	hostInHeader := false
	if len(widths) > 3 {
		header = widths[:len(widths)-1]
		meters = widths[len(widths)-1]
		w -= meters + 1
		hostInHeader = v.headerStats(c, w+1, y+1, full)
	}
	// Reserve 20 columns each for PCIe rates and meters, even on the first sample.
	v.pcieThroughput = full && meters >= 40
	driver := known(s.Driver)
	version := sides("MJTOP", "Driver "+driver+"  ioctl", w-4)
	if w >= 60 {
		title := "MJTOP  " + Version
		info := fmt.Sprintf("Driver Version: %s    GPUs: %d  ioctl", driver, len(gpus))
		if len(title)+len(info) >= w-4 {
			title = "MJTOP"
		}
		version = sides(title, info, w-4)
	}
	c.rule(y, "╒═╤╕", w-2)
	c.line(y+1, []int{w - 2}, []string{version}, plain)
	c.rule(y+2, "├─┬┤", header...)
	y += 3
	titles := [4]string{"GPU  Name", right("Memory-Usage", header[1]-2), "Util"}
	if c.w >= 67 {
		d := header[2] - 2
		titles[0] = "GPU Temp Perf GFX/MEM/VID MHz"
		if len(header) == 4 {
			titles[2] = "GPU-Util  Compute M."
			titles[3] = sides("Fan RPM", "Pwr:Usage/Cap", header[3]-2)
		} else if d >= 16 {
			titles[2] = sides("GPU-Util", "Pwr/Cap", d)
		} else {
			titles[2] = sides("Util", "Pwr", d)
		}
		if full {
			names := [4]string{"GPU  Name       Persistence-M", sides("Bus-Id", "PCIe", header[1]-2), engineFields(d, "FB", "ENC", "DEC")}
			if len(header) == 4 {
				names[3] = right("Volatile Uncorr. ECC", header[3]-2)
			}
			c.line(y, header, names[:], plain)
			y++
			titles[0] = "Temp Perf   GFX/MEM/VID (MHz)"
		}
	} else {
		if c.w >= 55 {
			titles[2] = "GPU-Util"
		}
		if !full {
			titles[0] = "GPU Temp  W"
			if header[0] >= 19 {
				titles[0] = "GPU Temp  Pwr/Cap"
			}
		}
	}
	c.line(y, header, titles[:], plain)
	y++
	c.rule(y, "╞═╪╡", widths...)
	if meters > 0 {
		c.put(c.w-1, y, 1, "╕", plain)
	}
	y++
	for i := range gpus {
		if i > 0 {
			c.rule(y, "├─┼┤", widths...)
			y++
		}
		y = c.device(y, header, &gpus[i], full, v.pcieThroughput, meters)
	}
	if graph {
		c.rule(y, "╞═╧╡", widths...)
	} else {
		c.rule(y, "╘═╧╛", widths...)
	}
	return y + 1, hostInHeader
}

func (v *view) headerStats(c canvas, x, y int, full bool) bool {
	if c.w-x < len("Tasks: 0, 0 thr, 0 kthr; 0 running") {
		return false
	}
	h := v.snap.Host
	tasks, threads, kernel := "N/A", "N/A", "N/A"
	if v.snap.HostProcessError == "" {
		tasks, threads, kernel = strconv.Itoa(h.Tasks), strconv.Itoa(h.Threads), strconv.Itoa(h.KernelThreads)
	}
	type part struct {
		text  string
		style tcell.Style
	}
	counts := []part{{"Tasks: ", cyan}, {tasks, cyan.Bold(true)}, {", ", cyan}, {threads, green.Bold(true)}, {" thr", cyan}}
	if !v.mac {
		counts = append(counts, part{", ", cyan}, part{kernel, green.Bold(true)}, part{" kthr; ", cyan},
			part{value(h.Running, "%.0f"), green.Bold(true)}, part{" running", cyan})
	}
	lines := [...][]part{
		counts,
		{
			{"Load average: ", cyan}, {value(h.Load[0], "%.2f"), bold.Foreground(tcell.ColorSilver)},
			{" ", cyan}, {value(h.Load[1], "%.2f"), cyan.Bold(true)}, {" " + value(h.Load[2], "%.2f"), cyan},
		},
		{{"Uptime: ", cyan}, {uptimeText(h.Uptime), cyan.Bold(true)}},
	}
	// Keep the entire block together as the sampled values change width.
	for _, line := range lines {
		width := 0
		for _, p := range line {
			width += len(p.text)
		}
		if x+width > c.w {
			return false
		}
	}
	for i, line := range lines {
		if full && i == 1 {
			y++ // Skip the rule between the version and GPU name.
		}
		col := x
		for _, p := range line {
			c.put(col, y, len(p.text), p.text, p.style)
			col += len(p.text)
		}
		y++
	}
	return true
}

func uptimeText(m monitor.Metric) string {
	if !m.Valid {
		return "N/A"
	}
	seconds := int(m.Value)
	clock := fmt.Sprintf("%02d:%02d:%02d", seconds/3600%24, seconds/60%60, seconds%60)
	days := seconds / 86400
	switch {
	case days == 0:
		return clock
	case days == 1:
		return "1 day, " + clock
	case days > 100:
		return strconv.Itoa(days) + " days(!), " + clock
	default:
		return strconv.Itoa(days) + " days, " + clock
	}
}

func deviceWidths(w int) []int {
	switch {
	case w >= 148:
		return []int{31, 22, 22, 24, w - 105}
	case w >= 100:
		return []int{31, 22, 22, w - 80}
	case w >= 79:
		return []int{31, 22 + (w - 79), 22}
	case w >= 67:
		return []int{31, 22, w - 57}
	case w >= 55:
		return []int{w - 36, 22, 10}
	default:
		return []int{w - 27, 16, 7}
	}
}

func engineFields(w int, fb, enc, dec string) string {
	// Each percentage needs four cells, plus one between adjacent fields.
	if w >= 14 {
		n := (w + 1) / 3
		return right(fb, w-2*n) + right(enc, n) + right(dec, n)
	}
	if w >= 9 {
		return right(fb, w/2) + right(enc, w-w/2)
	}
	return right(fb, w)
}

func powerText(power, limit monitor.Metric, width int) string {
	used, maxPower := value(power, "%.0fW"), value(limit, "%.0fW")
	switch {
	case len(used)+len(maxPower)+3 <= width:
		return used + " / " + maxPower
	case len(used)+len(maxPower)+1 <= width:
		return used + "/" + maxPower
	default:
		return used
	}
}

func (c canvas) device(y int, widths []int, g *monitor.GPU, full, throughput bool, meters int) int {
	a, b, d := widths[0]-2, widths[1]-2, widths[2]-2
	mem := g.Memory.Percent()
	style := intensity(g.Util, mem)
	id := strconv.Itoa(g.Index)
	util, temp := value(g.Util, "%.0f%%"), value(g.Temp, "%.0fC")
	perf := value(g.PState, "P%.0f")
	usage := bytesText(g.Memory.Used, false) + " / " + bytesText(g.Memory.Total, false)
	if len(usage) > b {
		usage = strings.ReplaceAll(strings.ReplaceAll(usage, "iB", ""), " ", "")
	}
	used := right(usage, b)
	extra := &g.Details
	switch {
	case c.w >= 67:
		if throughput {
			c.put(c.w-meters, y, 17, "TX  "+right(value(extra.TX, "%.1f"), 8)+" MB/s", style)
			c.put(c.w-meters, y+1, 17, "RX  "+right(value(extra.RX, "%.1f"), 8)+" MB/s", style)
			meters -= 20
		}
		if full {
			label := right(id, 3) + "  " + clip(known(g.Name), 19)
			bus := known(g.Bus)
			link := value(extra.LinkGen, "G%.0f") + " " + value(extra.LinkWidth, "x%.0f")
			if len(bus) == 16 && len(bus)+len(link)+1 > b {
				bus = strings.TrimPrefix(bus, "0000")
			}
			metrics := engineFields(d, value(extra.FB, "%.0f%%"), value(extra.Encoder, "%.0f%%"), value(extra.Decoder, "%.0f%%"))
			fields := [4]string{sides(label, known(g.Persistence), a), sides(bus, link, b), metrics}
			if len(widths) == 4 {
				fields[3] = right(value(g.ECC, "%.0f"), widths[3]-2)
			}
			c.line(y, widths, fields[:], style)
			if meters > 0 {
				c.meter(y, "MEM", mem, meters)
			}
			y++
		}
		left := right(temp, 4) + " " + right(perf, 3)
		if !full {
			left = right(id, 3) + " " + left
		}
		clocks := value(extra.GraphicsMHz, "%.0f") + "/" + value(extra.MemoryMHz, "%.0f") + "/" + value(extra.VideoMHz, "%.0f")
		fields := [4]string{sides(left, clocks, a), used}
		if len(widths) == 4 {
			fields[2] = sides(right(util, 7), known(g.Mode), d)
			fan := right(value(g.FanRPM, "%.0f"), 7)
			fields[3] = sides(fan, powerText(g.Power, g.Limit, widths[3]-10), widths[3]-2)
		} else if d >= 16 {
			fields[2] = sides(right(util, 4), powerText(g.Power, g.Limit, d-5), d)
		} else {
			fields[2] = sides(util, value(g.Power, "%.0fW"), d)
		}
		c.line(y, widths, fields[:], style)
		if meters > 0 {
			c.meter(y, "UTL", g.Util, meters)
		}
	case full:
		name := known(g.Name)
		if len(name)+5 > a {
			name = strings.TrimPrefix(name, "GeForce ")
		}
		label := right(id, 3) + "  " + name
		if a < 14 {
			label = right(id, 2) + " " + name
		}
		c.line(y, widths, []string{label, used, right(util, d)}, style)
		y++
		info := temp
		if a >= 24 {
			info += " " + value(extra.GraphicsMHz, "%.0fMHz")
		} else if a >= 20 {
			info += " " + perf
		}
		info = sides(info, powerText(g.Power, g.Limit, a-len(info)-1), a)
		c.line(y, widths, []string{info, sides(bar(mem, b-7), value(mem, "%.1f%%"), b), bar(g.Util, d)}, style)
	default:
		info := id + " " + temp
		info = sides(info, powerText(g.Power, g.Limit, a-len(info)-1), a)
		c.line(y, widths, []string{info, used, right(util, d)}, style)
	}
	return y + 1
}

func (c canvas) meter(y int, label string, m monitor.Metric, w int) {
	color := intensity(m, monitor.Metric{})
	if label == "MEM" {
		color = intensity(monitor.Metric{}, m)
	}
	c.put(c.w-w, y, w-2, sides(label+": "+bar(m, w-14), value(m, "%.1f%%"), w-2), color)
	c.put(c.w-1, y, 1, "│", plain)
}
