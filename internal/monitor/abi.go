package monitor

// Sizes and offsets measured from the release's Linux x86-64 RM headers.
// A zero command or offset marks a field not exposed by that interface.
type rmLayout struct {
	nameSize                        int
	samples, sampleSize, engineSize int
	eccUnits                        int
	eccCommand                      uint32
	pstate, pmuClocks, thermal      bool
	shared                          sharedLayout
}

type sharedLayout struct {
	size, limit, average, instant, fans int
	clock, clockStride                  int // Clock stride is in uint32 words.
	temp, ecc                           int
}
