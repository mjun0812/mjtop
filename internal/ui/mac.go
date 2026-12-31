package ui

import (
	"fmt"
	"strings"

	"mjtop/internal/monitor"
)

// newMacView shows the values that macOS and an Apple GPU can provide.
func newMacView() *view {
	v := newView()
	v.mac, v.gpu.mac, v.host.mac = true, true, true
	v.gpu.order = gpuTimeOrder
	return v
}

func (v *view) macDevice(c canvas, y int, small, graph bool) (int, bool) {
	g := &v.snap.GPUs[0]
	mem := g.Memory.Percent()
	short := bytesText(g.Memory.Used, true) + "/" + bytesText(g.Memory.Total, true)
	temp := value(g.Temp, "%.0f°C")
	if small {
		line := fmt.Sprintf("GPU %4s  %s", value(g.Util, "%.0f%%"), short)
		for _, item := range []string{temp, value(g.Power, "%.1f W"), value(g.Details.GraphicsMHz, "%.0f MHz")} {
			if textWidth(line)+2+textWidth(item) <= c.w {
				line += "  " + item
			}
		}
		c.put(0, y, c.w, line, intensity(g.Util, mem))
		return y + 1, false
	}

	w, hostInHeader := c.w, false
	if c.w >= 100 {
		w = 79 // The right border continues in the middle of the history charts.
		hostInHeader = v.headerStats(c, w+1, y+1, true)
	}
	panel, inner := []int{w - 2}, w-4
	c.rule(y, "╒═╤╕", w-2)
	c.line(y+1, panel, []string{sides("MJTOP  "+Version, v.snap.Driver, inner)}, plain)
	c.rule(y+2, "├─┬┤", w-2)

	// Keep the numbers aligned as they change. On a narrow screen, drop the
	// core count, then the fan, then the brand.
	speed := right(value(g.Details.GraphicsMHz, "%.0f"), 4) + " MHz " + right(value(g.Power, "%.1f"), 4) + " W  " + temp
	fan := ""
	if g.FanRPM.Valid {
		fan = value(g.FanRPM, "  Fan %.0f RPM")
	}
	var title string
	for _, t := range [][2]string{
		{fmt.Sprintf("%s  %d-core GPU", g.Name, g.Cores), speed + fan},
		{g.Name, speed + fan},
		{g.Name, speed},
		{strings.TrimPrefix(g.Name, "Apple "), speed},
	} {
		title = sides(t[0], t[1], inner)
		if textWidth(t[0])+2+textWidth(t[1]) <= inner {
			break
		}
	}
	c.line(y+3, panel, []string{title}, plain)

	usage, bars := bytesText(g.Memory.Used, false)+" / "+bytesText(g.Memory.Total, false), inner-37
	if inner <= 50 {
		usage, bars = short, inner-24
	}
	c.line(y+4, panel, []string{sides("UTL "+bar(g.Util, bars), value(g.Util, "%.1f%%"), inner)}, intensity(g.Util, monitor.Metric{}))
	c.line(y+5, panel, []string{sides("MEM "+bar(mem, bars), usage+" "+right(value(mem, "%.1f%%"), 6), inner)}, intensity(monitor.Metric{}, mem))
	y += 6
	switch {
	case graph && w < c.w:
		c.rule(y, "╞═╪╕", w-2, c.w-w-1)
	case graph:
		c.rule(y, "╞═╤╡", w-2)
	default:
		c.rule(y, "╘═╧╛", w-2)
	}
	return y + 1, hostInHeader
}
