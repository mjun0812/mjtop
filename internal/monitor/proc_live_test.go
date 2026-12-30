package monitor

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// Run on a Linux host to separate procfs cost from parsing and metadata.
// No process names or command lines are reported by this benchmark.
func BenchmarkLiveProcfs(b *testing.B) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		b.Skip("needs Linux procfs")
	}
	s := Sampler{root: "/proc", hz: 100, users: make(map[uint32]string), statLimit: statCacheLimit()}
	b.Cleanup(s.closeProcFiles)
	now := time.Now()
	visible := map[int]bool{os.Getpid(): true}
	var current, spare map[int]Process
	sample := func() {
		snap := Snapshot{Time: now, Processes: spare}
		s.readProcesses(&snap, Options{VisiblePIDs: visible})
		current, spare = snap.Processes, current
		now = now.Add(time.Second)
	}
	sample()
	sample()
	var tasks []*procTicks
	cached := 0
	for _, t := range s.prevTicks {
		tasks = append(tasks, t)
		if t.fd >= 0 {
			cached++
		}
	}
	var buf [4096]byte
	for _, phase := range []string{"List", "Stat", "StatParse", "Processes"} {
		b.Run(phase, func(b *testing.B) {
			b.ReportAllocs()
			var start, end syscall.Rusage
			syscall.Getrusage(syscall.RUSAGE_SELF, &start)
			for b.Loop() {
				switch phase {
				case "List":
					if _, err := s.processIDs(); err != nil {
						b.Fatal(err)
					}
					continue
				case "Processes":
					sample()
					continue
				}
				for _, t := range tasks {
					data := t.readStat(buf[:], s.statLimit)
					if phase == "StatParse" {
						parseStat(data)
					}
				}
			}
			syscall.Getrusage(syscall.RUSAGE_SELF, &end)
			b.ReportMetric(float64(len(tasks)), "PIDs")
			b.ReportMetric(float64(cached), "cached-FDs")
			b.ReportMetric(float64(end.Utime.Nano()-start.Utime.Nano())/float64(b.N), "user-ns/op")
			b.ReportMetric(float64(end.Stime.Nano()-start.Stime.Nano())/float64(b.N), "sys-ns/op")
		})
	}
}

func BenchmarkLiveGPU(b *testing.B) {
	var src gpuSource
	src.init()
	defer src.Close()
	s := Snapshot{Time: time.Now()}
	src.readGPUs(&s, Options{})
	if len(s.GPUs) == 0 {
		b.Skip("no NVIDIA GPU", s.GPUError)
	}
	if !s.GPUs[0].Memory.Total.Valid || s.GPUProcessError != "" {
		b.Fatal("incomplete GPU sample", s.GPUProcessError)
	}
	b.ReportAllocs()
	for b.Loop() {
		s := Snapshot{Time: time.Now()}
		src.readGPUs(&s, Options{})
	}
}
