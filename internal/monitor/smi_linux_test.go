//go:build amd64 && smicheck

package monitor

import (
	"bytes"
	"encoding/csv"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestNvidiaSMI is opt-in. The external reference tool is never part of mjtop.
func TestNvidiaSMI(t *testing.T) {
	var g gpuSource
	g.init()
	defer g.Close()
	if g.initError != nil || len(g.devices) == 0 {
		t.Fatalf("no NVIDIA devices: %v", g.initError)
	}
	t.Log("driver", g.driver)
	if g.layout.nameSize == 0 {
		t.Fatalf("unverified driver %q: regenerate the ABI table", g.driver)
	}
	if g.layout.shared.size == 0 {
		t.Log("power and clocks unavailable in these release headers")
	}
	sample := func() map[string]GPU {
		s := Snapshot{Time: time.Now()}
		g.readGPUs(&s, Options{})
		byBus := make(map[string]GPU)
		for _, gpu := range s.GPUs {
			byBus[gpu.Bus] = gpu
		}
		return byBus
	}
	const fields = "pci.bus_id,name,power.draw,power.limit,ecc.mode.current,ecc.errors.uncorrected.volatile.total," +
		"clocks.gr,clocks.mem,clocks.video,utilization.gpu"
	powerMatches := make(map[string]bool)
	for range 3 {
		time.Sleep(time.Second) // Allow the driver to refresh its shared records.
		before := sample()
		out, err := exec.Command("nvidia-smi", "--query-gpu="+fields, "--format=csv,noheader,nounits").CombinedOutput()
		if err != nil {
			t.Fatalf("nvidia-smi: %v: %s", err, out)
		}
		after := sample()
		r := csv.NewReader(bytes.NewReader(out))
		r.TrimLeadingSpace = true
		r.FieldsPerRecord = 10
		rows, err := r.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			bus := strings.ToUpper(row[0])
			gpu, ok := after[bus]
			if !ok {
				t.Fatalf("unexpected PCI address %s", bus)
			}
			delete(after, bus)
			if gpu.Name != strings.TrimPrefix(row[1], "NVIDIA ") {
				t.Errorf("%s name %q vs %q", bus, gpu.Name, row[1])
			}
			check := func(label, raw string, value Metric) {
				t.Helper()
				if raw == "[N/A]" || raw == "N/A" {
					if value.Valid {
						t.Errorf("%s %s: got %g, expected N/A", bus, label, value.Value)
					}
					return
				}
				want, err := strconv.ParseFloat(raw, 64)
				if err != nil || !value.Valid || math.Abs(value.Value-want) > 0.01 {
					t.Errorf("%s %s: got %+v, expected %s", bus, label, value, raw)
				}
			}
			if _, err := strconv.ParseFloat(row[9], 64); err == nil && !gpu.Util.Valid {
				t.Errorf("%s: missing GPU utilization, nvidia-smi reports %s%%", bus, row[9])
			}
			if g.layout.eccCommand != 0 || g.layout.shared.ecc != 0 {
				check("volatile uncorrected ECC ("+row[4]+")", row[5], gpu.ECC)
			}
			if g.layout.shared.size == 0 {
				continue
			}
			check("limit", row[3], gpu.Limit)
			// Clocks can change twice during one invocation, even when the
			// readings on either side are identical. Check availability only.
			clock := func(field, raw string, pre, post Metric) {
				t.Helper()
				switch strings.Trim(raw, "[]") {
				case "N/A", "Not Supported":
					t.Logf("%s %s: nvidia-smi %s, skipping", bus, field, raw)
					return
				}
				mhz, err := strconv.ParseFloat(raw, 64)
				if err != nil || !pre.Valid || !post.Valid {
					t.Errorf("%s %s MHz missing or invalid: before=%+v nvidia-smi=%q after=%+v", bus, field, pre, raw, post)
					return
				}
				t.Logf("%s %s MHz %g / %s / %g (ioctl - smi: %+.3f, %+.3f)", bus, field, pre.Value, raw, post.Value, pre.Value-mhz, post.Value-mhz)
			}
			a, b := before[bus].Details, gpu.Details
			clock("clocks.gr", row[6], a.GraphicsMHz, b.GraphicsMHz)
			clock("clocks.mem", row[7], a.MemoryMHz, b.MemoryMHz)
			clock("clocks.video", row[8], a.VideoMHz, b.VideoMHz)

			// The two readers can observe adjacent power samples. Record the
			// range around the command rather than requiring simultaneous reads.
			lo, hi := before[bus].Power, gpu.Power
			want, err := strconv.ParseFloat(row[2], 64)
			if err != nil || !lo.Valid || !hi.Valid {
				check("draw", row[2], hi)
				continue
			}
			t.Logf("%s W %.3f / %s / %.3f cap %s ECC %s", bus, lo.Value, row[2], hi.Value, row[3], row[5])
			inRange := want >= min(lo.Value, hi.Value)-0.01 && want <= max(lo.Value, hi.Value)+0.01
			powerMatches[bus] = powerMatches[bus] || inRange
		}
		for bus := range after {
			t.Errorf("%s missing from nvidia-smi", bus)
		}
	}
	for bus, ok := range powerMatches {
		if !ok {
			t.Errorf("%s: all three power readings outside the sampled range", bus)
		}
	}
}
