package monitor

import (
	"bytes"
	"net/netip"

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
	var speed [32]byte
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
			tmp := -1
			b := readCached(&tmp, "/sys/class/net/"+name, "/speed", speed[:], 0)
			if v, ok := procUint(bytes.TrimSpace(b)); ok {
				nic.BitsPerSecond = v * 1e6
			}
		}
		out[name] = nic
	}
	return out
}
