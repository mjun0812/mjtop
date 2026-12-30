//go:build amd64

package monitor

import (
	"encoding/binary"
	"math"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

type rmMap struct { // NVOS33_PARAMETERS + nv_ioctl_nvos33_parameters_with_fd
	root, device, memory    uint32
	offset, length, address uint64
	status, flags           uint32
	fd                      int32
}

type rmUnmap struct { // NVOS34_PARAMETERS
	root, device, memory uint32
	address              uint64
	status, flags        uint32
}

type rmShared struct {
	layout  sharedLayout
	data    []byte
	mapping rmUnmap
}

func (p *rmShared) open(c *rmClient, sub uint32, layout sharedLayout, ecc bool) {
	if layout.size == 0 {
		return
	}
	mask := uint64(8) // NV00DE_RUSD_POLL_POWER
	if layout.clock != 0 {
		mask |= 1
	}
	if layout.temp != 0 {
		mask |= 0x10
	}
	if layout.fans != 0 {
		mask |= 0x40
	}
	if !ecc {
		layout.ecc = 0
	}
	if layout.ecc != 0 {
		mask |= 4 // POLL_MEMORY
	}
	p.layout = layout
	handle, err := alloc(c, sub, 0xde, &mask) // RM_USER_SHARED_DATA
	if err != nil {
		return
	}
	// RM_MAP_MEMORY binds a separate control file to this mapping. The
	// kernel retains the file for the lifetime of the read-only mmap.
	fd, err := unix.Open("/dev/nvidiactl", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	m := rmMap{root: c.root, device: sub, memory: handle, length: uint64(layout.size), flags: 1, fd: int32(fd)}
	if nvIOCTL(c.fd, 0x4e, &m) != nil || m.status != 0 {
		return
	}
	p.mapping = rmUnmap{root: c.root, device: sub, memory: handle, address: m.address}
	p.data, err = unix.Mmap(fd, 0, layout.size, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		p.close(c)
	}
}

func (p *rmShared) close(c *rmClient) {
	if p.data != nil {
		unix.Munmap(p.data)
		p.data = nil
	}
	if p.mapping.memory != 0 {
		nvIOCTL(c.fd, 0x4f, &p.mapping)
		p.mapping = rmUnmap{}
	}
}

// RUSD_READ_DATA: each record has its own aligned timestamp. The driver
// marks it busy while replacing the payload. Never combine two samples.
func (p *rmShared) read(offset int, values []uint32) bool {
	stamp := (*uint64)(unsafe.Pointer(&p.data[offset]))
	for range 10 {
		before := atomic.LoadUint64(stamp)
		if before == 0 {
			return false
		}
		if before >= 0xff00000000000000 && before&1 != 0 {
			continue
		}
		for i := range values {
			values[i] = binary.LittleEndian.Uint32(p.data[offset+8+4*i:])
		}
		if before == atomic.LoadUint64(stamp) {
			return true
		}
	}
	return false
}

func (p *rmShared) watts(offset int) Metric {
	var mw [1]uint32
	if !p.read(offset, mw[:]) || mw[0] == math.MaxUint32 {
		return Metric{}
	}
	return Num(float64(mw[0]) / 1000)
}

func (p *rmShared) sample(dst *GPU) {
	if p.data == nil {
		return
	}
	dst.Power = p.watts(p.layout.average)
	if !dst.Power.Valid {
		dst.Power = p.watts(p.layout.instant)
	}
	dst.Limit = p.watts(p.layout.limit) // requestedmW, not enforcedmW
	var fans [16]uint32
	if p.layout.fans != 0 && p.read(p.layout.fans, fans[:]) {
		for _, rpm := range fans {
			if rpm != math.MaxUint32 && (!dst.FanRPM.Valid || float64(rpm) > dst.FanRPM.Value) {
				dst.FanRPM = Num(float64(rpm))
			}
		}
	}
	if stride := p.layout.clockStride; stride != 0 {
		// Some releases interleave actual kHz with target MHz.
		var words [5]uint32
		if p.read(p.layout.clock, words[:2*stride+1]) {
			for i, metric := range []*Metric{&dst.Details.GraphicsMHz, &dst.Details.MemoryMHz, &dst.Details.VideoMHz} {
				if mhz := words[i*stride]; mhz != math.MaxUint32 {
					*metric = Num(float64(mhz))
				}
			}
		}
	}
	if p.layout.temp != 0 {
		var temp [1]uint32 // NvTemp is signed 24.8 fixed point.
		if p.read(p.layout.temp, temp[:]) && temp[0] != math.MaxUint32 && temp[0] != 1<<31 {
			dst.Temp = Num(float64(int32(temp[0])) / 256)
		}
	}
	if p.layout.ecc != 0 {
		var values [6]uint32
		if p.read(p.layout.ecc, values[:]) {
			// Total uncorrected volatile errors, after the two corrected counts.
			if count := uint64(values[4]) | uint64(values[5])<<32; count != math.MaxUint64 {
				dst.ECC = Num(float64(count))
			}
		}
	}
}

// ctrl2080gpu.h: GPU_QUERY_ECC_STATUS has a variable unit array followed
// by 24 bytes of flags and routing. Counts also succeed on disabled GPUs.
func eccEnabled(c *rmClient, sub uint32, units int) bool {
	const stride = 40
	status := make([]byte, units*stride+24)
	if c.queryBytes(sub, 0x2080012f, status) != nil {
		return false
	}
	for i := range units {
		unit := status[i*stride:]
		if unit[0] != 0 && unit[2] != 0 { // enabled and supported
			return true
		}
	}
	return false
}

// ctrl2080ecc.h: ECC_GET_VOLATILE_COUNTS.
type rmECCCounts struct {
	sramCorrected, sramParity, sramSecDed, dramCorrected, dramUncorrected uint64
}

func (v rmECCCounts) uncorrected() Metric {
	if v.sramParity == math.MaxUint64 || v.sramSecDed == math.MaxUint64 || v.dramUncorrected == math.MaxUint64 {
		return Metric{}
	}
	return Num(float64(v.sramParity) + float64(v.sramSecDed) + float64(v.dramUncorrected))
}
