package monitor

import (
	"bytes"
	"context"
	"io"
	"maps"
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
}

func passwdEntry(line []byte) (uint32, []byte) {
	name, rest, _ := bytes.Cut(line, []byte(":"))
	_, rest, _ = bytes.Cut(rest, []byte(":"))
	id, rest, _ := bytes.Cut(rest, []byte(":"))
	gid, rest, _ := bytes.Cut(rest, []byte(":"))
	if len(name) == 0 || name[0] == '#' || name[0] == '+' || name[0] == '-' || bytes.Count(rest, []byte(":")) < 2 {
		return 0, nil
	}
	if _, err := strconv.ParseUint(string(gid), 10, 32); err != nil {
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
	if s.lookup.pending == nil {
		s.lookup.pending = make(userNames)
	}
	s.lookup.pending[uid] = id
	return id
}

type userLookup struct {
	pending userNames
	attr    syscall.SysProcAttr
	done    chan userNames
	cancel  context.CancelFunc
}

func (l *userLookup) start() {
	if len(l.pending) == 0 || l.done != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan userNames, 1)
	batch, attr := l.pending, l.attr
	l.pending, l.done, l.cancel = nil, done, cancel
	go func() {
		defer cancel()
		done <- batch.resolve(ctx, attr)
	}()
}

func (batch userNames) resolve(ctx context.Context, attr syscall.SysProcAttr) userNames {
	args := make([]string, 1, len(batch)+1)
	args[0] = "passwd"
	for _, id := range batch {
		args = append(args, id)
	}
	cmd := exec.CommandContext(ctx, "getent", args...)
	attr.Setpgid = true
	cmd.SysProcAttr = &attr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	// Read before Wait so the group remains cancellable even if a wrapper
	// exits first and leaves its child holding the pipe.
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		stdout.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return nil
	}
	data, readErr := io.ReadAll(stdout)
	err = cmd.Wait()
	// getent exits with 2 when only some of the requested keys exist.
	if readErr != nil || ctx.Err() != nil || (err != nil && cmd.ProcessState.ExitCode() != 2) {
		return nil
	}
	for line := range bytes.Lines(data) {
		uid, name := passwdEntry(line)
		if _, requested := batch[uid]; requested && len(name) != 0 {
			batch[uid] = string(name)
		}
	}
	return batch
}

func (s *Sampler) applyUserNames() {
	var names userNames
	select {
	case names = <-s.lookup.done:
		s.lookup.done, s.lookup.cancel = nil, nil
	default:
		return
	}
	if len(names) == 0 {
		return
	}
	maps.Copy(s.users, names)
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
