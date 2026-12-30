package monitor

import "golang.org/x/sys/unix"

func clockTicks() float64 {
	const atClktck = 17 // AT_CLKTCK from linux/auxvec.h, not exported by x/sys v0.38.
	auxv, _ := unix.Auxv()
	for _, entry := range auxv {
		if entry[0] == atClktck && entry[1] != 0 {
			return float64(entry[1])
		}
	}
	// Linux/amd64 USER_HZ when the runtime has no auxiliary vector.
	return 100
}
