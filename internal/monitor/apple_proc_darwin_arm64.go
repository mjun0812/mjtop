package monitor

// #include <libproc.h>
// #include <sys/param.h>
// #include <sys/sysctl.h>
// #include "apple_darwin_arm64.h"
import "C"

import (
	"bytes"
	"encoding/binary"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type appleProcess struct {
	start, seen uint64
	cpuTime     Metric
	comm        [C.MAXCOMLEN + 1]byte
	command     string
}

func (s *AppleSampler) readProcesses(snap *Snapshot, options Options, elapsed float64) {
	list, err := s.processList()
	if err != nil {
		snap.HostProcessError = "Cannot list processes"
		snap.Processes = nil
		clear(s.procs)
		return
	}
	if snap.Processes == nil {
		snap.Processes = make(map[int]Process, len(list))
	}
	if options.View == IOView {
		snap.prepareIO(options.Reuse.IO, len(list))
	}
	// A GPU search matches clients only. Ordering a tree by command also
	// compares parents, which can be anywhere in the process list.
	allCommands := options.Force || (options.HostFields|options.GPUAncestorFields)&ProcessCommand != 0
	var clients map[int]Client
	if options.GPUFields&ProcessCommand != 0 && len(snap.GPUs) > 0 {
		clients = snap.GPUs[0].Clients
	}
	s.usageBuf = slices.Grow(s.usageBuf[:0], len(list))[:len(list)]
	C.apple_usages(s.c, unsafe.Pointer(unsafe.SliceData(s.procBuf)), C.int32_t(len(list)), C.bool(snap.IO != nil), unsafe.SliceData(s.usageBuf))
	s.scan++
	for i := range list {
		info := &list[i]
		pid := int(info.Proc.P_pid)
		if pid == 0 {
			continue // The kernel is its own parent, which would break the process tree.
		}
		start := info.Proc.P_starttime.Nano()
		comm := info.Proc.P_comm
		t := s.procs[pid]
		same := t != nil && t.start == uint64(start)
		if !same {
			t = &appleProcess{start: uint64(start)}
			s.procs[pid] = t
		}
		uid := info.Eproc.Ucred.Uid
		usage := &s.usageBuf[i]
		if _, gpuClient := clients[pid]; !same || t.comm != comm || allCommands || gpuClient || options.VisiblePIDs[pid] {
			t.comm = comm
			t.command = s.readCommand(pid, t, bool(usage.can_inspect))
		}
		p := Process{
			PID: pid, PPID: int(info.Eproc.Ppid), Start: t.start, Nice: int(info.Proc.P_nice),
			User: s.users.lookup(uid), Command: t.command,
			Age: Num(snap.Time.Sub(time.Unix(0, start)).Seconds()),
		}
		if usage.ok {
			p.CPUTime = Num(float64(usage.cpu_nanoseconds) / 1e9)
			if t.cpuTime.Valid && p.CPUTime.Value >= t.cpuTime.Value {
				p.CPU = Num(100 * (p.CPUTime.Value - t.cpuTime.Value) / elapsed)
			}
			p.Resident = Num(float64(usage.resident))
			p.RAM = Num(100 * p.Resident.Value / s.ram)
		}
		t.cpuTime, t.seen = p.CPUTime, s.scan
		if usage.disk_ok {
			snap.IO[pid] = Transfer{In: uint64(usage.read), Out: uint64(usage.written)}
		}
		snap.Processes[pid] = p
	}
	for pid, t := range s.procs {
		if t.seen != s.scan {
			delete(s.procs, pid)
		}
	}
	// A reused map still holds the processes of an older sample.
	for pid := range snap.Processes {
		if s.procs[pid] == nil {
			delete(snap.Processes, pid)
		}
	}
}

// The list is valid until the next call. sysctl reports the required size
// for a nil buffer and returns ENOMEM if the process table has outgrown it.
func (s *AppleSampler) processList() ([]unix.KinfoProc, error) {
	mib := [...]C.int{C.CTL_KERN, C.KERN_PROC, C.KERN_PROC_ALL}
	for {
		size := C.size_t(len(s.procBuf))
		buf := unsafe.Pointer(unsafe.SliceData(s.procBuf))
		if rc, err := C.sysctl(&mib[0], C.uint(len(mib)), buf, &size, nil, 0); rc != 0 {
			if err != unix.ENOMEM {
				return nil, err
			}
			s.procBuf = nil
			continue
		}
		if buf == nil {
			s.procBuf = make([]byte, size)
			continue
		}
		return unsafe.Slice((*unix.KinfoProc)(buf), int(size)/unix.SizeofKinfoProc), nil
	}
}

// The arguments of another user's process are private, but the path of its executable is not.
func (s *AppleSampler) readCommand(pid int, t *appleProcess, canInspect bool) string {
	for canInspect {
		n := int(C.apple_args(C.int32_t(pid), unsafe.Pointer(&s.commandBuf[0]), C.int32_t(len(s.commandBuf))))
		if n <= 4 {
			break
		}
		if n > len(s.commandBuf) {
			s.commandBuf = make([]byte, n)
			continue
		}
		return commandLine(s.commandBuf[:n], t.command)
	}
	if n := C.proc_pidpath(C.int(pid), unsafe.Pointer(&s.commandBuf[0]), C.PROC_PIDPATHINFO_MAXSIZE); n > 0 {
		return commandText(s.commandBuf[:n], t.command)
	}
	return cleanCommand("[" + unix.ByteSliceToString(t.comm[:]) + "]")
}

// commandLine joins the arguments in place. A KERN_PROCARGS2 record holds the argument count, the
// path of the executable, the arguments and the environment. A NUL ends each string. More NULs
// extend the path to a multiple of 8 bytes, so any NULs after that are empty arguments.
func commandLine(record []byte, previous string) string {
	count := binary.LittleEndian.Uint32(record)
	path, _, _ := bytes.Cut(record[4:], []byte{0})
	args := record[min(len(record), 4+(len(path)/8+1)*8):] // The process can write over its record.
	end := 0
	for range count {
		n := bytes.IndexByte(args[end:], 0)
		if n < 0 {
			end = len(args)
			break
		}
		end += n + 1
	}
	args = bytes.TrimRight(args[:end], "\x00")
	if len(args) == 0 {
		return commandText(path, previous)
	}
	for i, b := range args {
		if b == 0 {
			args[i] = ' '
		}
	}
	return commandText(args, previous)
}

func commandText(raw []byte, previous string) string {
	if string(raw) == previous {
		return previous
	}
	return cleanCommand(string(raw))
}
