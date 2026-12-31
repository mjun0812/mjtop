package monitor

import "net/netip"

type HostView uint8

const (
	MainView HostView = iota
	IOView
	NetworkView
)

// In and Out are bytes read and written, or received and transmitted.
type Transfer struct {
	In, Out uint64
	Rate    Rates
}

type Rates struct {
	In, Out float64 // bytes per second
	Valid   bool
}

type Interface struct {
	Transfer
	Index         int
	Up            bool
	Address       netip.Addr
	BitsPerSecond uint64
}

func (s *Snapshot) prepareIO(reuse map[int]Transfer, count int) {
	if reuse == nil {
		reuse = make(map[int]Transfer, count)
	}
	clear(reuse)
	s.IO = reuse
}

// Compare the two owned snapshots before returning the older buffers to the
// sampler. No third copy of the per-PID counters is needed.
func (s *Snapshot) MeasureTraffic(prev *Snapshot) {
	elapsed := s.Time.Sub(prev.Time).Seconds()
	s.ProcessRate = Rates{}
	for pid, cur := range s.IO {
		old, ok := prev.IO[pid]
		cur.Rate = Rates{}
		if ok && s.Processes[pid].Start == prev.Processes[pid].Start {
			cur.Rate = cur.since(old, elapsed)
			if cur.Rate.Valid {
				s.ProcessRate.In += cur.Rate.In
				s.ProcessRate.Out += cur.Rate.Out
				s.ProcessRate.Valid = true
			}
		}
		s.IO[pid] = cur
	}
	for name, cur := range s.Interfaces {
		old, ok := prev.Interfaces[name]
		cur.Rate = Rates{}
		if ok && cur.Index == old.Index {
			cur.Rate = cur.since(old.Transfer, elapsed)
		}
		s.Interfaces[name] = cur
	}
}

func (t Transfer) since(old Transfer, seconds float64) Rates {
	if seconds <= 0 || t.In < old.In || t.Out < old.Out {
		return Rates{}
	}
	return Rates{float64(t.In-old.In) / seconds, float64(t.Out-old.Out) / seconds, true}
}
