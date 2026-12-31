package monitor

import (
	"strconv"
	"testing"
)

func TestLinkSpeedsMatchSysfs(t *testing.T) {
	var buf []byte
	speeds := make(map[string]string)
	for name, nic := range readInterfaces(nil, &buf) {
		if nic.Up {
			speeds[name] = readText("/sys/class/net/" + name + "/speed")
		}
	}
	checked := 0
	for name, nic := range readInterfaces(nil, &buf) {
		if !nic.Up || speeds[name] == "" || readText("/sys/class/net/"+name+"/speed") != speeds[name] {
			continue
		}
		mbps, err := strconv.ParseInt(speeds[name], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if nic.BitsPerSecond != uint64(max(0, mbps))*1e6 {
			t.Errorf("%s: %d bits/s, sysfs reports %d Mbps", name, nic.BitsPerSecond, mbps)
		}
		checked++
	}
	if checked == 0 {
		t.Skip("no active interface with a stable link speed")
	}
}
