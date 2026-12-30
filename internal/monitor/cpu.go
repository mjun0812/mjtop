package monitor

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type cpuTimes struct{ user, nice, system, idle uint64 }

type cpuHistory struct {
	times cpuTimes
	seen  uint64
}

func (s *Sampler) readCPUs(stat []byte, h *Host) {
	s.cpuScan++
	h.Cores = h.Cores[:0]
	for line := range bytes.SplitSeq(stat, []byte{'\n'}) {
		if field, ok := bytes.CutPrefix(line, []byte("procs_running ")); ok {
			if n, ok := procUint(field); ok {
				// Like htop, count at most one running task per online CPU.
				h.Running = Num(float64(min(n, uint64(len(h.Cores)))))
			}
			break
		}
		if !bytes.HasPrefix(line, []byte("cpu")) {
			continue
		}
		var fields [9][]byte
		firstFields(line, fields[:])
		id := -1 // aggregate CPU
		if len(fields[0]) > 3 {
			var err error
			id, err = strconv.Atoi(string(fields[0][3:]))
			if err != nil || id < 0 {
				continue
			}
		}
		var core Core
		if times, ok := parseCPU(fields[1:]); ok {
			// Slot zero holds the aggregate. A gap in samples invalidates
			// only the CPU that went offline, even when the IDs are sparse.
			slot := id + 1
			if slot >= len(s.prevCPU) {
				s.prevCPU = slices.Grow(s.prevCPU, slot+1-len(s.prevCPU))[:slot+1]
			}
			prev := &s.prevCPU[slot]
			if prev.seen != 0 && prev.seen+1 == s.cpuScan {
				core = times.delta(prev.times)
			}
			*prev = cpuHistory{times, s.cpuScan}
		}
		if id == -1 {
			h.CPU = core.Usage
			continue
		}
		core.ID = id
		h.Cores = append(h.Cores, core)
	}
}

func parseCPU(fields [][]byte) (cpuTimes, bool) {
	// guest and guest_nice are already included in user and nice.
	var ticks [8]uint64
	for i := range ticks {
		v, ok := procUint(fields[i])
		if !ok {
			return cpuTimes{}, false
		}
		ticks[i] = v
	}
	return cpuTimes{
		user: ticks[0], nice: ticks[1],
		system: ticks[2] + ticks[5] + ticks[6] + ticks[7],
		idle:   ticks[3] + ticks[4],
	}, true
}

func (t cpuTimes) delta(prev cpuTimes) Core {
	if t.user < prev.user || t.nice < prev.nice || t.system < prev.system || t.idle < prev.idle {
		return Core{}
	}
	user, nice, system := t.user-prev.user, t.nice-prev.nice, t.system-prev.system
	busy := user + nice + system
	total := float64(busy + (t.idle - prev.idle))
	if total == 0 {
		return Core{}
	}
	return Core{
		Usage:  Num(100 * float64(busy) / total),
		Nice:   100 * float64(nice) / total,
		System: 100 * float64(system) / total,
	}
}

func findTctl(hwmon, cpuDir string) string {
	// PCI locality and hwmon numbering do not reliably identify a CPU socket.
	devices, _ := filepath.Glob(hwmon + "/hwmon*")
	var sensor string
	for _, dir := range devices {
		if readText(dir+"/name") != "k10temp" {
			continue
		}
		if sensor != "" || readText(dir+"/temp1_label") != "Tctl" {
			return ""
		}
		sensor = dir + "/temp1_input"
	}
	if sensor == "" {
		return ""
	}
	cpus, _ := filepath.Glob(cpuDir + "/cpu[0-9]*")
	if len(cpus) == 0 {
		return ""
	}
	socket := -1
	for _, cpu := range cpus {
		id, err := strconv.Atoi(readText(cpu + "/topology/physical_package_id"))
		if err != nil || id < 0 || socket != -1 && socket != id {
			return ""
		}
		socket = id
	}
	return sensor
}

func readText(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

type frequencySource struct {
	id, owner, fd int
	dir           string
}

func (s *Sampler) readCoreDetails(h *Host, want CoreDetails) {
	if want.Temperature && s.tctlPath != "" {
		h.Tctl = decimal(string(bytes.TrimSpace(readProcFile(&s.hostBuf, s.tctlPath))))
		h.Tctl.Value /= 1000
	}
	if !want.Frequency {
		s.closeFrequencies()
		return
	}
	if !slices.EqualFunc(s.frequencies, h.Cores, func(f frequencySource, c Core) bool { return f.id == c.ID }) {
		s.bindFrequencies(h.Cores)
	}
	var buf [64]byte
	for i := range s.frequencies {
		f := &s.frequencies[i]
		if f.owner != i {
			h.Cores[i].MHz = h.Cores[f.owner].MHz
			continue
		}
		data := readCached(&f.fd, f.dir, "/scaling_cur_freq", buf[:], s.statLimit)
		if khz, ok := procUint(bytes.TrimSpace(data)); ok {
			h.Cores[i].MHz = Num(float64(khz) / 1000)
		} else {
			h.Cores[i].MHz = Metric{}
		}
	}
}

func (s *Sampler) bindFrequencies(cores []Core) {
	s.closeFrequencies()
	s.frequencies = make([]frequencySource, len(cores))
	// CPU directories sharing a cpufreq policy point at the same sysfs file.
	type fileID struct{ dev, ino uint64 }
	owners := make(map[fileID]int, len(cores))
	for i, core := range cores {
		dir := s.cpuDir + "/cpu" + strconv.Itoa(core.ID) + "/cpufreq"
		s.frequencies[i] = frequencySource{id: core.ID, owner: i, fd: -1, dir: dir}
		var info syscall.Stat_t
		if syscall.Stat(dir+"/scaling_cur_freq", &info) != nil {
			continue
		}
		key := fileID{uint64(info.Dev), info.Ino}
		if owner, ok := owners[key]; ok {
			s.frequencies[i].owner = owner
		} else {
			owners[key] = i
		}
	}
}

func (s *Sampler) closeFrequencies() {
	for _, f := range s.frequencies {
		if f.fd >= 0 {
			syscall.Close(f.fd)
		}
	}
	s.frequencies = nil
}
