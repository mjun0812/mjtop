package ui

import (
	"math"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

type coreGrid struct {
	rows, cols, digits, width int
}

const (
	coreGap   = 1
	coreInset = 3 // Both borders and the leading space. Each meter includes a trailing space.
)

// Reserve the bottom border, both gaps and headers, 12 processes and the footer.
func (c canvas) fitCores(y int, h monitor.Host) coreGrid {
	n := len(h.Cores)
	room := c.h - y - 1 - coreGap - processHeaderRows - processGap - 12 - 1
	if n == 0 || room <= 0 || c.w < 40 {
		return coreGrid{}
	}

	// Prefer htop-sized cells. Increase the column count until every CPU fits.
	cols := max(c.w/30, (n+room-1)/room)
	rows := (n + cols - 1) / cols
	cols = (n + rows - 1) / rows
	digits := len(strconv.Itoa(h.Cores[n-1].ID + 1))
	width := (c.w-coreInset)/cols - digits - 3 // One gap and two brackets.
	if width < 2+6 {                           // At least two bars and a percentage up to 100.0%.
		return coreGrid{}
	}
	return coreGrid{rows, cols, digits, width}
}

// Request additional readings only if there is room to show them.
func (c canvas) coreMeters(y int, h monitor.Host, grid coreGrid) monitor.CoreDetails {
	const minBar, mhzWidth, tempWidth = 2, 8, 6
	barWidth := grid.width - 6
	want := monitor.CoreDetails{Frequency: barWidth >= minBar+mhzWidth}
	freq := false
	if want.Frequency {
		for _, core := range h.Cores {
			if core.MHz.Valid {
				freq = true
				barWidth -= mhzWidth
				break
			}
		}
	}
	temp := ""
	want.Temperature = barWidth >= minBar+tempWidth
	if h.Tctl.Valid && want.Temperature {
		temp = right(value(h.Tctl, "%.0f°C"), tempWidth)
		barWidth -= tempWidth
	}

	for line := y; line < y+grid.rows; line++ {
		c.put(0, line, 1, "│", plain)
		c.put(c.w-1, line, 1, "│", plain)
	}
	for i, core := range h.Cores {
		x, line := 2+(i/grid.rows)*(c.w-coreInset)/grid.cols, y+i%grid.rows
		c.put(x, line, grid.digits, right(strconv.Itoa(core.ID+1), grid.digits), cyan)
		x += grid.digits
		c.put(x, line, 1, "[", bold)
		x++
		// Build the complete meter once, including the gap after the bars.
		filled := 0
		if core.Usage.Valid && core.Usage.Value > 0 {
			filled = max(1, int(math.Round(core.Usage.Value*float64(barWidth)/100)))
		}
		var cells strings.Builder
		cells.Grow(grid.width + 1) // The degree sign takes two bytes.
		for j := range barWidth {
			if j < filled {
				cells.WriteByte('|')
			} else {
				cells.WriteByte(' ')
			}
		}
		writeCoreValue(&cells, core.Usage, 6, 1, "%")
		if freq {
			writeCoreValue(&cells, core.MHz, mhzWidth, 0, "MHz")
		}
		cells.WriteString(temp)
		c.coreBar(x, line, grid.width, core, cells.String())
		c.put(x+grid.width, line, 1, "]", bold)
	}
	c.rule(y+grid.rows, "╘═╧╛", c.w-2)
	return want
}

func writeCoreValue(dst *strings.Builder, m monitor.Metric, width, precision int, unit string) {
	var buf [24]byte
	text := []byte("N/A")
	if m.Valid {
		text = strconv.AppendFloat(buf[:0], m.Value, 'f', precision, 64)
		text = append(text, unit...)
	}
	for i := len(text); i < width; i++ {
		dst.WriteByte(' ')
	}
	dst.Write(text)
}

func (c canvas) coreBar(x, y, width int, core monitor.Core, cells string) {
	if !core.Usage.Valid || core.Usage.Value == 0 {
		c.put(x, y, width, cells, gray)
		return
	}
	// Keep the original number of bars. Like htop, let color continue
	// across the readout as load increases. All meter glyphs occupy one cell.
	at := 0
	paint := func(share float64, style tcell.Style) {
		end := min(width, at+int(math.Ceil(share*float64(width)/100)))
		if end > at {
			part, _ := fitText(cells, end-at)
			c.put(x+at, y, end-at, part, style)
			cells = cells[len(part):]
			at = end
		}
	}
	paint(core.Nice, blue.Bold(true))
	paint(core.Usage.Value-core.Nice-core.System, green)
	paint(core.System, red)
	c.put(x+at, y, width-at, cells, gray)
}
