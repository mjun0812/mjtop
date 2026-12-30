package monitor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLogicalCPUDeltas(t *testing.T) {
	var s Sampler
	sample := func(stat string) Host {
		var h Host
		s.readCPUs([]byte(stat), &h)
		return h
	}
	first := sample("cpu 50 5 10 120 5 0 0 0\ncpu0 0 0 0 0 0 0 0 0\ncpu2 50 5 10 120 5 0 0 0\nintr 0")
	if len(first.Cores) != 2 || first.Cores[0].Usage.Valid || first.Cores[1].Usage.Valid {
		t.Fatal(first)
	}
	// 100 ticks on each CPU. CPU 2 has 20 user, 10 nice, 10 system, and 60 idle.
	next := sample("cpu 70 15 15 260 25 2 2 1 20 10\ncpu0 0 0 0 90 10 0 0 0\ncpu2 70 15 15 170 15 2 2 1 20 10\nintr 0")
	if next.CPU != Num(20) || next.Cores[0].Usage != Num(0) || next.Cores[1] != (Core{ID: 2, Usage: Num(40), Nice: 10, System: 10}) {
		t.Fatal(next)
	}
	only := sample("cpu2 170 15 15 170 15 2 2 1")
	if len(only.Cores) != 1 || only.Cores[0].Usage != Num(100) {
		t.Fatal(only)
	}
	back := sample("cpu0 150 0 0 90 10 0 0 0\ncpu2 170 15 15 170 15 2 2 1")
	if back.Cores[0].Usage.Valid || back.Cores[1].Usage.Valid {
		t.Fatal(back)
	}
}

func TestReusedCoreBuffers(t *testing.T) {
	s, _ := procFixture(t)
	sample := func(data string, reuse []Core) []Core {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.root, "stat"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return s.Sample(Options{Reuse: Buffers{Cores: reuse}}).Host.Cores
	}
	first := sample("cpu0 1 0 0 0 0 0 0 0\ncpu2 1 0 0 0 0 0 0 0", nil)
	second := sample("cpu0 2 0 0 3 0 0 0 0\ncpu2 1 0 0 4 0 0 0 0", nil)
	third := sample("cpu2 5 0 0 4 0 0 0 0", first)
	if len(third) != 1 || &first[0] != &third[0] || third[0].ID != 2 || third[0].Usage != Num(100) {
		t.Fatal("retired buffer was not reused correctly", third)
	}
	if len(second) != 2 || second[0].Usage != Num(25) || second[1].Usage != Num(0) {
		t.Fatal("active snapshot changed", second)
	}
}

func TestCoreSensors(t *testing.T) {
	root := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("cpu0/topology/physical_package_id", "0")
	write("cpu7/topology/physical_package_id", "0")
	write("cpu0/cpufreq/scaling_cur_freq", "600000")
	write("cpu7/cpufreq/scaling_cur_freq", "4375250")
	for i, name := range []string{"nvme", "amdgpu", "enp12s0"} {
		dir := []string{"hwmon0/", "hwmon1/", "hwmon2/"}[i]
		write(dir+"name", name)
		write(dir+"temp1_label", "edge")
		write(dir+"temp1_input", "95000")
	}
	if path := findTctl(root, root); path != "" {
		t.Fatalf("not a CPU sensor: %s", path)
	}
	write("hwmon3/name", "k10temp")
	write("hwmon3/temp1_label", "Tccd1")
	write("hwmon3/temp1_input", "41500")
	if path := findTctl(root, root); path != "" {
		t.Fatal("CCD mislabelled as shared temperature")
	}
	write("hwmon3/temp1_label", "Tctl")
	read := func() Host {
		s := Sampler{cpuDir: root, tctlPath: findTctl(root, root)}
		h := Host{Cores: []Core{{ID: 0}, {ID: 7}}}
		s.readCoreDetails(&h, CoreDetails{Frequency: true, Temperature: true})
		return h
	}
	h := read()
	if h.Tctl != Num(41.5) || h.Cores[0].MHz != Num(600) || h.Cores[1].MHz != Num(4375.25) {
		t.Fatal(h)
	}
	write("cpu7/topology/physical_package_id", "1")
	if read().Tctl.Valid {
		t.Fatal("single sensor across two packages")
	}
	write("hwmon4/name", "k10temp")
	write("hwmon4/temp1_label", "Tctl")
	write("hwmon4/temp1_input", "50500")
	for _, dir := range []string{"hwmon3/", "hwmon4/"} {
		write(dir+"device/local_cpulist", "48-63,176-191")
		write(dir+"device/numa_node", "3")
	}
	h = read()
	if h.Tctl.Valid || h.Cores[1].MHz != Num(4375.25) {
		t.Fatal("ambiguous sensors must not affect MHz", h)
	}
	write("cpu7/topology/physical_package_id", "0")
	if read().Tctl.Valid {
		t.Fatal("multiple Tctl sensors")
	}
}

func TestSharedFrequencyPolicy(t *testing.T) {
	s := Sampler{cpuDir: t.TempDir(), statLimit: statCacheLimit()}
	defer s.closeFrequencies()
	path := filepath.Join(s.cpuDir, "policy0")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cpu0", "cpu7", "cpu9"} {
		dir := filepath.Join(s.cpuDir, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, "cpufreq")); err != nil {
			t.Fatal(err)
		}
	}
	read := func(id int, khz string) Host {
		t.Helper()
		if err := os.WriteFile(filepath.Join(path, "scaling_cur_freq"), []byte(khz+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		h := Host{Cores: []Core{{ID: id}, {ID: 9}}}
		s.readCoreDetails(&h, CoreDetails{Frequency: true})
		if s.frequencies[0].id != id || s.frequencies[1].owner != 0 || s.frequencies[1].fd != -1 || h.Cores[0].MHz != h.Cores[1].MHz {
			t.Fatal("shared policy sampled twice or bound to a stale CPU", s.frequencies, h)
		}
		return h
	}
	first := read(0, "4300000")
	next := read(0, "600000")
	swapped := read(7, "2375000")
	if first.Cores[0].MHz != Num(4300) || next.Cores[0].MHz != Num(600) || swapped.Cores[0].MHz != Num(2375) {
		t.Fatal(first, next, swapped)
	}
	s.readCoreDetails(&Host{}, CoreDetails{Temperature: true})
	if len(s.frequencies) != 0 {
		t.Fatal("unused frequency files retained")
	}
}
