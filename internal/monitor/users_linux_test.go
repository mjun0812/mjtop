package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func ownerFixture(t *testing.T, script string) (*Sampler, string, string) {
	t.Helper()
	s, _ := procFixture(t)
	// Model a host where the process owner has no local passwd entry.
	s.users[123456789] = "local"
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("DIR", dir)
	if script != "" {
		program := "#!/bin/sh\necho \"$@\" >> \"$DIR/calls\"\n" + script
		if err := os.WriteFile(filepath.Join(dir, "getent"), []byte(program), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return s, strconv.Itoa(os.Getuid()), dir
}

func waitForOwner(t *testing.T, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if ready() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("owner lookup did not complete")
}

func TestProcessUsersCurrent(t *testing.T) {
	s, uid, _ := ownerFixture(t, `echo "remote:x:$2:1::/:/bin/sh"`)
	s.uid = uint32(os.Getuid())
	t.Setenv("USER", "inherited-name")
	// Run the same check as a local account and as a UID absent from passwd.
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		t.Fatal(err)
	}
	want := "remote"
	for line := range strings.Lines(string(passwd)) {
		if fields := strings.Split(line, ":"); len(fields) == 7 && fields[2] == uid {
			want = fields[0]
			break
		}
	}
	first := s.Sample(Options{Force: true})
	if first.Processes[41].User != want && first.Processes[41].User != uid {
		t.Fatalf("inherited an unrelated username: %q", first.Processes[41].User)
	}
	waitForOwner(t, func() bool {
		snap := s.Sample(Options{})
		return snap.User == want && snap.Processes[41].User == want
	})
}

func TestProcessUsersBatch(t *testing.T) {
	s, uid, dir := ownerFixture(t, `echo "remote:x:$OWNER:1::/:/bin/sh"
echo "unrequested:x:123456789:1::/:/bin/sh"
echo "badgid:x:987654321:abc::/:/bin/sh"
echo "short:x:987654321:"
exit 2`)
	t.Setenv("OWNER", uid)
	if err := os.Symlink(s.root+"/41", s.root+"/42"); err != nil {
		t.Fatal(err)
	}
	if got := s.processUser(123456789); got != "local" {
		t.Fatalf("local owner: %q", got)
	}
	if got := s.processUser(987654321); got != "987654321" {
		t.Fatalf("unresolved owner: %q", got)
	}
	s.Sample(Options{})
	waitForOwner(t, func() bool {
		snap := s.Sample(Options{})
		return snap.Processes[41].User == "remote" && snap.Processes[42].User == "remote"
	})
	for range 5 {
		if got := s.processUser(123456789); got != "local" {
			t.Fatalf("lookup replaced local owner: %q", got)
		}
		if got := s.processUser(987654321); got != "987654321" {
			t.Fatalf("partial response replaced missing UID: %q", got)
		}
		if p := s.Sample(Options{}).Processes[41]; p.User != "remote" {
			t.Fatalf("lost owner: %q", p.User)
		}
	}
	s.Close()
	got, err := os.ReadFile(dir + "/calls")
	if err != nil || (string(got) != "passwd 987654321 "+uid+"\n" && string(got) != "passwd "+uid+" 987654321\n") {
		t.Fatalf("getent requests: %q, %v", got, err)
	}
}

func TestProcessUsersSlow(t *testing.T) {
	s, uid, dir := ownerFixture(t, `
while [ ! -f "$DIR/release" ]; do /bin/sleep 0.01; done
echo "external:x:$2:1::/:/bin/sh"`)
	first := s.Sample(Options{})
	waitForOwner(t, func() bool {
		_, err := os.Stat(dir + "/calls")
		return err == nil
	})
	s.processUser(987654321)
	next := s.Sample(Options{GPUFields: ProcessUser, HostFields: ProcessUser})
	if next.Processes[41].User != uid || !next.Processes[41].CPU.Valid {
		t.Fatalf("sampling while waiting: %+v", next.Processes[41])
	}
	if err := os.WriteFile(dir+"/release", nil, 0600); err != nil {
		t.Fatal(err)
	}
	waitForOwner(t, func() bool {
		snap := s.Sample(Options{VisiblePIDs: map[int]bool{}})
		return snap.Processes[41].User == "external" && s.processUser(987654321) == "external"
	})
	if calls, err := os.ReadFile(dir + "/calls"); err != nil || string(calls) != "passwd "+uid+"\npasswd 987654321\n" {
		t.Fatalf("requests while resolving: %q, %v", calls, err)
	}
	if first.Processes[41].User != uid || next.Processes[41].User != uid {
		t.Fatal("lookup modified a previous snapshot")
	}
}

func TestProcessUsersUnavailable(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"missing", ""},
		{"failed", `echo "bad:x:$2:1::/:/bin/sh"
exit 1`},
		{"unknown", "exit 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, uid, dir := ownerFixture(t, tc.script)
			s.Sample(Options{})
			waitForOwner(t, func() bool {
				if got := s.Sample(Options{}).Processes[41].User; got != uid {
					t.Fatalf("got owner %q, want UID %q", got, uid)
				}
				return s.lookup.done == nil
			})
			for range 5 {
				if got := s.Sample(Options{}).Processes[41].User; got != uid {
					t.Fatalf("lost numeric owner: %q", got)
				}
			}
			s.Close()
			calls, _ := os.ReadFile(dir + "/calls")
			if tc.script != "" && string(calls) != "passwd "+uid+"\n" {
				t.Fatalf("getent requests: %q", calls)
			}
		})
	}
}

func TestProcessUsersCancel(t *testing.T) {
	for _, tc := range []struct {
		action string
		force  bool
	}{
		{"wait", false},
		{"wait", true},
		{"exit 0", false},
		{"exit 2", true},
	} {
		t.Run(fmt.Sprintf("%s/force=%t", tc.action, tc.force), func(t *testing.T) {
			s, _, dir := ownerFixture(t, `/bin/sleep 8 &
echo $$ $! > "$DIR/pids"
`+tc.action)
			s.Sample(Options{})
			var pid, child int
			waitForOwner(t, func() bool {
				data, _ := os.ReadFile(dir + "/pids")
				_, err := fmt.Sscan(string(data), &pid, &child)
				return err == nil
			})
			if tc.action != "wait" {
				// The wrapper exits while its child still owns the output pipe.
				waitForOwner(t, func() bool { return processStopped(pid) })
			}
			start := time.Now()
			if tc.force {
				s.Sample(Options{Force: true})
			} else {
				s.Close()
			}
			if time.Since(start) > time.Second {
				t.Fatal("cancellation waited for the helper's child")
			}
			waitForOwner(t, func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH })
			waitForOwner(t, func() bool { return processStopped(child) })
		})
	}
}

func processStopped(pid int) bool {
	// A container's PID 1 may not reap orphaned children.
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	return os.IsNotExist(err) || strings.Contains(string(data), "State:\tZ")
}

func TestProcessUsersRetry(t *testing.T) {
	for _, applied := range []bool{false, true} {
		t.Run(fmt.Sprintf("applied=%t", applied), func(t *testing.T) {
			testProcessUsersRetry(t, applied)
		})
	}
}

func testProcessUsersRetry(t *testing.T, applied bool) {
	s, _, dir := ownerFixture(t, `
case " $* " in
    *" 987654321 "*) ;;
    *) exit 2 ;;
esac
if [ -f "$DIR/retry" ]; then
    echo "retry:x:987654321:1::/:/bin/sh"
else
    echo "original:x:987654321:1::/:/bin/sh"
    : > "$DIR/retry"
    exit 2
fi`)
	const id = 987654321
	s.processUser(id)
	s.Sample(Options{})
	waitForOwner(t, func() bool { return len(s.lookup.done) > 0 })
	if applied {
		s.Sample(Options{})
		if got := s.processUser(id); got != "original" {
			t.Fatalf("initial owner: %q", got)
		}
	}
	s.Sample(Options{Force: true})
	if got := s.processUser(id); got != "987654321" {
		t.Fatalf("stale owner after refresh: %q", got)
	}
	waitForOwner(t, func() bool {
		s.Sample(Options{})
		return s.processUser(id) == "retry"
	})
	if calls, err := os.ReadFile(dir + "/calls"); err != nil || strings.Count(string(calls), "987654321") != 2 {
		t.Fatalf("requests after refresh: %q, %v", calls, err)
	}
}
