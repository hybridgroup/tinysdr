package protocol

import (
	"bytes"
	"errors"
	"hash/crc32"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
)

func word(i, q int) tinysdr.Sample {
	return tinysdr.Sample(uint32(i)&0x3FF | uint32(-q)&0x3FF<<10 | 74<<20)
}

func TestPack(t *testing.T) {
	tests := []struct {
		name string
		bits int
		in   []tinysdr.Sample
		want []byte
	}{
		{"16", Bits16, []tinysdr.Sample{word(4, -8), word(-512, 511), word(511, -511)},
			[]byte{0x01, 0x02, 0x80, 0x80, 0x7F, 0x7F}},
		// I=1 -Q=2 is 0x00801. I=-1 -Q=-1 is 0xFFFFF.
		{"20 even", Bits20, []tinysdr.Sample{word(1, -2), word(-1, 1)},
			[]byte{0x01, 0x08, 0xF0, 0xFF, 0xFF}},
		{"20 odd", Bits20, []tinysdr.Sample{word(1, -2), word(-1, 1), word(3, -511)},
			[]byte{0x01, 0x08, 0xF0, 0xFF, 0xFF, 0x03, 0xFC, 0x07}},
		{"20 one", Bits20, []tinysdr.Sample{word(1, -2)}, []byte{0x01, 0x08, 0x00}},
		{"32", Bits32, []tinysdr.Sample{0x04CFFC01}, []byte{0x01, 0xFC, 0xCF, 0x04}},
		{"empty", Bits16, nil, nil},
	}
	for _, tt := range tests {
		if got := pack(tt.in, tt.bits); !bytes.Equal(got, tt.want) {
			t.Errorf("%s: got % x, want % x", tt.name, got, tt.want)
		}
	}
}

func TestUnpackAllValues(t *testing.T) {
	for _, bits := range []int{Bits16, Bits20, Bits32} {
		var in []tinysdr.Sample
		for v := -511; v <= 511; v++ {
			in = append(in, word(v, -v), word(-v, v/2))
		}
		in = append(in, word(5, 6))
		want := append([]tinysdr.Sample(nil), in...)
		got := make([]complex64, len(in))
		Unpack(got, pack(in, bits), bits)
		limit := float32(0)
		if bits == Bits16 {
			limit = 4.0 / 512
		}
		for n, s := range want {
			i, q := s.IQ()
			di, dq := real(got[n])-float32(i)/512, imag(got[n])-float32(q)/512
			if max(di, -di) > limit || max(dq, -dq) > limit {
				t.Fatalf("%d bits sample %d: got %v, want %d %d", bits, n, got[n], i, q)
			}
		}
	}
}

func TestChecksum(t *testing.T) {
	data := []byte("123456789")
	if got := Checksum(data); got != 0xCBF43926 || got != crc32.ChecksumIEEE(data) {
		t.Errorf("got %08x", got)
	}
}

type fakeRadio struct {
	mhz, bandwidth int
	gain           tinysdr.Gain
	samples        []tinysdr.Sample
	err            error
}

func (r *fakeRadio) SetFrequency(mhz int) error   { r.mhz = mhz; return r.err }
func (r *fakeRadio) SetGain(g tinysdr.Gain) error { r.gain = g; return r.err }
func (r *fakeRadio) SetBandwidth(mhz int) error   { r.bandwidth = mhz; return r.err }
func (r *fakeRadio) Capture(n int, _ tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error) {
	if r.err != nil {
		return nil, 0, r.err
	}
	return append([]tinysdr.Sample(nil), r.samples[:n]...), 205 * time.Microsecond, nil
}

type filterRadio struct {
	fakeRadio
	code int
}

func (r *filterRadio) FilterCode() (selected, calibrated int) { return r.code, 29 }
func (r *filterRadio) SetFilterCode(code int) error {
	if code > 63 {
		return tinysdr.ErrBandwidth
	}
	r.code = code
	return nil
}

func TestServerFilter(t *testing.T) {
	const in = "CAPS\nLPF 12\nLPF?\nLPF 64\nLPF x\nLPF\nLPF AUTO\nLPF?\n"
	want := "CAPS VERSION RXLIMITS TUNEEXT GAIN HWAGC LPFANA\nOK\nLPF 12 29\nERR lpf_args\nERR lpf_args\nERR lpf_args\nOK\nLPF -1 29\n"
	if got := run(t, &filterRadio{}, in); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func testDevice() Device {
	return Device{
		Family: "C3SDR", MaxSamples: 16380, MinMHz: 100, MaxMHz: 6000, Transport: "USB 0",
		Limits: Limits{
			Gain: [3]int{0, 76, 1}, Bandwidth: &[4]int{5, 40, 1, 20},
			Rates: []int{80e6, 40e6, 16e6}, Bits: []int{8, 10},
		},
		Build: Build{Revision: "abc", Date: "2026-12-31", Timestamp: "2026-12-31T10:00:00Z", Profile: "esp32c3"},
	}
}

type stream struct {
	io.Reader
	io.Writer
}

func run(t *testing.T, radio Radio, input string) string {
	t.Helper()
	var out bytes.Buffer
	if err := NewServer(stream{strings.NewReader(input), &out}, radio, testDevice()).Serve(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestServerReplies(t *testing.T) {
	tests := []struct{ in, want string }{
		{"SYNC 1234", "SYNC 1234"},
		{"SYNC 1234\r", "SYNC 1234"},
		{"INFO", "C3SDR 6 burst 16380"},
		{"CAPS", "CAPS VERSION RXLIMITS TUNEEXT GAIN HWAGC"},
		{"VERSION?", `VERSION {"revision":"abc","build_date":"2026-12-31","build_timestamp":"2026-12-31T10:00:00Z","profile":"esp32c3"}`},
		{"TRANSPORT?", "TRANSPORT USB 0"},
		{"RANGE?", "RANGE 100 6000 1"},
		{"LIMITS?", `LIMITS {"gain":[0,76,1],"bandwidth":[5,40,1,20],"rates":[80000000,40000000,16000000],"bits":[8,10]}`},
		{"RELEASE", "OK"},
		{"FREQ 2412", "OK"},
		{"FREQ 99", "ERR freq_args"},
		{"FREQ 6001", "ERR freq_args"},
		{"FREQ", "ERR freq_args"},
		{"FREQ -1", "ERR freq_args"},
		{"FREQ 2412 1", "ERR freq_args"},
		{"GAIN?", "GAIN HARDWARE 0"},
		{"GAIN MANUAL 40\nGAIN?", "OK\nGAIN MANUAL 40"},
		{"GAIN MANUAL 40\nGAIN HARDWARE\nGAIN?", "OK\nOK\nGAIN HARDWARE 0"},
		{"GAIN MANUAL 77\nGAIN?", "ERR gain_args\nGAIN HARDWARE 0"},
		{"GAIN MANUAL", "ERR gain_args"},
		{"GAIN AUTO", "ERR gain_args"},
		{"BANDWIDTH 0", "OK"},
		{"BANDWIDTH 20", "OK"},
		{"BANDWIDTH 41", "ERR bandwidth_args"},
		{"CAP16 0 0", "ERR capture_args"},
		{"CAP16 16381 0", "ERR capture_args"},
		{"CAP16 10 2", "ERR capture_args"},
		{"CAP16 10 256", "ERR capture_args"},
		{"CAP16 10", "ERR capture_args"},
		{"CAP20 99999999999 0", "ERR capture_args"},
		{"LPF?", "ERR command"},
		{"LPF 12", "ERR command"},
		{"SPEC 256", "ERR command"},
		{"INFO 1", "ERR command"},
		{"\n\nINFO", "C3SDR 6 burst 16380"},
		{strings.Repeat("x", 300) + "\nRELEASE", "ERR command\nOK"},
	}
	for _, tt := range tests {
		if got := run(t, &fakeRadio{}, tt.in+"\n"); got != tt.want+"\n" {
			t.Errorf("%q: got %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestServerCapture(t *testing.T) {
	radio := &fakeRadio{samples: []tinysdr.Sample{word(4, -8), word(-512, 511)}}
	payload := "\x01\x02\x80\x80"
	want := "DATA 2 " + hex8(crc32.ChecksumIEEE([]byte(payload))) + " 205\n" + payload
	if got := run(t, radio, "CAP16 2 0\n"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func hex8(v uint32) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 8)
	for i := range b {
		b[i] = digits[v>>(28-4*i)&15]
	}
	return string(b)
}

func TestServerRadioErrors(t *testing.T) {
	bad := &fakeRadio{err: errors.New("bad")}
	if got := run(t, bad, "FREQ 2412\nGAIN MANUAL 3\nGAIN?\nCAP 1 0\n"); got != "ERR radio\nERR radio\nGAIN HARDWARE 0\nERR capture\n" {
		t.Errorf("got %q", got)
	}
	slow := &fakeRadio{err: tinysdr.ErrTimeout}
	if got := run(t, slow, "CAP 1 0\n"); got != "ERR capture_timeout\n" {
		t.Errorf("got %q", got)
	}
}
