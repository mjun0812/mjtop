package monitor

// #include <libproc.h>
// #include <sys/param.h>
// #include <sys/sysctl.h>
// #include "apple_darwin_arm64.h"
import "C"

import (
	"bytes"
	"encoding/binary"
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
	// Reading every command line takes several times as long as the rest of
	// the sample, so only do that when a table is searched or sorted by it.
	allCommands := options.Force || (options.HostFields|options.GPUFields)&ProcessCommand != 0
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
		if !same || t.comm != comm || allCommands || options.VisiblePIDs[pid] {
			t.comm, t.command = comm, readCommand(pid, comm[:], s.pathBuf[:])
		}
		p := Process{
			PID: pid, PPID: int(info.Eproc.Ppid), Start: t.start, Nice: int(info.Proc.P_nice),
			User: s.users.lookup(info.Eproc.Ucred.Uid), Command: t.command,
			Age: Num(snap.Time.Sub(time.Unix(0, start)).Seconds()),
		}
		if usage := C.apple_usage(s.c, C.int32_t(pid)); usage.ok {
			p.CPUTime = Num(float64(usage.cpu_nanoseconds) / 1e9)
			if t.cpuTime.Valid && p.CPUTime.Value >= t.cpuTime.Value {
				p.CPU = Num(100 * (p.CPUTime.Value - t.cpuTime.Value) / elapsed)
			}
			p.Resident = Num(float64(usage.resident))
			p.RAM = Num(100 * p.Resident.Value / s.ram)
		}
		t.cpuTime, t.seen = p.CPUTime, s.scan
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
func readCommand(pid int, comm, path []byte) string {
	if args, err := unix.SysctlRaw("kern.procargs2", pid); err == nil && len(args) > 4 {
		return commandLine(args)
	}
	if n := C.proc_pidpath(C.int(pid), unsafe.Pointer(&path[0]), C.uint32_t(len(path))); n > 0 {
		return cleanCommand(string(path[:n]))
	}
	return cleanCommand("[" + unix.ByteSliceToString(comm) + "]")
}

// commandLine joins the arguments in a KERN_PROCARGS2 record. It holds the argument count, the
// path of the executable, the arguments and the environment. A NUL ends each string. More NULs
// extend the path to a multiple of 8 bytes, so any NULs after that are empty arguments.
func commandLine(record []byte) string {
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
		return cleanCommand(string(path))
	}
	return cleanCommand(string(args))
}
