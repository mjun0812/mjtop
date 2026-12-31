package monitor

import (
	"os"
	"syscall"
)

func New() *Sampler {
	host, _ := os.Hostname()
	s := &Sampler{
		root: "/proc", hostname: host, uid: uint32(os.Getuid()), users: make(userNames),
		gpuSource: &gpuSource{},
		hz:        clockTicks(),
		cpuDir:    "/sys/devices/system/cpu",
		statLimit: statCacheLimit(),
	}
	s.tctlPath = findTctl("/sys/class/hwmon", s.cpuDir)
	// The UI can exit before the sampling goroutine gets to Close.
	s.lookup.attr.Pdeathsig = syscall.SIGKILL
	s.gpuSource.init()
	return s
}
