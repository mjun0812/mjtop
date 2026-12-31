package monitor

// #cgo LDFLAGS: -framework CoreFoundation -framework IOKit -lIOReport
// #include <libproc.h>
// #include "apple_darwin_arm64.h"
import "C"

import (
	"encoding/binary"
	"os"
	"os/user"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// AppleSampler monitors a Mac with Apple Silicon. None of its sources need root.
type AppleSampler struct {
	c                           *C.apple_t
	username, hostname, version string
	ram                         float64
	gpu                         GPU // Only the name and core count. The name is empty without a GPU.
	gpuClock                    stateClock
	coreClocks                  []stateClock
	prevGPU, prevCores          []channel
	prevClients                 map[uint64]int64
	prevCPUs                    []cpuTimes
	users                       userNames
	procs                       map[int]*appleProcess
	scan                        uint64
	prevTime                    time.Time

	// Scratch space for the next read. Snapshots and previous counters own their data.
	procBuf, commandBuf      []byte
	usageBuf                 []C.usage_t
	netBuf                   []byte
	spareChannels            []channel
	channelBuf               [C.MAX_CHANNELS]C.channel_t
	clientBuf                [C.MAX_CLIENTS]C.client_t
	cpuBuf                   [C.MAX_CPUS]C.cpu_t
	smcTemps, hidTemps, fans [C.MAX_SENSORS]float64
}

func New() *AppleSampler {
	host, _ := os.Hostname()
	version, _ := unix.Sysctl("kern.osproductversion")
	ram, _ := unix.SysctlUint64("hw.memsize")
	s := &AppleSampler{
		c:          C.apple_open(),
		hostname:   strings.TrimSuffix(host, ".local"),
		version:    "macOS " + version,
		ram:        float64(ram),
		users:      make(userNames),
		procs:      make(map[int]*appleProcess),
		commandBuf: make([]byte, C.PROC_PIDPATHINFO_MAXSIZE),
	}
	if u, err := user.Current(); err == nil {
		s.username = u.Username
	}
	var chip C.chip_t
	C.apple_chip(s.c, &chip)
	s.gpu = GPU{Name: C.GoString(&chip.gpu[0]), Cores: int(chip.gpu_cores)}
	for _, l := range s.legends(C.GPU_REPORT) {
		if len(l.states) > 0 {
			s.gpuClock = newStateClock(l.states, clocks(&chip.gpu_clocks))
		}
	}
	s.coreClocks = coreClocks(s.legends(C.CORE_REPORT), runtime.NumCPU(), clocks(&chip.efficiency_clocks), clocks(&chip.performance_clocks))
	return s
}

func clocks(table *C.table_t) []uint32 {
	out := make([]uint32, table.count)
	for i := range out {
		out[i] = uint32(table.clock[i])
	}
	return out
}

// A legend names an IOReport channel and its states, in the order of its values.
type legend struct {
	name   string
	states []string
}

func (s *AppleSampler) legends(report C.int32_t) []legend {
	names := make([]C.names_t, C.MAX_CHANNELS)
	channels := s.readChannels(report, &names[0])
	out := make([]legend, len(channels))
	for i, c := range channels {
		out[i].name = C.GoString(&names[i].channel[0])
		for j := range c.ticks {
			out[i].states = append(out[i].states, C.GoString(&names[i].state[j][0]))
		}
	}
	return out
}

// A stateClock holds the clocks in MHz of the states that do work. They follow the idle states.
type stateClock struct {
	idle int
	mhz  []float64
}

func newStateClock(states []string, table []uint32) stateClock {
	var c stateClock
	for _, name := range states {
		if name == "OFF" || name == "IDLE" || name == "DOWN" {
			c.idle++
		}
	}
	for _, clock := range table {
		switch {
		case clock == 0: // The GPU's table has an entry for OFF.
		case clock < 1e8: // CPU tables switched from Hz to kHz with the M4.
			c.mhz = append(c.mhz, float64(clock)/1e3)
		default:
			c.mhz = append(c.mhz, float64(clock)/1e6)
		}
	}
	return c
}

// CPU numbers follow the channel order on chips that list their efficiency cores and then
// their performance cores. The order is unknown on others, such as an Ultra with two dies.
func coreClocks(cores []legend, cpus int, efficiency, performance []uint32) []stateClock {
	if len(cores) != cpus {
		return nil
	}
	out := make([]stateClock, cpus)
	first := 0 // The first performance core.
	for i, core := range cores {
		switch core.name {
		case "ECPU" + strconv.Itoa(i):
			out[i] = newStateClock(core.states, efficiency)
			first++
		case "PCPU" + strconv.Itoa(i-first):
			out[i] = newStateClock(core.states, performance)
		default:
			return nil
		}
	}
	return out
}

func (s *AppleSampler) Sample(options Options) Snapshot {
	// The GPU driver is a part of macOS.
	snap := Snapshot{Time: time.Now(), User: s.username, Hostname: s.hostname, Driver: s.version, Processes: options.Reuse.Processes}
	snap.Host.Cores = options.Reuse.Cores
	if options.Force {
		clear(s.users)
	}
	elapsed := snap.Time.Sub(s.prevTime).Seconds()
	s.readGPU(&snap, elapsed, options.Reuse)
	s.readHost(&snap)
	s.readCoreClocks(snap.Host.Cores, options.CoreDetails.Frequency)
	s.readProcesses(&snap, options, elapsed)
	if options.View == NetworkView {
		snap.Interfaces = readInterfaces(options.Reuse.Interfaces, &s.netBuf)
	} else {
		s.netBuf = nil
	}
	s.prevTime = snap.Time
	return snap
}

func (s *AppleSampler) readGPU(snap *Snapshot, elapsed float64, reuse Buffers) {
	if s.gpu.Name == "" {
		snap.GPUError = "No Apple GPU found"
		return
	}
	snap.GPUs = reuse.prepareGPUs(1)
	g := &snap.GPUs[0]
	g.Name, g.Cores = s.gpu.Name, s.gpu.Cores
	channels := s.readChannels(C.GPU_REPORT, nil)
	g.addRates(channels, s.prevGPU, s.gpuClock, elapsed)
	s.prevGPU, s.spareChannels = channels, s.prevGPU

	smc := C.apple_gpu_temps(s.c, (*C.double)(&s.smcTemps[0]), C.MAX_SENSORS)
	hid := C.apple_hid_gpu_temps(s.c, (*C.double)(&s.hidTemps[0]), C.MAX_SENSORS)
	g.Temp = gpuTemp(s.smcTemps[:smc], s.hidTemps[:hid])
	if n := C.apple_fans(s.c, (*C.double)(&s.fans[0]), C.MAX_SENSORS); n > 0 {
		g.FanRPM = Num(slices.Max(s.fans[:n]))
	}
	g.Memory.Total = Num(s.ram)
	if used := C.apple_gpu_memory(s.c); used >= 0 {
		g.Memory.Used = Num(float64(used))
	}

	n := C.apple_clients(s.c, &s.clientBuf[0], C.MAX_CLIENTS)
	clients := s.clientBuf[:n]
	gpuShares(g.Clients, clients, s.prevClients, elapsed)
	for pid, c := range g.Clients {
		c.Memory = Num(float64(C.apple_graphics_memory(s.c, C.int32_t(pid))))
		g.Clients[pid] = c
	}
	if s.prevClients == nil {
		s.prevClients = make(map[uint64]int64, len(clients))
	}
	clear(s.prevClients)
	for _, c := range clients {
		s.prevClients[uint64(c.id)] = int64(c.nanoseconds)
	}
}

// A channel is an IOReport counter: the time spent in each state, or energy if it has no states.
type channel struct {
	ticks      []int64
	nanojoules int64
}

func (s *AppleSampler) readChannels(report C.int32_t, names *C.names_t) []channel {
	n := int(C.apple_channels(s.c, report, &s.channelBuf[0], names, C.MAX_CHANNELS))
	out := slices.Grow(s.spareChannels[:0], n)[:n]
	for i := range out {
		c := &s.channelBuf[i]
		out[i].ticks = slices.Grow(out[i].ticks[:0], int(c.states))[:c.states]
		out[i].nanojoules = int64(c.nanojoules)
		for j := range out[i].ticks {
			out[i].ticks[j] = int64(c.ticks[j])
		}
	}
	return out
}

func (g *GPU) addRates(cur, prev []channel, clock stateClock, elapsed float64) {
	if len(prev) != len(cur) {
		return
	}
	for i, c := range cur {
		if len(c.ticks) > 0 {
			g.Util, g.Details.GraphicsMHz = clock.since(c.ticks, prev[i].ticks)
			continue
		}
		watts := float64(c.nanojoules-prev[i].nanojoules) / 1e9 / elapsed
		g.Power = Num(g.Power.Value + watts)
	}
}

// since returns the share of time spent on work and the average clock during that time.
func (c stateClock) since(cur, prev []int64) (util, mhz Metric) {
	var total, active, cycles float64
	for i := range cur {
		ticks := float64(cur[i] - prev[i])
		total += ticks
		if i < c.idle {
			continue
		}
		active += ticks
		// The GPU has more states than clocks. It never enters the extra ones.
		if n := i - c.idle; n < len(c.mhz) {
			cycles += ticks * c.mhz[n]
		}
	}
	if total <= 0 {
		return Metric{}, Metric{}
	}
	if active == 0 {
		return Num(0), Num(0)
	}
	return Num(100 * active / total), Metric{Value: cycles / active, Valid: cycles > 0} // The chip may lack a table.
}

// gpuTemp returns the hottest sensor. On an M1, the SMC lists its sensors but they read
// zero. The HID sensors work there, and read exactly 30 while the GPU has no power.
func gpuTemp(smc, hid []float64) Metric {
	hottest := 0.
	for _, t := range smc {
		if t > 10 && t <= 150 {
			hottest = max(hottest, t)
		}
	}
	if hottest == 0 {
		for _, t := range hid {
			if t != 30 {
				hottest = max(hottest, t)
			}
		}
	}
	return Metric{Value: hottest, Valid: hottest > 0}
}

// A process can have several connections to the GPU driver.
type client = C.client_t

func gpuShares(shares map[int]Client, clients []client, prev map[uint64]int64, elapsed float64) {
	for _, c := range clients {
		share := shares[int(c.pid)]
		if prev != nil {
			// A new client starts at zero. Closing a command queue takes
			// its time off the counter, which can then go backwards.
			busy := max(0, int64(c.nanoseconds)-prev[uint64(c.id)])
			share.SM = Num(share.SM.Value + 100*float64(busy)/1e9/elapsed)
		}
		shares[int(c.pid)] = share
	}
}

func (s *AppleSampler) readHost(snap *Snapshot) {
	h := &snap.Host
	n := int(C.apple_cpus(s.c, &s.cpuBuf[0], C.MAX_CPUS))
	var cpus [C.MAX_CPUS + 1]cpuTimes // The last entry in use is the total.
	for i := range n {
		c := &s.cpuBuf[i]
		cpus[i] = cpuTimes{user: uint64(c.user), nice: uint64(c.nice), system: uint64(c.system), idle: uint64(c.idle)}
		cpus[n].user += cpus[i].user
		cpus[n].nice += cpus[i].nice
		cpus[n].system += cpus[i].system
		cpus[n].idle += cpus[i].idle
	}
	prev := s.prevCPUs
	if len(prev) != n+1 {
		prev = cpus[:n+1] // Without any elapsed time, usage stays unavailable.
	}
	h.Cores = h.Cores[:0]
	for i := range n {
		core := cpus[i].delta(prev[i])
		core.ID = i
		h.Cores = append(h.Cores, core)
	}
	h.CPU = cpus[n].delta(prev[n]).Usage
	s.prevCPUs = append(s.prevCPUs[:0], cpus[:n+1]...)

	h.RAM = Memory{Used: Num(float64(C.apple_memory_used(s.c))), Total: Num(s.ram)}
	if swap, err := unix.SysctlRaw("vm.swapusage"); err == nil {
		h.Swap = Memory{Used: Num(float64(binary.LittleEndian.Uint64(swap[16:]))), Total: Num(float64(binary.LittleEndian.Uint64(swap)))}
	}
	if load, err := unix.SysctlRaw("vm.loadavg"); err == nil {
		scale := float64(binary.LittleEndian.Uint64(load[16:]))
		for i := range h.Load {
			h.Load[i] = Num(float64(binary.LittleEndian.Uint32(load[4*i:])) / scale)
		}
	}
	if boot, err := unix.SysctlTimeval("kern.boottime"); err == nil {
		h.Uptime = Num(snap.Time.Sub(time.Unix(boot.Unix())).Seconds())
	}
	counts := C.apple_counts(s.c)
	h.Tasks = int(counts.tasks)
	h.Threads = int(counts.threads - counts.tasks) // Like the Linux count, without each task's first thread.
}

func (s *AppleSampler) readCoreClocks(cores []Core, want bool) {
	if !want || s.coreClocks == nil {
		s.prevCores = nil
		return
	}
	channels := s.readChannels(C.CORE_REPORT, nil)
	if len(channels) == len(s.prevCores) && len(channels) == len(cores) {
		for i, c := range channels {
			_, cores[i].MHz = s.coreClocks[i].since(c.ticks, s.prevCores[i].ticks)
		}
	}
	s.prevCores, s.spareChannels = channels, s.prevCores
}

func (s *AppleSampler) Close() { C.apple_close(s.c) }
