package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProcessFieldSelection(t *testing.T) {
	const search = ProcessUser | ProcessCommand
	for _, tc := range []struct {
		name           string
		host, gpu      ProcessFields
		visible, force bool
		want           ProcessFields
	}{
		{"background", 0, 0, false, false, 0},
		{"host search", search, 0, false, false, search},
		{"host USER", ProcessUser, 0, false, false, ProcessUser},
		{"host SHR", ProcessShared, 0, false, false, ProcessShared},
		{"host search by SHR", search | ProcessShared, 0, false, false, allProcessFields},
		{"GPU search", 0, search, false, false, search},
		{"GPU USER", 0, ProcessUser, false, false, ProcessUser},
		{"host USER and GPU search", ProcessUser, search, false, false, search},
		{"host SHR and GPU USER", ProcessShared, ProcessUser, false, false, ProcessUser | ProcessShared},
		{"visible", ProcessUser, 0, true, false, allProcessFields},
		{"forced", 0, search, false, true, allProcessFields},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, write := procFixture(t)
			page := float64(os.Getpagesize())
			initial := Snapshot{Time: time.Unix(1000, 0)}
			s.readProcesses(&initial, Options{VisiblePIDs: map[int]bool{}})
			old := initial.Processes[41]
			// Change every source independently before this PID's next staggered refresh.
			s.users[uint32(os.Getuid())] = "new-owner"
			write("cmdline", "new\x00command\x00")
			write("statm", "20 14 6 0 0 0 0\n")
			write("stat", procStat("worker", 125, 500, 12, 123))
			next := Snapshot{Time: time.Unix(1001, 0), GPUs: []GPU{{Clients: map[int]Client{41: {}}}}}
			next.Host.RAM.Total = Num(100 * page)
			s.readProcesses(&next, Options{
				HostFields: tc.host, GPUFields: tc.gpu, VisiblePIDs: map[int]bool{41: tc.visible}, Force: tc.force,
			})
			user, cmd, shared, res := old.User, old.Command, old.Shared, 12.0
			if tc.want&ProcessUser != 0 {
				user = "new-owner"
			}
			if tc.want&ProcessCommand != 0 {
				cmd = "new command"
			}
			if tc.want&ProcessShared != 0 {
				shared, res = Num(6*page), 14
			}
			p := next.Processes[41]
			if p.User != user || p.Command != cmd || p.Shared != shared || p.Resident != Num(res*page) || p.RAM != Num(res) || p.CPU != Num(25) {
				t.Fatalf("got %+v, want user=%q command=%q SHR=%v RES=%v pages MEM=%v%%", p, user, cmd, shared, res, res)
			}
			// A partial read must not postpone the five-second sweep.
			periodic := Snapshot{Time: time.Unix(1005, 0)}
			s.readProcesses(&periodic, Options{VisiblePIDs: map[int]bool{}, HostFields: tc.host})
			if p = periodic.Processes[41]; p.User != "new-owner" || p.Command != "new command" || p.Shared != Num(6*page) {
				t.Fatalf("stale periodic metadata: %+v", p)
			}
		})
	}
}

func TestSharedSortMissingStatm(t *testing.T) {
	s, write := procFixture(t)
	page := float64(os.Getpagesize())
	sample := func(sec int64, fields ProcessFields) Process {
		snap := Snapshot{Time: time.Unix(sec, 0)}
		snap.Host.RAM.Total = Num(100 * page)
		s.readProcesses(&snap, Options{HostFields: fields, VisiblePIDs: map[int]bool{}})
		return snap.Processes[41]
	}
	sample(1000, 0)
	write("statm", "")
	if p := sample(1001, ProcessShared); p.Shared.Valid || p.Resident.Valid || p.RAM.Valid {
		t.Fatalf("SHR sort used stale or mixed memory counters: %+v", p)
	}
	write("stat", procStat("worker", 125, 500, 12, 123))
	if p := sample(1002, ProcessUser|ProcessCommand); p.Shared.Valid || p.Resident != Num(12*page) || p.RAM != Num(12) {
		t.Fatalf("search lost current RSS from stat: %+v", p)
	}
}

func TestGPUFieldsUseCurrentClientsAndParents(t *testing.T) {
	s, write := procFixture(t)
	// All PIDs are in the same refresh window as PID 41.
	add := func(pid, ppid int, cmd string) {
		t.Helper()
		dir := filepath.Join(s.root, fmt.Sprint(pid))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		stat := fmt.Sprintf("%d (app) S %d 3 4 0 1 2 3 4 5 6 10 20 0 0 20 0 1 0 500 40960 8 0 0 0 123\n", pid, ppid)
		for name, data := range map[string]string{"stat": stat, "cmdline": cmd, "statm": "10 8 3\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(46, 41, "ancestor")
	add(51, 41, "previous")
	add(56, 51, "client")
	add(61, 41, "other")
	initial := Snapshot{Time: time.Unix(1000, 0), GPUs: []GPU{{Clients: map[int]Client{51: {}}}}}
	opts := Options{VisiblePIDs: map[int]bool{}, GPUFields: ProcessUser | ProcessCommand, GPUAncestorFields: ProcessUser}
	s.readProcesses(&initial, opts)
	old := initial.Processes[41].User
	s.users[uint32(os.Getuid())] = "changed"
	write("cmdline", "changed root")
	add(46, 41, "changed ancestor")
	add(51, 41, "changed previous")
	add(56, 46, "changed client")
	add(61, 41, "changed other")
	next := Snapshot{Time: time.Unix(1001, 0), GPUs: []GPU{
		{Clients: map[int]Client{56: {}, 999: {}}},
		{Clients: map[int]Client{56: {}}},
	}}
	s.readProcesses(&next, opts)
	if len(next.Processes) != 5 {
		t.Fatal("missing PID or phantom GPU-only process")
	}
	for _, tc := range []struct {
		pid       int
		user, cmd string
	}{
		{41, "changed", "python script"}, {46, "changed", "ancestor"},
		{51, old, "previous"}, {56, "changed", "changed client"}, {61, old, "other"},
	} {
		if p := next.Processes[tc.pid]; p.User != tc.user || p.Command != tc.cmd {
			t.Fatalf("PID %d: got %q %q, want %q %q", tc.pid, p.User, p.Command, tc.user, tc.cmd)
		}
	}
	// A search alone matches GPU clients only. Parents are included later by the UI.
	s.users[uint32(os.Getuid())] = "searched"
	opts.GPUAncestorFields = 0
	next.Time = time.Unix(1002, 0)
	s.readProcesses(&next, opts)
	if next.Processes[56].User != "searched" || next.Processes[46].User != "changed" {
		t.Fatal("client-only search read parent metadata")
	}
	opts.GPUFields, opts.GPUAncestorFields = ProcessCommand, ProcessCommand
	next.Time = time.Unix(1003, 0)
	s.readProcesses(&next, opts)
	if next.Processes[46].Command != "changed ancestor" || next.Processes[41].Command != "changed root" || next.Processes[46].User != "changed" {
		t.Fatal("command sort should refresh only command lines on the path to the root")
	}
}
