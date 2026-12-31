package monitor

import (
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func near(m Metric, want float64) bool { return m.Valid && math.Abs(m.Value-want) < 1e-6 }

func TestAppleGPURates(t *testing.T) {
	clock := newStateClock([]string{"OFF", "P1", "P2", "P3"}, []uint32{0, 400e6, 800e6, 1200e6})
	prev := []channel{{ticks: []int64{1000, 500, 700, 200}}}
	for _, tc := range []struct {
		name      string
		ticks     []int64
		valid     bool
		util, mhz float64
	}{
		// Of 100 ticks, 60 are off, 10 at 400 MHz and 30 at 1200 MHz.
		{"busy", []int64{1060, 510, 700, 230}, true, 40, 1000},
		{"off", []int64{1100, 500, 700, 200}, true, 0, 0},
		{"no time passed", prev[0].ticks, false, 0, 0},
	} {
		var g GPU
		g.addRates([]channel{{ticks: tc.ticks}}, prev, clock, 1)
		if g.Power.Valid {
			t.Errorf("%s: %v W without an energy counter", tc.name, g.Power)
		}
		if !tc.valid {
			if g.Util.Valid || g.Details.GraphicsMHz.Valid {
				t.Errorf("%s: got %v%% at %v MHz, want no values", tc.name, g.Util, g.Details.GraphicsMHz)
			}
			continue
		}
		if !near(g.Util, tc.util) || !near(g.Details.GraphicsMHz, tc.mhz) {
			t.Errorf("%s: got %v%% at %v MHz, want %v%% at %v MHz", tc.name, g.Util, g.Details.GraphicsMHz, tc.util, tc.mhz)
		}
	}
	var first GPU
	first.addRates(prev, nil, clock, 1)
	if first.Util.Valid || first.Details.GraphicsMHz.Valid {
		t.Errorf("rates without an earlier sample: %+v", first)
	}
}

func TestAppleGPUPower(t *testing.T) {
	// Each die of an Ultra has its own counter.
	prev := []channel{{nanojoules: 7_000_000_000}, {nanojoules: 1_000_000_000}}
	cur := []channel{{nanojoules: 12_000_000_000}, {nanojoules: 2_000_000_000}}
	var g, first GPU
	g.addRates(cur, prev, stateClock{}, 2)
	if !near(g.Power, 3) {
		t.Errorf("6 J in 2 s gives %v W, want 3", g.Power)
	}
	first.addRates(cur, nil, stateClock{}, 2)
	if first.Power.Valid {
		t.Errorf("power without an earlier sample: %v", first.Power)
	}
}

func TestAppleStateClocks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		states []string
		table  []uint32
		ticks  []int64
	}{
		{"clocks in Hz", []string{"IDLE", "V0P1", "V1P0"}, []uint32{600e6, 1800e6}, []int64{50, 25, 25}},
		{"clocks in kHz", []string{"IDLE", "V0P1", "V1P0"}, []uint32{600e3, 1800e3}, []int64{50, 25, 25}},
		{"two idle states", []string{"DOWN", "IDLE", "V0P1", "V1P0"}, []uint32{600e6, 1800e6}, []int64{20, 30, 25, 25}},
	} {
		if util, mhz := newStateClock(tc.states, tc.table).since(tc.ticks, make([]int64, len(tc.ticks))); !near(util, 50) || !near(mhz, 1200) {
			t.Errorf("%s: got %v%% at %v MHz, want 50%% at 1200 MHz", tc.name, util, mhz)
		}
	}
	if util, mhz := newStateClock([]string{"IDLE", "V0P1"}, nil).since([]int64{50, 50}, []int64{0, 0}); !near(util, 50) || mhz.Valid {
		t.Errorf("without a clock table: got %v%% at %v MHz, want 50%% at an unknown clock", util, mhz)
	}
}

func TestAppleCoreClocks(t *testing.T) {
	core := func(name string) legend { return legend{name, []string{"IDLE", "V0P0"}} }
	efficiency, performance := []uint32{1000e6}, []uint32{3000e6}
	got := coreClocks([]legend{core("ECPU0"), core("ECPU1"), core("PCPU0")}, 3, efficiency, performance)
	if len(got) != 3 {
		t.Fatalf("clocks for %d CPUs, want 3", len(got))
	}
	for i, want := range []float64{1000, 1000, 3000} {
		if _, mhz := got[i].since([]int64{0, 10}, []int64{0, 0}); !near(mhz, want) {
			t.Errorf("CPU %d runs at %v MHz, want %v", i, mhz, want)
		}
	}
	for name, cores := range map[string][]legend{
		"a third kind of core": {core("MCPU0"), core("PCPU0")},
		"two dies":             {core("DIE_0_ECPU_CPU0"), core("DIE_1_ECPU_CPU0")},
		"another order":        {core("PCPU0"), core("ECPU0")},
		"a missing CPU":        {core("ECPU0")},
	} {
		if clocks := coreClocks(cores, 2, efficiency, performance); clocks != nil {
			t.Errorf("%s: guessed which CPU each channel belongs to", name)
		}
	}
}

func TestAppleGPUShares(t *testing.T) {
	const ms = 1_000_000
	clients := []client{
		{id: 1, pid: 10, nanoseconds: 1300 * ms},
		{id: 2, pid: 10, nanoseconds: 700 * ms},
		{id: 3, pid: 20, nanoseconds: 100 * ms}, // Opened after the previous sample.
		{id: 4, pid: 30, nanoseconds: 50 * ms},  // Closed a queue that had used more.
	}
	got := make(map[int]Client)
	gpuShares(got, clients, map[uint64]int64{1: 900 * ms, 2: 500 * ms, 4: 800 * ms}, 2)
	if len(got) != 3 || !near(got[10].SM, 30) || !near(got[20].SM, 5) || !near(got[30].SM, 0) {
		t.Errorf("got %+v, want 30%%, 5%% and 0%% for PIDs 10, 20 and 30", got)
	}
	first := make(map[int]Client)
	gpuShares(first, clients, nil, 2)
	if len(first) != 3 || first[10].SM.Valid || first[20].SM.Valid || first[30].SM.Valid {
		t.Errorf("shares without an earlier sample: %+v", first)
	}
}

func TestAppleGPUTemperature(t *testing.T) {
	for _, tc := range []struct {
		name     string
		smc, hid []float64
		want     Metric
	}{
		{"hottest SMC sensor", []float64{0, 48.5, 61.25, 151, -3}, []float64{90}, Num(61.25)},
		{"HID when no SMC sensor works", []float64{0, 10, 0}, []float64{30, 48.5, 52.5}, Num(52.5)},
		{"HID while the GPU is off", nil, []float64{30, 30}, Metric{}},
		{"no sensors", nil, nil, Metric{}},
	} {
		if got := gpuTemp(tc.smc, tc.hid); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAppleCommandLine(t *testing.T) {
	for _, tc := range []struct {
		name             string
		count            byte
		path, rest, want string
	}{
		{"arguments", 3, "/opt/bin/python3", "python3\x00train 学習.py\x00--batch=8\x00HOME=/Users/me\x00", "python3 train 学習.py --batch=8"},
		{"control characters", 2, "/bin/sh", "sh\x00a\tb\nc\x1b[2J\x00", "sh a b c [2J"},
		{"title written over the arguments", 3, "/bin/srv", "srv: idle\x00\x00\x00HOME=/\x00", "srv: idle"},
		{"empty first argument", 3, "/bin/cat", "\x00left\x00right\x00HOME=/\x00", " left right"},
		{"no arguments", 0, "/usr/libexec/helper", "HOME=/\x00", "/usr/libexec/helper"},
	} {
		padding := strings.Repeat("\x00", 8-len(tc.path)%8)
		if got := commandLine([]byte(string(rune(tc.count))+"\x00\x00\x00"+tc.path+padding+tc.rest), ""); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := commandLine([]byte("\x01\x00\x00\x00overwritten"), ""); got != "overwritten" {
		t.Errorf("a record that the process wrote over: %q", got)
	}
}

// spin keeps this process on a CPU.
func spin(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); {
	}
}

func TestAppleProcessList(t *testing.T) {
	// One entry cannot hold both launchd and this test process.
	s := AppleSampler{procBuf: make([]byte, unix.SizeofKinfoProc)}
	list, err := s.processList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 2 {
		t.Fatalf("got %d processes after growing the buffer", len(list))
	}

	// Leave room for new processes and check that unused slots stay out of the list.
	buf := make([]byte, 2*len(s.procBuf))
	s.procBuf = buf
	list, err = s.processList()
	if err != nil {
		t.Fatal(err)
	}
	if &s.procBuf[0] != &buf[0] {
		t.Fatal("replaced a buffer with room to spare")
	}
	if slots := len(buf) / unix.SizeofKinfoProc; len(list) < 2 || len(list) >= slots {
		t.Fatalf("got %d processes in a buffer for %d", len(list), slots)
	}
}

func TestAppleLiveProcesses(t *testing.T) {
	s := New()
	defer s.Close()
	s.Sample(Options{})
	spin(200 * time.Millisecond)
	snap := s.Sample(Options{})
	if snap.HostProcessError != "" {
		t.Fatal(snap.HostProcessError)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	p := snap.Processes[os.Getpid()]
	if p.PID != os.Getpid() || p.PPID != os.Getppid() || p.User != me.Username || p.Command != strings.Join(os.Args, " ") {
		t.Errorf("own process: %+v", p)
	}
	if !p.CPU.Valid || p.CPU.Value < 10 || p.CPU.Value > 100*float64(runtime.NumCPU()) || !p.CPUTime.Valid || p.CPUTime.Value < .1 || !p.Age.Valid || p.Age.Value < .2 || p.Age.Value > 600 ||
		p.Resident.Value < 1<<20 || p.RAM.Value <= 0 || p.RAM.Value > 100 {
		t.Errorf("own process: %+v", p)
	}
	// launchd belongs to root.
	launchd := snap.Processes[1]
	if launchd.User != "root" || launchd.Command != "/sbin/launchd" || !launchd.CPU.Valid || launchd.CPUTime.Value <= 0 || launchd.Resident.Value < 1<<20 {
		t.Errorf("PID 1: %+v", launchd)
	}
	if _, ok := snap.Processes[0]; ok {
		t.Error("listed the kernel, which is its own parent")
	}
}

func TestAppleProcessCountersAcrossTabs(t *testing.T) {
	s := New()
	defer s.Close()
	pid := os.Getpid()
	f, err := os.CreateTemp(t.TempDir(), "io")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	written := s.Sample(Options{View: IOView}).IO[pid].Out
	before := s.Sample(Options{})
	spin(50 * time.Millisecond)
	if _, err := f.Write(make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	disk := s.Sample(Options{View: IOView})
	after := s.Sample(Options{})
	if disk.IO[pid].Out <= written || before.IO != nil || after.IO != nil {
		t.Fatalf("expected writes only on the I/O tab, written bytes: %d → %d", written, disk.IO[pid].Out)
	}
	p := disk.Processes[pid]
	if !p.CPU.Valid || p.CPU.Value <= 0 || !p.Resident.Valid || p.Resident.Value < 1<<20 {
		t.Fatalf("missing process counters on the I/O tab: %+v", p)
	}
	if !after.Processes[pid].CPU.Valid || p.CPUTime.Value < before.Processes[pid].CPUTime.Value+0.01 ||
		p.CPUTime.Value > after.Processes[pid].CPUTime.Value {
		t.Fatalf("CPU time across tabs: %v, %v, %v", before.Processes[pid].CPUTime, p.CPUTime, after.Processes[pid].CPUTime)
	}
}

func TestAppleLiveHost(t *testing.T) {
	s := New()
	defer s.Close()
	first := s.Sample(Options{})
	spin(100 * time.Millisecond)
	snap := s.Sample(Options{})
	ram, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		t.Fatal(err)
	}
	version, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		t.Fatal(err)
	}
	h := snap.Host
	percent := func(m Metric) bool { return m.Valid && m.Value >= 0 && m.Value <= 100 }
	if len(h.Cores) != runtime.NumCPU() || !percent(h.CPU) || h.CPU.Value == 0 || first.Host.CPU.Valid {
		t.Errorf("%d CPUs at %v after %v, want %d CPUs", len(h.Cores), h.CPU, first.Host.CPU, runtime.NumCPU())
	}
	for i, core := range h.Cores {
		if core.ID != i || !percent(core.Usage) {
			t.Errorf("CPU %d: %+v", i, core)
		}
	}
	if h.RAM.Total != Num(float64(ram)) || h.RAM.Used.Value < 1<<28 || h.RAM.Used.Value > float64(ram) || !h.Swap.Used.Valid || !h.Swap.Total.Valid {
		t.Errorf("RAM %+v, swap %+v, want %d bytes of RAM", h.RAM, h.Swap, ram)
	}
	if !h.Load[0].Valid || !h.Load[1].Valid || !h.Load[2].Valid || h.Load[0].Value <= 0 || h.Uptime.Value < 1 {
		t.Errorf("load %v, uptime %v", h.Load, h.Uptime)
	}
	if n := len(snap.Processes); h.Tasks < n/2 || h.Tasks > 2*n || h.Threads < h.Tasks {
		t.Errorf("%d tasks and %d more threads for %d processes", h.Tasks, h.Threads, n)
	}
	if snap.User == "" || snap.Hostname == "" || snap.Driver != "macOS "+version {
		t.Errorf("header: %q %q %q", snap.User, snap.Hostname, snap.Driver)
	}
}

func TestAppleMissingCPUs(t *testing.T) {
	s := New()
	defer s.Close()
	s.prevCPUs = make([]cpuTimes, 1) // Only the total, without any CPU.
	var snap Snapshot
	s.readHost(&snap)
	if len(snap.Host.Cores) != runtime.NumCPU() || snap.Host.CPU.Valid {
		t.Errorf("%d CPUs at %v after a sample without any", len(snap.Host.Cores), snap.Host.CPU)
	}
	spin(100 * time.Millisecond)
	if s.readHost(&snap); !snap.Host.CPU.Valid {
		t.Error("CPU usage did not come back")
	}
	for range 2 { // The second call has earlier counters to compare with.
		s.readCoreClocks(nil, true)
	}
}

func TestAppleLiveGPU(t *testing.T) {
	s := New()
	defer s.Close()
	details := Options{CoreDetails: CoreDetails{Frequency: true}}
	first := s.Sample(details)
	// Cycle the scratch buffers through both reports before checking their deltas.
	for range 3 {
		s.Sample(details)
	}
	spin(100 * time.Millisecond)
	snap := s.Sample(details)
	accelerators, err := exec.Command("ioreg", "-rc", "AGXAccelerator", "-d1").Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(accelerators) == 0 {
		if s.gpu.Name != "" {
			t.Errorf("found %q, but the system has no Apple GPU", s.gpu.Name)
		}
		t.Skip("no Apple GPU")
	}
	if len(snap.GPUs) != 1 || snap.GPUError != "" {
		t.Fatalf("%d GPUs, error %q", len(snap.GPUs), snap.GPUError)
	}
	g := snap.GPUs[0]
	if !strings.HasPrefix(g.Name, "Apple") || g.Cores < 1 || !g.Util.Valid || g.Util.Value < 0 || g.Util.Value > 100 ||
		!g.Details.GraphicsMHz.Valid || g.Details.GraphicsMHz.Value > 5000 || !g.Power.Valid || g.Power.Value < 0 || g.Power.Value > 500 ||
		g.Memory.Total != snap.Host.RAM.Total || g.Memory.Used.Value < 1<<20 || g.Memory.Used.Value > g.Memory.Total.Value {
		t.Errorf("GPU: %+v", g)
	}
	if old := first.GPUs[0]; old.Util.Valid || old.Power.Valid || !old.Memory.Used.Valid {
		t.Errorf("first sample: %+v", old)
	}
	for pid, c := range g.Clients {
		if !c.SM.Valid || c.SM.Value < 0 || !c.Memory.Valid {
			t.Errorf("GPU client %d: %+v", pid, c)
		}
	}
	// The desktop has used the GPU since the Mac started.
	if times := slices.Collect(maps.Values(s.prevClients)); len(times) == 0 || slices.Max(times) == 0 {
		t.Errorf("GPU time of every client: %v", times)
	}
	// Larger chips have more than one cluster of performance cores, or a third kind of core.
	if !regexp.MustCompile(`^Apple M[1-5]$`).MatchString(g.Name) {
		return
	}
	for i, core := range snap.Host.Cores {
		if !core.MHz.Valid || core.MHz.Value > 6000 || first.Host.Cores[i].MHz.Valid {
			t.Errorf("CPU %d runs at %v MHz after %v", i, core.MHz, first.Host.Cores[i].MHz)
		}
	}
}

// inSandbox runs the test again in a process under the rule. It returns true in that process.
func inSandbox(t *testing.T, rule string) bool {
	if os.Getenv("MJTOP_TEST_SANDBOX") != "" {
		return true
	}
	cmd := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)"+rule, os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "MJTOP_TEST_SANDBOX=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return false
}

func TestAppleWithoutGPUMemory(t *testing.T) {
	if !inSandbox(t, `(deny iokit-get-properties (iokit-property "PerformanceStatistics"))`) {
		return
	}
	s := New()
	defer s.Close()
	if s.gpu.Name == "" {
		t.Skip("no Apple GPU")
	}
	if m := s.Sample(Options{}).GPUs[0].Memory; m.Used.Valid || !m.Total.Valid {
		t.Errorf("GPU memory without its statistics: %+v", m)
	}
}

// Without any properties there is no GPU and no IOReport channel, as in a virtual machine.
func TestAppleWithoutGPU(t *testing.T) {
	if !inSandbox(t, "(deny iokit-get-properties)") {
		return
	}
	s := New()
	defer s.Close()
	s.Sample(Options{})
	spin(100 * time.Millisecond)
	snap := s.Sample(Options{})
	if len(snap.GPUs) != 0 || snap.GPUError == "" || len(snap.Processes) == 0 || !snap.Host.CPU.Valid {
		t.Errorf("%d GPUs, error %q, %d processes, CPU %v", len(snap.GPUs), snap.GPUError, len(snap.Processes), snap.Host.CPU)
	}
}

func TestAppleLiveProcessChanges(t *testing.T) {
	// The first record exceeds the initial command buffer. Both programs
	// are called sh, so only their arguments differ after exec.
	cmd := exec.Command("/bin/sh", "-c", "read x; exec /bin/sh -c 'read y; exit' second", strings.Repeat("a", 32<<10))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	s := New()
	defer s.Close()
	pid := cmd.Process.Pid
	options := Options{VisiblePIDs: map[int]bool{pid: true}}
	// The child takes a moment to start each program.
	waitFor := func(command string) Process {
		t.Helper()
		var p Process
		for range 500 {
			if p = s.Sample(options).Processes[pid]; p.Command == command {
				return p
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("got %.100q (%d bytes), want %.100q (%d bytes)", p.Command, len(p.Command), command, len(command))
		return p
	}
	first := waitFor(strings.Join(cmd.Args, " "))
	io.WriteString(stdin, "\n")
	if second := waitFor("/bin/sh -c read y; exit second"); second.Start != first.Start {
		t.Errorf("start time changed from %d to %d", first.Start, second.Start)
	}
	last := s.Sample(options)
	io.WriteString(stdin, "\n")
	cmd.Wait()
	// The UI hands back the maps of an old snapshot.
	options.Reuse = Buffers{Processes: last.Processes, Cores: last.Host.Cores}
	if p, ok := s.Sample(options).Processes[pid]; ok {
		t.Errorf("still listed after it exited: %+v", p)
	}
}

func TestAppleGPUCommands(t *testing.T) {
	s := New()
	defer s.Close()
	pid := os.Getpid()
	snap := Snapshot{Time: time.Now(), GPUs: []GPU{{Clients: map[int]Client{pid: {}}}}}
	s.readProcesses(&snap, Options{}, 1)
	parent := snap.Processes[pid].PPID
	for _, tc := range []struct {
		options    Options
		wantParent bool
	}{
		{Options{GPUFields: ProcessCommand}, false},
		{Options{GPUFields: ProcessCommand, VisiblePIDs: map[int]bool{parent: true}}, true},
		{Options{GPUFields: ProcessCommand, GPUAncestorFields: ProcessCommand}, true},
		{Options{HostFields: ProcessCommand}, true},
		{Options{Force: true}, true},
	} {
		s.procs[pid].command, s.procs[parent].command = "old", "old"
		s.readProcesses(&snap, tc.options, 1)
		if snap.Processes[pid].Command != strings.Join(os.Args, " ") || (snap.Processes[parent].Command != "old") != tc.wantParent {
			t.Errorf("wrong command refresh for %+v", tc.options)
		}
	}
}

func BenchmarkAppleSample(b *testing.B) {
	s := New()
	defer s.Close()
	options := Options{CoreDetails: CoreDetails{Frequency: true}}
	for b.Loop() {
		snap := s.Sample(options)
		options.Reuse = snap.Buffers()
	}
}
