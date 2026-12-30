// This experiment compares only PID enumeration with BenchmarkLiveProcfs/List.
// It never runs in mjtop. Run on the host, in the initial PID namespace.
package taskiter

import (
	"bytes"
	"encoding/binary"
	"os"
	"slices"
	"testing"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
)

func taskSpec(t testing.TB) *ebpf.ProgramSpec {
	t.Helper()
	spec, err := ebpf.LoadCollectionSpec("task.o")
	if err != nil {
		t.Fatal(err)
	}
	p := spec.Programs["list_pids"]
	if p == nil || p.Type != ebpf.Tracing || p.AttachType != ebpf.AttachTraceIter || p.AttachTo != "task" {
		t.Fatal("expected an iter/task program")
	}
	return p
}

func TestTaskObject(t *testing.T) {
	taskSpec(t)
}

func BenchmarkTaskPIDs(b *testing.B) {
	prog, err := ebpf.NewProgram(taskSpec(b))
	if err != nil {
		b.Fatal(err)
	}
	defer prog.Close()
	it, err := link.AttachIter(link.IterOptions{Program: prog})
	if err != nil {
		b.Fatal(err)
	}
	defer it.Close()

	var buf bytes.Buffer
	var ids []int
	read := func() {
		r, err := it.Open()
		if err != nil {
			b.Fatal(err)
		}
		buf.Reset()
		_, err = buf.ReadFrom(r)
		r.Close()
		if err != nil {
			b.Fatal(err)
		}
		if buf.Len()%4 != 0 {
			b.Fatal("truncated PID record")
		}
		ids = ids[:0]
		for data := buf.Bytes(); len(data) != 0; data = data[4:] {
			ids = append(ids, int(binary.NativeEndian.Uint32(data)))
		}
	}
	read()
	if !slices.Contains(ids, os.Getpid()) {
		b.Fatal("missing own PID, check PID namespace")
	}
	b.ReportAllocs()
	for b.Loop() {
		read()
	}
	b.ReportMetric(float64(len(ids)), "PIDs")
}
