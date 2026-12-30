package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func procFixture(t *testing.T) (*Sampler, func(string, string)) {
	t.Helper()
	s := &Sampler{root: t.TempDir(), hz: 100, users: make(map[uint32]string), statLimit: statCacheLimit()}
	t.Cleanup(s.Close)
	dir := filepath.Join(s.root, "41")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("stat", procStat("worker", 100, 500, 8, 123))
	write("statm", "10 8 3 1 1 0 0\n")
	write("cmdline", "python\x00script\x00")
	return s, write
}

func procStat(comm string, ticks, start, rss, stack int) string {
	return fmt.Sprintf("41 (%s) S 1 3 4 0 1 2 3 4 5 6 %d 20 0 0 20 0 1 0 %d 40960 %d 0 0 0 %d\n", comm, ticks, start, rss, stack)
}

func TestOffscreenProcessRefresh(t *testing.T) {
	s, write := procFixture(t)
	page := float64(os.Getpagesize())
	sample := func(sec int64, visible bool) Process {
		snap := Snapshot{Time: time.Unix(sec, 0)}
		snap.Host.RAM.Total = Num(100 * page)
		s.readProcesses(&snap, Options{VisiblePIDs: map[int]bool{41: visible}})
		return snap.Processes[41]
	}
	first := sample(1000, false)
	write("cmdline", "python\x00updated\x00")
	write("stat", procStat("worker", 130, 500, 12, 123))
	p := sample(1001, false)
	if p.CPU != Num(30) || p.CPUTime != Num(1.5) || p.Resident != Num(12*page) || p.RAM != Num(12) || p.Command != "python script" {
		t.Fatalf("offscreen deltas: %+v", p)
	}
	write("statm", "20 12 6 1 1 0 0\n")
	if p = sample(1002, true); p.Command != "python updated" || p.Shared != Num(6*page) {
		t.Fatalf("visible: %+v", p)
	}
	write("cmdline", "new\x00argv\x00")
	if p = sample(1007, false); p.Command != "new argv" {
		t.Fatalf("stale after five seconds: %+v", p)
	}
	write("cmdline", "exec1\x00")
	write("stat", procStat("worker", 135, 500, 12, 456))
	if p = sample(1008, false); p.Command != "exec1" || p.CPU != Num(5) {
		t.Fatalf("exec with same comm: %+v", p)
	}
	write("cmdline", "exec2\x00")
	write("stat", procStat("next", 140, 500, 12, 456))
	if p = sample(1010, false); p.Command != "exec2" || p.CPU != Num(2.5) {
		t.Fatalf("changed comm: %+v", p)
	}
	write("cmdline", "other\x00")
	write("stat", procStat("next", 151, 600, 12, 456))
	if p = sample(1011, false); p.Command != "other" || p.CPU.Valid || first.Command != "python script" {
		t.Fatalf("PID reuse: %+v, first %+v", p, first)
	}
}

func TestForceProcessMetadata(t *testing.T) {
	s, write := procFixture(t)
	visible := map[int]bool{41: true}
	if err := os.Symlink("/bin/worker", filepath.Join(s.root, "41/exe")); err != nil {
		t.Fatal(err)
	}
	first := s.Sample(Options{VisiblePIDs: visible})
	write("cmdline", "changed\x00")
	s.users[uint32(os.Getuid())] = "stale user"
	if err := os.Remove(filepath.Join(s.root, "41/exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/worker (deleted)", filepath.Join(s.root, "41/exe")); err != nil {
		t.Fatal(err)
	}
	p := s.Sample(Options{VisiblePIDs: visible, Force: true}).Processes[41]
	if !p.ExeDeleted || p.User != first.Processes[41].User || p.Command != "changed" {
		t.Fatalf("forced visible PID: %+v", p)
	}
	write("cmdline", "hidden\x00")
	if p = s.Sample(Options{VisiblePIDs: map[int]bool{}, Force: true}).Processes[41]; p.Command != "hidden" {
		t.Fatalf("forced hidden PID: %+v", p)
	}
	write("cmdline", "match\x00")
	if p = s.Sample(Options{VisiblePIDs: map[int]bool{}, HostFields: ProcessUser | ProcessCommand}).Processes[41]; p.Command != "match" {
		t.Fatalf("active filter: %+v", p)
	}
}

func TestRetiredProcessMapAndStatFiles(t *testing.T) {
	s, write := procFixture(t)
	var live, spare map[int]Process
	sample := func(sec int64) {
		snap := Snapshot{Time: time.Unix(sec, 0), Processes: spare}
		s.readProcesses(&snap, Options{VisiblePIDs: map[int]bool{}})
		live, spare = snap.Processes, live
	}
	sample(1000)
	if s.prevTicks[41].fd < 0 {
		t.Fatal("stat file was not retained")
	}
	// Simulate a procfs descriptor which no longer yields data, while the
	// path already points at a new task with the same PID.
	write("stat", "")
	write("replacement", procStat("replacement", 200, 800, 3, 150))
	if err := os.Rename(s.root+"/41/replacement", s.root+"/41/stat"); err != nil {
		t.Fatal(err)
	}
	sample(1001)
	if live[41].Start != 800 || live[41].CPU.Valid || spare[41].Start != 500 {
		t.Fatal("stale stat or mutation of a live snapshot")
	}
	fd := s.prevTicks[41].fd
	if err := os.RemoveAll(s.root + "/41"); err != nil {
		t.Fatal(err)
	}
	sample(1002)
	if len(live) != 0 || len(spare) != 1 || len(s.prevTicks) != 0 {
		t.Fatal("retired process was retained")
	}
	var info syscall.Stat_t
	if err := syscall.Fstat(fd, &info); err != syscall.EBADF {
		t.Fatalf("stat file retained after PID exited: %v", err)
	}
	sample(1003)
	if len(live) != 0 {
		t.Fatal("stale PID returned in an older buffer")
	}
}

func TestStatFileBudget(t *testing.T) {
	s, write := procFixture(t)
	s.statLimit = 0
	s.Sample(Options{})
	write("stat", procStat("worker", 200, 500, 8, 123))
	if p := s.Sample(Options{}).Processes[41]; p.CPUTime != Num(2.2) || s.prevTicks[41].fd != -1 {
		t.Fatalf("uncached read: %+v", p)
	}
	s.statLimit = statCacheLimit()
	s.Sample(Options{})
	fd := s.prevTicks[41].fd
	s.closeProcFiles()
	var info syscall.Stat_t
	if fd < 0 || syscall.Fstat(fd, &info) != syscall.EBADF {
		t.Fatalf("sampler shutdown retained stat file %d", fd)
	}
}

func TestCommandDescriptorLifetime(t *testing.T) {
	s, write := procFixture(t)
	visible := map[int]bool{41: true}
	sample := func() Process {
		return s.Sample(Options{VisiblePIDs: visible}).Processes[41]
	}
	sample()
	if s.prevTicks[41].cmdFD != -1 {
		t.Fatal("first sample consumed the stat descriptor budget")
	}
	long := strings.Repeat("x", 32768)
	write("cmdline", "worker\x00"+long+"\x00")
	if sample().Command != "worker "+long {
		t.Fatal("truncated long command")
	}
	fd := s.prevTicks[41].cmdFD
	write("cmdline", "changed\x00")
	if p := sample(); fd < 0 || s.prevTicks[41].cmdFD != fd || p.Command != "changed" {
		t.Fatal("failed to reread cmdline from the start")
	}
	visible[41] = false
	sample()
	var info syscall.Stat_t
	if s.prevTicks[41].cmdFD != -1 || syscall.Fstat(fd, &info) != syscall.EBADF {
		t.Fatal("offscreen process held a cmdline descriptor")
	}
	visible[41] = true
	s.statLimit = 0
	write("cmdline", "uncached")
	if p := sample(); p.Command != "uncached" || s.prevTicks[41].cmdFD != -1 {
		t.Fatal("edits or descriptor limit ignored")
	}
	s.statLimit = statCacheLimit()
	sample()
	fd = s.prevTicks[41].cmdFD
	write("stat", procStat("worker", 1, 800, 8, 100))
	write("cmdline", "replacement")
	if p := sample(); p.Command != "replacement" || p.CPU.Valid || fd < 0 || syscall.Fstat(fd, &info) != syscall.EBADF {
		t.Fatal("command handle survived PID reuse")
	}
}

func TestProcessIDsEveryScan(t *testing.T) {
	s := Sampler{root: t.TempDir()}
	// Enough entries for several ReadDirent batches, with gaps in the PIDs.
	want := make(map[int]bool)
	for i := range 600 {
		id := 10000 + 17*i
		if err := os.Mkdir(fmt.Sprintf("%s/%d", s.root, id), 0700); err != nil {
			t.Fatal(err)
		}
		want[id] = true
	}
	for _, name := range []string{"self", "thread-self", "9abc", "stat"} {
		if err := os.Mkdir(filepath.Join(s.root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		ids, err := s.processIDs()
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) != len(want) {
			t.Fatalf("scanned %d PIDs, want %d", len(ids), len(want))
		}
		seen := make(map[int]bool)
		for _, pid := range ids {
			if !want[pid] || seen[pid] {
				t.Fatalf("unexpected or duplicate PID %d", pid)
			}
			seen[pid] = true
		}
	}
	check()
	if err := os.Rename(s.root+"/10000", s.root+"/33"); err != nil {
		t.Fatal(err)
	}
	delete(want, 10000)
	want[33] = true
	check()
}

func TestKernelThreadMetadata(t *testing.T) {
	s, write := procFixture(t)
	sample := func(sec int64) Process {
		snap := Snapshot{Time: time.Unix(sec, 0)}
		s.readProcesses(&snap, Options{VisiblePIDs: map[int]bool{}})
		return snap.Processes[41]
	}
	first := sample(1000)
	if first.User == "" || first.Command != "python script" {
		t.Fatal(first)
	}
	stat := func(name string, ticks int) {
		write("stat", fmt.Sprintf("41 (%s) I 2 3 4 0 1 2097152 3 4 5 6 %d 0 0 0 0 -20 1 0 600 0 0\n", name, ticks))
	}
	stat("worker", 10)
	p := sample(1001)
	if !p.KernelThread || p.Command != "[worker]" || p.CPU.Valid || p.User != first.User ||
		p.Shared != Num(0) || p.Resident != Num(0) || s.prevTicks[41].procMetadata != nil {
		t.Fatalf("PID reused by a kernel thread: %+v", p)
	}
	stat("worker ) #2\n", 35)
	if p = sample(1002); p.Command != "[worker ) #2 ]" || p.CPU != Num(25) || p.Nice != -20 || p.CPUTime != Num(.35) {
		t.Fatalf("kernel thread changed: %+v", p)
	}
	if p = s.Sample(Options{Force: true}).Processes[41]; !p.KernelThread || p.User != first.User {
		t.Fatalf("manual refresh: %+v", p)
	}
	write("stat", procStat("worker", 120, 700, 8, 123))
	if p = sample(1004); p.Command != first.Command || p.Shared != first.Shared || p.KernelThread || p.CPU.Valid {
		t.Fatalf("PID reused by a user process: %+v", p)
	}
}
