//go:build amd64

package monitor

import (
	"encoding/binary"
	"math"
	"net"
	"time"
)

func computeMode(c *rmClient, sub uint32) string {
	var mode uint32
	names := [...]string{"Default", "E. Thread", "Prohibited", "E. Process"}
	if query(c, sub, 0x20800131, &mode) != nil || mode >= uint32(len(names)) {
		return ""
	}
	return names[mode]
}

type pciAddress struct {
	domain, bus, slot, function uint32
}

func persistenceMode(pci pciAddress) string {
	const timeout = 100 * time.Millisecond
	conn, err := net.DialTimeout("unix", "/run/nvidia-persistenced/socket", timeout)
	if err != nil {
		return ""
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))
	return readPersistence(conn, pci)
}

func readPersistence(conn net.Conn, pci pciAddress) string {
	// NVIDIA nvpd_rpc.h: ONC RPC v2, program 35006 v1, nvPdGetPersistenceMode.
	// One final XDR record, with AUTH_NONE for both credentials and verifier.
	const xid = 1
	request := [...]uint32{
		0x80000038, xid, 0, 2, 35006, 1, 2, 0, 0, 0, 0,
		pci.domain, pci.bus, pci.slot, pci.function,
	}
	if binary.Write(conn, binary.BigEndian, &request) != nil {
		return ""
	}
	// The daemon omits the mode when the device query fails.
	var header [8]uint32
	if binary.Read(conn, binary.BigEndian, &header) != nil || header != [8]uint32{0x80000020, xid, 1} {
		return ""
	}
	var mode uint32
	if binary.Read(conn, binary.BigEndian, &mode) != nil || mode > 1 {
		return ""
	}
	return [...]string{"Off", "On"}[mode]
}

// ctrl2080clk.h: CLK_PMUMON_CLK_DOMAINS_GET_SAMPLES. With latest-only
// retrieval the newest sample is always copied to slot zero.
type rmClocks struct {
	tail, sequence, head, count, resets, retrieval uint32
	samples                                        [250]struct {
		stamp                         uint64
		graphics, dram, video, active uint32
	}
}

func (g *gpuSource) readClocks(sub uint32, details *GPUDetails) {
	// Start a fresh query: PMUMON sequence IDs belong to individual GPUs.
	g.clocks = rmClocks{retrieval: 1}
	if query(&g.rmClient, sub, 0x20801037, &g.clocks) != nil || g.clocks.count == 0 {
		return
	}
	sample := &g.clocks.samples[0]
	details.GraphicsMHz = clockMHz(sample.graphics)
	details.MemoryMHz = clockMHz(sample.dram)
	details.VideoMHz = clockMHz(sample.video)
}

func clockMHz(kHz uint32) Metric {
	if kHz == math.MaxUint32 {
		return Metric{}
	}
	return Num(float64(kHz) / 1000)
}

func readLink(c *rmClient, sub uint32, details *GPUDetails) {
	// BUS_GET_INFO, PCIE_GPU_LINK_CTRL_STATUS.
	status := rmInfo{index: 7}
	if query(c, sub, 0x20801802, &rmList[rmInfo]{count: 1, data: &status}) != nil {
		return
	}
	if gen := status.value >> 16 & 15; gen != 0 {
		details.LinkGen = Num(float64(gen))
	}
	if width := status.value >> 20 & 63; width != 0 {
		details.LinkWidth = Num(float64(width))
	}
}

type pcieSample struct {
	tx, rx uint32
	at     time.Time
}

// The 32-bit byte counters can wrap several times between screen updates.
// All GPUs share the same 20 ms measurement window on the sampler goroutine.
func (g *gpuSource) readThroughput(gpus []GPU) {
	var start time.Time
	for i := range g.devices {
		d := &g.devices[i]
		if d.err != nil {
			continue
		}
		d.counters = readCounters(&g.rmClient, d.sub)
		if start.IsZero() {
			start = d.counters.at
		}
	}
	if start.IsZero() {
		return
	}
	time.Sleep(time.Until(start.Add(20 * time.Millisecond)))
	for i, d := range g.devices {
		if d.counters.at.IsZero() {
			continue
		}
		end := readCounters(&g.rmClient, d.sub)
		gpus[i].Details.TX, gpus[i].Details.RX = d.counters.rates(end)
	}
}

func readCounters(c *rmClient, sub uint32) pcieSample {
	raw := [8]uint32{3} // BUS_GET_PEX_UTIL_COUNTERS, TX_BYTES | RX_BYTES
	if query(c, sub, 0x20801819, &raw) != nil {
		return pcieSample{}
	}
	return pcieSample{raw[1], raw[2], time.Now()}
}

func (start pcieSample) rates(end pcieSample) (Metric, Metric) {
	dt := end.at.Sub(start.at)
	// At 128 GB/s a full 32-bit counter span takes just over 33 ms.
	if dt <= 0 || dt >= 33*time.Millisecond {
		return Metric{}, Metric{}
	}
	mb := dt.Seconds() * 1e6
	return Num(float64(end.tx-start.tx) / mb), Num(float64(end.rx-start.rx) / mb)
}
