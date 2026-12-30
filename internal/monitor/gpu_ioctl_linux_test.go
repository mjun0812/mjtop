//go:build amd64

package monitor

import (
	"encoding/binary"
	"net"
	"testing"
	"time"
	"unsafe"
)

func TestRMLayout(t *testing.T) {
	// Linux x86-64 RM headers: check padding as well as lengths.
	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"card", unsafe.Sizeof(rmCard{}), 72},
		{"minor", unsafe.Offsetof(rmCard{}.minor), 56},
		{"alloc", unsafe.Sizeof(rmAlloc{}), 32},
		{"control", unsafe.Sizeof(rmControl{}), 32},
		{"map", unsafe.Sizeof(rmMap{}), 56},
		{"map fd", unsafe.Offsetof(rmMap{}.fd), 48},
		{"unmap", unsafe.Sizeof(rmUnmap{}), 32},
		{"ECC counts", unsafe.Sizeof(rmECCCounts{}), 40},
		{"device", unsafe.Sizeof(rmDeviceParams{}), 56},
		{"list", unsafe.Sizeof(rmList[uint32]{}), 16},
		{"thermal", unsafe.Sizeof(rmThermal{}), 1432},
		{"clocks", unsafe.Sizeof(rmClocks{}), 6024},
		{"graphics MHz", unsafe.Offsetof(rmClocks{}.samples) + unsafe.Offsetof(rmClocks{}.samples[0].graphics), 32},
		{"pids", unsafe.Sizeof(rmPIDs{}), 3812},
		{"pid info", unsafe.Sizeof(rmPIDInfo{}), 14408},
		{"private", unsafe.Offsetof(rmPID{}.private), 16},
	} {
		if c.got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestFramebufferExcludesReserved(t *testing.T) {
	if m := framebuffer(25153536, 24680896, 24271680); m.Used != Num(419037184) || m.Total != Num(25757220864) {
		t.Fatal(m)
	}
	if m := framebuffer(1024, 900, 900); m.Used != Num(0) {
		t.Fatal(m)
	}
	if m := framebuffer(1024, 900, 901); m.Used.Valid {
		t.Fatal(m)
	}
}

func TestPerfmonRing(t *testing.T) {
	// Raw sample sizes from ctrl2080perf.h, independent of the generated table.
	for _, tc := range []struct {
		version               string
		count, stride, engine int
	}{
		{"515.43.04", 100, 472, 116},
		{"515.105.01", 72, 472, 116},
		{"550.163.01", 72, 704, 116},
		{"610.43.02", 72, 776, 128},
	} {
		l := driverLayout(tc.version)
		if l.samples != tc.count || l.sampleSize != tc.stride || l.engineSize != tc.engine {
			t.Fatalf("%s: %+v", tc.version, l)
		}
		p := make([]byte, tc.count*tc.stride)
		put := func(i int, stamp uint64, smPID, sm, fbPID, fb uint32) {
			data := p[i*tc.stride:]
			binary.LittleEndian.PutUint64(data, stamp)
			for j, v := range [][2]uint32{{fb, fbPID}, {sm, smPID}, {0, 0}, {^uint32(0), 0}} {
				engine := data[8+j*tc.engine:]
				binary.LittleEndian.PutUint32(engine, v[0])
				binary.LittleEndian.PutUint32(engine[8:], v[1])
			}
		}
		g := GPU{Clients: map[int]Client{12: {Memory: Num(32)}, 14: {}, 15: {}}}
		l.applyPerf(p, &g)
		if g.Util.Valid {
			t.Fatal("empty ring showed utilization")
		}
		put(0, 5e9, 12, 405, 14, 157)
		put(tc.count-1, 48e8, 12, 8300, 12, 0)
		put(tc.count-2, 46e8, 66, 10000, 0, 0)
		put(tc.count-3, 4e9, 15, 10000, 0, 0)
		l.applyPerf(p, &g)
		if g.Details.FB != Num(2) || g.Details.Encoder != Num(0) || g.Details.Decoder.Valid {
			t.Fatal(tc.version, g.Details)
		}
		if g.Util != Num(4) || len(g.Clients) != 3 || g.Clients[12] != (Client{Memory: Num(32), SM: Num(4), Bandwidth: Num(0)}) || g.Clients[14].Bandwidth != Num(2) || g.Clients[15].SM.Valid {
			t.Fatalf("%s: %+v", tc.version, g)
		}
		put(1, 52e8, 0, ^uint32(0), 0, 0)
		g = GPU{}
		l.applyPerf(p, &g)
		if g.Util.Valid {
			t.Fatal("invalid sample presented as utilization")
		}
	}
}

func TestClockMHz(t *testing.T) {
	if clockMHz(2520000) != Num(2520) || clockMHz(405000) != Num(405) || clockMHz(0) != Num(0) || clockMHz(^uint32(0)).Valid {
		t.Fatal("invalid clock conversion")
	}
}

func TestPCIeRates(t *testing.T) {
	// The counter can roll over even over a short interval.
	a := pcieSample{tx: ^uint32(0) - 99, rx: 9800000, at: time.Unix(1, 0)}
	b := pcieSample{tx: 19900, rx: 9800000, at: a.at.Add(20 * time.Millisecond)}
	tx, rx := a.rates(b)
	if tx != Num(1) || rx != Num(0) {
		t.Fatalf("TX/RX = %v/%v", tx, rx)
	}
	for _, sample := range []pcieSample{{}, a, {at: a.at.Add(time.Second)}} {
		if tx, rx := a.rates(sample); tx.Valid || rx.Valid {
			t.Fatal("missing or ambiguous counter reported as valid")
		}
	}
}

func TestPersistencePerAddress(t *testing.T) {
	for _, tc := range []struct {
		pci          pciAddress
		status, mode uint32
		want         string
	}{
		{pciAddress{0, 9, 0, 0}, 0, 1, "On"},
		{pciAddress{2, 61, 3, 1}, 0, 0, "Off"},
		{pciAddress{0, 34, 0, 0}, 2, 0, ""},
	} {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			var req [15]uint32
			if binary.Read(server, binary.BigEndian, &req) != nil {
				return
			}
			if req[4] != 35006 || req[6] != 2 || (pciAddress{req[11], req[12], req[13], req[14]}) != tc.pci {
				t.Errorf("bad persistence request %v", req)
			}
			if tc.status != 0 {
				binary.Write(server, binary.BigEndian, [8]uint32{0x8000001c, req[1], 1, 0, 0, 0, 0, tc.status})
				return
			}
			binary.Write(server, binary.BigEndian, [9]uint32{0x80000020, req[1], 1, 0, 0, 0, 0, 0, tc.mode})
		}()
		got := readPersistence(client, tc.pci)
		client.Close()
		if got != tc.want {
			t.Fatalf("persistence = %q, want %q", got, tc.want)
		}
	}
}

func TestLegacySharedSample(t *testing.T) {
	l := driverLayout("545.29.06").shared
	p := rmShared{layout: l, data: make([]byte, 304)}
	le := binary.LittleEndian
	for _, offset := range []int{0, 16, 72, 192, 208, 264, 288} {
		le.PutUint64(p.data[offset:], 1)
	}
	le.PutUint32(p.data[24:], 2700)
	le.PutUint32(p.data[28:], 10251)
	le.PutUint32(p.data[32:], 2085)
	le.PutUint64(p.data[96:], 1<<33+7)
	le.PutUint32(p.data[200:], 450000)
	le.PutUint32(p.data[216:], 42*256+128)
	le.PutUint32(p.data[272:], 35000)
	var g GPU
	p.sample(&g)
	if g.FanRPM.Valid || g.Temp != Num(42.5) || g.ECC != Num(1<<33+7) || g.Limit != Num(450) || g.Power != Num(35) || g.Details.GraphicsMHz != Num(2700) || g.Details.MemoryMHz != Num(10251) || g.Details.VideoMHz != Num(2085) {
		t.Fatalf("%+v", g)
	}
}

func TestSharedSample(t *testing.T) {
	for _, version := range []string{"575.64.05", "580.65.06", "590.48.01", "595.71.05", "610.43.02", "621.73.07"} {
		l := driverLayout(version).shared
		p := rmShared{layout: l, data: make([]byte, l.size)}
		put := func(offset int, stamp uint64, values ...uint32) {
			binary.LittleEndian.PutUint64(p.data[offset:], stamp)
			for i, v := range values {
				binary.LittleEndian.PutUint32(p.data[offset+8+4*i:], v)
			}
		}
		sample := func() GPU {
			var gpu GPU
			p.sample(&gpu)
			return gpu
		}
		put(l.average, 0, 35000)
		put(l.instant, ^uint64(0), 80000)
		put(l.limit, 0xff00000000000001, 450000)
		if g := sample(); g.Power.Valid || g.Limit.Valid || g.FanRPM.Valid {
			t.Fatalf("%s: unavailable or busy record shown", version)
		}
		put(l.average, 1, 35123)
		put(l.instant, 1, 50000)
		put(l.limit, 2, 450000, 400000)
		put(l.fans, 3, 780, 1012, ^uint32(0))
		if l.clockStride == 2 {
			put(72, 3, 2700, 2699000, 10251, 10250000, 2085, 2084000)
		} else if l.clockStride == 1 {
			put(72, 3, 2700, 10251, 2085)
		}
		g := sample()
		if g.Power != Num(35.123) || g.Limit != Num(450) || g.FanRPM != Num(1012) {
			t.Fatalf("%s power=%v cap=%v fan=%v", version, g.Power, g.Limit, g.FanRPM)
		}
		if l.clock != 0 && (g.Details.GraphicsMHz != Num(2700) || g.Details.MemoryMHz != Num(10251) || g.Details.VideoMHz != Num(2085)) {
			t.Fatal(g.Details)
		}
		put(l.average, 1, ^uint32(0))
		put(l.fans, 4, 0, 0)
		if g := sample(); g.Power != Num(50) || g.FanRPM != Num(0) {
			t.Fatal(g.Power, g.FanRPM)
		}
		put(l.average, 1, 0)
		if g := sample(); g.Power != Num(0) {
			t.Fatal(g.Power)
		}
	}
}

func TestVolatileECC(t *testing.T) {
	c := rmECCCounts{sramCorrected: 10, dramCorrected: 23}
	if c.uncorrected() != Num(0) {
		t.Fatal("corrected errors counted or zero lost")
	}
	c.sramParity, c.sramSecDed, c.dramUncorrected = 1, 2, 4
	if c.uncorrected() != Num(7) {
		t.Fatal(c.uncorrected())
	}
	c.dramUncorrected = ^uint64(0)
	if c.uncorrected().Valid {
		t.Fatal("unavailable counter contributed to total")
	}
}
