package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkReadHost256(b *testing.B) {
	s := Sampler{root: b.TempDir()}
	for name, data := range map[string]string{
		"stat":    cpuStat256() + "intr 0" + strings.Repeat(" 0", 16384) + "\n",
		"meminfo": "MemTotal:  134217728 kB\nMemAvailable: 8388608 kB\nSwapTotal: 4096 kB\nSwapFree: 2048 kB\n",
		"uptime":  "125000.0 512345.0\n",
		"loadavg": "4.0 3.2 2.7 3/3200 4444\n",
	} {
		if err := os.WriteFile(filepath.Join(s.root, name), []byte(data), 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	var snap Snapshot
	for b.Loop() {
		s.readHost(&snap)
		if len(snap.Host.Cores) != 256 {
			b.Fatal("incomplete CPU sample")
		}
	}
}

func BenchmarkCoreDetails32(b *testing.B) {
	s := Sampler{cpuDir: b.TempDir(), statLimit: statCacheLimit()}
	b.Cleanup(s.closeFrequencies)
	h := Host{Cores: make([]Core, 32)}
	for i := range h.Cores {
		h.Cores[i].ID = i
		dir := filepath.Join(s.cpuDir, fmt.Sprintf("cpu%d/cpufreq", i))
		if err := os.MkdirAll(dir, 0700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "scaling_cur_freq"), []byte("4600000\n"), 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		s.readCoreDetails(&h, CoreDetails{Frequency: true, Temperature: true})
		if h.Cores[31].MHz != Num(4600) {
			b.Fatal("missing frequency")
		}
	}
}
