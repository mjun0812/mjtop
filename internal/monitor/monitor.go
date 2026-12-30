// Package monitor samples Linux and NVIDIA GPUs. Each snapshot owns its maps and slices.
package monitor

import (
	"bytes"
	"os"
	"os/user"
	"time"
)

// Metric's zero value means unavailable. Memory is in bytes, time in seconds.
type Metric struct {
	Value float64
	Valid bool
}

func Num(v float64) Metric { return Metric{Value: v, Valid: true} }

type Memory struct{ Used, Total Metric }

func (m Memory) Percent() Metric {
	if !m.Used.Valid || !m.Total.Valid || m.Total.Value == 0 {
		return Metric{}
	}
	return Num(100 * m.Used.Value / m.Total.Value)
}

type GPU struct {
	Details                                       GPUDetails
	Index                                         int
	Name, Bus, Persistence, Mode                  string
	Util, FanRPM, Temp, PState, Power, Limit, ECC Metric
	Memory                                        Memory
	Clients                                       map[int]Client
}

// GPUDetails holds the extra measurements available with the ioctl collector.
// Clocks are in MHz. TX and RX are decimal MB/s from the GPU's perspective.
type GPUDetails struct {
	GraphicsMHz, MemoryMHz, VideoMHz Metric
	LinkGen, LinkWidth, TX, RX       Metric
	FB, Encoder, Decoder             Metric
}

type Client struct{ Memory, SM, Bandwidth Metric }

func utilization(v uint32) Metric {
	if v > 100 {
		return Metric{}
	}
	return Num(float64(v))
}

type Core struct {
	ID           int // Linux logical CPU number, starting at zero.
	Usage, MHz   Metric
	Nice, System float64 // Shares of the sampling interval, in percent.
}

type Host struct {
	CPU, Uptime                   Metric
	Cores                         []Core
	Tctl                          Metric // Shared CPU control temperature, not a per-core measurement.
	RAM, Swap                     Memory
	Load                          [3]Metric
	Tasks, Threads, KernelThreads int
	Running                       Metric
}

type Process struct {
	PID, PPID            int
	Start                uint64
	User, Command, State string
	Priority, Nice       int
	KernelThread         bool
	ProcessDetails
	CPU, RAM, Age, CPUTime    Metric
	Virtual, Resident, Shared Metric
}

type ProcessDetails struct {
	Elevated, ExeDeleted, LibDeleted bool
}

type Snapshot struct {
	Time                      time.Time
	User, Hostname, Driver    string
	Host                      Host
	GPUs                      []GPU
	Processes                 map[int]Process
	GPUError, GPUProcessError string
	HostProcessError          string
}

type Sampler struct {
	*gpuSource
	root, username, hostname string
	cpuDir, tctlPath         string
	users                    map[uint32]string
	hz                       float64
	hostBuf                  bytes.Buffer
	pids                     []int
	prevCPU                  []cpuHistory
	cpuScan                  uint64
	frequencies              []frequencySource
	prevTime                 time.Time
	prevTicks                map[int]*procTicks
	statLimit                int
	scan                     uint64
}

func New() *Sampler {
	host, _ := os.Hostname()
	s := &Sampler{
		root: "/proc", hostname: host, users: make(map[uint32]string),
		gpuSource: &gpuSource{},
		hz:        clockTicks(),
		cpuDir:    "/sys/devices/system/cpu",
		statLimit: statCacheLimit(),
	}
	s.tctlPath = findTctl("/sys/class/hwmon", s.cpuDir)
	if u, err := user.Current(); err == nil {
		s.username = u.Username
	}
	s.gpuSource.init()
	return s
}

type CoreDetails struct {
	Frequency, Temperature bool
}

// Buffers may be reused only once the UI has replaced the entire snapshot.
type Buffers struct {
	Processes map[int]Process
	Cores     []Core
}

// ProcessFields selects extra offscreen reads needed to filter or sort a table.
type ProcessFields uint8

const (
	ProcessUser ProcessFields = 1 << iota
	ProcessCommand
	ProcessShared
	allProcessFields = ProcessUser | ProcessCommand | ProcessShared
)

type Options struct {
	PCIeThroughput        bool
	Force                 bool
	CoreDetails           CoreDetails
	VisiblePIDs           map[int]bool
	HostFields, GPUFields ProcessFields
	GPUAncestorFields     ProcessFields // Sort keys for ancestors in the GPU tree.
	Reuse                 Buffers
}

func (s *Sampler) Sample(options Options) Snapshot {
	snap := Snapshot{Time: time.Now(), User: s.username, Hostname: s.hostname, Processes: options.Reuse.Processes}
	snap.Host.Cores = options.Reuse.Cores
	if options.Force {
		s.closeFrequencies()
		clear(s.users)
		for _, t := range s.prevTicks {
			if t.procMetadata != nil {
				t.nextCheck = 0
			}
		}
	}
	if s.gpuSource != nil {
		s.readGPUs(&snap, options)
	}
	s.readHost(&snap)
	s.readCoreDetails(&snap.Host, options.CoreDetails)
	s.readProcesses(&snap, options)
	return snap
}

func (s *Sampler) Close() {
	s.closeFrequencies()
	s.closeProcFiles()
	if s.gpuSource != nil {
		s.gpuSource.Close()
	}
}
