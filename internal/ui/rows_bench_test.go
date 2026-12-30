package ui

import (
	"reflect"
	"syscall"
	"testing"

	"mjtop/internal/monitor"
)

func BenchmarkRows3200(b *testing.B) {
	s := coreFixture(256, 8)
	s.Processes = make(map[int]monitor.Process, 3200)
	for i := range 3200 {
		p := monitor.Process{PID: 10000 + i, PPID: 10000 + i/8, User: "alice", Command: "[kworker/1:2]", CPU: monitor.Num(0)}
		if i == 0 {
			p.PPID = 0
		}
		if i%4 == 0 {
			p.Command = "/opt/train/bin/python train.py --batch 4096"
			p.CPU = monitor.Num(float64(i*73%117) / 10)
		}
		s.Processes[p.PID] = p
	}
	for i := range s.GPUs {
		s.GPUs[i].Clients = map[int]monitor.Client{10000 + i*4: {Memory: monitor.Num(1 << 30)}}
	}
	for _, mode := range []string{"Default", "Filter", "Tree", "FilteredTree", "GPUTree"} {
		b.Run(mode, func(b *testing.B) {
			v := newView()
			if mode == "Filter" || mode == "FilteredTree" {
				v.host.query = "train"
			}
			v.host.tree = mode == "Tree" || mode == "FilteredTree"
			v.gpu.tree = mode == "GPUTree"
			v.update(s)
			b.ReportAllocs()
			var start, end syscall.Rusage
			syscall.Getrusage(syscall.RUSAGE_SELF, &start)
			for b.Loop() {
				v.update(s)
			}
			syscall.Getrusage(syscall.RUSAGE_SELF, &end)
			cpu := end.Utime.Nano() + end.Stime.Nano() - start.Utime.Nano() - start.Stime.Nano()
			b.ReportMetric(float64(cpu)/float64(b.N), "cpu-ns/op")
			b.ReportMetric(float64(reflect.TypeOf(row{}).Size()), "B/row")
		})
	}
}
