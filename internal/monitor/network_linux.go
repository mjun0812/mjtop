package monitor

import (
	"bytes"
	"net/netip"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func readInterfaces(out map[string]Interface, buf *[]byte) map[string]Interface {
	// One procfs read covers both counters for every interface.
	scratch := bytes.NewBuffer((*buf)[:0])
	data := readProcFile(scratch, "/proc/net/dev")
	*buf = scratch.Bytes()
	if data == nil {
		return nil
	}
	if out == nil {
		out = make(map[string]Interface)
	}
	clear(out)
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	defer unix.Close(fd)
	for line := range bytes.Lines(data) {
		label, fields, ok := bytes.Cut(line, []byte(":"))
		var values [9][]byte
		if !ok || !firstFields(fields, values[:]) {
			continue
		}
		in, rx := procUint(values[0])
		tx, sent := procUint(values[8])
		if !rx || !sent {
			continue
		}
		name := string(bytes.TrimSpace(label))
		req, err := unix.NewIfreq(name)
		if err != nil || unix.IoctlIfreq(fd, unix.SIOCGIFINDEX, req) != nil {
			continue
		}
		nic := Interface{Index: int(req.Uint32()), Transfer: Transfer{In: in, Out: tx}}
		if unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, req) != nil {
			continue
		}
		nic.Up = req.Uint16()&unix.IFF_UP != 0
		if unix.IoctlIfreq(fd, unix.SIOCGIFADDR, req) == nil {
			addr, _ := req.Inet4Addr()
			nic.Address, _ = netip.AddrFromSlice(addr)
		}
		if nic.Up {
			nic.BitsPerSecond = linkSpeed(fd, name)
		}
		out[name] = nic
	}
	return out
}

// ETHTOOL_GSET reads the same driver link settings as sysfs speed, using
// the socket we already have. Linux splits the speed in Mbps across two fields.
func linkSpeed(fd int, name string) uint64 {
	type ethtoolCmd struct {
		cmd     uint32
		_       [8]byte
		speed   uint16
		_       [14]byte
		speedHi uint16
		_       [14]byte
	}
	req := struct {
		name [unix.IFNAMSIZ]byte
		data *ethtoolCmd
		_    [unsafe.Sizeof(unix.Ifreq{}) - unix.IFNAMSIZ - unix.SizeofPtr]byte
	}{data: &ethtoolCmd{cmd: unix.ETHTOOL_GSET}}
	copy(req.name[:], name)
	_, _, errno := syscall.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.SIOCETHTOOL, uintptr(unsafe.Pointer(&req)))
	speed := uint32(req.data.speedHi)<<16 | uint32(req.data.speed)
	if errno != 0 || speed == ^uint32(0) {
		return 0
	}
	return uint64(speed) * 1e6
}
