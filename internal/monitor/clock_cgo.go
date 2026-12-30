//go:build cgo && !linux

package monitor

// #include <unistd.h>
import "C"

func clockTicks() float64 {
	return float64(C.sysconf(C._SC_CLK_TCK))
}
