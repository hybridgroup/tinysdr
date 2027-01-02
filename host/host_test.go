package host

import (
	"bufio"
	"errors"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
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
		s[i] = 256 | 0x380<<10 // I=256 Q=128, stored as -128
	}
	return s, 205 * time.Microsecond, nil
}

var limits = protocol.Limits{
	Gain: [3]int{0, 76, 1}, Bandwidth: &[4]int{5, 40, 1, 20},
	Rates: []int{80e6, 40e6, 16e6}, Bits: []int{8, 10},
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

func connect(t *testing.T, radio protocol.Radio) *Client {
	port, _ := serve(t, radio)
	return New(port)
}

func serve(t *testing.T, radio protocol.Radio) (net.Conn, *protocol.Server) {
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	server := protocol.NewServer(pollPort{b}, radio, protocol.Device{
		Family: "C3SDR", MaxSamples: 16380, MinMHz: 100, MaxMHz: 6000, Limits: limits,
		Build: protocol.Build{Revision: "abc", Profile: "esp32c3"},
	})
	go server.Serve()
	return a, server
}

func TestRoundTrip(t *testing.T) {
	radio := &fakeRadio{}
	c := connect(t, radio)
	if err := c.Sync(); err != nil {
		t.Fatal(err)
	}
	info, err := c.Info()
	if want := (Info{"C3SDR", 6, "burst", 16380}); err != nil || info != want {
		t.Errorf("info %v %v", info, err)
	}
	if l, err := c.Limits(); err != nil || !reflect.DeepEqual(l, limits) {
		t.Errorf("limits %v %v", l, err)
	}
	if b, err := c.Build(); err != nil || b.Revision != "abc" || b.Profile != "esp32c3" {
		t.Errorf("build %v %v", b, err)
	}
	manual := tinysdr.Gain{Manual: true, Index: 40}
	if err := errors.Join(c.SetFrequency(2412), c.SetBandwidth(20), c.SetGain(manual)); err != nil {
		t.Error(err)
	}
	if radio.mhz != 2412 || radio.bandwidth != 20 || radio.gain != manual {
		t.Errorf("radio %+v", radio)
	}
	for _, bits := range []int{protocol.Bits16, protocol.Bits20, protocol.Bits32} {
		for _, n := range []int{1, 2, 3, 16380} {
			got, err := c.Capture(n, tinysdr.Rate80M, bits)
			if err != nil || len(got) != n || got[0] != 0.5+0.25i || got[n-1] != 0.5+0.25i {
				t.Fatalf("%d bits %d samples: %v", bits, n, err)
			}
		}
	}
	var de DeviceError
	if err := c.SetFrequency(1); !errors.As(err, &de) || de != "freq_args" {
		t.Errorf("got %v", err)
	}
	if err := c.SetFrequency(2437); err != nil {
		t.Errorf("after an error reply: %v", err)
	}
}

// script answers each command with a fixed reply.
func script(t *testing.T, reply func(line string) string) *Client {
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	go func() {
		r := bufio.NewReader(b)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			io.WriteString(b, reply(strings.TrimSpace(line)))
		}
	}()
	return New(a)
}

func TestSyncSkipsOldData(t *testing.T) {
	c := script(t, func(line string) string {
		if line == "" {
			return ""
		}
		return "boot log\nSYNC 0\n\x01\x02" + line + "\n"
	})
	if err := c.Sync(); err != nil {
		t.Fatal(err)
	}
}

func TestBadReplies(t *testing.T) {
	tests := []struct {
		reply string
		want  error
	}{
		{"DATA 2 00000000 205\n\x01\x02\x03\x04", ErrChecksum},
		{"DATA 3 00000000 205\n", ErrReply},
		{"DATA 2\n", ErrReply},
		{"OK\n", ErrReply},
	}
	for _, tt := range tests {
		c := script(t, func(string) string { return tt.reply })
		if _, err := c.Capture(2, tinysdr.Rate80M, protocol.Bits16); !errors.Is(err, tt.want) {
			t.Errorf("%q: got %v, want %v", tt.reply, err, tt.want)
		}
	}
}
