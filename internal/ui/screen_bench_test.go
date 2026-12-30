package ui

import (
	"fmt"
	"io"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"mjtop/internal/monitor"
)

// Exercise the actual terminal encoder and diff, without requiring a TTY.
type benchTTY struct {
	size    tcell.WindowSize
	done    chan struct{}
	written int
}

func (t *benchTTY) Start() error                          { return nil }
func (t *benchTTY) Stop() error                           { return nil }
func (t *benchTTY) Close() error                          { return nil }
func (t *benchTTY) Drain() error                          { close(t.done); return nil }
func (t *benchTTY) NotifyResize(func())                   {}
func (t *benchTTY) WindowSize() (tcell.WindowSize, error) { return t.size, nil }
func (t *benchTTY) Read([]byte) (int, error)              { <-t.done; return 0, io.EOF }
func (t *benchTTY) Write(buf []byte) (int, error)         { t.written += len(buf); return len(buf), nil }

func BenchmarkScreen(b *testing.B) {
	b.Setenv("LC_ALL", "C.UTF-8")
	b.Setenv("NO_COLOR", "")
	b.Setenv("TERM", "xterm-256color")
	for _, tc := range []struct{ w, h, cores, gpus int }{
		{40, 24, 32, 2}, {148, 82, 32, 2}, {165, 82, 256, 8},
	} {
		b.Run(fmt.Sprintf("%dx%d", tc.w, tc.h), func(b *testing.B) {
			f := coreFixture(tc.cores, tc.gpus)
			for i := range 64 {
				p := f.Processes[1290456]
				p.PID = 10000 + i
				p.CPU = monitor.Num(float64(64 - i))
				f.Processes[p.PID] = p
			}
			v := newView()
			for i := range 180 {
				f.Time = f.Time.Add(time.Second)
				f.Host.CPU = monitor.Num(float64(i % 50))
				v.update(f)
			}
			tty := &benchTTY{size: tcell.WindowSize{Width: tc.w, Height: tc.h}, done: make(chan struct{})}
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			screen, err := newScreen(tty)
			if err != nil {
				b.Fatal(err)
			}
			if err := screen.Init(); err != nil {
				b.Fatal(err)
			}
			b.Cleanup(screen.Fini)
			frame := func() {
				f.Time = f.Time.Add(time.Second)
				sec := int(f.Time.Unix())
				f.Host.CPU = monitor.Num(float64(sec % 50))
				for i := range f.Host.Cores {
					f.Host.Cores[i].Usage = monitor.Num(float64((sec + i) % 101))
				}
				for i := range f.GPUs {
					f.GPUs[i].Util = monitor.Num(float64((sec + i) % 100))
				}
				v.update(f)
				v.draw(screen)
				screen.Show()
			}
			frame()
			frame()
			runtime.GC()
			runtime.ReadMemStats(&after)
			b.ReportAllocs()
			tty.written = 0
			var start, end syscall.Rusage
			syscall.Getrusage(syscall.RUSAGE_SELF, &start)
			for b.Loop() {
				frame()
			}
			syscall.Getrusage(syscall.RUSAGE_SELF, &end)
			cpu := end.Utime.Nano() + end.Stime.Nano() - start.Utime.Nano() - start.Stime.Nano()
			b.ReportMetric(float64(cpu)/float64(b.N), "cpu-ns/op")
			b.ReportMetric(float64(tty.written)/float64(b.N), "terminal-B/op")
			b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)), "live-B")
		})
	}
}
