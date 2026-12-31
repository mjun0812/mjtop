// Package monitor samples processes, CPUs and GPUs, on Linux with NVIDIA GPUs and on
// Macs with Apple Silicon. Each snapshot owns its maps and slices.
package monitor

import (
	"bytes"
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
	Cores                                         int // Only known for an Apple GPU.
	Name, Bus, Persistence, Mode                  string
	Util, FanRPM, Temp, PState, Power, Limit, ECC Metric
	Memory                                        Memory
	Clients                                       map[int]Client
}

// GPUDetails holds the extra measurements available with the ioctl collector.
// An Apple GPU only has GraphicsMHz.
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
	ID           int // Logical CPU number, starting at zero.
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
	IO                        map[int]Transfer
	Interfaces                map[string]Interface
	ProcessRate               Rates
	GPUError, GPUProcessError string
	HostProcessError          string
}

type Sampler struct {
	*gpuSource
	root, username, hostname string
	cpuDir, tctlPath         string
	users                    userNames
	hz                       float64
	hostBuf                  bytes.Buffer
	netBuf                   []byte
	pids                     []int
	procMount                procMount
	resume                   pidCursor
	forks, threads           uint64
	lastPID                  int
	prevCPU                  []cpuHistory
	cpuScan                  uint64
	frequencies              []frequencySource
	prevTime                 time.Time
	prevTicks                map[int]*procTicks
	statLimit                int
	scan                     uint64
}

type CoreDetails struct {
	Frequency, Temperature bool
}

// Buffers may be reused only once the UI has replaced the entire snapshot.
type Buffers struct {
	Processes  map[int]Process
	Cores      []Core
	GPUs       []GPU
	IO         map[int]Transfer
	Interfaces map[string]Interface
}

func (s *Snapshot) Buffers() Buffers {
	return Buffers{Processes: s.Processes, Cores: s.Host.Cores, GPUs: s.GPUs, IO: s.IO, Interfaces: s.Interfaces}
}

func (b Buffers) prepareGPUs(n int) []GPU {
	if len(b.GPUs) != n {
		b.GPUs = make([]GPU, n)
	}
	for i := range b.GPUs {
		clients := b.GPUs[i].Clients
		if clients == nil {
			clients = make(map[int]Client)
		}
		clear(clients)
		// Failed reads must not leave metrics from the previous use.
		b.GPUs[i] = GPU{Clients: clients}
	}
	return b.GPUs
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
	View                  HostView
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
	if options.View == NetworkView {
		snap.Interfaces = readInterfaces(options.Reuse.Interfaces, &s.netBuf)
	} else {
		s.netBuf = nil
	}
	return snap
}

func (s *Sampler) Close() {
	s.closeFrequencies()
	s.closeProcFiles()
	if s.gpuSource != nil {
		s.gpuSource.Close()
	}
}
