package monitor

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProcUint(t *testing.T) {
	for _, tc := range []struct {
		text string
		want uint64
		ok   bool
	}{
		{"0", 0, true}, {"019", 19, true}, {"9999999999999999999", 9999999999999999999, true},
		{"18446744073709551615", math.MaxUint64, true}, {"18446744073709551616", 0, false},
		{"", 0, false}, {"-1", 0, false}, {"1a", 0, false},
	} {
		got, ok := procUint([]byte(tc.text))
		if ok != tc.ok || ok && got != tc.want {
			t.Errorf("procUint(%q) = %d, %t", tc.text, got, ok)
		}
	}
}

func TestProcSamples(t *testing.T) {
	s := Sampler{root: t.TempDir(), hz: 100, users: make(map[uint32]string)}
	if err := os.Mkdir(filepath.Join(s.root, "41"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("meminfo", "MemTotal:  1024 kB\nMemAvailable: 768 kB\nSwapTotal: 20 kB\nSwapFree: 10 kB\n")
	write("stat", "cpu 100 0 20 800 80 0 0 0 100 0\ncpu0 1 2\nintr 100\nprocs_running 7\nprocs_blocked 0\n")
	write("uptime", "101.0 35.5\n")
	write("loadavg", "0.11 0.02 0.00 1/70 44\n")
	stat := func(cpu, start string) {
		write("41/stat", "41 (worker ) #1) R 2 3 4 0 1 2 3 4 5 6 "+cpu+" 20 42 50 15 -5 2 0 "+start+" 40960 7\n")
	}
	stat("100", "500")
	write("41/statm", "10 8 3 1 1 0 0\n")
	write("41/cmdline", "cat\x00data\nfile\x1b\x00")
	sample := func(sec int64) Snapshot {
		snap := Snapshot{Time: time.Unix(sec, 0), GPUs: []GPU{{Clients: map[int]Client{41: {}, 42: {}}}}}
		s.readHost(&snap)
		s.readProcesses(&snap, Options{})
		return snap
	}
	a := sample(1)
	if a.Host.Tasks != 1 || a.Host.Threads != 1 || a.Host.KernelThreads != 0 || a.Host.Running != Num(1) {
		t.Fatalf("multithreaded task on one CPU: %+v", a.Host)
	}
	p := a.Processes[41]
	if a.Host.CPU.Valid || p.CPU.Valid || p.PPID != 2 || p.Age != Num(96) || p.Command != "cat data file " ||
		p.RAM != Num(100*8*float64(os.Getpagesize())/(1024*1024)) || len(a.Processes) != 1 {
		t.Fatalf("first: %+v", a)
	}
	if p.CPUTime != Num(1.2) || p.Priority != 15 || p.Nice != -5 || p.State != "R" ||
		p.Virtual != Num(40960) || p.Resident != Num(8*float64(os.Getpagesize())) || p.Shared != Num(3*float64(os.Getpagesize())) {
		t.Fatalf("host process: %+v", p)
	}
	if a.Host.RAM.Percent() != Num(25) || a.Host.Swap.Percent() != Num(50) || a.Host.Load != [3]Metric{Num(.11), Num(.02), Num(0)} {
		t.Fatal(a.Host)
	}
	write("stat", "cpu 120 0 25 850 105 0 0 0 120 0")
	stat("350", "500")
	write("41/statm", "10 8 0 1 1 0 0\n")
	b := sample(3)
	if b.Host.Running.Valid {
		t.Fatal("missing procs_running should be unavailable")
	}
	if b.Host.CPU != Num(25) || b.Processes[41].CPU != Num(125) || b.Processes[41].Shared != Num(0) {
		t.Fatalf("deltas: %+v", b)
	}
	stat("1", "700")
	if err := os.Remove(filepath.Join(s.root, "41/cmdline")); err != nil {
		t.Fatal(err)
	}
	write("41/statm", "")
	c := sample(4)
	if c.Processes[41].CPU.Valid || c.Processes[41].Command != "[worker ) #1]" ||
		c.Processes[41].Shared.Valid || c.Processes[41].Resident.Valid || c.Processes[41].RAM.Valid {
		t.Fatal(c.Processes[41])
	}
}

func TestHostProcessesWithoutGPU(t *testing.T) {
	s := Sampler{root: t.TempDir(), hz: 100, users: make(map[uint32]string)}
	for _, pid := range []string{"11", "12", "13"} {
		if err := os.Mkdir(filepath.Join(s.root, pid), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	long := strings.Repeat("x", 8192)
	write("11/stat", "11 (python) S 1 3 4 0 1 2 3 4 5 6 20 30 0 0 20 0 6 0 12 81920 8")
	write("11/statm", "20 12 6 0 0 0 0")
	write("11/cmdline", "python\x00"+long+"\x00")
	write("12/stat", "12 (kworker) I 2 3 4 0 1 2097152 3 4 5 6 0 0 0 0 0 -20 1 0 13 0 0")
	// PID 13 disappeared between enumeration and the stat read.
	a := Snapshot{Time: time.Unix(1, 0)}
	s.readProcesses(&a, Options{})
	if a.Host.Tasks != 1 || a.Host.Threads != 5 || a.Host.KernelThreads != 1 {
		t.Fatalf("task counts with kernel and vanished PIDs: %+v", a.Host)
	}
	p, k := a.Processes[11], a.Processes[12]
	if len(a.Processes) != 2 || p.Command != "python "+long || p.CPUTime != Num(.5) || p.KernelThread || !k.KernelThread ||
		k.Command != "[kworker]" || k.State != "I" || k.Shared != Num(0) || k.Resident != Num(0) {
		t.Fatalf("unexpected host sample, rows=%d command length=%d kernel=%+v", len(a.Processes), len(p.Command), k)
	}
	write("11/cmdline", "changed\x00")
	write("11/stat", "11 (python) S 1 3 4 0 1 2 3 4 5 6 20 30 0 0 20 0 1 0 12 81920 8")
	b := Snapshot{Time: time.Unix(2, 0)}
	s.readProcesses(&b, Options{})
	if b.Host.Tasks != 1 || b.Host.Threads != 0 || b.Host.KernelThreads != 1 {
		t.Fatalf("updated thread counts: %+v", b.Host)
	}
	if b.Processes[11].Command != "changed" || b.Processes[11].CPU != Num(0) || a.Processes[11].Command != "python "+long {
		t.Fatal("sample buffer reused across live values")
	}
}

func TestMemoryMissingAndZero(t *testing.T) {
	ram, swap := parseMemory([]byte("MemTotal: 123 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n"))
	if ram.Used.Valid || ram.Percent().Valid || swap.Used != Num(0) || swap.Percent().Valid {
		t.Fatal(ram, swap)
	}
}

func TestGPUBufferReuse(t *testing.T) {
	var spare Buffers
	old := Snapshot{GPUs: spare.prepareGPUs(2)}
	old.GPUs[0].Clients[17] = Client{Memory: Num(1024)}
	old.GPUs[1].Details.TX = Num(20)
	current := Snapshot{GPUs: spare.prepareGPUs(2)}
	current.GPUs[0].Clients[17] = Client{Memory: Num(2048)}
	next := old.Buffers().prepareGPUs(2)
	if len(next[0].Clients) != 0 || next[1].Details.TX.Valid {
		t.Fatal("stale GPU client or throughput", next)
	}
	next[0].Clients[17] = Client{}
	if current.GPUs[0].Clients[17].Memory != Num(2048) {
		t.Fatal("live snapshot modified by a later sample")
	}
}

func TestUtilization(t *testing.T) {
	if utilization(0) != Num(0) || utilization(100) != Num(100) || utilization(101).Valid || utilization(math.MaxUint32).Valid {
		t.Fatal("GPU utilization must distinguish 0–100% from missing data")
	}
}

func TestLiveLinux(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("needs procfs")
	}
	s := New()
	defer s.Close()
	a := s.Sample(Options{CoreDetails: CoreDetails{Frequency: true, Temperature: true}})
	p := a.Processes[os.Getpid()]
	if !a.Host.RAM.Total.Valid || p.PID != os.Getpid() || !p.CPUTime.Valid || !p.Shared.Valid || p.State == "" {
		t.Fatalf("missing host sample for %d", os.Getpid())
	}
	t.Logf("processes=%d self=%+v GPUs=%d error=%s %s %s", len(a.Processes), p, len(a.GPUs), a.GPUError, a.GPUProcessError, a.HostProcessError)
}

func TestVisibleProcessDetails(t *testing.T) {
	s := Sampler{root: t.TempDir(), hz: 100, users: make(map[uint32]string)}
	dir := filepath.Join(s.root, "24")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/bin/app", filepath.Join(dir, "exe")); err != nil {
		t.Fatal(err)
	}
	write("status", "Name:\tapp\nCapPrm:\t0000000020000000\n")
	write("maps", "1000-2000 rw-p 0000 00:01 3 /lib/not-executable (deleted)\n2000-3000 r-xp 0000 00:01 4 /memfd:jit (deleted)\n")
	var buf bytes.Buffer
	p := Process{Age: Num(30)}
	p.readDetails(dir, 1000, &buf)
	if !p.Elevated || p.ExeDeleted || p.LibDeleted {
		t.Fatal(p.ProcessDetails)
	}
	write("maps", "1000-2000 r-xp 0000 00:01 3 /lib/lib example.so (deleted)\n")
	sample := func(sec int64, start string, visible bool) Process {
		t.Helper()
		write("stat", "24 (app) S 1 3 4 0 1 2 3 4 5 6 20 30 0 0 20 0 1 0 "+start+" 81920 8")
		snap := Snapshot{Time: time.Unix(sec, 0), Host: Host{Uptime: Num(30)}}
		s.readProcesses(&snap, Options{VisiblePIDs: map[int]bool{24: visible}})
		return snap.Processes[24]
	}
	if sample(100, "12", false).LibDeleted || !sample(101, "12", true).LibDeleted {
		t.Fatal("visible mapping")
	}
	write("maps", "")
	if !sample(102, "12", true).LibDeleted || sample(106, "12", true).LibDeleted {
		t.Fatal("flag refresh")
	}
	write("maps", "1000-2000 r-xp 0000 00:01 3 /lib/lib.so (deleted)\n")
	if !sample(107, "13", true).LibDeleted {
		t.Fatal("PID reuse")
	}
	if err := os.Remove(filepath.Join(dir, "exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/app (deleted)", filepath.Join(dir, "exe")); err != nil {
		t.Fatal(err)
	}
	p = Process{Age: Num(30)}
	p.readDetails(dir, 0, &buf)
	if p.Elevated || !p.ExeDeleted || p.LibDeleted {
		t.Fatal(p.ProcessDetails)
	}
}
