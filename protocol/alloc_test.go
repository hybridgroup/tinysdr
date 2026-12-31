//go:build !tinygo

package protocol

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
)

// bankRadio reuses its samples, as the hardware does.
type bankRadio struct {
	fakeRadio
	bank [16380]tinysdr.Sample
}

func (r *bankRadio) Capture(n int, _ tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error) {
	return r.bank[:n], 205 * time.Microsecond, nil
}

func TestCommandsDoNotAllocate(t *testing.T) {
	device := testDevice()
	device.Build.Revision = strings.Repeat("a", 40) + "-dirty"
	s := NewServer(stream{strings.NewReader(""), io.Discard}, &bankRadio{}, device)
	for _, line := range []string{
		"SYNC 12345678", "INFO", "CAPS", "VERSION?", "RANGE?", "LIMITS?", "FREQ 2412",
		"GAIN MANUAL 40", "GAIN?", "BANDWIDTH 20", "CAP 16380 0", "CAP16 16380 0", "CAP20 16380 0",
	} {
		allocs := testing.AllocsPerRun(10, func() {
			for i := 0; i < len(line); i++ {
				s.input(line[i])
			}
			s.input('\n')
		})
		if allocs != 0 {
			t.Errorf("%s: %v allocations", line, allocs)
		}
	}
}
