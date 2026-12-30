package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func cpuStat256() string {
	return cpuStat(256)
}

func cpuStat(count int) string {
	var stat strings.Builder
	stat.WriteString("cpu  1000 500 111 10000 0 123 234 0 0 0\n")
	for n := range count {
		fmt.Fprintf(&stat, "cpu%d 150000 100 8838 19121252 1123 0 12 0 0 0\n", n)
	}
	return stat.String()
}

func BenchmarkCPUStat256(b *testing.B) {
	var s Sampler
	stat := []byte(cpuStat256())
	b.ReportAllocs()
	var h Host
	s.readCPUs(stat, &h)
	for b.Loop() {
		s.readCPUs(stat, &h)
	}
}

// Use real files so the cost of opening each per-PID file is included even
// without Linux procfs. The larger case has 2,750 kernel threads.
func BenchmarkProcessSample(b *testing.B) {
	for _, tc := range []struct{ tasks, users, shown, cores int }{
		{560, 240, 36, 32}, {3250, 500, 12, 256},
	} {
		b.Run(strconv.Itoa(tc.tasks), func(b *testing.B) {
			benchmarkProcessSample(b, tc.tasks, tc.users, tc.shown, tc.cores, Options{})
		})
	}
}

func BenchmarkProcessMetadata(b *testing.B) {
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"Default", Options{}},
		// The former search/sort strategy, with the same parser and buffers.
		{"AllFields", Options{HostFields: allProcessFields}},
		{"HostSearch", Options{HostFields: ProcessUser | ProcessCommand}},
		{"HostUser", Options{HostFields: ProcessUser}},
		{"HostSHR", Options{HostFields: ProcessShared}},
		{"GPUSearch", Options{GPUFields: ProcessUser | ProcessCommand}},
		{"GPUUser", Options{GPUFields: ProcessUser}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			benchmarkProcessSample(b, 3250, 500, 12, 256, tc.opts)
		})
	}
}

func benchmarkProcessSample(b *testing.B, tasks, users, shown, cores int, opts Options) {
	s := Sampler{root: b.TempDir(), users: make(map[uint32]string), hz: 100, statLimit: statCacheLimit()}
	b.Cleanup(s.closeProcFiles)
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(s.root, name), []byte(data), 0600); err != nil {
			b.Fatal(err)
		}
	}
	write("stat", cpuStat(cores))
	write("uptime", "125000.0 512345.0\n")
	write("loadavg", "4.0 3.2 2.7 3/3200 4444\n")
	write("meminfo", "MemTotal:  134217728 kB\nMemAvailable: 8388608 kB\nSwapTotal: 4096 kB\nSwapFree: 2048 kB\n")
	visible := make(map[int]bool)
	for i := range tasks {
		pid := 10000 + i
		dir := strconv.Itoa(pid)
		if err := os.Mkdir(filepath.Join(s.root, dir), 0700); err != nil {
			b.Fatal(err)
		}
		comm, flags, size := "kworker/1:0", 2097152, 0
		if i < users {
			comm, flags, size = "python3", 4194304, 123456789
			write(dir+"/statm", "120024 11365 5160 1 0 12004 0\n")
			write(dir+"/cmdline", "/opt/train/bin/python3\x00train.py\x00--config\x00./data/benchmark/example.yaml\x00--batch\x004096\x00")
			if i < shown {
				visible[pid] = true
				write(dir+"/status", "CapPrm:\t0000000000000000\n")
				write(dir+"/maps", "1000-2000 r-xp 0000 00:01 3 /lib/language.so\n")
				if err := os.Symlink("/usr/bin/python3", filepath.Join(s.root, dir, "exe")); err != nil {
					b.Fatal(err)
				}
			}
		}
		write(dir+"/stat", fmt.Sprintf("%d (%s) S 1 3 4 0 1 %d 100 0 5 6 234 111 0 0 20 0 1 0 %d %d 8 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n",
			pid, comm, flags, 1723+i, size))
	}
	// Include offscreen clients and one PID shared by both GPUs.
	gpus := []GPU{
		{Clients: map[int]Client{10002: {}, 10100: {}, 10101: {}}},
		{Clients: map[int]Client{10101: {}, 10102: {}}},
	}
	opts.VisiblePIDs = visible
	now := time.Unix(1000, 0)
	var previous, spare Buffers
	sample := func() Snapshot {
		snap := Snapshot{Time: now, Processes: spare.Processes, GPUs: gpus}
		snap.Host.Cores = spare.Cores
		s.readHost(&snap)
		s.readProcesses(&snap, opts)
		previous, spare = Buffers{Processes: snap.Processes, Cores: snap.Host.Cores}, previous
		now = now.Add(time.Second)
		return snap
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if snap := sample(); len(snap.Processes) != tasks || len(snap.Host.Cores) != cores {
		b.Fatal("incomplete sample")
	}
	sample() // Both display buffers are populated.
	runtime.GC()
	runtime.ReadMemStats(&after)
	b.ReportAllocs()
	var start, end syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &start)
	for b.Loop() {
		sample()
	}
	syscall.Getrusage(syscall.RUSAGE_SELF, &end)
	cpu := end.Utime.Nano() + end.Stime.Nano() - start.Utime.Nano() - start.Stime.Nano()
	b.ReportMetric(float64(cpu)/float64(b.N), "cpu-ns/op")
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)), "live-B")
}

func BenchmarkParseStat(b *testing.B) {
	stat := []byte("123 (kworker/23:1) S 2 0 0 0 -1 2097216 0 0 0 0 1 43203 0 0 20 0 1 0 15579 0 0 18446744073709551615 0 0 0 0 0 0 0 2147483647 0 0 0 0 0 17 23 0 0 0 0 0 0 0 0 0 0 0 0 0\n")
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := parseStat(stat); !ok {
			b.Fatal("invalid stat record")
		}
	}
}
