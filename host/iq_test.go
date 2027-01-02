package host

import (
	"errors"
	"math"
	"math/cmplx"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/protocol"
)

// streamRadio receives a tone at half of full scale, 4.05 MHz above its frequency.
type streamRadio struct {
	fakeRadio
	gap uint64
	err error
}

func (r *streamRadio) StreamRate() tinysdr.Rate { return tinysdr.Rate16M }

func (r *streamRadio) Stream(process func(uint64, []tinysdr.Sample) bool) error {
	// The tone repeats after 320 samples.
	tone := make([]tinysdr.Sample, 320)
	for i := range tone {
		sin, cos := math.Sincos(2 * math.Pi * 4.05 / 16 * float64(i))
		re, im := int(math.Round(256*cos)), int(math.Round(-256*sin))
		tone[i] = tinysdr.Sample(re&0x3ff | im&0x3ff<<10)
	}
	for first := uint64(0); process(first, tone); first += 320 {
		if first == 320*500 {
			first += r.gap
		}
		time.Sleep(20 * time.Microsecond)
	}
	return r.err
}

func connectStream(t *testing.T, radio *streamRadio) *Client {
	port, server := serve(t, radio)
	go server.Work(new(protocol.StreamMemory))
	c := New(port)
	for range 100 {
		if caps, err := c.query("CAPS", "CAPS"); err != nil {
			t.Fatal(err)
		} else if caps[len(caps)-4:] == " IQS" {
			return c
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no IQS in CAPS")
	return nil
}

func TestStream(t *testing.T) {
	for _, bits := range []int{4, 8, 16} {
		c := connectStream(t, &streamRadio{})
		var x []complex64
		st, err := c.Stream(StreamOptions{Decimation: 64, Bits: bits, Duration: 50 * time.Millisecond},
			func(first uint64, samples []complex64) error {
				if first != uint64(len(x)) {
					t.Errorf("sample %d, want %d", first, len(x))
				}
				x = append(x, samples...)
				return nil
			})
		if err != nil {
			t.Fatal(err)
		}
		if st.Rate != 250000 || st.Samples != uint64(len(x)) || len(x) < 12470 || st.Lost != 0 || st.Gaps != 0 {
			t.Errorf("bits %d: got %+v and %d samples", bits, st, len(x))
		}
		// The tone is 50 kHz above the center of the stream.
		var sum complex128
		for k, v := range x[100:12100] {
			sum += complex128(v) * cmplx.Rect(1, -2*math.Pi*50/250*float64(k))
		}
		if level := cmplx.Abs(sum) / 12000; level < 0.47 || level > 0.52 {
			t.Errorf("bits %d: level %.3f of the tone, want 0.5", bits, level)
		}
	}
}

func TestStreamGap(t *testing.T) {
	c := connectStream(t, &streamRadio{gap: 64000})
	st, err := c.Stream(StreamOptions{Decimation: 64, Bits: 8, Duration: 50 * time.Millisecond},
		func(uint64, []complex64) error { return nil })
	if err != nil || st.Gaps != 1 || st.Lost < 1000 || st.Lost > 1025 {
		t.Errorf("got %+v %v", st, err)
	}
}

func TestStreamErrors(t *testing.T) {
	receive := func(uint64, []complex64) error { return nil }
	ok := StreamOptions{Decimation: 64, Bits: 8, Duration: time.Millisecond}
	if _, err := connect(t, &fakeRadio{}).Stream(ok, receive); err != ErrNoStream {
		t.Errorf("without Stream: %v", err)
	}
	c := connectStream(t, &streamRadio{err: tinysdr.ErrTimeout})
	for _, o := range []StreamOptions{{64, 8, 0, false}, {100, 8, time.Second, false}, {64, 7, time.Second, false}} {
		if _, err := c.Stream(o, receive); err == nil {
			t.Errorf("%+v: no error", o)
		}
	}
	if _, err := c.Stream(ok, receive); !errors.Is(err, DeviceError("stream status 2")) {
		t.Errorf("timeout: %v", err)
	}
	// The connection works after an error.
	if err := c.SetFrequency(2440); err != nil {
		t.Error(err)
	}
}
