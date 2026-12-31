package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hybridgroup/tinysdr/host"
	"github.com/hybridgroup/tinysdr/spectrum"
)

func (r *fakeRadio) Workspace() *spectrum.Workspace { return new(spectrum.Workspace) }

func TestSpectrumFile(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.csv")
	r := &fakeRadio{}
	var out bytes.Buffer
	args := []string{"spectrum", "-freq", "2437", "-bins", "256", "-time", "10ms", "-o", name}
	if err := run(args, &out, fake(t, r)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 257 || lines[0] != "mhz,dbfs" || !strings.HasPrefix(lines[1], "2397.000000,-") ||
		!strings.HasPrefix(lines[256], "2476.687500,-") || r.mhz != 2437 {
		t.Errorf("got %d lines, %q to %q", len(lines), lines[1], lines[len(lines)-1])
	}
	if !strings.Contains(out.String(), "Wrote 256 bins") {
		t.Errorf("got %q", out.String())
	}
}

func TestSpectrumErrors(t *testing.T) {
	for _, args := range []string{"-o a.png", "-bins 300", "-rate 2", "-rate 256", "-time 0s", "2437"} {
		if err := run(strings.Fields("spectrum "+args), &bytes.Buffer{}, fake(t, &fakeRadio{})); err == nil {
			t.Errorf("%s: no error", args)
		}
	}
}

func TestChart(t *testing.T) {
	s := &host.Spectrum{CenterMHz: 2440, Rate: 80e6, Power: make([]float64, 256)}
	for i := range s.Power {
		s.Power[i] = -80
	}
	s.Power[128], s.Power[192] = -10, -30 // center and 2460 MHz
	if best := strongest(s); s.MHz(best) != 2460 {
		t.Errorf("strongest at %v MHz", s.MHz(best))
	}
	var out bytes.Buffer
	chart(&out, s)
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != chartRows+1 || lines[1] != " 2400.0  -80.0 #" ||
		lines[21] != " 2440.0  -10.0 "+strings.Repeat("#", chartWidth) {
		t.Errorf("got\n%s", out.String())
	}
}
