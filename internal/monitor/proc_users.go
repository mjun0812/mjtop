package monitor

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// Read local accounts once per cache lifetime. With cgo, even a single
// os/user.LookupId can wait on a network directory in the sampling loop.
func (u userNames) loadLocal() {
	data, _ := os.ReadFile("/etc/passwd")
	for line := range bytes.Lines(data) {
		uid, name := passwdEntry(bytes.TrimSpace(line))
		if len(name) != 0 && u[uid] == "" {
			u[uid] = string(name)
		}
	}
	uid := uint32(os.Getuid())
	if name := os.Getenv("USER"); name != "" && u[uid] == "" {
		u[uid] = name
	}
}

func passwdEntry(line []byte) (uint32, []byte) {
	name, rest, _ := bytes.Cut(line, []byte(":"))
	_, rest, _ = bytes.Cut(rest, []byte(":"))
	id, _, ok := bytes.Cut(rest, []byte(":"))
	if !ok || len(name) == 0 || name[0] == '#' || name[0] == '+' || name[0] == '-' {
		return 0, nil
	}
	uid, err := strconv.ParseUint(string(id), 10, 32)
	if err != nil {
		return 0, nil
	}
	return uint32(uid), name
}

func (s *Sampler) processUser(uid uint32) string {
	if name, ok := s.users[uid]; ok {
		return name
	}
	// The numeric entry also deduplicates requests and caches negative results.
	id := strconv.FormatUint(uint64(uid), 10)
	s.users[uid] = id
	s.lookup.pending = append(s.lookup.pending, id)
	return id
}

type userLookup struct {
	pending []string
	attr    syscall.SysProcAttr
	done    chan []byte
	cancel  context.CancelFunc
}

func (l *userLookup) start() {
	if len(l.pending) == 0 || l.done != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan []byte, 1)
	ids, attr := l.pending, l.attr
	l.pending, l.done, l.cancel = nil, done, cancel
	go func() {
		defer cancel()
		cmd := exec.CommandContext(ctx, "getent", append([]string{"passwd"}, ids...)...)
		// A getent wrapper can leave a child holding the output pipe open.
		attr.Setpgid = true
		cmd.SysProcAttr = &attr
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = 100 * time.Millisecond
		var out bytes.Buffer
		cmd.Stdout = &out
		err := cmd.Run()
		// getent exits with 2 when only some of the requested keys exist.
		if err != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2) {
			done <- nil
			return
		}
		done <- out.Bytes()
	}()
}

func (s *Sampler) applyUserNames() {
	var data []byte
	select {
	case data = <-s.lookup.done:
		s.lookup.done, s.lookup.cancel = nil, nil
	default:
		return
	}
	if len(data) == 0 {
		return
	}
	for line := range bytes.Lines(data) {
		if uid, name := passwdEntry(line); len(name) != 0 {
			s.users[uid] = string(name)
		}
	}
	// Offscreen rows reuse metadata for five seconds. Update the cached
	// strings between snapshots without another stat of every process.
	for _, t := range s.prevTicks {
		if t.procMetadata != nil && t.user != "" {
			t.user = s.users[t.uid]
		}
	}
}

func (l *userLookup) stop() {
	l.pending = nil
	if l.cancel != nil {
		l.cancel()
		<-l.done
		l.done, l.cancel = nil, nil
	}
}
