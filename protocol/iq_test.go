package protocol

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
)

// streamRadio sends constant samples in parts of uneven size.
type streamRadio struct {
	fakeRadio
	gapAt, gap uint64
	err        error
	pause      time.Duration
	at         func(first uint64) // called before each part
}

func (r *streamRadio) StreamRate() tinysdr.Rate { return tinysdr.Rate16M }

func (r *streamRadio) Stream(process func(uint64, []tinysdr.Sample) bool) error {
	bank := make([]tinysdr.Sample, 512)
	for k := range bank {
		bank[k] = 256 | 0x380<<10 | 55<<20 // I=256 Q=-128, gain 55
	}
	first := uint64(0)
	for n := 300; ; n = n%512 + 1 {
		if r.gap != 0 && first >= r.gapAt {
			first += r.gap
			r.gap = 0
		}
		if r.at != nil {
			r.at(first)
		}
		if !process(first, bank[:n]) {
			return r.err
		}
		first += uint64(n)
		time.Sleep(r.pause)
	}
}

// typist gives one line for each Read after the earlier one has been answered.
type typist struct {
	mu    sync.Mutex
	in    []string
	out   bytes.Buffer
	ready func(out string) bool
	stuck bool
}

func (p *typist) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.in) == 0 {
		if strings.Contains(p.out.String(), "IQSEND") || strings.Contains(p.out.String(), "ERR") {
			return 0, io.EOF
		}
		return 0, nil
	}
	if p.ready != nil && len(p.in) == 1 && !p.ready(p.out.String()) {
		return 0, nil
	}
	n := copy(b, p.in[0])
	p.in = p.in[1:]
	return n, nil
}

func (p *typist) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stuck {
		return 0, nil
	}
	// A serial port can take a part.
	n := min(len(b), 700)
	p.out.Write(b[:n])
	return n, nil
}

func serveIQ(t *testing.T, r *streamRadio, p *typist) error {
	t.Helper()
	s := NewServer(p, r, testDevice())
	go s.Work(new(StreamMemory))
	for !s.canStream.Load() {
		time.Sleep(time.Millisecond)
	}
	defer close(s.iq.jobs)
	return s.Serve()
}

// split returns the reply, the frames and the end line.
func split(t *testing.T, out string) (reply string, frames [][]byte, end string) {
	t.Helper()
	reply, out, _ = strings.Cut(out, "\n")
	for !strings.HasPrefix(out, "IQSEND") {
		_, size, err := ParseIQHeader([]byte(out))
		if err != nil || size > len(out) {
			t.Fatalf("no frame after %d: %v", len(frames), err)
		}
		frames = append(frames, []byte(out[:size]))
		out = out[size:]
	}
	return reply, frames, strings.TrimSuffix(out, "\n")
}

func TestIQ(t *testing.T) {
	for _, bits := range []int{4, 8, 16} {
		for _, decimation := range []int{64, 1024} {
			t.Run(fmt.Sprintf("%d bits %d", bits, decimation), func(t *testing.T) {
				t.Parallel()
				testIQ(t, bits, decimation)
			})
		}
	}
}

func testIQ(t *testing.T, bits, decimation int) {
	p := &typist{in: []string{fmt.Sprintf("IQS 100 %d %d 6\n", decimation, bits)}}
	if err := serveIQ(t, &streamRadio{pause: time.Microsecond}, p); err != nil {
		t.Fatal(err)
	}
	reply, frames, end := split(t, p.out.String())
	if want := fmt.Sprintf("IQS %d %d %d %d 0 2412", 16000000/decimation, decimation, bits, max(0, 15-bits)); reply != want {
		t.Errorf("reply %q, want %q", reply, want)
	}
	next, received := uint64(0), uint64(0)
	for n, b := range frames {
		f, _, _ := ParseIQHeader(b)
		x, err := UnpackIQ(nil, b)
		if err != nil {
			t.Fatal(err)
		}
		if f.FirstSample < next || f.FirstSample > next && f.Flags&IQDropped == 0 || f.Gain != 55 || int(f.Decimation) != decimation || int(f.Bits) != bits {
			t.Errorf("bits %d frame %d: %+v, want sample %d", bits, n, f, next)
		}
		next = f.FirstSample + uint64(f.Samples)
		received += uint64(f.Samples)
		// The filter settles in the first 20 samples.
		if last := x[len(x)-1]; n > 0 && (real(last) < 0.45 || real(last) > 0.55 || imag(last) < 0.2 || imag(last) > 0.3) {
			t.Errorf("bits %d frame %d: sample %v, want 0.5+0.25i", bits, n, last)
		}
	}
	fields := strings.Fields(end)
	if len(fields) != 13 {
		t.Fatalf("end %q", end)
	}
	drops, err := strconv.ParseUint(fields[9], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	// The fake radio can be faster than the sender, which then drops frames and counts them.
	sent := received + drops*uint64(iqPayload*4/bits)
	if limit := uint64(1600000 / decimation); sent < limit-25 || next > limit {
		t.Errorf("bits %d decimation %d: %d samples and %d drops, want about %d", bits, decimation, received, drops, limit)
	}
	if !strings.HasPrefix(end, "IQSEND 0 0 ") || !strings.HasSuffix(end, " 0 0 0") {
		t.Errorf("end %q", end)
	}
}

func TestIQGap(t *testing.T) {
	t.Parallel()
	p := &typist{in: []string{"IQS 50 64 16 6\n"}}
	if err := serveIQ(t, &streamRadio{gapAt: 300000, gap: 10001, pause: time.Microsecond}, p); err != nil {
		t.Fatal(err)
	}
	_, frames, end := split(t, p.out.String())
	gaps, next := 0, uint64(0)
	for _, b := range frames {
		f, _, _ := ParseIQHeader(b)
		if f.Flags&IQGap != 0 {
			gaps++
			if lost := f.FirstSample - next; lost < 10001/64 || lost > 10001/64+25 {
				t.Errorf("gap of %d samples", lost)
			}
		} else if f.Flags == 0 && f.FirstSample != next {
			t.Errorf("sample %d without a flag, want %d", f.FirstSample, next)
		}
		next = f.FirstSample + uint64(f.Samples)
	}
	var lost int
	fields := strings.Fields(end)
	fmt.Sscan(fields[11], &lost)
	if gaps != 1 || lost < 10001 || lost > 10001+64 {
		t.Errorf("%d gaps, lost %d: %s", gaps, lost, end)
	}
}

func TestIQStop(t *testing.T) {
	t.Parallel()
	p := &typist{
		in:    []string{"IQS 0 64 8 6\n", "\nSYNC 1\n"},
		ready: func(out string) bool { return len(out) > 5000 },
	}
	if err := serveIQ(t, &streamRadio{pause: 10 * time.Microsecond}, p); err != nil {
		t.Fatal(err)
	}
	out := p.out.String()
	if !strings.HasSuffix(out, "\nSYNC 1\n") {
		t.Fatalf("no SYNC reply at the end: %q", out[max(0, len(out)-80):])
	}
	_, _, end := split(t, strings.TrimSuffix(out, "SYNC 1\n"))
	if !strings.HasSuffix(end, " 1") {
		t.Errorf("end %q", end)
	}
}

func TestIQDrops(t *testing.T) {
	t.Parallel()
	p := &typist{in: []string{"IQS 200 64 8 6\n"}}
	// The host stops for 20 frames, then the radio waits until it has caught up.
	r := &streamRadio{}
	s := NewServer(p, r, testDevice())
	setStuck := func(v bool) { p.mu.Lock(); p.stuck = v; p.mu.Unlock() }
	r.at = func(first uint64) {
		if first == 0 {
			setStuck(true)
		}
		if first >= 20*512*64 && first < 20*512*64+512 {
			setStuck(false)
			for s.iq.sent.Load() != s.iq.filled.Load() {
				time.Sleep(time.Millisecond)
			}
		}
		if first > 20*512*64 {
			for s.iq.filled.Load()-s.iq.sent.Load() > iqQueue/2 {
				time.Sleep(time.Millisecond)
			}
		}
	}
	go s.Work(new(StreamMemory))
	for !s.canStream.Load() {
		time.Sleep(time.Millisecond)
	}
	defer close(s.iq.jobs)
	if err := s.Serve(); err != nil {
		t.Fatal(err)
	}
	_, frames, end := split(t, p.out.String())
	var drops int
	fmt.Sscan(strings.Fields(end)[9], &drops)
	flagged, sequence := 0, uint32(0)
	for n, b := range frames {
		if _, err := UnpackIQ(nil, b); err != nil {
			t.Fatal(err)
		}
		f, _, _ := ParseIQHeader(b)
		if (f.Flags&IQDropped != 0) != (n > 0 && f.Sequence != sequence) || f.FirstSample != uint64(f.Sequence)*512 {
			t.Errorf("frame %d: %+v", n, f)
		}
		if f.Flags&IQDropped != 0 {
			flagged++
		}
		sequence = f.Sequence + 1
	}
	if drops < 11 || drops > 13 || flagged != 1 {
		t.Errorf("%d drops, %d flags, want about 12 and 1", drops, flagged)
	}
}

func TestIQErrors(t *testing.T) {
	for _, args := range []string{"", "0", "0 64 8", "0 63 8 6", "0 64 9 6", "0 64 8 0", "0 64 8 6 16", "0 64 8 6 7 1", "0 64 8 6 7 2 0", "0 2048 8 6", "x 64 8 6", "-1 64 8 6"} {
		p := &typist{in: []string{"IQS " + args + "\n"}}
		if err := serveIQ(t, &streamRadio{}, p); err != nil || p.out.String() != "ERR args\n" {
			t.Errorf("%q: %q %v", args, p.out.String(), err)
		}
	}
	p := &typist{in: []string{"IQS 1 64 8 6\n"}}
	if err := serveIQ(t, &streamRadio{err: tinysdr.ErrTimeout}, p); err != nil || !strings.Contains(p.out.String(), "IQSEND 2 ") {
		t.Errorf("timeout: %q %v", p.out.String(), err)
	}
	if got := run(t, &fakeRadio{}, "IQS 1 64 8 6\n"); got != "ERR command\n" {
		t.Errorf("without Stream: %q", got)
	}
}

func TestIQBlockedHost(t *testing.T) {
	t.Parallel()
	p := &typist{in: []string{"IQS 0 64 8 6\n"}}
	r := &streamRadio{pause: 10 * time.Microsecond}
	s := NewServer(p, r, testDevice())
	go s.Work(new(StreamMemory))
	for !s.canStream.Load() {
		time.Sleep(time.Millisecond)
	}
	time.AfterFunc(50*time.Millisecond, func() { p.mu.Lock(); p.stuck = true; p.mu.Unlock() })
	if err := s.Serve(); err != io.ErrShortWrite {
		t.Fatal(err)
	}
	// The next Serve stops the worker.
	p.mu.Lock()
	p.stuck, p.in = false, nil
	p.out.Reset()
	p.out.WriteString("ERR")
	p.mu.Unlock()
	if err := s.Serve(); err != nil || s.iq.running.Load() || s.iq.active {
		t.Errorf("%v, worker runs %v", err, s.iq.running.Load())
	}
	close(s.iq.jobs)
}
