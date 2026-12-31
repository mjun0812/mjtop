package ui

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

var tabs = [...]string{" 1 Main ", " 2 I/O ", " 3 Network "}

const (
	readOrder      column = "READ/s"
	writeOrder     column = "WRITE/s"
	ioOrder        column = "I/O/s"
	readTotal      column = "READ"
	writeTotal     column = "WRITE"
	interfaceOrder column = "Interface"
	linkState      column = "State"
	rxOrder        column = "RX/s"
	txOrder        column = "TX/s"
	rxTotal        column = "RX"
	txTotal        column = "TX"
	speedOrder     column = "Link"
	addressOrder   column = "IPv4"
)

func isIOColumn(col column) bool {
	switch col {
	case readOrder, writeOrder, ioOrder, readTotal, writeTotal:
		return true
	}
	return false
}

func transferMetric(io monitor.Transfer, col column) monitor.Metric {
	switch col {
	case readTotal, rxTotal:
		return monitor.Num(float64(io.In))
	case writeTotal, txTotal:
		return monitor.Num(float64(io.Out))
	}
	if !io.Rate.Valid {
		return monitor.Metric{}
	}
	switch col {
	case readOrder, rxOrder:
		return monitor.Num(io.Rate.In)
	case writeOrder, txOrder:
		return monitor.Num(io.Rate.Out)
	default:
		return monitor.Num(io.Rate.In + io.Rate.Out)
	}
}

func (t *table) sortInterfaces(data map[string]monitor.Interface, selected string) {
	for _, r := range t.rows {
		nic := data[r.text]
		switch t.order {
		case interfaceOrder, addressOrder:
		case linkState:
			if nic.Up {
				r.number = -1
			}
		case speedOrder:
			r.number, r.missing = -float64(nic.BitsPerSecond), nic.BitsPerSecond == 0
		default:
			m := transferMetric(nic.Transfer, t.order)
			r.number, r.missing = -m.Value, !m.Valid
		}
		if t.reverse {
			r.number = -r.number
		}
	}
	slices.SortFunc(t.rows, func(a, b *row) int {
		d := cmp.Compare(a.text, b.text)
		switch t.order {
		case addressOrder:
			if n := data[a.text].Address.Compare(data[b.text].Address); n != 0 {
				d = n
			}
		case interfaceOrder:
		default:
			if n := compareNumber(a, b); n != 0 {
				return n
			}
			return d
		}
		if t.reverse {
			return -d
		}
		return d
	})
	t.cursor = min(t.cursor, len(t.rows)-1)
	if t.cursor < 0 && len(t.rows) > 0 && data[t.rows[0].text].Rate.Valid {
		t.cursor = 0
	}
	if t.cursor >= 0 {
		for i, r := range t.rows {
			if r.text == selected {
				t.cursor = i
				break
			}
		}
	}
}

func interfaceField(name string, nic monitor.Interface, col column) (string, tcell.Style) {
	switch col {
	case interfaceOrder:
		return name, plain
	case linkState:
		if nic.Up {
			return "UP", green
		}
		return "DOWN", dim
	case speedOrder:
		if nic.BitsPerSecond == 0 {
			return "N/A", dim
		}
		v := float64(nic.BitsPerSecond)
		i := 0
		for v >= 1000 && i < 4 {
			v /= 1000
			i++
		}
		return strconv.FormatFloat(v, 'f', 1, 64) + [...]string{"b/s", "Kb/s", "Mb/s", "Gb/s", "Tb/s"}[i], plain
	default:
		return transferField(transferMetric(nic.Transfer, col), col)
	}
}

func transferField(m monitor.Metric, col column) (string, tcell.Style) {
	style := plain
	switch {
	case !m.Valid:
		return "N/A", dim
	case m.Value == 0:
		return "0B", dim
	case col == readOrder || col == rxOrder:
		style = cyan
	case col == writeOrder || col == txOrder:
		style = magenta
	}
	return transferText(m.Value), style
}

func transferText(n float64) string {
	unit := 0
	for n >= 1024 && unit < 6 {
		n /= 1024
		unit++
	}
	precision := 0
	if n < 100 && n != float64(int(n)) {
		precision = 1
	}
	return strconv.FormatFloat(n, 'f', precision, 64) + string("BKMGTPE"[unit])
}

type rateHistory [len(history{})]struct {
	second  int64
	in, out float32
}

func (v *view) addTraffic() {
	switch v.host.kind {
	case monitor.IOView:
		v.recordRate("", v.snap.ProcessRate)
	case monitor.NetworkView:
		for name := range v.traffic {
			if _, ok := v.snap.Interfaces[name]; !ok {
				delete(v.traffic, name)
			}
		}
		for name, nic := range v.snap.Interfaces {
			if !nic.Rate.Valid {
				delete(v.traffic, name)
				continue
			}
			v.recordRate(name, nic.Rate)
		}
	}
}

func (v *view) recordRate(name string, r monitor.Rates) {
	if !r.Valid {
		return
	}
	h := v.traffic[name]
	if h == nil {
		// Idle virtual interfaces need no ring until the first transfer.
		if r.In == 0 && r.Out == 0 {
			return
		}
		if v.traffic == nil {
			v.traffic = make(map[string]*rateHistory)
		}
		h = new(rateHistory)
		v.traffic[name] = h
	}
	sec := v.snap.Time.Unix()
	p := &h[sec%int64(len(h))]
	p.second, p.in, p.out = sec, float32(r.In), float32(r.Out)
}

func (v *view) trafficPlot(c canvas, y, width, height int) {
	name, in, out := "", "PROC READ", "PROC WRITE"
	rate := v.snap.ProcessRate
	if v.host.kind == monitor.NetworkView {
		if len(v.host.rows) > 0 {
			name = v.host.rows[max(0, v.host.cursor)].text
		}
		in, out = name+" RX", name+" TX"
		rate = v.snap.Interfaces[name].Rate
	}
	if h := v.traffic[name]; h != nil {
		// Use one visible peak so the two directions are comparable.
		now := v.snap.Time.Unix()
		peak := float32(1)
		for i := range min(width*2, len(h)) {
			sec := now - int64(i)
			if sec < 0 {
				break
			}
			if p := h[sec%int64(len(h))]; p.second == sec {
				peak = max(peak, p.in, p.out)
			}
		}
		draw := func(row int, reverse bool, style tcell.Style) {
			v.plotValues(c, 1, row, width, height, reverse, style, func(sec int64) monitor.Metric {
				p := h[sec%int64(len(h))]
				n := p.in
				if reverse {
					n = p.out
				}
				if p.second != sec || n == 0 {
					return monitor.Metric{}
				}
				return monitor.Num(float64(n/peak) * 100)
			})
		}
		draw(y, false, cyan)
		draw(y+height+1, true, magenta)
	}
	label := func(key string, n float64) string {
		text := "N/A"
		if rate.Valid {
			text = transferText(n) + "/s"
		}
		return " " + key + ": " + text + " "
	}
	c.put(1, y, width, label(in, rate.In), cyan)
	c.put(1, y+2*height, width, label(out, rate.Out), magenta)
}
