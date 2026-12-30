package monitor

import "testing"

func TestClockTicks(t *testing.T) {
	if hz := clockTicks(); hz <= 0 {
		t.Fatalf("invalid clock tick rate: %v", hz)
	}
}
