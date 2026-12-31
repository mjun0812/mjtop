package ui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

// Keep only the identity, current sort key and tree position for each row.
// Full process records stay in the snapshot until a row is drawn.
type row struct {
	PID   int
	Start uint64
	gpu   int
	*gpuFields
	number                  float64
	text                    string
	parent, next            *row
	missing, branch, closed bool
}

type gpuFields struct {
	monitor.Client
	color tcell.Style
}

type processRow struct {
	*row
	*monitor.Process
}

type column string

const (
	gpuOrder      column = "GPU"
	pidOrder      column = "PID"
	userOrder     column = "USER"
	vramOrder     column = "GPU-MEM"
	smOrder       column = "%SM"
	gpuTimeOrder  column = "GPU%"
	bwOrder       column = "%GMBW"
	cpuOrder      column = "CPU%"
	ramOrder      column = "MEM%"
	timeOrder     column = "TIME"
	priorityOrder column = "PRI"
	niceOrder     column = "NI"
	virtOrder     column = "VIRT"
	resOrder      column = "RES"
	shrOrder      column = "SHR"
	stateOrder    column = "S"
	cpuTimeOrder  column = "TIME+"
	commandOrder  column = "Command"
)

var (
	ioColumns      = []column{pidOrder, userOrder, readOrder, writeOrder, ioOrder, readTotal, writeTotal, commandOrder}
	networkColumns = []column{interfaceOrder, linkState, rxOrder, txOrder, rxTotal, txTotal, speedOrder, addressOrder}
	macHostColumns = []column{pidOrder, userOrder, niceOrder, resOrder, cpuOrder, ramOrder, cpuTimeOrder, commandOrder}
	macGPUColumns  = []column{pidOrder, userOrder, vramOrder, gpuTimeOrder, cpuOrder, ramOrder, timeOrder, commandOrder}
	hostColumns    = []column{pidOrder, userOrder, priorityOrder, niceOrder, virtOrder, resOrder, shrOrder, stateOrder, cpuOrder, ramOrder, cpuTimeOrder, commandOrder}
	gpuColumns     = []column{gpuOrder, pidOrder, userOrder, vramOrder, smOrder, bwOrder, cpuOrder, ramOrder, timeOrder, commandOrder}
)

func (t *table) columns() []column {
	switch {
	case t.kind == monitor.IOView:
		return ioColumns
	case t.kind == monitor.NetworkView:
		return networkColumns
	case t.mac && t.host:
		return macHostColumns
	case t.mac:
		return macGPUColumns
	case t.host:
		return hostColumns
	default:
		return gpuColumns
	}
}

func (t *table) rebuild(s monitor.Snapshot) {
	var selected row
	if t.cursor >= 0 {
		selected = *t.rows[t.cursor]
	}
	rows := t.records[:0]
	query := strings.ToLower(t.query)
	if t.kind == monitor.NetworkView {
		rows = slices.Grow(rows, len(s.Interfaces))
		for name, nic := range s.Interfaces {
			if query != "" && !strings.Contains(strings.ToLower(name), query) && !(nic.Address.IsValid() && strings.Contains(nic.Address.String(), query)) {
				continue
			}
			rows = append(rows, row{text: name})
		}
	} else if t.host {
		if query == "" || t.tree {
			rows = slices.Grow(rows, len(s.Processes))
		}
		sortIO := t.kind == monitor.IOView && isIOColumn(t.order)
		for _, p := range s.Processes {
			if query != "" && !t.tree && !matches(&p, query) {
				continue
			}
			if !sortIO {
				rows = append(rows, t.makeRow(&p, -1, nil))
				continue
			}
			io, ok := s.IO[p.PID]
			m := transferMetric(io, t.order)
			if t.reverse {
				m.Value = -m.Value
			}
			rows = append(rows, row{PID: p.PID, Start: p.Start, gpu: -1, number: -m.Value, missing: !ok || !m.Valid})
		}
	} else {
		t.clients = t.clients[:0]
		for _, g := range s.GPUs {
			color := intensity(g.Util, g.Memory.Percent())
			for pid, client := range g.Clients {
				// The GPU driver may see a PID outside our /proc namespace.
				p := s.Processes[pid]
				p.PID = pid
				if query != "" && !t.tree && !matches(&p, query) {
					continue
				}
				t.clients = append(t.clients, gpuFields{client, color})
				rows = append(rows, t.makeRow(&p, g.Index, &t.clients[len(t.clients)-1]))
			}
		}
	}
	if t.tree && (!t.host || query != "") {
		rows = t.withAncestors(rows, s.Processes, query)
	}
	if len(rows) < len(t.records) {
		clear(t.records[len(rows):])
	}
	t.records = rows
	t.rows = slices.Grow(t.rows[:0], len(rows))[:len(rows)]
	for i := range rows {
		t.rows[i] = &rows[i]
	}
	if t.kind == monitor.NetworkView {
		t.sortInterfaces(s.Interfaces, selected.text)
		return
	}
	if t.order == userOrder || t.order == stateOrder || t.order == commandOrder {
		slices.SortFunc(t.rows, t.compareText)
	} else {
		slices.SortFunc(t.rows, compareNumber)
	}
	if t.tree {
		t.rows = t.treeRows(t.rows, s.Processes)
	} else {
		t.children = nil
	}
	if t.cursor < 0 {
		return
	}
	t.cursor = min(t.cursor, len(t.rows)-1)
	for i, r := range t.rows {
		if selected.PID == r.PID && selected.Start == r.Start && selected.gpu == r.gpu {
			t.cursor = i
			break
		}
	}
}

func matches(p *monitor.Process, q string) bool {
	if q == "" {
		return true
	}
	if q[0] >= '0' && q[0] <= '9' && strings.Contains(strconv.Itoa(p.PID), q) {
		return true
	}
	if strings.Contains(q, " ") {
		return strings.Contains(strings.ToLower(p.User+" "+p.Command), q)
	}
	return strings.Contains(strings.ToLower(p.User), q) || strings.Contains(strings.ToLower(p.Command), q)
}

func (t *table) makeRow(p *monitor.Process, gpu int, fields *gpuFields) row {
	r := row{PID: p.PID, Start: p.Start, gpu: gpu, gpuFields: fields}
	switch t.order {
	case gpuOrder:
		r.number = float64(gpu)
	case pidOrder:
		r.number = float64(p.PID)
	case userOrder:
		r.text = p.User
	case commandOrder:
		r.text = p.Command
	case priorityOrder:
		r.number = float64(p.Priority)
	case niceOrder:
		r.number = float64(p.Nice)
	case stateOrder:
		r.text = p.State
	default:
		// Numeric metrics start in descending order.
		m := (&processRow{&r, p}).metric(t.order)
		r.number, r.missing = -m.Value, !m.Valid
	}
	if t.reverse {
		r.number = -r.number
	}
	return r
}

func (t *table) withAncestors(rows []row, processes map[int]monitor.Process, query string) []row {
	visible := make(map[int]bool)
	for i := range rows {
		r := &rows[i]
		p := processes[r.PID]
		if query != "" {
			p.PID = r.PID
			if !matches(&p, query) {
				continue
			}
		}
		visible[r.PID] = true
		for parent := p.PPID; parent != 0 && !visible[parent]; {
			ancestor, ok := processes[parent]
			if !ok {
				break
			}
			visible[parent] = true
			parent = ancestor.PPID
		}
	}
	rows = slices.DeleteFunc(rows, func(r row) bool { return !visible[r.PID] })
	if !t.host {
		// Add only the ancestors that don't already have a GPU row.
		for _, r := range rows {
			delete(visible, r.PID)
		}
		for pid := range visible {
			p := processes[pid]
			rows = append(rows, t.makeRow(&p, -1, nil))
		}
	}
	return rows
}

func compareNumber(a, b *row) int {
	if a.missing != b.missing {
		if a.missing {
			return 1
		}
		return -1
	}
	if a.number != b.number {
		return cmp.Compare(a.number, b.number)
	}
	return compareIdentity(a, b)
}

func (t *table) compareText(a, b *row) int {
	if d := strings.Compare(a.text, b.text); d != 0 {
		if t.reverse {
			return -d
		}
		return d
	}
	return compareIdentity(a, b)
}

func compareIdentity(a, b *row) int {
	if a.PID != b.PID {
		return a.PID - b.PID
	}
	return a.gpu - b.gpu
}

func (r *processRow) metric(order column) monitor.Metric {
	if r.gpuFields == nil && (order == vramOrder || order == smOrder || order == gpuTimeOrder || order == bwOrder) {
		return monitor.Metric{}
	}
	switch order {
	case vramOrder:
		return r.Memory
	case smOrder, gpuTimeOrder:
		return r.SM
	case bwOrder:
		return r.Bandwidth
	case cpuOrder:
		return r.CPU
	case ramOrder:
		return r.RAM
	case virtOrder:
		return r.Virtual
	case resOrder:
		return r.Resident
	case shrOrder:
		return r.Shared
	case cpuTimeOrder:
		return r.CPUTime
	default:
		return r.Age
	}
}

func (t *table) treeRows(rows []*row, processes map[int]monitor.Process) []*row {
	if t.children == nil {
		t.children = make(map[int]*row)
	}
	clear(t.children)
	if !t.host {
		// A PID visible only to the GPU driver can still be a parent.
		for _, r := range rows {
			t.children[r.PID] = nil
		}
	}
	// Prepend in reverse sort order. A filtered tree already includes all
	// available ancestors.
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		parent := processes[r.PID].PPID
		if _, ok := processes[parent]; !ok {
			if _, present := t.children[parent]; !present {
				parent = 0
			}
		}
		r.next = t.children[parent]
		t.children[parent] = r
	}
	// The sibling links now preserve the order, so reuse the pointer slice.
	result := rows[:0]
	var walk func(parent, first *row)
	walk = func(parent, first *row) {
		for r := first; r != nil; r = r.next {
			r.parent = parent
			child := t.children[r.PID]
			r.branch = child != nil
			if r.branch {
				start, folded := t.folded[r.PID]
				r.closed = folded && start == r.Start
			}
			result = append(result, r)
			if r.branch && !r.closed {
				// A PID on multiple GPUs owns its subtree only once.
				delete(t.children, r.PID)
				walk(r, child)
			}
		}
	}
	walk(nil, t.children[0])
	return result
}

// Build only the visible end of the prefix, starting at the process itself.
func (r *row) treePrefix(buf []rune, width int) []rune {
	if r.branch && width >= 2 {
		arrow := '▼'
		if r.closed {
			arrow = '▶'
		}
		buf = append(buf, ' ', arrow)
	}
	for p := r; p.parent != nil && len(buf)+2 <= width; p = p.parent {
		if p == r {
			edge := '├'
			if p.next == nil {
				edge = '└'
			}
			buf = append(buf, '─', edge)
		} else if p.next != nil {
			buf = append(buf, ' ', '│')
		} else {
			buf = append(buf, ' ', ' ')
		}
	}
	slices.Reverse(buf)
	return buf
}
