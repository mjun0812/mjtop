//go:build !linux || !amd64

package monitor

// The NVIDIA RM layouts in this package target Linux x86-64.
type gpuSource struct{}

func (*gpuSource) init()  {}
func (*gpuSource) Close() {}
func (*gpuSource) readGPUs(s *Snapshot, _ Options) {
	s.GPUError = "GPU monitoring requires Linux x86-64"
}
