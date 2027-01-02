package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
	"github.com/hybridgroup/tinysdr/protocol"
)

type fakeRadio struct {
	mhz, bandwidth int
	gain           tinysdr.Gain
}

func (r *fakeRadio) SetFrequency(mhz int) error   { r.mhz = mhz; return nil }
func (r *fakeRadio) SetGain(g tinysdr.Gain) error { r.gain = g; return nil }
func (r *fakeRadio) SetBandwidth(mhz int) error   { r.bandwidth = mhz; return nil }
func (r *fakeRadio) Capture(n int, _ tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error) {
	s := make([]tinysdr.Sample, n)
	for i := range s {
		s[i] = 256 | 0x200<<10 // I=256 Q=512
	}
	return s, 205 * time.Microsecond, nil
}

// pollPort returns from Read at once when there is no data, like the USB port of a board.
type pollPort struct {
	net.Conn
}

func (p pollPort) Read(b []byte) (int, error) {
	p.SetReadDeadline(time.Now().Add(100 * time.Microsecond))
	n, err := p.Conn.Read(b)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		err = nil
	}
	return n, err
}

func fake(t *testing.T, r *fakeRadio) connector {
	return func(string) (*host.Client, error) {
		a, b := net.Pipe()
		t.Cleanup(func() { b.Close() })
		server := protocol.NewServer(pollPort{b}, r, protocol.Device{
			Family: "C3SDR", MaxSamples: 16380, MinMHz: 100, MaxMHz: 6000,
			Limits: protocol.Limits{Gain: [3]int{0, 79, 1}, Bandwidth: &[4]int{13, 60, 1, 22}, Rates: []int{80e6, 40e6, 16e6}, Bits: []int{8, 10}},
			Build:  protocol.Build{Revision: "abc", Profile: "esp32c3"},
		})
		go server.Work(new(protocol.StreamMemory))
		go server.Serve()
		return host.New(a), nil
	}
}

func TestSettings(t *testing.T) {
	r := &fakeRadio{}
	for _, args := range []string{"freq 2437", "gain 40", "bandwidth 30"} {
		if err := run(strings.Fields(args), &bytes.Buffer{}, fake(t, r)); err != nil {
			t.Errorf("%s: %v", args, err)
		}
	}
	if want := (fakeRadio{2437, 30, tinysdr.Gain{Manual: true, Index: 40}}); *r != want {
		t.Errorf("got %+v, want %+v", *r, want)
	}
	if err := run([]string{"gain", "auto"}, &bytes.Buffer{}, fake(t, r)); err != nil || r.gain.Manual {
		t.Errorf("gain auto: %v %+v", err, r.gain)
	}
}

func TestInfo(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"info"}, &out, fake(t, &fakeRadio{})); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"C3SDR, protocol 6", "0 to 79", "13 to 60 MHz, default 22", "0=80 1=40 6=16 MS/s"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
}

func TestCapture(t *testing.T) {
	for _, tt := range []struct {
		file, bits string
		want       []byte
	}{
		{"a.cs8", "16", []byte{64, 127}},
		{"a.cs8", "20", []byte{64, 127}},
		{"a.cf32", "32", []byte{0, 0, 0, 0x3F, 0, 0, 0x80, 0x3F}},
	} {
		r := &fakeRadio{}
		name := filepath.Join(t.TempDir(), tt.file)
		err := run([]string{"capture", "-freq", "2412", "-n", "3", "-bits", tt.bits, "-o", name}, &bytes.Buffer{}, fake(t, r))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(got, bytes.Repeat(tt.want, 3)) || r.mhz != 2412 {
			t.Errorf("%s %s: got % x %v, tuned to %d", tt.file, tt.bits, got, err, r.mhz)
		}
	}
}

func TestBadArguments(t *testing.T) {
	name := filepath.Join(t.TempDir(), "x.cs8")
	for _, args := range []string{
		"nope", "freq", "freq 1 2", "freq abc", "freq 1", "gain high", "gain 80", "gain 300", "bandwidth 61",
		"capture", "capture -o x.wav", "capture -n -1 -o " + name, "capture -rate 2 -o " + name, "capture -bits 8 -o " + name,
	} {
		if err := run(strings.Fields(args), &bytes.Buffer{}, fake(t, &fakeRadio{})); err == nil {
			t.Errorf("%s: no error", args)
		}
	}
	if _, err := os.Stat(name); err == nil {
		t.Error("a failed capture left a file")
	}
}
