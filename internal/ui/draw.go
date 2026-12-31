package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"mjtop/internal/monitor"
)

var (
	plain   = tcell.StyleDefault
	bold    = plain.Bold(true)
	dim     = plain.Dim(true)
	cyan    = plain.Foreground(tcell.ColorTeal)
	magenta = plain.Foreground(tcell.ColorPurple)
	blue    = plain.Foreground(tcell.ColorNavy)
	green   = plain.Foreground(tcell.ColorGreen)
	yellow  = plain.Foreground(tcell.ColorOlive)
	red     = plain.Foreground(tcell.ColorMaroon)
	gray    = bold.Foreground(tcell.ColorGray)

	gpuHeader  = plain.Foreground(tcell.ColorBlack).Background(tcell.ColorPurple)
	hostHeader = plain.Foreground(tcell.ColorBlack).Background(tcell.ColorGreen)
	highlight  = plain.Foreground(tcell.ColorBlack).Background(tcell.ColorTeal)
)

type canvas struct {
	Screen
	w, h    int
	painted []bool
}

func (v *view) draw(screen Screen) {
	v.coreDetails = monitor.CoreDetails{}
	v.pcieThroughput = false
	w, h := screen.Size()
	screen.HideCursor()
	if w < 1 || h < 1 {
		return
	}
	c := canvas{Screen: screen, w: w, h: h}
	// The compact terminal starts each frame blank. tcell retains its grid.
	if _, compact := screen.(*terminal); !compact {
		if len(v.painted) != w*h {
			v.painted = make([]bool, w*h)
		} else {
			clear(v.painted)
		}
		c.painted = v.painted
		defer c.eraseGaps()
	}
	if v.help {
		c.help()
		return
	}
	if v.snap.Time.IsZero() {
		c.put(0, 0, w, "MJTOP  Sampling...", bold)
		return
	}
	n := max(1, len(v.snap.GPUs))
	// Keep both tables readable before expanding the devices and history.
	small := h < 18+2*n || w < 40
	full := !small && v.layout != 'c' && (h >= 29+3*n || (v.layout == 'f' && h >= 18+3*n))
	graph := full && h >= 29+3*n && len(v.snap.GPUs) > 0
	y := 0
	if h >= 11 {
		c.clock(v.snap, small)
		y++
	}
	minRows := processHeaderRows + 2 + 1 // One row per table and the footer.
	if v.hasGPUWarning() {
		minRows++
	}
	var hostInHeader bool
	if h > minRows {
		y, hostInHeader = v.devices(c, y, small, full, graph)
	}
	var grid coreGrid
	if graph {
		// Shorten the two plots together only if this makes all CPUs fit.
		height := maxChartHeight
		for rows := height; rows >= 3; rows-- {
			grid = c.fitCores(y+2*rows+2, v.snap.Host)
			if grid.rows > 0 {
				height = rows
				break
			}
		}
		y = v.chart(c, y, height, hostInHeader, grid.rows > 0)
	} else if full && h >= 32 && len(v.snap.GPUs) == 0 && v.host.kind != monitor.MainView {
		c.rule(y, "╒═╤╕", w-2)
		y++
		for row := y; row <= y+2*maxChartHeight; row++ {
			c.put(0, row, 1, "│", plain)
			c.put(w-1, row, 1, "│", plain)
		}
		v.trafficPlot(c, y, w-2, maxChartHeight)
		c.rule(y+maxChartHeight, "├─┼┤", w-2)
		c.axis(1, y+maxChartHeight, w-2)
		y += 2*maxChartHeight + 1
		c.rule(y, "╘═╧╛", w-2)
		y++
	} else if h-y >= 12 {
		y = v.compactHost(c, y, hostInHeader)
	} else if h-y >= 10 {
		c.summary(y, v.snap.Host, hostInHeader)
		y++
	}
	// Compact and CPU-only layouts don't have a full history panel.
	if v.layout == 'c' || len(v.snap.GPUs) == 0 {
		grid = c.fitCores(y+1, v.snap.Host)
		if grid.rows > 0 {
			c.rule(y, "╒═╤╕", w-2)
			y++
		}
	}
	if grid.rows > 0 {
		v.coreDetails = c.coreMeters(y, v.snap.Host, grid)
		y += grid.rows + 1 + coreGap
	}
	v.processes(c, y)
	v.footer(c)
}

// Clearing before the draw marks unchanged text dirty in tcell. Only erase
// cells that the new frame did not cover (e.g. a command that got shorter).
func (c canvas) eraseGaps() {
	for i, used := range c.painted {
		if !used {
			c.PutStrStyled(i%c.w, i/c.w, " ", plain)
		}
	}
}

func (c canvas) clock(s monitor.Snapshot, small bool) {
	left := s.Time.Format("Mon Jan _2 15:04:05 2006")
	right := "(Press h for help or q to quit)"
	if c.w < 60 {
		left = s.Time.Format("Mon Jan _2 15:04:05")
		right = "h Help  q Quit"
	}
	if small {
		left = "MJTOP  " + s.Time.Format("15:04:05")
	}
	x := c.w - len(right)
	c.put(0, 0, x-1, left, plain)
	context := s.User + "@" + s.Hostname
	if s.User != "" && s.Hostname != "" && len(left)+4+uniseg.StringWidth(context) <= x {
		c.put(len(left)+2, 0, c.w, context, plain)
	}
	c.put(x, 0, len(right), right, plain)
	for _, key := range []string{"h", "q"} {
		c.put(x+strings.Index(right, key), 0, 1, key, magenta.Bold(true).Italic(true))
	}
}

func (c canvas) put(x, y, n int, str string, style tcell.Style) {
	n = min(n, c.w-x)
	if n <= 0 || x < 0 || y < 0 || y >= c.h {
		return
	}
	if s, ok := c.Screen.(*terminal); ok {
		// The terminal can clip while decoding graphemes into the frame.
		s.put(x, y, n, str, style)
		return
	}
	str, used := fitText(str, n)
	c.PutStrStyled(x, y, str, style)
	if c.painted != nil {
		for i := range used {
			c.painted[y*c.w+x+i] = true
		}
	}
}

// Formatted fields use printable ASCII. Copy them straight from their scratch
// buffer; only the general text path needs to retain multi-rune graphemes.
func (c canvas) putASCII(x, y int, text []byte, style tcell.Style) {
	s, ok := c.Screen.(*terminal)
	if !ok {
		c.put(x, y, len(text), string(text), style)
		return
	}
	if x < 0 || x >= c.w || y < 0 || y >= c.h {
		return
	}
	id := s.styleID(style)
	at := y*s.w + x
	for i, b := range text[:min(len(text), c.w-x)] {
		g := cell(rune(b), id)
		if g == ' ' {
			g = 0
		}
		s.next.cells[at+i] = g
	}
}

func clip(s string, width int) string {
	s, _ = fitText(s, width)
	return s
}

func fitText(s string, width int) (string, int) {
	// Check one byte past the cut in case a combining mark follows it.
	for i := range min(len(s), width+1) {
		if s[i] >= 0x80 {
			return fitGraphemes(s, width)
		}
	}
	n := min(width, len(s))
	return s[:n], n
}

func fitGraphemes(s string, width int) (string, int) {
	used := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		if used+g.Width() > width {
			i, _ := g.Positions()
			return s[:i], used
		}
		used += g.Width()
	}
	return s, used
}

func (c canvas) rule(y int, chars string, widths ...int) {
	p := []rune(chars)
	x := 0
	left := p[0]
	for _, w := range widths {
		c.fill(x, y, 1, left, plain)
		c.fill(x+1, y, w, p[1], plain)
		x += max(0, w) + 1
		left = p[2]
	}
	c.fill(x, y, 1, p[3], plain)
}

// Borders, bars and braille are all known to occupy one cell per rune.
func (c canvas) fill(x, y, n int, r rune, style tcell.Style) {
	n = min(n, c.w-x)
	if n <= 0 || x < 0 || y < 0 || y >= c.h {
		return
	}
	if s, ok := c.Screen.(*terminal); ok {
		i := y*s.w + x
		g := cell(r, s.styleID(style))
		if g == ' ' {
			g = 0
		}
		for j := range n {
			s.next.cells[i+j] = g
		}
		return
	}
	c.put(x, y, n, strings.Repeat(string(r), n), style)
}

func (c canvas) line(y int, widths []int, fields []string, style tcell.Style) {
	x := 0
	c.put(0, y, 1, "│", plain)
	for i, w := range widths {
		c.put(x+2, y, w-2, fields[i], style)
		x += w + 1
		c.put(x, y, 1, "│", plain)
	}
}

func right(s string, w int) string {
	return strings.Repeat(" ", max(0, w-textWidth(s))) + s
}

func textWidth(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] >= 127 {
			return uniseg.StringWidth(s)
		}
	}
	return len(s)
}

func sides(a, b string, w int) string {
	pad := w - textWidth(a) - textWidth(b)
	if pad <= 0 {
		return a
	}
	return a + strings.Repeat(" ", pad) + b
}

func known(s string) string {
	if s == "" {
		return "N/A"
	}
	return s
}

func value(m monitor.Metric, format string) string {
	if !m.Valid {
		return "N/A"
	}
	return fmt.Sprintf(format, m.Value)
}

func bytesText(m monitor.Metric, short bool) string {
	if !m.Valid {
		return "N/A"
	}
	v := m.Value
	unit := 0
	for v >= 1024 && unit < 5 {
		v /= 1024
		unit++
	}
	if unit == 0 {
		return strconv.Itoa(int(v)) + "B"
	}
	precision := 0
	if unit >= 2 && v < 100 {
		precision = 2
	}
	if v >= 100 && v < 1000 && unit >= 2 {
		precision = 1
	}
	u := string("BKMGTP"[unit])
	if short {
		precision = min(precision, 1)
		if v >= 100 {
			precision = 0
		}
	} else {
		if unit == 3 && v < 20 {
			return fmt.Sprintf("%.0fMiB", v*1024)
		}
		u += "iB"
	}
	return strconv.FormatFloat(v, 'f', precision, 64) + u
}

func intensity(util, mem monitor.Metric) tcell.Style {
	if util.Valid && util.Value >= 75 || mem.Valid && mem.Value >= 80 {
		return red
	}
	if util.Valid && util.Value >= 10 || mem.Valid && mem.Value >= 10 {
		return yellow
	}
	if !util.Valid && !mem.Valid {
		return dim
	}
	return green
}

func bar(m monitor.Metric, w int) string {
	if w <= 0 || !m.Valid {
		return ""
	}
	n := min(w*8, max(1, int(math.Round(m.Value*float64(w)*.08))))
	b := strings.Repeat("█", n/8)
	if n%8 > 0 {
		b += string([]rune(" ▏▎▍▌▋▊▉")[n%8])
	}
	return b
}
