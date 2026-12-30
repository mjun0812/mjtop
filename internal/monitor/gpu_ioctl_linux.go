//go:build amd64

package monitor

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type gpuSource struct {
	rmClient
	driver    string
	layout    rmLayout
	initError error
	devices   []rmGPU
	// One set of large RM output buffers shared by sequential device queries.
	clocks  rmClocks
	perf    []byte
	pidInfo rmPIDInfo
}

type rmGPU struct {
	fd                int
	sub               uint32
	name, bus         string
	pci               pciAddress
	mode, persistence string
	nextConfig        time.Time
	counters          pcieSample
	classes           []uint32
	sensor            int
	shared            rmShared
	ecc               bool
	err               error
}

func (g *gpuSource) init() {
	version, _ := os.ReadFile("/sys/module/nvidia/version")
	g.driver = strings.TrimSpace(string(version))
	g.fd, g.initError = unix.Open("/dev/nvidiactl", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if g.initError != nil {
		return
	}
	var cards [32]rmCard // NV_ESC_CARD_INFO
	if g.initError = nvIOCTL(g.fd, 200, &cards); g.initError != nil {
		return
	}
	g.root, g.initError = alloc[uint32](&g.rmClient, 0, 0x41, nil) // NV01_ROOT_CLIENT
	if g.initError != nil {
		return
	}
	g.layout = driverLayout(g.driver)
	if g.layout.samples != 0 {
		g.perf = make([]byte, 16+g.layout.samples*g.layout.sampleSize)
	}
	for _, card := range cards {
		if card.valid == 0 {
			continue
		}
		d := rmGPU{
			bus: fmt.Sprintf("%08X:%02X:%02X.%d", card.domain, card.bus, card.slot, card.function),
			pci: pciAddress{card.domain, uint32(card.bus), uint32(card.slot), uint32(card.function)},
		}
		d.err = d.open(&g.rmClient, card, &g.layout)
		g.devices = append(g.devices, d)
	}
}

func (d *rmGPU) open(c *rmClient, card rmCard, layout *rmLayout) error {
	path := fmt.Sprintf("/dev/nvidia%d", card.minor)
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	d.fd = fd
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	device, sub, err := c.device(card.id)
	if err != nil {
		return err
	}
	d.sub = sub
	if layout.nameSize != 0 {
		name := make([]byte, layout.nameSize)
		if c.queryBytes(sub, 0x20800110, name) == nil {
			d.name = strings.TrimPrefix(unix.ByteSliceToString(name[4:68]), "NVIDIA ")
		}
	}
	d.ecc = (layout.eccCommand != 0 || layout.shared.ecc != 0) && eccEnabled(c, sub, layout.eccUnits)
	d.shared.open(c, sub, layout.shared, d.ecc)
	d.sensor = -1
	if layout.thermal {
		d.sensor = gpuSensor(c, sub)
	}

	// GET_PIDS needs the hardware's compute and graphics classes. A subdevice
	// query would also include monitoring processes without GPU contexts.
	var supported rmList[uint32]
	if query(c, device, 0x800201, &supported) != nil || supported.count == 0 {
		return nil
	}
	classes := make([]uint32, supported.count)
	supported.data = &classes[0]
	if query(c, device, 0x800201, &supported) == nil {
		for _, id := range classes {
			if id&0xff == 0xc0 || id&0xff == 0x97 {
				d.classes = append(d.classes, id)
			}
		}
	}
	return nil
}

func (g *gpuSource) Close() {
	for i := range g.devices {
		g.devices[i].shared.close(&g.rmClient)
	}
	if g.root != 0 {
		// Releasing the root also destroys its device and subdevice handles.
		nvIOCTL(g.fd, 0x29, &[4]uint32{g.root, 0, g.root, 0})
	}
	for _, d := range g.devices {
		if d.fd >= 0 {
			unix.Close(d.fd)
		}
	}
	if g.fd >= 0 {
		unix.Close(g.fd)
	}
}

func (g *gpuSource) readGPUs(s *Snapshot, options Options) {
	s.Driver = g.driver
	if g.initError != nil {
		s.GPUError = "NVIDIA ioctl: " + g.initError.Error()
		return
	}
	s.GPUs = make([]GPU, len(g.devices))
	for i := range g.devices {
		d := &g.devices[i]
		dst := &s.GPUs[i]
		dst.Index, dst.Bus, dst.Name = i, d.bus, d.name
		if d.err != nil {
			dst.Name = d.err.Error()
			s.GPUProcessError = fmt.Sprintf("GPU %d: %v", i, d.err)
			continue
		}
		// FB_GET_INFO: RAM_SIZE, HEAP_SIZE, HEAP_FREE, all in KiB.
		fb := [3]rmInfo{{index: 7}, {index: 9}, {index: 22}}
		if query(&g.rmClient, d.sub, 0x20801301, &rmList[rmInfo]{count: 3, data: &fb[0]}) == nil {
			dst.Memory = framebuffer(fb[0].value, fb[1].value, fb[2].value)
		}
		var state uint32
		if g.layout.pstate && query(&g.rmClient, d.sub, 0x20802068, &state) == nil && bits.OnesCount32(state) == 1 && state <= 1<<15 {
			dst.PState = Num(float64(bits.TrailingZeros32(state)))
		}
		if d.sensor >= 0 {
			if value, ok := thermal(&g.rmClient, d.sub, 0x1500, uint32(d.sensor)); ok {
				dst.Temp = Num(float64(int32(value)))
			}
		}
		if options.Force || !s.Time.Before(d.nextConfig) {
			d.mode = computeMode(&g.rmClient, d.sub)
			d.persistence = persistenceMode(d.pci)
			d.nextConfig = s.Time.Add(5 * time.Second)
		}
		dst.Mode, dst.Persistence = d.mode, d.persistence
		d.shared.sample(dst)
		if g.layout.pmuClocks {
			g.readClocks(d.sub, &dst.Details)
		}
		if d.ecc && g.layout.eccCommand != 0 {
			var counts rmECCCounts
			if query(&g.rmClient, d.sub, g.layout.eccCommand, &counts) == nil {
				dst.ECC = counts.uncorrected()
			}
		}
		readLink(&g.rmClient, d.sub, &dst.Details)
		if !g.clients(d, dst) {
			s.GPUProcessError = fmt.Sprintf("GPU %d: process list incomplete", i)
		}
		if g.perf != nil {
			clear(g.perf)
			g.perf[0] = 2 // PERFMON_UTIL
			binary.LittleEndian.PutUint32(g.perf[4:], uint32(len(g.perf)-16))
			if g.queryBytes(d.sub, 0x20802096, g.perf) == nil {
				g.layout.applyPerf(g.perf[16:], dst)
			}
		}
	}
	if options.PCIeThroughput {
		g.readThroughput(s.GPUs)
	}
}

// The inline V2 arrays change size across driver branches. The list form
// of GET_CLASSLIST and FB_GET_INFO takes a caller-sized buffer instead.
type rmList[T any] struct {
	count uint32
	data  *T
}

type rmInfo struct{ index, value uint32 }

func framebuffer(total, heap, free uint32) Memory {
	// Exclude driver-reserved memory from used bytes.
	if free > heap || heap > total {
		return Memory{}
	}
	return Memory{Num(float64(heap-free) * 1024), Num(float64(total) * 1024)}
}

func gpuSensor(c *rmClient, sub uint32) int {
	n, _ := thermal(c, sub, 0x500, 0) // sensors available
	for i := uint32(0); i < n; i++ {
		target, ok := thermal(c, sub, 0x520, i)
		if !ok {
			continue
		}
		if kind, ok := thermal(c, sub, 0x101, target); ok && kind == 1 { // TARGET_GPU
			return int(i)
		}
	}
	return -1
}

type rmThermal struct {
	version, revision, stride, flags, success, count uint32
	instructions                                     [32]struct {
		result, executed, opcode uint32
		args                     [8]uint32
	}
}

func thermal(c *rmClient, sub, opcode, index uint32) (uint32, bool) {
	req := rmThermal{version: 1, stride: 44, count: 1}
	instr := &req.instructions[0]
	instr.opcode = opcode
	instr.args[0] = index
	if query(c, sub, 0x20800513, &req) != nil || req.success != 1 {
		return 0, false
	}
	if opcode == 0x500 {
		return instr.args[0], true
	}
	return instr.args[1], true
}

// GPU_GET_PIDS and GPU_GET_PID_INFO from ctrl2080gpu.h.
type rmPIDs struct {
	kind, class, count uint32
	ids                [950]uint32
}

type rmPID struct {
	pid, index, status           uint32
	private, owned, duped        uint64
	protected                    [3]uint64
	computeInstance, gpuInstance uint32
}

type rmPIDInfo struct {
	count uint32
	rows  [200]rmPID
}

func (g *gpuSource) clients(d *rmGPU, dst *GPU) bool {
	dst.Clients = make(map[int]Client)
	complete := len(d.classes) > 0
	batch := &g.pidInfo
	batch.count = 0
	for _, class := range d.classes {
		list := rmPIDs{class: class}
		if query(&g.rmClient, d.sub, 0x2080018d, &list) != nil {
			complete = false
			continue
		}
		for _, pid := range list.ids[:list.count] {
			if _, ok := dst.Clients[int(pid)]; ok {
				continue
			}
			dst.Clients[int(pid)] = Client{}
			batch.rows[batch.count] = rmPID{pid: pid}
			batch.count++
			if int(batch.count) == len(batch.rows) {
				g.readBatch(d.sub, dst)
			}
		}
	}
	if batch.count != 0 {
		g.readBatch(d.sub, dst)
	}
	return complete
}

func (g *gpuSource) readBatch(sub uint32, dst *GPU) {
	batch := &g.pidInfo
	if query(&g.rmClient, sub, 0x2080018e, batch) == nil {
		for _, row := range batch.rows[:batch.count] {
			if row.status == 0 {
				// A shared allocation belongs to its owner, not to every mapping.
				dst.Clients[int(row.pid)] = Client{Memory: Num(float64(row.private + row.owned))}
			}
		}
	}
	batch.count = 0
}

// GPUMON_PERFMON_UTIL_SAMPLES_V2. Each sample starts with GPU time
// followed by FB, graphics, encoder and decoder records. Newer drivers
// add engines and extend each record without moving its utilization or PID.
func (l *rmLayout) applyPerf(samples []byte, dst *GPU) {
	le := binary.LittleEndian
	newest := 0
	var latest uint64
	for i := 0; i < len(samples); i += l.sampleSize {
		if stamp := le.Uint64(samples[i:]); stamp > latest {
			newest, latest = i, stamp
		}
	}
	if latest == 0 {
		return
	}
	data := samples[newest+8:]
	dst.Details.FB = enginePercent(data)
	dst.Util = enginePercent(data[l.engineSize:])
	dst.Details.Encoder = enginePercent(data[2*l.engineSize:])
	dst.Details.Decoder = enginePercent(data[3*l.engineSize:])

	// Walk backwards around the ring to get the latest value per PID.
	i := newest
	for range l.samples {
		stamp := le.Uint64(samples[i:])
		if stamp == 0 || latest-stamp >= 1e9 {
			break
		}
		fb := samples[i+8:]
		gr := fb[l.engineSize:]
		id := int(le.Uint32(gr[8:]))
		if c, ok := dst.Clients[id]; ok && !c.SM.Valid {
			c.SM = enginePercent(gr)
			dst.Clients[id] = c
		}
		id = int(le.Uint32(fb[8:]))
		if c, ok := dst.Clients[id]; ok && !c.Bandwidth.Valid {
			c.Bandwidth = enginePercent(fb)
			dst.Clients[id] = c
		}
		if i == 0 {
			i = len(samples)
		}
		i -= l.sampleSize
	}
}

func enginePercent(record []byte) Metric {
	util := binary.LittleEndian.Uint32(record)
	if util > 10000 {
		return Metric{}
	}
	return utilization((util + 50) / 100)
}
