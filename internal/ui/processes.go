package ui

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"mjtop/internal/monitor"
)

const (
	processHeaderRows = 2
	processGap        = 1
)

func (v *view) hasGPUWarning() bool {
	return v.snap.GPUProcessError != "" && len(v.gpu.rows) > 0
}

func (v *view) processes(c canvas, y int) {
	room := c.h - y - processHeaderRows - 1 // Keep the footer.
	partial := room > 2 && v.hasGPUWarning()
	if partial {
		room--
	}
	gap := 0
	if room >= 2+processGap {
		gap = processGap
		room -= gap
	}
	// Keep at least a third for the host. An idle GPU needs just one row.
	limit := room * 2 / 3
	if v.mac {
		limit = room / 3 // Dozens of idle apps keep a connection to an Apple GPU.
	}
	v.gpu.page = min(max(1, len(v.gpu.rows)), max(1, limit))
	v.host.page = max(1, room-v.gpu.page)

	y = v.processTable(c, y, &v.gpu)
	if partial {
		c.put(0, y, c.w, "! "+v.snap.GPUProcessError, yellow)
		y++
	}
	v.tabY = -1
	if gap > 0 {
		v.tabY = y
		x := 0
		for i, label := range tabs {
			style := plain
			if monitor.HostView(i) == v.host.kind {
				style = hostHeader
			}
			c.put(x, y, c.w-x, label, style)
			x += len(label)
		}
		if v.host.kind != monitor.MainView && c.w >= 58 {
			s := v.snap.Host
			status := "CPU " + value(s.CPU, "%.1f%%") + "  MEM " + value(s.RAM.Percent(), "%.1f%%")
			c.put(c.w-len(status), y, len(status), status, plain)
		}
	}
	v.processTable(c, y+gap, &v.host)
}

func (v *view) processTable(c canvas, y int, t *table) int {
	t.headerY, t.width = y, c.w
	widths := t.widths(c.w)
	v.processLine(c, y, t, widths, -1)
	y++
	t.top = min(t.top, max(0, len(t.rows)-t.page))
	if t.cursor < 0 {
		t.top = 0
	} else {
		t.top = max(t.cursor-t.page+1, min(t.top, t.cursor))
	}
	end := min(len(t.rows), t.top+t.page)
	t.endY = min(c.h-1, y+end-t.top) // Exclude messages, gaps and the footer.
	if len(t.rows) == 0 {
		c.put(0, y, c.w, t.emptyMessage(v.snap), plain)
		return y + 1
	}
	for i := t.top; i < end; i++ {
		v.processLine(c, y, t, widths, i)
		y++
	}
	return y
}

func (t *table) columnAt(x int) column {
	cols := t.columns()
	for i, w := range t.widths(t.width) {
		if w == 0 {
			continue
		}
		if x <= w { // The trailing cell can hold the sort arrow.
			return cols[i]
		}
		x -= w + 1
	}
	return cols[len(cols)-1]
}

func (t *table) emptyMessage(s monitor.Snapshot) string {
	switch {
	case t.kind == monitor.NetworkView:
		if t.query != "" {
			return "No matching interfaces"
		}
		if s.Interfaces == nil {
			return "Interface data unavailable"
		}
		return "No interfaces"
	case !t.host && s.GPUProcessError != "":
		return s.GPUProcessError
	case t.query != "":
		return "No matching processes"
	case t.host && s.HostProcessError != "":
		return s.HostProcessError
	case t.host:
		return "No visible processes"
	case s.GPUError != "" || len(s.GPUs) == 0:
		return "GPU list unavailable"
	default:
		return "No running processes found"
	}
}

func (t *table) direction() string {
	desc := true
	switch t.order {
	case gpuOrder, pidOrder, userOrder, priorityOrder, niceOrder, stateOrder, commandOrder, interfaceOrder, addressOrder:
		desc = false
	}
	if desc != t.reverse {
		return "▽"
	}
	return "△"
}

func (t *table) widths(w int) []int {
	const pid = 7
	user, cpu, mem := 5, 5, 4
	switch {
	case w >= 100:
		user, cpu, mem = 10, 6, 5
	case w >= 78:
		user = 7
	case w >= 55:
		user = 6
	case w < 36:
		user = 0
	}
	if t.kind == monitor.IOView {
		total, combined := 0, 0
		if w >= 46 {
			combined = 7
		}
		if w >= 67 {
			total = 7
		}
		return []int{pid, user, 7, 7, combined, total, total}
	}
	if t.kind == monitor.NetworkView {
		name, state, total, speed := 10, 0, 0, 0
		if w >= 34 {
			state = 5
		}
		// Leave 15 cells for a full IPv4 address before adding both totals.
		if w >= 64 {
			total = 7
		}
		if w >= 77 {
			speed = 9
		}
		if w >= 86 {
			name = 16
		}
		return []int{name, state, 7, 7, total, total, speed}
	}
	if t.host {
		var pri, nice, virt, res, shr, cpuTime int
		if w >= 46 {
			res = 5
		}
		if w >= 55 {
			cpuTime = 8
		}
		if w >= 67 {
			virt, shr = 5, 5
		}
		if w >= 78 {
			pri, nice = 4, 3
		}
		if w >= 100 {
			virt, res, shr, cpuTime = 6, 6, 6, 9
		}
		if t.mac {
			return []int{pid, user, nice, res, cpu, mem, cpuTime}
		}
		return []int{pid, user, pri, nice, virt, res, shr, 2, cpu, mem, cpuTime}
	}

	// Reserve GPU, VRAM and SM before adding shared metrics and elapsed time.
	vram, sm, bw, age := 5, 3, 0, 0
	switch {
	case w >= 67:
		vram, sm, bw, age = 8, 4, 6, 6
	case w >= 63:
		vram, bw, age = 8, 5, 6
	case w >= 60:
		vram, bw, age = 6, 5, 5
	case w >= 53:
		vram, age = 6, 5
	case w < 41:
		sm, cpu, mem = 4, 0, 0
	case w < 46:
		mem = 0
	}
	if t.mac {
		return []int{pid, user, vram, max(5, sm), cpu, mem, age}
	}
	return []int{3, pid, user, vram, sm, bw, cpu, mem, age}
}

func (v *view) processLine(c canvas, y int, t *table, widths []int, i int) {
	header := i < 0
	selected := !header && t == v.focus && i == t.cursor
	base := plain
	switch {
	case selected:
		base = highlight
	case header && t.host:
		base = hostHeader
	case header:
		base = gpuHeader
	}
	if base != plain {
		// Include the gaps, the command's trailing spaces and wide-cell tails.
		c.fill(0, y, c.w, ' ', base)
	}
	var r processRow
	network := t.kind == monitor.NetworkView
	var nic monitor.Interface
	var io monitor.Transfer
	var readable bool
	if !header && network {
		nic = v.snap.Interfaces[t.rows[i].text]
	} else if !header {
		r.row = t.rows[i]
		p := v.snap.Processes[r.row.PID]
		r.Process = &p
		if t.kind == monitor.IOView {
			io, readable = v.snap.IO[r.row.PID]
		}
	}
	x := 0
	cols := t.columns()
	for j, w := range widths {
		if w == 0 {
			continue
		}
		col := cols[j]
		start := x
		x += w + 1
		if header {
			label := string(col)
			if col == vramOrder && w < 7 {
				label = "VRAM"
			}
			// Reserve the arrow even when unsorted. The padding keeps the
			// table's background, including when the arrow uses the gap.
			if col != userOrder && col != interfaceOrder {
				start += max(0, w-len(label)-1)
			}
			style := base
			if col == t.order {
				label += t.direction()
				style = highlight
			}
			c.put(start, y, x-start, label, style)
			continue
		}
		if col == virtOrder || col == resOrder || col == shrOrder || col == cpuTimeOrder {
			c.hostNumber(start, y, w, col, &r, selected)
			continue
		}
		var text string
		style := base
		if network {
			text, style = interfaceField(t.rows[i].text, nic, col)
		} else if t.kind == monitor.IOView && isIOColumn(col) {
			if readable {
				text, style = transferField(transferMetric(io, col), col)
			} else {
				text, style = "N/A", dim
			}
		} else {
			text = r.field(col, w)
			if !selected {
				style = r.fieldStyle(col, v.snap.User)
			}
		}
		if selected {
			style = base
		}
		if col != userOrder && col != interfaceOrder {
			if pad := w - textWidth(text); pad > 0 {
				if style != plain && !selected {
					c.fill(start, y, pad, ' ', style)
				}
				start += pad
				w -= pad
			}
		}
		c.put(start, y, w, text, style)
	}
	if header {
		last := cols[len(cols)-1]
		label := string(last)
		if t.order == last {
			if c.w-x <= len(label) {
				label = "Cmd"
				if network {
					label = "IP"
				}
				label = label[:min(len(label), max(0, c.w-x-1))]
			}
			label += t.direction()
			base = highlight
		}
		c.put(x, y, c.w-x, label, base)
		return
	}
	if network {
		text := "-"
		if nic.Address.IsValid() {
			text = nic.Address.String()
			if len(text) > c.w-x {
				text = "…"
			}
		}
		c.put(x, y, c.w-x, text, base)
		return
	}
	t.command(c, x, y, &r, base)
}

func (r *processRow) fieldStyle(col column, user string) tcell.Style {
	switch col {
	case gpuOrder:
		if r.gpu < 0 {
			return dim
		}
		return r.color
	case vramOrder, smOrder, gpuTimeOrder, bwOrder, timeOrder:
		if !r.metric(col).Valid {
			return dim
		}
	case userOrder:
		if r.Elevated {
			return magenta
		}
		if r.User != user {
			return gray
		}
	case niceOrder:
		switch {
		case r.Nice < 0:
			return red
		case r.Nice > 0:
			return green
		default:
			return gray
		}
	case stateOrder:
		switch r.State {
		case "R", "U", "t":
			return green
		case "D", "B", "T", "Z", "X":
			return red.Bold(true)
		case "S", "I", "Q", "W":
			return gray
		}
	case cpuOrder, ramOrder:
		m := r.metric(col)
		if !m.Valid || m.Value < 0.05 {
			return gray
		}
		if m.Value >= 99.9 {
			return cyan
		}
	}
	return plain
}

func (c canvas) hostNumber(x, y, width int, col column, r *processRow, selected bool) {
	// Reserve the padding first so even a multi-color field needs only one buffer.
	var buf [40]byte
	for i := range width {
		buf[i] = ' '
	}
	text := r.appendHostNumber(buf[:width], col)
	text = text[min(width, len(text)-width):]
	if selected {
		c.putASCII(x, y, text[:width], highlight)
		return
	}
	write := func(n int, style tcell.Style) {
		c.putASCII(x, y, text[:n], style)
		x += n
		text = text[n:]
	}
	if bytes.HasSuffix(text, []byte("N/A")) {
		write(len(text), gray)
		return
	}
	if col == cpuTimeOrder {
		for {
			i := bytes.IndexAny(text, "ydh")
			if i < 0 {
				write(len(text), plain)
				return
			}
			switch text[i] {
			case 'y':
				write(i+1, red.Bold(true))
			case 'd':
				write(i+1, green)
			case 'h':
				write(i+1, cyan)
			}
		}
	}
	// The thousands group has the next unit's color, decimals the previous one.
	unit := strings.IndexByte("MGTP", text[len(text)-1]) + 1
	colors := [...]tcell.Style{plain, cyan, green, red.Bold(true)}
	style := colors[min(unit, 3)]
	if dot := bytes.IndexByte(text, '.'); dot >= 0 {
		write(dot, style)
		write(len(text)-1, colors[min(unit-1, 3)])
	} else {
		tail := 3
		if unit > 0 {
			tail++ // include the suffix
		}
		if len(bytes.TrimLeft(text, " ")) > tail {
			write(len(text)-tail, colors[min(unit+1, 3)])
		}
	}
	write(len(text), style)
}

func (t *table) command(c canvas, x, y int, r *processRow, base tcell.Style) {
	width := c.w - x
	// Keep the executable visible even in deep trees.
	var tree string
	var indent int
	if t.tree {
		var buf [32]rune
		prefix := r.treePrefix(buf[:0], width-5)
		tree, indent = string(prefix), len(prefix)
	}
	cmd := known(r.Command)
	argv0, _, _ := strings.Cut(cmd, " ")
	name := strings.LastIndexByte(argv0, '/') + 1
	if available := width - indent; name > 0 && len(argv0) > available && uniseg.StringWidth(argv0) > available {
		cmd = cmd[name:]
		argv0 = argv0[name:]
		name = 0
	}
	cmd = tree + cmd
	start := 0
	if t.pan > 0 {
		g := uniseg.NewGraphemes(cmd)
		offset := min(t.pan, uniseg.StringWidth(cmd)-width)
		for n := 0; n < offset && g.Next(); {
			n += g.Width()
			_, start = g.Positions()
		}
	}
	if base == highlight {
		c.put(x, y, width, cmd[start:], base)
		return
	}
	if r.KernelThread {
		base = green
	}
	c.put(x, y, width, cmd[start:], base)
	if start < len(tree) {
		c.put(x, y, width, tree[start:], cyan)
	}
	// Ordinary paths, basenames and arguments all use the terminal default.
	// Only a deleted executable or mapped library changes the basename.
	if !r.ExeDeleted && !r.LibDeleted {
		return
	}
	left, end := max(start, len(tree)+name), len(tree)+len(argv0)
	if left < end {
		style := yellow.Bold(true)
		if r.ExeDeleted {
			style = red.Bold(true)
		}
		skip := uniseg.StringWidth(cmd[start:left])
		c.put(x+skip, y, width-skip, cmd[left:end], style)
	}
}

func (r *processRow) field(col column, w int) string {
	if r.gpu < 0 && (col == gpuOrder || col == vramOrder || col == smOrder || col == gpuTimeOrder || col == bwOrder) {
		return "-"
	}
	switch col {
	case priorityOrder:
		return strconv.Itoa(r.Priority)
	case niceOrder:
		return strconv.Itoa(r.Nice)
	case stateOrder:
		return r.State
	case gpuOrder:
		return strconv.Itoa(r.gpu)
	case pidOrder:
		return strconv.Itoa(r.row.PID)
	case userOrder:
		return known(r.User)
	case vramOrder:
		s := bytesText(r.Memory, false)
		if len(s) > w {
			return bytesText(r.Memory, true)
		}
		return s
	case smOrder, bwOrder:
		return value(r.metric(col), "%.0f")
	case timeOrder:
		if !r.Age.Valid {
			return "N/A"
		}
		t := int(r.Age.Value)
		if t >= 86400 {
			if len(strconv.Itoa(t/86400))+4 > w {
				return fmt.Sprintf("%dd", t/86400)
			}
			return fmt.Sprintf("%dd%02dh", t/86400, t/3600%24)
		}
		if t >= 3600 {
			return fmt.Sprintf("%dh%02dm", t/3600, t/60%60)
		}
		return fmt.Sprintf("%02d:%02d", t/60, t%60)
	default:
		m := r.metric(col)
		if !m.Valid {
			return "N/A"
		}
		if m.Value == 0 {
			return "0.0"
		}
		s := strconv.FormatFloat(m.Value, 'f', 1, 64)
		if len(s) > w {
			return strconv.FormatFloat(m.Value, 'f', 0, 64)
		}
		return s
	}
}

func (r *processRow) appendHostNumber(dst []byte, col column) []byte {
	if col != cpuTimeOrder {
		return appendProcessMemory(dst, r.metric(col))
	}
	if !r.CPUTime.Valid {
		return append(dst, "N/A"...)
	}
	cs := int(math.Round(100 * r.CPUTime.Value))
	sec := cs / 100
	days := sec / 86400
	switch {
	case days >= 365:
		return fmt.Appendf(dst, "%dy%03dd", days/365, days%365)
	case days >= 10:
		return fmt.Appendf(dst, "%dd%02dh", days, sec/3600%24)
	case days > 0:
		return fmt.Appendf(dst, "%dd%02dh%02dm", days, sec/3600%24, sec/60%60)
	case sec >= 3600:
		return fmt.Appendf(dst, "%dh%02d:%02d", sec/3600, sec/60%60, sec%60)
	default:
		return fmt.Appendf(dst, "%d:%02d.%02d", sec/60, sec%60, cs%100)
	}
}

func appendProcessMemory(dst []byte, m monitor.Metric) []byte {
	if !m.Valid {
		return append(dst, "N/A"...)
	}
	kib := int64(m.Value) / 1024
	if kib < 100000 {
		return strconv.AppendInt(dst, kib, 10)
	}
	// Fit the same five-character field as htop, truncating at the unit boundary.
	units := "MGTP"
	hundredths := kib * 100 / 1024
	for hundredths >= 10000*100 && len(units) > 1 {
		hundredths /= 1024
		units = units[1:]
	}
	switch {
	case hundredths < 1000:
		return fmt.Appendf(dst, "%d.%02d%c", hundredths/100, hundredths%100, units[0])
	case hundredths < 10000:
		return fmt.Appendf(dst, "%d.%d%c", hundredths/100, hundredths/10%10, units[0])
	default:
		return append(strconv.AppendInt(dst, hundredths/100, 10), units[0])
	}
}

func (v *view) footer(c canvas) {
	y := c.h - 1
	c.put(0, y, c.w, strings.Repeat(" ", c.w), highlight)
	host := [...]string{"All", "I/O", "Net"}[v.host.kind]
	active, target, other := "▶ GPU", host, &v.host
	if v.focus.host {
		active, target, other = "▶ "+host, "GPU", &v.gpu
	}
	if v.focus.searching {
		prompt := active + " Find: " + v.focus.query
		c.put(0, y, c.w, prompt, highlight)
		c.ShowCursor(min(c.w-1, uniseg.StringWidth(prompt)), y)
		return
	}

	// Keep Tab and Quit even when the current filter is long.
	status := clip(active+v.focus.status(c.w), max(5, c.w-17))
	c.put(0, y, c.w, status, highlight)
	x := uniseg.StringWidth(status) + 2
	room := c.w - x - len("Tab All  q Quit")
	if info := other.status(c.w); room >= uniseg.StringWidth(info)+8 {
		target += info
		room -= uniseg.StringWidth(info)
	}
	keys := []string{"Tab", target}
	if room >= 33 {
		keys = append(keys, ",.", "Sort")
	}
	if room >= 16 {
		keys = append(keys, "/", "Find")
	}
	if room >= 24 && v.focus.kind != monitor.NetworkView {
		keys = append(keys, "t", "Tree")
	}
	if room >= 51 {
		keys = append(keys, "I", "Invert")
		if v.focus.kind != monitor.NetworkView {
			keys = append(keys, "←→", "Cmd")
		}
	}
	if room >= 8 {
		keys = append(keys, "h", "Help")
	}
	keys = append(keys, "q", "Quit")
	for i := 0; i < len(keys); i += 2 {
		c.put(x, y, c.w, keys[i], plain)
		x += uniseg.StringWidth(keys[i]) + 1
		c.put(x, y, c.w, keys[i+1], highlight)
		x += uniseg.StringWidth(keys[i+1]) + 2
	}
}

func (t *table) status(width int) string {
	var info string
	if width >= 79 {
		info = fmt.Sprintf(" (%d)", len(t.rows))
	}
	if t.tree {
		info += " Tree"
	}
	// A resize can hide the sort column without changing the order.
	widths := t.widths(width)
	if i := slices.Index(t.columns(), t.order); i < len(widths) && widths[i] == 0 {
		info += " " + string(t.order) + t.direction()
	}
	if t.query != "" {
		info += " /" + t.query
	}
	return info
}

func (c canvas) help() {
	lines := []string{
		"MJTOP  ·  read-only",
		"CPU cores → GPU → All processes",
		"1 2 3     Main / I/O / Network",
		"Tab       Focus GPU / lower table",
		"▶         Active table in footer",
		"TIME      Elapsed    TIME+  CPU time",
		"↑ ↓ j k   Select process or interface",
		"PgUp/Dn   Move one page",
		"Home End  First / last",
		"← →       Scroll command",
		", . F6    Previous / next sort",
		"I         Reverse sort",
		"Click     Sort/reverse header, pick row",
		"Wheel     Scroll 3 rows under pointer",
		"/ F3      Filter processes or interfaces",
		"Enter     Keep filter",
		"Esc       Cancel / clear filter",
		"t F5      Tree with ancestors",
		"Space     Fold / unfold branch",
		"a f c     Auto / full / compact",
		"[ ]       Page GPUs on short screens",
		"r         Refresh",
		"N/A       No sample   -  No GPU",
		"q F10 Ctrl-C   Quit",
		"I/O       Readable process totals",
		"Network   Select an interface for RX/TX",
		"/s        Bytes per second; K/M/G are binary",
		"Rates     Need two samples on the tab",
	}
	for i, line := range lines {
		if i >= c.h-1 {
			break
		}
		c.put(1, i, c.w-1, line, plain)
		if i == 0 {
			c.put(1, i, c.w-1, line, magenta)
		}
	}
	c.put(1, c.h-1, c.w-1, "Any key: back    q: quit", cyan)
}
