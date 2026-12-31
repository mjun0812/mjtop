package monitor

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unsafe"

	"golang.org/x/sys/unix"
)

func (s *Sampler) readHost(snap *Snapshot) {
	read := func(file string) []byte {
		return readProcFile(&s.hostBuf, s.root+"/"+file)
	}
	h := &snap.Host
	s.readCPUs(read("stat"), h)
	h.RAM, h.Swap = parseMemory(read("meminfo"))
	uptime, _, _ := bytes.Cut(read("uptime"), []byte(" "))
	h.Uptime = decimal(string(uptime))
	i := 0
	for v := range bytes.FieldsSeq(read("loadavg")) {
		h.Load[i] = decimal(string(v))
		i++
		if i == len(h.Load) {
			break
		}
	}
}

func parseMemory(data []byte) (Memory, Memory) {
	var ram, available, swap, free Metric
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		key, rest, _ := bytes.Cut(line, []byte(":"))
		var dst *Metric
		switch string(key) {
		case "MemTotal":
			dst = &ram
		case "MemAvailable":
			dst = &available
		case "SwapTotal":
			dst = &swap
		case "SwapFree":
			dst = &free
		default:
			continue
		}
		field := bytes.TrimSpace(bytes.TrimSuffix(rest, []byte("kB")))
		if v, ok := procUint(field); ok {
			*dst = Num(float64(v) * 1024)
		}
	}
	memory := func(total, unused Metric) Memory {
		m := Memory{Total: total}
		if total.Valid && unused.Valid {
			m.Used = Num(total.Value - unused.Value)
		}
		return m
	}
	return memory(ram, available), memory(swap, free)
}

func decimal(str string) Metric {
	v, err := strconv.ParseFloat(str, 64)
	if err != nil {
		return Metric{}
	}
	return Num(v)
}

// A denied I/O file needs a retry schedule but never holds a descriptor.
const ioDenied = -2

type procTicks struct {
	start, ticks, seen uint64
	dir, comm, command string
	fd, ioFD           int
	*procMetadata
}

// Kernel threads without a user address space need none of these fields.
type procMetadata struct {
	stack     uint64
	cmdFD     int
	user      string
	shared    Metric
	nextCheck int64
	details   ProcessDetails
	hasMemory bool
	fresh     ProcessFields
}

// Leave ample descriptors for GPU devices, the terminal and short-lived reads.
// Above this budget stat is still sampled, with an open/read/close per PID.
func statCacheLimit() int {
	var limit syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit) != nil {
		return 0
	}
	return int(min(limit.Cur/2, 4096))
}

func (s *Sampler) closeProcFiles() {
	for _, t := range s.prevTicks {
		t.close()
	}
	s.prevTicks = nil
}

func (t *procTicks) close() {
	if t.fd >= 0 {
		syscall.Close(t.fd)
	}
	if t.ioFD >= 0 {
		syscall.Close(t.ioFD)
	}
	t.dropMetadata()
}

func (t *procTicks) dropMetadata() {
	if t.procMetadata != nil {
		t.closeCommand()
	}
	t.procMetadata = nil
}

func (t *procTicks) closeCommand() {
	if t.cmdFD >= 0 {
		syscall.Close(t.cmdFD)
		t.cmdFD = -1
	}
}

// Read every top-level entry on every sample. Reuse the scratch space for
// /proc/stat and parse numeric names without allocating one string per PID.
func (s *Sampler) processIDs() ([]int, error) {
	root, err := os.Open(s.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	s.hostBuf.Reset()
	s.hostBuf.Grow(min(128<<10, max(8<<10, 32*len(s.prevTicks))))
	buf := s.hostBuf.AvailableBuffer()
	ids := s.pids[:0]
	for {
		n, err := syscall.ReadDirent(int(root.Fd()), buf[:cap(buf)])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			break
		}
		// Use the target platform's exported dirent layout. No pointers into
		// the syscall buffer survive the iteration.
		const reclen = unsafe.Offsetof(syscall.Dirent{}.Reclen)
		const name = unsafe.Offsetof(syscall.Dirent{}.Name)
		for entries := buf[:n]; len(entries) > 0; {
			size := binary.NativeEndian.Uint16(entries[reclen:])
			id, _, _ := bytes.Cut(entries[name:size], []byte{0})
			entries = entries[size:]
			if len(id) == 0 || id[0] < '0' || id[0] > '9' {
				continue
			}
			if pid, err := strconv.Atoi(string(id)); err == nil {
				ids = append(ids, pid)
			}
		}
	}
	s.pids = ids
	return ids, nil
}

func (s *Sampler) readProcesses(snap *Snapshot, options Options) {
	pids, err := s.processIDs()
	if err != nil {
		snap.HostProcessError = "Cannot read /proc"
		snap.Processes = nil
		s.closeProcFiles()
		return
	}
	if s.prevTicks == nil {
		s.prevTicks = make(map[int]*procTicks, len(pids))
	}
	if snap.Processes == nil {
		snap.Processes = make(map[int]Process, len(pids))
	}
	if options.View == IOView {
		snap.prepareIO(options.Reuse.IO, len(pids))
	}
	hostFields := options.HostFields
	if options.Force || options.VisiblePIDs == nil {
		hostFields = allProcessFields
	}
	var stat [4096]byte
	var kernelUser string
	elapsed := snap.Time.Sub(s.prevTime).Seconds()
	now, previous := snap.Time.Unix(), s.prevTime.Unix()
	s.scan++
	for _, pid := range pids {
		t := s.prevTicks[pid]
		if t == nil {
			t = &procTicks{dir: s.root + "/" + strconv.Itoa(pid), fd: -1, ioFD: -1}
			s.prevTicks[pid] = t
		}
		rec, ok := parseStat(t.readStat(stat[:], s.statLimit))
		if !ok {
			continue
		}
		p := rec.Process
		p.PID = pid
		if p.KernelThread {
			snap.Host.KernelThreads++
		} else {
			snap.Host.Tasks++
			// num_threads includes the process leader already counted in Tasks.
			snap.Host.Threads += max(0, rec.threads-1)
		}
		p.CPUTime = Num(float64(rec.ticks) / s.hz)
		same := t.seen != 0 && t.start == p.Start
		if same && elapsed > 0 && rec.ticks >= t.ticks {
			p.CPU = Num(100 * float64(rec.ticks-t.ticks) / s.hz / elapsed)
		}
		if up := snap.Host.Uptime; up.Valid {
			p.Age = Num(max(0, up.Value-float64(p.Start)/s.hz))
		}
		hasMemory := p.Virtual.Value > 0
		nameChanged := !same || t.comm != string(rec.comm)
		refresh := (now+int64(pid))/5 != (previous+int64(pid))/5
		if nameChanged {
			t.comm = string(rec.comm)
		}
		if p.KernelThread && !hasMemory {
			// Linux task_dump_owner assigns PF_KTHREAD the same global UID.
			// Resolve its namespace mapping once per scan, without assuming "root".
			if kernelUser == "" {
				var info syscall.Stat_t
				if syscall.Stat(t.dir, &info) == nil {
					kernelUser = s.users.lookup(info.Uid)
				}
			}
			if nameChanged || t.procMetadata != nil {
				t.dropMetadata()
				t.command = cleanCommand("[" + t.comm + "]")
			}
			p.User = kernelUser
		} else {
			changed := nameChanged || t.procMetadata == nil || t.stack != rec.stack || t.hasMemory != hasMemory
			if changed {
				t.dropMetadata()
				t.procMetadata = &procMetadata{stack: rec.stack, hasMemory: hasMemory, cmdFD: -1}
			}
			shown := options.VisiblePIDs[pid]
			requested := hostFields
			if shown {
				requested = allProcessFields
			}
			// Keep cmdline open only for rows read every second. The first
			// pass reserves descriptors for stat across the entire PID list.
			keepCommand := !changed && requested&ProcessCommand != 0
			if !keepCommand {
				t.closeCommand()
			}
			// Partial reads never postpone the staggered five-second refresh.
			t.fresh = requested
			if changed || refresh {
				t.fresh = allProcessFields
			}
			if t.fresh&(ProcessUser|ProcessCommand) != 0 {
				s.readIdentity(t, &p, t.fresh, shown, keepCommand, now)
			}
			if hasMemory && t.fresh&ProcessShared != 0 {
				// statm has just seven counters. One read is sufficient.
				fd := -1
				resident, shared := parseStatm(readCached(&fd, t.dir, "/statm", stat[:], 0))
				t.shared = shared
				// Use statm's paired RES and SHR for display or SHR sorting.
				// Otherwise keep the fresh RSS from stat even if statm is missing.
				if requested&ProcessShared != 0 {
					p.Resident = resident
				}
			}
			p.User, p.ProcessDetails, p.Shared = t.user, t.details, t.shared
		}
		p.Command = t.command
		if !hasMemory {
			p.Resident, p.Shared = Num(0), Num(0)
		}
		if total := snap.Host.RAM.Total; p.Resident.Valid && total.Valid && total.Value > 0 {
			p.RAM = Num(100 * p.Resident.Value / total.Value)
		}
		t.start, t.ticks, t.seen = p.Start, rec.ticks, s.scan
		if t.ioFD != -1 && (snap.IO == nil || !same) {
			if t.ioFD >= 0 {
				syscall.Close(t.ioFD)
			}
			t.ioFD = -1
		}
		if snap.IO != nil && (t.ioFD != ioDenied || refresh || options.Force) {
			limit := 0
			if same {
				limit = s.statLimit
			}
			data, err := readCachedWithError(&t.ioFD, t.dir, "/io", stat[:], limit)
			if err == syscall.EACCES || err == syscall.EPERM {
				t.ioFD = ioDenied
			} else if io, ok := parseIO(data); ok {
				snap.IO[pid] = io
			}
		}
		snap.Processes[pid] = p
	}
	for pid, t := range s.prevTicks {
		if t.seen != s.scan {
			t.close()
			delete(s.prevTicks, pid)
		}
	}
	// A returned UI map may be several samples old. Keep entries in place
	// for live PIDs: clearing the map would free every indirect Process value.
	for pid := range snap.Processes {
		if s.prevTicks[pid] == nil {
			delete(snap.Processes, pid)
		}
	}
	if extra := options.GPUFields &^ hostFields; extra != 0 {
		s.refreshGPUIdentities(snap, extra, options.GPUAncestorFields&extra)
	}
	s.prevTime = snap.Time
}

func parseIO(data []byte) (Transfer, bool) {
	// rchar/wchar include pipes and cache hits. Only count storage I/O.
	var io Transfer
	var read, written bool
	for line := range bytes.Lines(data) {
		key, value, _ := bytes.Cut(line, []byte(":"))
		switch string(key) {
		case "read_bytes":
			io.In, read = procUint(bytes.TrimSpace(value))
		case "write_bytes":
			io.Out, written = procUint(bytes.TrimSpace(value))
		}
	}
	return io, read && written
}

// Resolve this sample's GPU clients and parents after the stat pass. Searching
// matches only clients, while tree sorting also compares their ancestors.
func (s *Sampler) refreshGPUIdentities(snap *Snapshot, extra, ancestors ProcessFields) {
	needs := make(map[int]ProcessFields)
	for _, g := range snap.GPUs {
		for pid := range g.Clients {
			needs[pid] |= extra
			if ancestors == 0 {
				continue
			}
			for parent := snap.Processes[pid].PPID; parent != 0 && needs[parent]&ancestors == 0; {
				needs[parent] |= ancestors
				parent = snap.Processes[parent].PPID
			}
		}
	}
	for pid, fields := range needs {
		t := s.prevTicks[pid]
		if t == nil || t.procMetadata == nil {
			continue
		}
		missing := fields &^ t.fresh
		if missing == 0 {
			continue
		}
		p := snap.Processes[pid]
		s.readIdentity(t, &p, missing, false, false, snap.Time.Unix())
		t.fresh |= missing
		p.User, p.Command = t.user, t.command
		snap.Processes[pid] = p
	}
}

// Pread at zero regenerates the single stat record. A procfs descriptor for
// an exited task cannot follow a reused PID, so retry through the current path.
func (t *procTicks) readStat(buf []byte, limit int) []byte {
	return readCached(&t.fd, t.dir, "/stat", buf, limit)
}

func readCached(cached *int, dir, name string, buf []byte, limit int) []byte {
	data, _ := readCachedWithError(cached, dir, name, buf, limit)
	return data
}

func readCachedWithError(cached *int, dir, name string, buf []byte, limit int) ([]byte, error) {
	if *cached >= 0 {
		if n, err := syscall.Pread(*cached, buf, 0); err == nil && n > 0 {
			return buf[:n], nil
		}
		syscall.Close(*cached)
	}
	*cached = -1
	fd, err := openSampleFile(dir, name, buf)
	if err != nil {
		return nil, err
	}
	n, err := syscall.Pread(fd, buf, 0)
	if err != nil || n == 0 {
		syscall.Close(fd)
		return nil, err
	}
	if fd < limit {
		*cached = fd
	} else {
		syscall.Close(fd)
	}
	return buf[:n], nil
}

func openSampleFile(dir, name string, buf []byte) (int, error) {
	const flags = syscall.O_RDONLY | syscall.O_CLOEXEC
	if runtime.GOOS != "linux" {
		return syscall.Open(dir+name, flags, 0)
	}
	// syscall.Open allocates a NUL-terminated path even on permission failures.
	// The read buffer is free until openat returns.
	path := append(buf[:0], dir...)
	path = append(path, name...)
	path = append(path, 0)
	cwd := unix.AT_FDCWD
	fd, _, errno := syscall.Syscall6(unix.SYS_OPENAT, uintptr(cwd), uintptr(unsafe.Pointer(&path[0])), flags, 0, 0, 0)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

func (s *Sampler) readIdentity(t *procTicks, p *Process, fields ProcessFields, shown, keepCommand bool, now int64) {
	if fields&ProcessUser != 0 {
		var info syscall.Stat_t
		t.user = ""
		if err := syscall.Stat(t.dir, &info); err == nil {
			t.user = s.users.lookup(info.Uid)
			if t.hasMemory && shown && now >= t.nextCheck {
				p.readDetails(t.dir, info.Uid, &s.hostBuf)
				t.details, t.nextCheck = p.ProcessDetails, now+5
			}
		}
	}
	if fields&ProcessCommand == 0 {
		return
	}
	var cmd []byte
	if t.hasMemory {
		cmd = t.readCommand(&s.hostBuf, keepCommand, s.statLimit)
	}
	if len(cmd) == 0 {
		t.command = cleanCommand("[" + t.comm + "]")
		return
	}
	// Normalize argv separators in the scratch buffer before comparing.
	cmd = bytes.TrimRight(cmd, "\x00")
	for i, c := range cmd {
		if c == 0 {
			cmd[i] = ' '
		}
	}
	if t.command != string(cmd) {
		t.command = cleanCommand(string(cmd))
	}
}

func (t *procTicks) readCommand(buf *bytes.Buffer, keep bool, limit int) []byte {
	if t.cmdFD < 0 {
		fd, err := syscall.Open(t.dir+"/cmdline", syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil
		}
		t.cmdFD = fd
	}
	cmd := readContents(buf, t.cmdFD)
	if !keep || cmd == nil || t.cmdFD >= limit {
		t.closeCommand()
	}
	return cmd
}

func cleanCommand(cmd string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, cmd)
}

// Only PIDs visible in either table need these extra procfs reads.
func (p *Process) readDetails(dir string, uid uint32, buf *bytes.Buffer) {
	if uid != 0 {
		status := readProcFile(buf, dir+"/status")
		if _, rest, ok := bytes.Cut(status, []byte("CapPrm:")); ok {
			value, _, _ := bytes.Cut(rest, []byte{'\n'})
			caps, _ := strconv.ParseUint(string(bytes.TrimSpace(value)), 16, 64)
			p.Elevated = caps != 0
		}
	}
	exe, err := os.Readlink(dir + "/exe")
	if err != nil {
		return
	}
	p.ExeDeleted = strings.HasSuffix(exe, " (deleted)")
	if p.ExeDeleted || p.Age.Value < 10 {
		return
	}
	f, err := os.Open(dir + "/maps")
	if err != nil {
		return
	}
	defer f.Close()
	// A GPU worker can have a large maps file. Stream it using the same
	// scratch space as stat and stop at the first deleted executable mapping.
	buf.Reset()
	buf.Grow(8192)
	lines := bufio.NewScanner(f)
	lines.Buffer(buf.AvailableBuffer(), bufio.MaxScanTokenSize)
	for lines.Scan() {
		line := lines.Bytes()
		if !bytes.HasSuffix(line, []byte(" (deleted)")) {
			continue
		}
		fields := bytes.Fields(line)
		if len(fields) < 7 || len(fields[1]) < 3 || fields[1][2] != 'x' || bytes.Equal(fields[4], []byte("0")) {
			continue
		}
		path := fields[5]
		if path[0] == '/' && !bytes.HasPrefix(path, []byte("/memfd:")) && !bytes.Equal(path, []byte("/dev/zero")) {
			p.LibDeleted = true
			return
		}
	}
}

// Procfs files report size zero. Reuse one buffer without a size probe
// for each file, and still read long command lines in full.
func readProcFile(buf *bytes.Buffer, path string) []byte {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	defer syscall.Close(fd)
	return readContents(buf, fd)
}

func readContents(buf *bytes.Buffer, fd int) []byte {
	buf.Reset()
	for {
		buf.Grow(512)
		tail := buf.AvailableBuffer()
		n, err := syscall.Pread(fd, tail[:cap(tail)], int64(buf.Len()))
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil
		}
		if n == 0 {
			return buf.Bytes()
		}
		buf.Write(tail[:n])
	}
}

// Keep RES, SHR and MEM% on the same accounting basis as htop. The RSS
// counter in stat may differ from the resident count in statm.
func parseStatm(data []byte) (resident, shared Metric) {
	var fields [3][]byte
	if !firstFields(data, fields[:]) {
		return Metric{}, Metric{}
	}
	pageBytes := func(field []byte) Metric {
		pages, ok := procUint(field)
		if !ok {
			return Metric{}
		}
		return Num(float64(pages) * float64(os.Getpagesize()))
	}
	return pageBytes(fields[1]), pageBytes(fields[2])
}

// procUint parses the unsigned decimal fields shared by procfs counters.
// Only fields with 20 or more digits can overflow a uint64.
func procUint(field []byte) (uint64, bool) {
	if len(field) >= 20 {
		v, err := strconv.ParseUint(string(field), 10, 64)
		return v, err == nil
	}
	var v uint64
	for _, c := range field {
		digit := c - '0'
		if digit > 9 {
			return 0, false
		}
		v = v*10 + uint64(digit)
	}
	return v, len(field) > 0
}

func firstFields(data []byte, dst [][]byte) bool {
	// Only the ASCII numeric columns of procfs records reach this point.
	for i := range dst {
		for len(data) > 0 && data[0] <= ' ' {
			data = data[1:]
		}
		if len(data) == 0 {
			return false
		}
		n := 1
		for n < len(data) && data[n] > ' ' {
			n++
		}
		dst[i], data = data[:n], data[n:]
	}
	return true
}

type userNames map[uint32]string

func (u userNames) lookup(uid uint32) string {
	if name, ok := u[uid]; ok {
		return name
	}
	name := strconv.FormatUint(uint64(uid), 10)
	if account, err := user.LookupId(name); err == nil {
		name = account.Username
	}
	u[uid] = name
	return name
}

type statRecord struct {
	Process
	comm         []byte
	threads      int
	ticks, stack uint64
}

func parseStat(data []byte) (statRecord, bool) {
	// comm can contain spaces and ')' so field 3 starts after the last ')'.
	left := bytes.IndexByte(data, '(')
	if left < 0 {
		return statRecord{}, false
	}
	right := left
	for {
		i := bytes.IndexByte(data[right+1:], ')')
		if i < 0 {
			break
		}
		right += i + 1
	}
	if right == left {
		return statRecord{}, false
	}
	// Field 28 (startstack), when accessible, also helps detect exec.
	var f [26][]byte
	firstFields(data[right+1:], f[:])
	var fields [6]uint64
	for i, n := range [...]int{4, 14, 15, 20, 22, 23} {
		v, ok := procUint(f[n-3])
		if !ok {
			return statRecord{}, false
		}
		fields[i] = v
	}
	priority, errPri := strconv.Atoi(string(f[18-3]))
	nice, errNice := strconv.Atoi(string(f[19-3]))
	if errPri != nil || errNice != nil {
		return statRecord{}, false
	}
	const pfKthread = 0x00200000 // Linux PF_KTHREAD
	flags, _ := strconv.ParseUint(string(f[9-3]), 10, 32)
	p := Process{
		PPID: int(fields[0]), Start: fields[4], State: string(f[0]), Priority: priority,
		Nice: nice, Virtual: Num(float64(fields[5])), KernelThread: flags&pfKthread != 0,
	}
	var stack uint64
	if fields[5] > 0 {
		if rss, ok := procUint(f[24-3]); ok {
			p.Resident = Num(float64(rss) * float64(os.Getpagesize()))
		}
		stack, _ = procUint(f[28-3])
	}
	return statRecord{
		Process: p, comm: data[left+1 : right], threads: int(fields[3]),
		ticks: fields[1] + fields[2], stack: stack,
	}, true
}
