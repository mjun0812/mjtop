package monitor

// #include <sys/sysctl.h>
import "C"

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/unix"
)

func readInterfaces(out map[string]Interface, buf *[]byte) map[string]Interface {
	// getifaddrs exposes only 32-bit byte counters on Darwin. IFLIST2
	// provides 64-bit counters and the addresses in the same dump.
	mib := [...]C.int{unix.CTL_NET, unix.AF_ROUTE, 0, 0, unix.NET_RT_IFLIST2, 0}
	for {
		size := C.size_t(len(*buf))
		ptr := unsafe.Pointer(unsafe.SliceData(*buf))
		if rc, err := C.sysctl(&mib[0], 6, ptr, &size, nil, 0); rc != 0 {
			if err != unix.ENOMEM {
				return nil
			}
			*buf = nil
			continue
		}
		if ptr == nil {
			if size == 0 {
				return nil
			}
			*buf = make([]byte, size)
			continue
		}
		return parseInterfaces((*buf)[:size], out)
	}
}

func parseInterfaces(data []byte, out map[string]Interface) map[string]Interface {
	if out == nil {
		out = make(map[string]Interface)
	}
	clear(out)
	var name string
	for len(data) >= 4 {
		n := int(binary.NativeEndian.Uint16(data))
		if n < 4 || n > len(data) {
			break
		}
		msg := data[:n]
		data = data[n:]
		switch msg[3] {
		case unix.RTM_IFINFO2:
			name = ""
			if len(msg) < unix.SizeofIfMsghdr2+8 {
				continue
			}
			h := (*unix.IfMsghdr2)(unsafe.Pointer(&msg[0]))
			link := msg[unix.SizeofIfMsghdr2:]
			if link[1] != unix.AF_LINK || int(link[5])+8 > len(link) {
				continue
			}
			name = string(link[8 : 8+int(link[5])])
			out[name] = Interface{Index: int(h.Index), Up: h.Flags&unix.IFF_UP != 0, BitsPerSecond: h.Data.Baudrate, Transfer: Transfer{In: h.Data.Ibytes, Out: h.Data.Obytes}}
		case unix.RTM_NEWADDR:
			// Address messages follow their interface. Darwin rounds each
			// variable-size sockaddr to four bytes even on 64-bit hosts.
			if name == "" || len(msg) < unix.SizeofIfaMsghdr {
				continue
			}
			h := (*unix.IfaMsghdr)(unsafe.Pointer(&msg[0]))
			nic := out[name]
			if int(h.Index) != nic.Index || nic.Address.IsValid() {
				continue
			}
			body := msg[unix.SizeofIfaMsghdr:]
			for i := 0; i <= unix.RTAX_IFA && len(body) >= 2; i++ {
				if h.Addrs&(1<<i) == 0 {
					continue
				}
				size := max(4, (int(body[0])+3)&^3)
				if size > len(body) {
					break
				}
				if i == unix.RTAX_IFA && body[1] == unix.AF_INET && size >= 8 {
					nic.Address = netip.AddrFrom4([4]byte(body[4:8]))
					out[name] = nic
				}
				body = body[size:]
			}
		}
	}
	return out
}
