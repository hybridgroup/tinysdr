//go:build !tinygo

package protocol

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/spectrum"
)

// bankRadio reuses its samples, as the hardware does.
type bankRadio struct {
	fakeRadio
	bank [16380]tinysdr.Sample
	work spectrum.Workspace
}

func (r *bankRadio) Workspace() *spectrum.Workspace { return &r.work }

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
		"SPECINFO?", "DC 0", "DC?",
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

func TestSpectrumDoesNotAllocate(t *testing.T) {
	s := NewServer(stream{strings.NewReader(""), io.Discard}, &bankRadio{}, testDevice())
	s.startSpectrum("0 1 1 0 0 2048 1")
	allocs := testing.AllocsPerRun(5, func() {
		s.streamSpectrum()
		s.stream.statsStart = s.stream.statsStart.Add(-time.Second)
		s.sendStats()
	})
	if allocs != 0 {
		t.Errorf("%v allocations", allocs)
	}
}
