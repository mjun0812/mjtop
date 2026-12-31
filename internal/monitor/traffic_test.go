package monitor

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestTrafficRates(t *testing.T) {
	now := time.Unix(100, 0)
	prev := Snapshot{Time: now, Processes: map[int]Process{1: {Start: 4}, 2: {Start: 5}}, IO: map[int]Transfer{1: {In: 10, Out: 20}, 2: {In: 1}}}
	cur := Snapshot{Time: now.Add(2 * time.Second), Processes: map[int]Process{1: {Start: 4}, 2: {Start: 6}}, IO: map[int]Transfer{1: {In: 14, Out: 30}, 2: {In: 100}, 3: {In: 100}}}
	cur.MeasureTraffic(&prev)
	if cur.IO[1].Rate != (Rates{2, 5, true}) || cur.IO[2].Rate.Valid || cur.IO[3].Rate.Valid || prev.IO[1].In != 10 {
		t.Fatal(cur.IO)
	}
	for _, p := range []Snapshot{{Time: now}, cur, {Time: now, Processes: prev.Processes, IO: map[int]Transfer{1: {In: 100}}}} {
		cur.MeasureTraffic(&p)
		if cur.IO[1].Rate.Valid {
			t.Fatal(cur.IO)
		}
	}
}

func TestTrafficProcIO(t *testing.T) {
	s, write := procFixture(t)
	write("io", "rchar: 99999\nwchar: 1234\nread_bytes: 4096\nwrite_bytes: 8192\ncancelled_write_bytes: 15\n")
	opts := Options{View: IOView}
	first := s.Sample(opts)
	if got := first.IO[41]; got.In != 4096 || got.Out != 8192 {
		t.Fatal(got)
	}
	write("io", "read_bytes: 8192\nwrite_bytes: 12288\n")
	second := s.Sample(opts)
	fd := s.prevTicks[41].ioFD
	if second.IO[41].In != 8192 || first.IO[41].In != 4096 {
		t.Fatal(first.IO, second.IO)
	}
	if main := s.Sample(Options{}); main.IO != nil {
		t.Fatal(main.IO)
	}
	if fd >= 0 {
		var stat syscall.Stat_t
		if err := syscall.Fstat(fd, &stat); err != syscall.EBADF {
			t.Fatal("I/O file remained open")
		}
	}
	opts.Reuse = first.Buffers()
	write("io", "read_bytes: 9000\n")
	if third := s.Sample(opts); len(third.IO) != 0 || second.IO[41].In != 8192 {
		t.Fatal(third.IO, second.IO)
	}
}

func TestTrafficIORetry(t *testing.T) {
	for _, tc := range []string{"open", "read", "force", "reopen", "reuse", "missing"} {
		t.Run(tc, func(t *testing.T) {
			s, write := procFixture(t)
			opts := Options{View: IOView}
			var prev Snapshot
			sample := func(sec int64) Snapshot {
				snap := Snapshot{Time: time.Unix(sec, 0)}
				s.readProcesses(&snap, opts)
				snap.MeasureTraffic(&prev)
				prev = snap
				return snap
			}
			path := s.root + "/41/io"
			switch {
			case tc == "read":
				denyIORead(t, path)
			case tc != "missing":
				if err := os.WriteFile(path, []byte("read_bytes: 1\nwrite_bytes: 2\n"), 0); err != nil {
					t.Fatal(err)
				}
				if _, err := os.ReadFile(path); err == nil {
					t.Skip("requires a user subject to file permissions")
				} else if !os.IsPermission(err) {
					t.Fatal(err)
				}
			}
			// PID 41 starts a new five-second refresh window at 1009.
			if got := sample(1009); len(got.IO) != 0 || len(got.Processes) != 1 {
				t.Fatal(got.IO)
			}
			if tc != "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			write("io", "read_bytes: 10\nwrite_bytes: 20\n")
			sec := int64(1010)
			switch tc {
			case "open", "read":
				for ; sec < 1014; sec++ {
					if got := sample(sec); len(got.IO) != 0 {
						t.Fatalf("retried denied I/O early at %d", sec)
					}
				}
			case "force":
				opts.Force = true
			case "reopen":
				opts.View = MainView
				sample(sec)
				opts.View = IOView
				sec++
			case "reuse":
				write("stat", procStat("worker", 100, 501, 8, 123))
			}
			if got := sample(sec).IO[41]; got.In != 10 || got.Rate.Valid {
				t.Fatal("expected a fresh baseline", got)
			}
			opts.Force = false
			write("io", "read_bytes: 13\nwrite_bytes: 25\n")
			if got := sample(sec + 1).IO[41].Rate; got != (Rates{3, 5, true}) {
				t.Fatal(got)
			}
		})
	}
}

func denyIORead(t *testing.T, path string) {
	t.Helper()
	// Without CAP_SYS_ADMIN, Linux normally lets us open our own stack
	// but denies the read. This exercises the failure after a successful open.
	f, err := os.Open("/proc/self/stack")
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	var buf [1]byte
	if _, err := f.ReadAt(buf[:], 0); !os.IsPermission(err) {
		t.Skip("requires a kernel that denies reading /proc/self/stack")
	}
	stack, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/proc/self/stack", path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range fds {
			if info, err := os.Stat("/proc/self/fd/" + fd.Name()); err == nil && os.SameFile(stack, info) {
				t.Fatal("descriptor left open after a denied read")
			}
		}
	})
}

func TestTrafficInterfaceReset(t *testing.T) {
	prev := Snapshot{Time: time.Unix(10, 0), Interfaces: map[string]Interface{"eth0": {Index: 1, Transfer: Transfer{In: 1, Out: 9}}}}
	cur := Snapshot{Time: time.Unix(11, 0)}
	for _, nic := range []Interface{{Index: 2, Transfer: Transfer{In: 10, Out: 20}}, {Index: 1, Transfer: Transfer{In: 10, Out: 1}}} {
		cur.Interfaces = map[string]Interface{"eth0": nic}
		cur.MeasureTraffic(&prev)
		if cur.Interfaces["eth0"].Rate.Valid {
			t.Fatal(cur.Interfaces)
		}
	}
}

func TestTrafficCollection(t *testing.T) {
	s := New()
	defer s.Close()
	normal := s.Sample(Options{})
	if normal.IO != nil || normal.Interfaces != nil {
		t.Fatal("unexpected traffic collection")
	}
	io := s.Sample(Options{View: IOView})
	if _, ok := io.IO[os.Getpid()]; !ok || io.Interfaces != nil {
		t.Fatal("cannot read own I/O")
	}
	net := s.Sample(Options{View: NetworkView})
	if len(net.Interfaces) == 0 || net.IO != nil {
		t.Fatal("no interfaces")
	}
	next := s.Sample(Options{View: NetworkView})
	next.MeasureTraffic(&net)
	for name, n := range next.Interfaces {
		if name != "" && n.Rate.Valid && n.Up && n.Address.IsValid() {
			return
		}
	}
	t.Fatal(next.Interfaces)
}

func BenchmarkTrafficSample(b *testing.B) {
	s := New()
	defer s.Close()
	for _, tc := range []struct {
		name string
		view HostView
	}{{"Main", MainView}, {"IO", IOView}, {"Network", NetworkView}} {
		b.Run(tc.name, func(b *testing.B) {
			opts := Options{View: tc.view, VisiblePIDs: map[int]bool{os.Getpid(): true}}
			var prev Snapshot
			sample := func() {
				snap := s.Sample(opts)
				snap.MeasureTraffic(&prev)
				opts.Reuse = prev.Buffers()
				prev = snap
			}
			sample()
			sample()
			b.ReportAllocs()
			for b.Loop() {
				sample()
			}
		})
	}
}
