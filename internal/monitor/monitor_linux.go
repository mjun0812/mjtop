package monitor

import (
	"os"
	"os/user"
)

func New() *Sampler {
	host, _ := os.Hostname()
	s := &Sampler{
		root: "/proc", hostname: host, users: make(map[uint32]string),
		gpuSource: &gpuSource{},
		hz:        clockTicks(),
		cpuDir:    "/sys/devices/system/cpu",
		statLimit: statCacheLimit(),
	}
	s.tctlPath = findTctl("/sys/class/hwmon", s.cpuDir)
	if u, err := user.Current(); err == nil {
		s.username = u.Username
	}
	s.gpuSource.init()
	return s
}
