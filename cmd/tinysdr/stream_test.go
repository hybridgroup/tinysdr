package main

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
)

func (r *fakeRadio) StreamRate() tinysdr.Rate { return tinysdr.Rate16M }

func (r *fakeRadio) Stream(process func(uint64, []tinysdr.Sample) bool) error {
	part := make([]tinysdr.Sample, 512)
	for first := uint64(0); process(first, part); first += 512 {
		time.Sleep(20 * time.Microsecond)
	}
	return nil
}

func TestStream(t *testing.T) {
	for _, tt := range []struct {
		file string
		size int64 // of a sample
	}{{"a.cs8", 2}, {"a.cf32", 8}} {
		r := &fakeRadio{}
		name := filepath.Join(t.TempDir(), tt.file)
		var out bytes.Buffer
		args := []string{"stream", "-freq", "2440", "-time", "20ms", "-o", name}
		err := run(args, &out, fake(t, r))
		// The worker of the fake receiver may need a moment to start.
		for k := 0; k < 100 && errors.Is(err, host.ErrNoStream); k++ {
			time.Sleep(time.Millisecond)
			err = run(args, &out, fake(t, r))
		}
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if n := float64(info.Size() / tt.size); math.Abs(n-4980) > 20 || r.mhz != 2436 {
			t.Errorf("%s: %v samples, tuned to %d", tt.file, n, r.mhz)
		}
		if !strings.Contains(out.String(), " at 250 kS/s to ") || strings.Contains(out.String(), "Lost") {
			t.Errorf("got %q", out.String())
		}
	}
}

func TestStreamErrors(t *testing.T) {
	for _, args := range []string{"-freq 2440", "-o a.cs8", "-freq 2440 -o a.wav"} {
		if err := run(strings.Fields("stream "+args), &bytes.Buffer{}, fake(t, &fakeRadio{})); err == nil {
			t.Errorf("%s: no error", args)
		}
	}
}
