package ui

import (
	"reflect"
	"syscall"
	"testing"
	"time"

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
	for _, mode := range []string{"Default", "Filter", "Tree", "FilteredTree", "GPUTree", "IO", "Network"} {
		b.Run(mode, func(b *testing.B) {
			s := s
			v := newView()
			var previous map[int]monitor.Transfer
			if mode == "IO" {
				v.selectView(monitor.IOView)
				s.IO = make(map[int]monitor.Transfer, len(s.Processes))
				previous = make(map[int]monitor.Transfer, len(s.Processes))
				for pid := range s.Processes {
					s.IO[pid] = monitor.Transfer{In: uint64(pid%117) * 4096}
					previous[pid] = monitor.Transfer{}
				}
			}
			if mode == "Network" {
				v.selectView(monitor.NetworkView)
				s.Interfaces = map[string]monitor.Interface{"eth0": {Index: 1}, "lo": {Index: 2}}
			}
			if mode == "Filter" || mode == "FilteredTree" {
				v.host.query = "train"
			}
			v.host.tree = mode == "Tree" || mode == "FilteredTree"
			v.gpu.tree = mode == "GPUTree"
			before := s
			before.IO = previous
			before.Time = s.Time.Add(-time.Second)
			if mode == "Network" {
				before.Interfaces = map[string]monitor.Interface{"eth0": {Index: 1}, "lo": {Index: 2}}
			}
			v.update(before)
			v.update(s)
			b.ReportAllocs()
			var start, end syscall.Rusage
			syscall.Getrusage(syscall.RUSAGE_SELF, &start)
			for b.Loop() {
				v.snap = before
				v.update(s)
			}
			syscall.Getrusage(syscall.RUSAGE_SELF, &end)
			cpu := end.Utime.Nano() + end.Stime.Nano() - start.Utime.Nano() - start.Stime.Nano()
			b.ReportMetric(float64(cpu)/float64(b.N), "cpu-ns/op")
			b.ReportMetric(float64(reflect.TypeOf(row{}).Size()), "B/row")
		})
	}
}
