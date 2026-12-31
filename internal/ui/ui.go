// Package ui owns the interactive state and draws immutable monitor snapshots.
package ui

import (
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

type view struct {
	mac            bool
	painted        []bool
	snap           monitor.Snapshot
	history        history
	layout         rune
	help           bool
	coreDetails    monitor.CoreDetails
	pcieThroughput bool
	gpuTop         int
	gpu, host      table
	focus          *table
	saved          [3]tableSettings
	tabY           int
	traffic        map[string]*rateHistory
}

type table struct {
	tableSettings
	kind                   monitor.HostView
	mac                    bool
	host                   bool
	clients                []gpuFields
	records                []row
	rows                   []*row
	children               map[int]*row
	cursor, top, page, pan int
	headerY, endY, width   int
}

type tableSettings struct {
	tree, searching   bool
	query, savedQuery string
	order             column
	reverse           bool
	folded            map[int]uint64
}

func newView() *view {
	v := &view{
		layout: 'a',
		tabY:   -1,
		gpu:    table{cursor: -1, tableSettings: tableSettings{order: gpuOrder, folded: make(map[int]uint64)}},
		host:   table{host: true, cursor: -1, tableSettings: tableSettings{order: cpuOrder, folded: make(map[int]uint64)}},
	}
	v.saved[monitor.IOView].order = ioOrder
	v.saved[monitor.NetworkView].order = rxOrder
	v.focus = &v.gpu
	return v
}

func Run(screen InteractiveScreen) {
	var sampling sync.WaitGroup
	if runtime.GOOS == "linux" {
		// Let the sampler stop its account lookup before the process exits.
		defer sampling.Wait()
	}
	done := make(chan struct{})
	defer close(done)
	events := screen.Events()

	// Only one sample can be in flight. Slow reads never block resize or keys.
	requests := make(chan monitor.Options)
	samples := make(chan monitor.Snapshot)
	sampling.Go(func() {
		s := monitor.New()
		defer s.Close()
		for {
			select {
			case <-done:
				return
			case options := <-requests:
				snap := s.Sample(options)
				select {
				case samples <- snap:
				case <-done:
					return
				}
			}
		}
	})
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	v := newView()
	if runtime.GOOS == "darwin" {
		v = newMacView()
	}
	pending := requests
	var options monitor.Options
	var spare monitor.Buffers
	for {
		options.Reuse = spare
		select {
		case <-ticker.C:
			if !options.Force {
				options = v.sampleOptions()
			}
			pending = requests
			continue
		case pending <- options:
			options.Force = false
			spare = monitor.Buffers{}
			pending = nil
			continue
		case snap := <-samples:
			spare = v.snap.Buffers()
			v.update(snap)
		case event := <-events:
			before := v.host.kind
			switch e := event.(type) {
			case nil, *tcell.EventError:
				return
			case *tcell.EventMouse:
				if !v.mouse(e) {
					continue
				}
			case *tcell.EventKey:
				refresh := !v.help && !v.focus.searching && e.Rune() == 'r'
				if v.key(e) {
					return
				}
				if refresh {
					options = v.sampleOptions()
					options.Force = true
					pending = requests
				}
			case *tcell.EventResize:
			default:
				continue
			}
			if before != v.host.kind {
				options = v.sampleOptions()
				pending = requests
			}
		}
		v.draw(screen)
		screen.Show()
	}
}

func (v *view) sampleOptions() monitor.Options {
	visible := make(map[int]bool, v.gpu.page+v.host.page)
	for _, t := range []*table{&v.gpu, &v.host} {
		if t.kind == monitor.NetworkView {
			continue
		}
		for i := t.top; i < min(len(t.rows), t.top+t.page); i++ {
			visible[t.rows[i].PID] = true
		}
	}
	var ancestors monitor.ProcessFields
	if v.gpu.tree {
		ancestors = v.gpu.sortFields()
	}
	return monitor.Options{
		View:        v.host.kind,
		CoreDetails: v.coreDetails, PCIeThroughput: v.pcieThroughput, VisiblePIDs: visible,
		HostFields: v.host.processFields(), GPUFields: v.gpu.processFields(),
		GPUAncestorFields: ancestors,
	}
}

func (t *table) processFields() monitor.ProcessFields {
	if t.kind == monitor.NetworkView {
		return 0
	}
	fields := t.sortFields()
	if t.query != "" {
		fields |= monitor.ProcessUser | monitor.ProcessCommand
	}
	return fields
}

func (t *table) sortFields() monitor.ProcessFields {
	switch t.order {
	case userOrder:
		return monitor.ProcessUser
	case commandOrder:
		return monitor.ProcessCommand
	case shrOrder:
		return monitor.ProcessShared
	}
	return 0
}

func (v *view) update(s monitor.Snapshot) {
	if s.IO != nil || s.Interfaces != nil {
		s.MeasureTraffic(&v.snap)
	}
	v.snap = s
	v.history.add(s)
	v.addTraffic()
	v.gpu.rebuild(s)
	v.host.rebuild(s)
}

func (v *view) selectView(kind monitor.HostView) {
	t := &v.host
	v.focus = t
	if kind == t.kind {
		return
	}
	v.saved[t.kind] = t.tableSettings
	t.kind, t.tableSettings = kind, v.saved[kind]
	v.traffic = nil
	t.reset(v.snap)
}

func (v *view) mouse(e *tcell.EventMouse) bool {
	if v.help {
		return false
	}
	x, y := e.Position()
	if y >= 0 && y == v.tabY && x >= 0 && x < v.host.width && e.Buttons() == tcell.Button1 {
		for i, label := range tabs {
			if x < len(label) {
				if monitor.HostView(i) == v.host.kind && v.focus == &v.host {
					return false
				}
				v.selectView(monitor.HostView(i))
				return true
			}
			x -= len(label)
		}
		return false
	}
	for _, t := range []*table{&v.gpu, &v.host} {
		if x < 0 || x >= t.width || y < t.headerY || y >= t.endY {
			continue
		}
		switch e.Buttons() {
		case tcell.Button1:
			if y == t.headerY {
				t.sortBy(v.snap, t.columnAt(x))
			} else {
				t.cursor = t.top + y - t.headerY - 1
			}
		case tcell.WheelUp, tcell.WheelDown:
			step := 3
			if e.Buttons() == tcell.WheelUp {
				step = -step
			}
			top := max(0, min(t.top+step, len(t.rows)-t.page))
			if top != t.top {
				t.top = top
				// Keep the selected process until it leaves the viewport.
				t.cursor = min(top+t.page-1, max(top, t.cursor))
			}
		default:
			return false
		}
		v.focus = t
		return true
	}
	return false
}

func (v *view) key(k *tcell.EventKey) bool {
	if k.Key() == tcell.KeyCtrlC || k.Key() == tcell.KeyF10 {
		return true
	}
	if v.help {
		v.help = false
		return k.Rune() == 'q'
	}
	t := v.focus
	if k.Key() == tcell.KeyTab {
		v.focus = &v.host
		if t.host {
			v.focus = &v.gpu
		}
		return false
	}
	if t.searching {
		switch k.Key() {
		case tcell.KeyEscape:
			t.query, t.searching = t.savedQuery, false
		case tcell.KeyEnter:
			t.searching = false
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			if q := []rune(t.query); len(q) > 0 {
				t.query = string(q[:len(q)-1])
			}
		case tcell.KeyCtrlU:
			t.query = ""
		case tcell.KeyRune:
			t.query += string(k.Rune())
		}
		if t.searching {
			clear(t.folded)
		}
		t.reset(v.snap)
		return false
	}
	switch k.Key() {
	case tcell.KeyEscape:
		t.query = ""
		t.reset(v.snap)
	case tcell.KeyF3:
		t.search()
	case tcell.KeyF5:
		t.toggleTree(v.snap)
	case tcell.KeyF6:
		t.sort(v.snap, 1)
	case tcell.KeyUp:
		t.cursor = max(0, t.cursor-1)
	case tcell.KeyDown:
		t.cursor++
	case tcell.KeyHome:
		t.cursor = 0
	case tcell.KeyEnd:
		t.cursor = len(t.rows) - 1
	case tcell.KeyPgUp:
		t.cursor = max(0, t.cursor-t.page)
	case tcell.KeyPgDn:
		t.cursor += t.page
	case tcell.KeyLeft:
		t.pan = max(0, t.pan-4)
	case tcell.KeyRight:
		t.pan += 4
	case tcell.KeyRune:
		switch k.Rune() {
		case '1', '2', '3':
			v.selectView(monitor.HostView(k.Rune() - '1'))
		case 'q':
			return true
		case 'h', '?':
			v.help = true
		case 'a', 'f', 'c':
			v.layout = k.Rune()
		case '[':
			v.gpuTop--
		case ']':
			v.gpuTop++
		case 'j':
			t.cursor++
		case 'k':
			t.cursor = max(0, t.cursor-1)
		case '/':
			t.search()
		case 't':
			t.toggleTree(v.snap)
		case ' ':
			if t.tree && t.cursor >= 0 && t.rows[t.cursor].branch {
				r := t.rows[t.cursor]
				if r.closed {
					delete(t.folded, r.PID)
				} else {
					t.folded[r.PID] = r.Start
				}
				t.rebuild(v.snap)
			}
		case '.':
			t.sort(v.snap, 1)
		case ',':
			t.sort(v.snap, -1)
		case 'I':
			t.sortBy(v.snap, t.order)
		}
	}
	t.cursor = min(len(t.rows)-1, max(-1, t.cursor))
	return false
}

func (t *table) search() { t.searching, t.savedQuery = true, t.query }

func (t *table) toggleTree(s monitor.Snapshot) {
	if t.kind == monitor.NetworkView {
		return
	}
	if t.folded == nil {
		t.folded = make(map[int]uint64)
	}
	t.tree = !t.tree
	clear(t.folded)
	t.reset(s)
}

func (t *table) sort(s monitor.Snapshot, delta int) {
	cols := t.columns()
	t.sortBy(s, cols[(slices.Index(cols, t.order)+delta+len(cols))%len(cols)])
}

func (t *table) sortBy(s monitor.Snapshot, order column) {
	t.reverse = order == t.order && !t.reverse
	t.order = order
	t.reset(s)
}

func (t *table) reset(s monitor.Snapshot) {
	t.cursor, t.top, t.pan = -1, 0, 0
	t.rebuild(s)
}
