package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
	"github.com/hybridgroup/tinysdr/protocol"
	"github.com/hybridgroup/tinysdr/spectrum"
)

// fakeRadio receives a tone at 1/8 of the sample rate above its frequency.
type fakeRadio struct {
	mu             sync.Mutex
	mhz, bandwidth int
	gain           tinysdr.Gain
	settings       int // number of changes
}

func (r *fakeRadio) update(f func()) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	f()
	r.settings++
	return nil
}

func (r *fakeRadio) get() (mhz, bandwidth int, gain tinysdr.Gain, settings int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mhz, r.bandwidth, r.gain, r.settings
}

func (r *fakeRadio) SetFrequency(mhz int) error     { return r.update(func() { r.mhz = mhz }) }
func (r *fakeRadio) SetGain(g tinysdr.Gain) error   { return r.update(func() { r.gain = g }) }
func (r *fakeRadio) SetBandwidth(mhz int) error     { return r.update(func() { r.bandwidth = mhz }) }
func (r *fakeRadio) Workspace() *spectrum.Workspace { return new(spectrum.Workspace) }
func (r *fakeRadio) StreamRate() tinysdr.Rate       { return tinysdr.Rate16M }

func tone(n int) []tinysdr.Sample {
	s := make([]tinysdr.Sample, n)
	for i := range s {
		sin, cos := math.Sincos(2 * math.Pi * float64(i%8) / 8)
		re, im := int(math.Round(500*cos)), int(math.Round(-500*sin))
		s[i] = tinysdr.Sample(re&0x3ff | im&0x3ff<<10)
	}
	return s
}

func (r *fakeRadio) Capture(n int, _ tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error) {
	time.Sleep(time.Millisecond)
	return tone(n), 205 * time.Microsecond, nil
}

func (r *fakeRadio) Stream(process func(uint64, []tinysdr.Sample) bool) error {
	part := tone(4096)
	for first := uint64(0); process(first, part); first += 4096 {
		time.Sleep(20 * time.Microsecond)
	}
	return nil
}

// pollPort returns from Read at once when there is no data, like the USB port of a board.
type pollPort struct{ net.Conn }

func (p pollPort) Read(b []byte) (int, error) {
	p.SetReadDeadline(time.Now().Add(100 * time.Microsecond))
	n, err := p.Conn.Read(b)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		err = nil
	}
	return n, err
}

type test struct {
	*testing.T
	radio  *fakeRadio
	url    string
	events *bufio.Reader
	mu     sync.Mutex
	board  net.Conn
}

// start runs a server with one open page.
func start(t *testing.T) *test {
	tt := &test{T: t, radio: &fakeRadio{}}
	connect := func() (*host.Client, error) {
		a, b := net.Pipe()
		server := protocol.NewServer(pollPort{b}, tt.radio, protocol.Device{
			Family: "S3SDR", MaxSamples: 16380, MinMHz: 100, MaxMHz: 6000,
			Limits: protocol.Limits{Gain: [3]int{0, 79, 1}, Bandwidth: &[4]int{13, 60, 1, 22}, Rates: []int{80e6, 40e6, 16e6}, Bits: []int{8, 10}},
			Build:  protocol.Build{Revision: "abc", Profile: "esp32s3"},
		})
		go server.Work(new(protocol.StreamMemory))
		time.Sleep(10 * time.Millisecond) // the worker must be ready for CAPS
		go server.Serve()
		tt.mu.Lock()
		tt.board = b
		tt.mu.Unlock()
		return host.New(a), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := New(connect, 2437, io.Discard)
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	web := httptest.NewServer(s.Handler(false))
	tt.url = web.URL
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run does not end")
		}
		web.CloseClientConnections()
		web.Close()
	})
	reply, err := http.Get(tt.url + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reply.Body.Close() })
	tt.events = bufio.NewReaderSize(reply.Body, 1<<16)
	tt.state(func(st testState) bool { return st.Device != nil })
	return tt
}

type testState struct {
	Device   *Device
	Settings Settings
	Error    string
}

// next reads events of one kind until ok returns true.
func next[T any](t *test, kind string, ok func(T) bool) T {
	t.Helper()
	// The server always sends frames, so the number of events is the limit.
	for range 1000 {
		name, err := t.events.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		data, _ := t.events.ReadString('\n')
		t.events.ReadString('\n')
		var v T
		if strings.TrimSpace(name) != "event: "+kind {
			continue
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &v); err != nil {
			t.Fatal(err)
		}
		if ok(v) {
			return v
		}
	}
	t.Fatalf("no %s event that fits", kind)
	panic("unreachable")
}

func (t *test) state(ok func(testState) bool) testState {
	t.Helper()
	return next(t, "state", ok)
}

func (t *test) frame(ok func(frame) bool) frame { t.Helper(); return next(t, "frame", ok) }

func (t *test) post(body string, want int) {
	t.Helper()
	reply, err := http.Post(t.url+"/api/settings", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(reply.Body)
	reply.Body.Close()
	if reply.StatusCode != want {
		t.Errorf("%s: status %d %s, want %d", body, reply.StatusCode, text, want)
	}
}

func (t *test) get(path string) (*http.Response, []byte) {
	t.Helper()
	reply, err := http.Get(t.url + path)
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	data, err := io.ReadAll(reply.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply, data
}

func peakBin(f frame) int {
	best := 0
	for i, p := range f.Power {
		if p > f.Power[best] {
			best = i
		}
	}
	return best
}

func TestModes(t *testing.T) {
	t.Parallel()
	tt := start(t)
	f := tt.frame(func(frame) bool { return true })
	if f.Center != 2437 || f.Rate != 80e6 || len(f.Power) != 1024 || peakBin(f) != 640 {
		t.Errorf("spectrum: center %d rate %d, %d bins, peak %d", f.Center, f.Rate, len(f.Power), peakBin(f))
	}
	tt.post(`{"mode":"iq","bins":4096,"rate":40000000,"bits":10}`, http.StatusNoContent)
	f = tt.frame(func(f frame) bool { return f.Rate == 40e6 })
	if len(f.Power) != 4096 || peakBin(f) != 2560 || f.Power[2560] < -5 || f.Power[2560] > 5 {
		t.Errorf("iq: %d bins, peak %d", len(f.Power), peakBin(f))
	}
	tt.post(`{"mode":"stream","decimation":128,"bins":256}`, http.StatusNoContent)
	f = tt.frame(func(f frame) bool { return f.Rate == 125e3 })
	if mhz, _, _, _ := tt.radio.get(); mhz != 2433 || f.Center != 2437 || len(f.Power) != 256 {
		t.Errorf("stream: tuned to %d, center %d, %d bins", mhz, f.Center, len(f.Power))
	}
	tt.post(`{"mode":"iq","bins":4096}`, http.StatusNoContent)
	tt.post(`{"mode":"spectrum"}`, http.StatusNoContent)
	tt.frame(func(f frame) bool { return f.Rate == 40e6 && len(f.Power) == 2048 })
}

func TestSettings(t *testing.T) {
	t.Parallel()
	tt := start(t)
	tt.post(`{"freq":2412,"gain":40,"bandwidth":30}`, http.StatusNoContent)
	tt.frame(func(f frame) bool { return f.Center == 2412 })
	mhz, bandwidth, gain, before := tt.radio.get()
	if mhz != 2412 || bandwidth != 30 || gain != (tinysdr.Gain{Manual: true, Index: 40}) {
		t.Errorf("got %d MHz, bandwidth %d, gain %+v", mhz, bandwidth, gain)
	}
	for _, body := range []string{
		`{"freq":1}`, `{"gain":80}`, `{"gain":-2}`, `{"bandwidth":61}`, `{"rate":1}`, `{"bins":300}`, `{"bins":4096}`,
		`{"bits":9}`, `{"decimation":32}`, `{"streamBits":5}`, `{"mode":"x"}`, `{"nope":1}`, `x`, `{"mode":"stream","freq":101}`,
	} {
		tt.post(body, http.StatusBadRequest)
	}
	tt.post(`{"paused":true}`, http.StatusNoContent)
	tt.state(func(s testState) bool { return s.Settings.Paused })
	if _, _, _, after := tt.radio.get(); after != before {
		t.Errorf("bad settings reached the radio")
	}
}

func TestSave(t *testing.T) {
	t.Parallel()
	tt := start(t)
	if reply, _ := tt.get("/api/capture?format=wav"); reply.StatusCode != http.StatusBadRequest {
		t.Errorf("wav: status %d", reply.StatusCode)
	}
	tt.frame(func(frame) bool { return true })
	reply, data := tt.get("/api/spectrum.csv")
	if !strings.HasPrefix(string(data), "mhz,dbfs\n2397.000000,") || strings.Count(string(data), "\n") != 1025 {
		t.Errorf("csv: %s %.60q", reply.Status, data)
	}
	for format, size := range map[string]int{"cs8": 2, "cf32": 8} {
		reply, data := tt.get("/api/capture?format=" + format)
		name := reply.Header.Get("Content-Disposition")
		if len(data) != 16380*size || !strings.Contains(name, "tinysdr_2437MHz_80000000Sps."+format) {
			t.Errorf("%s: %d bytes, %s", format, len(data), name)
		}
	}
	// A capture also works while the page is paused.
	tt.post(`{"paused":true}`, http.StatusNoContent)
	if _, data := tt.get("/api/capture?format=cs8"); len(data) != 2*16380 {
		t.Errorf("paused: %d bytes", len(data))
	}
	tt.post(`{"mode":"stream","decimation":1024}`, http.StatusNoContent)
	reply, data = tt.get("/api/capture?format=cs8&seconds=1")
	if len(data) != 2*15625 || !strings.Contains(reply.Header.Get("Content-Disposition"), "_15625Sps.cs8") {
		t.Errorf("stream: %s, %d bytes", reply.Status, len(data))
	}
}

func TestReconnect(t *testing.T) {
	t.Parallel()
	tt := start(t)
	tt.post(`{"freq":2412,"gain":40}`, http.StatusNoContent)
	tt.frame(func(f frame) bool { return f.Center == 2412 })
	tt.radio.update(func() { tt.radio.mhz, tt.radio.gain = 0, tinysdr.Gain{} })
	tt.mu.Lock()
	tt.board.Close()
	tt.mu.Unlock()
	tt.state(func(s testState) bool { return s.Device == nil && s.Error != "" })
	tt.post(`{"freq":2440}`, http.StatusServiceUnavailable)
	tt.state(func(s testState) bool { return s.Device != nil })
	tt.frame(func(f frame) bool { return f.Center == 2412 })
	if mhz, _, gain, _ := tt.radio.get(); mhz != 2412 || gain.Index != 40 {
		t.Errorf("after the restart: %d MHz, gain %+v", mhz, gain)
	}
}

func TestOtherSites(t *testing.T) {
	t.Parallel()
	h := New(nil, 2412, io.Discard).Handler(false)
	for _, c := range []struct {
		method, target, host, header, value string
		want                                int
	}{
		{"GET", "/", "localhost:8080", "", "", 200},
		{"GET", "/app.js", "[::1]:8080", "", "", 200},
		{"GET", "/", "example.com", "", "", 403},
		{"GET", "/api/spectrum.csv", "127.0.0.1:8080", "", "", 404},
		{"GET", "/api/spectrum.csv", "localhost:8080", "Sec-Fetch-Site", "cross-site", 403},
		{"GET", "/api/capture?format=cs8", "localhost:8080", "Sec-Fetch-Site", "same-origin", 503},
		{"POST", "/api/settings", "localhost:8080", "Origin", "http://example.com", 403},
		{"POST", "/api/settings", "localhost:8080", "Origin", "http://localhost:8080", 503},
	} {
		r := httptest.NewRequest(c.method, c.target, strings.NewReader("{}"))
		r.Host = c.host
		if c.header != "" {
			r.Header.Set(c.header, c.value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%+v: got %d", c, w.Code)
		}
	}
}
