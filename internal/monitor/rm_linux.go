//go:build amd64

package monitor

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux x86-64 ABI from NVIDIA/open-gpu-kernel-modules:
// nv-ioctl.h, nv_escape.h, nvos.h, cl0080.h and cl2080.h.
// Only the outer ioctl packet is encoded in _IOC_SIZE. The nested parameters
// must remain live through the call, so their address stays a Go pointer.
func nvIOCTL[T any](fd int, op uintptr, arg *T) error {
	const readWriteF = 0xc0004600 // _IOWR('F', op, T)
	_, _, errno := syscall.Syscall(unix.SYS_IOCTL, uintptr(fd), readWriteF|unsafe.Sizeof(*arg)<<16|op, uintptr(unsafe.Pointer(arg)))
	if errno != 0 {
		return errno
	}
	return nil
}

type rmClient struct {
	fd   int
	root uint32
}

type rmCard struct {
	valid               uint8
	domain              uint32
	bus, slot, function uint8
	vendor, device      uint16
	id                  uint32
	irq                 uint16
	_                   [4]uint64 // register and framebuffer ranges
	minor               uint32
	_                   [10]byte
}

type rmAlloc struct { // NVOS21_PARAMETERS
	root, parent, handle, class uint32
	params                      unsafe.Pointer
	size, status                uint32
}

func alloc[T any](c *rmClient, parent, class uint32, params *T) (uint32, error) {
	req := rmAlloc{root: c.root, parent: parent, class: class, params: unsafe.Pointer(params)}
	if params != nil {
		req.size = uint32(unsafe.Sizeof(*params))
	}
	if err := nvIOCTL(c.fd, 0x2b, &req); err != nil {
		return 0, err
	}
	if req.status != 0 {
		return 0, fmt.Errorf("RM_ALLOC class %#x: status %#x", class, req.status)
	}
	return req.handle, nil
}

type rmControl struct { // NVOS54_PARAMETERS
	root, object, command, flags uint32
	params                       unsafe.Pointer
	size, status                 uint32
}

func query[T any](c *rmClient, object, command uint32, params *T) error {
	return c.control(object, command, unsafe.Pointer(params), uint32(unsafe.Sizeof(*params)))
}

// Variable-sized RM packets use the exact length from the driver table.
func (c *rmClient) queryBytes(object, command uint32, buf []byte) error {
	return c.control(object, command, unsafe.Pointer(unsafe.SliceData(buf)), uint32(len(buf)))
}

func (c *rmClient) control(object, command uint32, params unsafe.Pointer, size uint32) error {
	req := rmControl{root: c.root, object: object, command: command, params: params, size: size}
	if err := nvIOCTL(c.fd, 0x2a, &req); err != nil {
		return err
	}
	if req.status != 0 {
		return fmt.Errorf("RM_CONTROL %#x: status %#x", command, req.status)
	}
	return nil
}

type rmDeviceParams struct {
	id, share, target, targetDevice, flags uint32
	size, start, limit                     uint64
	mode                                   uint32
}

func (c *rmClient) device(id uint32) (uint32, uint32, error) {
	// The PCI minor is not necessarily the RM device instance.
	info := struct {
		id, flags, device, subdevice uint32
		_                            [4]uint32
	}{id: id}
	if err := query(c, c.root, 0x205, &info); err != nil { // GPU_GET_ID_INFO_V2
		return 0, 0, err
	}
	device, err := alloc(c, c.root, 0x80, &rmDeviceParams{id: info.device, share: c.root})
	if err != nil {
		return 0, 0, err
	}
	sub, err := alloc(c, device, 0x2080, &info.subdevice)
	return device, sub, err
}
