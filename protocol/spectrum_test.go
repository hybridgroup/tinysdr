package protocol

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/spectrum"
)

func TestSpectrumFrame(t *testing.T) {
	f := SpectrumFrame{
		Sequence: 0x04030201, FirstSample: 0x0807060504030201, Samples: 16380,
		FFTs: 63, Flags: SpectrumPeak | SpectrumGaps, Gain: 40, Drops: 0x0201, BinsLog2: 8,
	}
	got := f.AppendHeader(nil)
	want := []byte("SPC1\x01\x02\x03\x04\x01\x02\x03\x04\x05\x06\x07\x08\xfc\x3f\x00\x00\x3f\x00\x09\x28\x01\x02\x08\x02")
	if !bytes.Equal(got, want) || len(got) != SpectrumHeaderSize {
		t.Fatalf("got %x, want %x", got, want)
	}
	frame := AppendChecksum(append(got, make([]byte, 256)...))
	if len(frame) != 288 || binary.LittleEndian.Uint32(frame[284:]) != Checksum(frame[:284]) {
		t.Errorf("bad checksum or length %d", len(frame))
	}
	parsed, codes, err := ParseSpectrumFrame(frame)
	if err != nil || parsed != f || len(codes) != 256 {
		t.Errorf("got %+v, %d codes, %v", parsed, len(codes), err)
	}
	for _, bad := range [][]byte{nil, frame[:31], frame[:287], AppendChecksum(frame[:283:283])} {
		if _, _, err := ParseSpectrumFrame(bad); err != ErrFrame {
			t.Errorf("%d bytes: got %v", len(bad), err)
		}
	}
	frame[100]++
	if _, _, err := ParseSpectrumFrame(frame); err != ErrFrame {
		t.Errorf("changed byte: got %v", err)
	}
}

type spectrumRadio struct {
	fakeRadio
	work spectrum.Workspace
}

func (r *spectrumRadio) Workspace() *spectrum.Workspace { return &r.work }

func newSpectrumRadio() *spectrumRadio {
	r := new(spectrumRadio)
	r.samples = make([]tinysdr.Sample, 16380)
	for i := range r.samples {
		// I is 256 and -256 in turn, which is the middle bin.
		r.samples[i] = word(256-512*(i&1), 0)
	}
	return r
}

func TestSpectrumReplies(t *testing.T) {
	const caps = "CAPS VERSION RXLIMITS TUNEEXT GAIN HWAGC UARTBAUD SPEC SPECN SPECCAPS SPECSTAT DCT"
	const info = `SPECINFO {"continuous":false,"transports":["USB"],"profiles":[` +
		`[80000000,0,256,1,1,0],[80000000,0,512,1,1,0],[80000000,0,1024,1,1,0],[80000000,0,2048,1,1,0],` +
		`[40000000,1,256,1,1,0],[40000000,1,512,1,1,0],[40000000,1,1024,1,1,0],[40000000,1,2048,1,1,0],` +
		`[16000000,6,256,1,1,0],[16000000,6,512,1,1,0],[16000000,6,1024,1,1,0],[16000000,6,2048,1,1,0]]}`
	tests := []struct{ in, want string }{
		{"CAPS", caps},
		{"SPECINFO?", info},
		{"DC?", "DC 1"},
		{"DC 0\nDC?\nDC 1\nDC?", "OK\nDC 0\nOK\nDC 1"},
		{"DC 2", "ERR dc_args"},
	}
	for _, args := range []string{
		"", "0 1 1 0", "0 2 1 0 0 256", "0 1 0 0 0 256", "0 1 1001 0 0 256", "0 1 1 2 0 256",
		"0 1 1 0 2 256", "0 1 1 0 0 128", "0 1 1 0 0 300", "0 1 1 0 0 4096", "0 1 1 0 0 256 2",
		"0 1 1 0 0 256 1 1", "x 1 1 0 0 256", "0 1 1 0 0 256 ",
	} {
		tests = append(tests, struct{ in, want string }{"SPEC " + args, "ERR spec_args"})
	}
	for _, tt := range tests {
		if got := run(t, newSpectrumRadio(), tt.in+"\n"); got != tt.want+"\n" {
			t.Errorf("%q: got %q, want %q", tt.in, got, tt.want)
		}
	}
	for _, in := range []string{"SPEC 0 1 1 0 0", "SPECINFO?", "DC?", "DC 1"} {
		if got := run(t, &fakeRadio{}, in+"\n"); got != "ERR command\n" {
			t.Errorf("%q without Spectrum: got %q", in, got)
		}
	}
}

// chunks returns one string per Read. An empty one is a Read without data.
type chunks []string

func (c *chunks) Read(p []byte) (int, error) {
	if len(*c) == 0 {
		return 0, io.EOF
	}
	n := copy(p, (*c)[0])
	*c = (*c)[1:]
	return n, nil
}

func runChunks(t *testing.T, radio Radio, in ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	c := chunks(in)
	if err := NewServer(stream{&c, &out}, radio, testDevice()).Serve(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSpectrumStream(t *testing.T) {
	// The first frame follows the command in the same pass of the loop.
	out := runChunks(t, newSpectrumRadio(), "FREQ 2440\n", "SPEC 0 1 1 1 0 512\n", "", "", "\nRELEASE\n")
	head, rest, _ := bytes.Cut(bytes.TrimPrefix(out, []byte("OK\n")), []byte("\n"))
	if string(head) != "SPEC 512 80000000 16380 2440" {
		t.Fatalf("got %q", head)
	}
	const size = SpectrumHeaderSize + 512 + 4
	last := uint64(0)
	for n := range 3 {
		frame := rest[:size]
		rest = rest[size:]
		want := SpectrumFrame{
			Sequence: uint32(n), FirstSample: binary.LittleEndian.Uint64(frame[8:]), Samples: 16380,
			FFTs: 31, Flags: SpectrumPeak | SpectrumGaps, Gain: 74, BinsLog2: 9,
		}
		if !bytes.Equal(frame[:SpectrumHeaderSize], want.AppendHeader(nil)) || want.FirstSample < last {
			t.Errorf("frame %d: header % x", n, frame[:SpectrumHeaderSize])
		}
		last = want.FirstSample
		if binary.LittleEndian.Uint32(frame[size-4:]) != Checksum(frame[:size-4]) {
			t.Errorf("frame %d: bad checksum", n)
		}
		// 20*log10(power) for an amplitude of 256*64/2.
		if got := frame[SpectrumHeaderSize+256]; got < 156 || got > 157 {
			t.Errorf("frame %d: middle bin is %d", n, got)
		}
	}
	end := strings.Split(string(rest), "\n")
	f := strings.Fields(end[0])
	if len(end) != 3 || end[1] != "OK" || len(f) != 13 || f[0] != "SPECEND" || f[1] != "0" ||
		f[3] != "3" || f[4] != "49140" || f[8] != "3" || f[11] != "93" || f[12] != "1" {
		t.Errorf("got end %q", rest)
	}
}

func TestSpectrumEnds(t *testing.T) {
	slow := func(r *spectrumRadio) *slowRadio { return &slowRadio{r} }
	out := runChunks(t, slow(newSpectrumRadio()), "SPEC 5 1 1 0 0\n", "", "", "", "")
	if i := bytes.LastIndex(out, []byte("SPECEND 0 0 ")); i < 0 || !bytes.HasSuffix(out, []byte(" 0\n")) {
		t.Errorf("duration: got end %q", out[max(0, len(out)-60):])
	}
	radio := newSpectrumRadio()
	radio.err = tinysdr.ErrTimeout
	out = runChunks(t, radio, "SPEC 0 1 1 0 0\n", "")
	if !bytes.Contains(out, []byte("\nSPECEND 2 0 0 0 ")) {
		t.Errorf("timeout: got %q", out)
	}
}

type slowRadio struct{ *spectrumRadio }

func (r *slowRadio) Capture(n int, rate tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error) {
	time.Sleep(3 * time.Millisecond)
	return r.spectrumRadio.Capture(n, rate)
}

func TestSpectrumStats(t *testing.T) {
	var out bytes.Buffer
	s := NewServer(stream{strings.NewReader(""), &out}, newSpectrumRadio(), testDevice())
	if err := s.startSpectrum("0 1 1 0 6 1024 1"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	s.stream.statsStart = time.Now().Add(-time.Second)
	if err := s.streamSpectrum(); err != nil {
		t.Fatal(err)
	}
	b := out.Bytes()[SpectrumHeaderSize+1024+4:]
	if len(b) != 40 || string(b[:4]) != "SPS1" || binary.LittleEndian.Uint32(b[36:]) != Checksum(b[:36]) {
		t.Fatalf("got % x", b)
	}
	// 15 FFTs of 1024 samples from 16 million.
	if coverage, ffts := binary.LittleEndian.Uint16(b[8:]), binary.LittleEndian.Uint32(b[32:]); coverage != 1 || ffts > 15 || ffts < 10 {
		t.Errorf("got coverage %d, %d FFTs per second", coverage, ffts)
	}
}
