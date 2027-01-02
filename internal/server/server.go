// Package server shows the data of a receiver on a web page.
package server

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
	"github.com/hybridgroup/tinysdr/internal/export"
)

//go:embed web
var web embed.FS

const (
	maxRecording = 60 * time.Second
	// maxChunks is about 8 seconds of a stream at the highest rate.
	maxChunks = 4096
)

// Server owns the connection to one receiver. Run reads from it, and Handler has the page.
type Server struct {
	connect func() (*host.Client, error)
	log     io.Writer
	wake    chan struct{} // tells Run about changes

	mu         sync.Mutex
	set        Settings
	generation int     // of set
	device     *Device // nil without a connection
	err        string
	pages      map[*page]struct{}
	recording  *recording
	last       *host.Spectrum
}

// page is one open web page.
type page struct {
	state chan struct{}
	frame chan []byte // only holds the newest frame
}

// New returns a Server that calls connect to open the receiver, tuned to freq in MHz.
func New(connect func() (*host.Client, error), freq int, log io.Writer) *Server {
	return &Server{
		connect: connect,
		log:     log,
		wake:    make(chan struct{}, 1),
		pages:   map[*page]struct{}{},
		err:     "connecting",
		set: Settings{
			Mode: modeSpectrum, Freq: freq, Gain: autoGain, Bins: 1024, Bits: 8,
			Decimation: 64, StreamBits: 8,
		},
	}
}

func (s *Server) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// changed tells the pages to get the state. The caller holds mu.
func (s *Server) changed() {
	for p := range s.pages {
		select {
		case p.state <- struct{}{}:
		default:
		}
	}
}

func (s *Server) online(d *Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.device, s.err = d, ""
	s.set.fit(d)
	s.generation++
	s.changed()
	fmt.Fprintf(s.log, "Connected to %s\n", d.Family)
}

func (s *Server) offline(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.device != nil || s.err != err.Error() {
		fmt.Fprintln(s.log, "Not connected:", err)
	}
	s.device, s.err = nil, err.Error()
	s.changed()
}

func (s *Server) setError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != err.Error() {
		s.err = err.Error()
		s.changed()
	}
}

// job returns what the receiver should do. It is idle when nobody needs data.
func (s *Server) job() (set Settings, generation int, rec *recording, idle bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set, s.generation, s.recording, s.recording == nil && (s.set.Paused || len(s.pages) == 0)
}

func (s *Server) maxSamples() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.device.MaxSamples
}

func (s *Server) mostBits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Max(s.device.Limits.Bits)
}

func (s *Server) fixedBandwidth() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.device.Limits.Bandwidth == nil
}

// frame is a spectrum for the page. Power is in 0.1 dB to keep it short.
type frame struct {
	Center int    `json:"center"` // MHz
	Rate   int    `json:"rate"`
	FFTs   int    `json:"ffts"`
	Lost   uint64 `json:"lost"`
	Power  []int  `json:"power"`
}

func (s *Server) publish(sp *host.Spectrum, lost uint64) {
	f := frame{Center: sp.CenterMHz, Rate: sp.Rate, FFTs: sp.FFTs, Lost: lost, Power: make([]int, len(sp.Power))}
	for i, p := range sp.Power {
		f.Power[i] = int(math.Round(p * 10))
	}
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != "" {
		s.err = ""
		s.changed()
	}
	if s.set.Paused {
		return
	}
	s.last = sp
	for p := range s.pages {
		// Only this function sends, so there is room after the old frame is gone.
		select {
		case <-p.frame:
		default:
		}
		p.frame <- data
	}
}

// Handler returns the page and its API. Without remote, it refuses requests that use
// another name than this computer, so other web sites cannot reach it with DNS.
func (s *Server) Handler(remote bool) http.Handler {
	files, err := fs.Sub(web, "web")
	if err != nil {
		panic(err)
	}
	api := http.NewServeMux()
	api.HandleFunc("GET /api/events", s.events)
	api.HandleFunc("POST /api/settings", s.settings)
	api.HandleFunc("GET /api/capture", s.capture)
	api.HandleFunc("GET /api/spectrum.csv", s.csv)

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(files))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "same-origin", "none":
			api.ServeHTTP(w, r)
		default:
			http.Error(w, "request from another site", http.StatusForbidden)
		}
	})
	safe := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !remote && !isLocal(r.Host) {
			http.Error(w, "unknown host", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		safe.ServeHTTP(w, r)
	})
}

func isLocal(hostport string) bool {
	name, _, err := net.SplitHostPort(hostport)
	if err != nil {
		name = hostport
	}
	if name == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(name)
	return err == nil && addr.IsLoopback()
}

func (s *Server) state() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, _ := json.Marshal(struct {
		Device   *Device  `json:"device"`
		Settings Settings `json:"settings"`
		Error    string   `json:"error"`
	}{s.device, s.set, s.err})
	return data
}

// events sends the state and the spectra until the page closes.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	p := &page{state: make(chan struct{}, 1), frame: make(chan []byte, 1)}
	p.state <- struct{}{}
	s.mu.Lock()
	s.pages[p] = struct{}{}
	s.mu.Unlock()
	s.notify()
	defer func() {
		s.mu.Lock()
		delete(s.pages, p)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	out := http.NewResponseController(w)
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-p.state:
			_, err = fmt.Fprintf(w, "event: state\ndata: %s\n\n", s.state())
		case data := <-p.frame:
			_, err = fmt.Fprintf(w, "event: frame\ndata: %s\n\n", data)
		}
		if err != nil || out.Flush() != nil {
			return
		}
	}
}

// settings changes the values that are in the request and keeps the others.
func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.device == nil {
		http.Error(w, errOffline.Error(), http.StatusServiceUnavailable)
		return
	}
	set := s.set
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&set); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if set.Mode != s.set.Mode {
		set.fitBins()
	}
	if err := set.check(s.device); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if set != s.set {
		s.set = set
		s.generation++
		s.changed()
		s.notify()
	}
	w.WriteHeader(http.StatusNoContent)
}

// capture sends raw samples as a file.
func (s *Server) capture(w http.ResponseWriter, r *http.Request) {
	format := r.FormValue("format")
	write := export.CS8
	switch format {
	case "cs8":
	case "cf32":
		write = export.CF32
	default:
		http.Error(w, "format must be cs8 or cf32", http.StatusBadRequest)
		return
	}
	seconds := 1
	if v := r.FormValue("seconds"); v != "" {
		var err error
		if seconds, err = strconv.Atoi(v); err != nil || seconds < 1 || seconds > int(maxRecording/time.Second) {
			http.Error(w, fmt.Sprintf("seconds must be from 1 to %d", maxRecording/time.Second), http.StatusBadRequest)
			return
		}
	}
	rec := &recording{
		ctx: r.Context(), duration: time.Duration(seconds) * time.Second,
		chunks: make(chan []complex64, maxChunks),
	}
	set, err := s.startRecording(rec)
	if err != nil {
		status := http.StatusConflict
		if err == errOffline {
			status = http.StatusServiceUnavailable
		}
		http.Error(w, err.Error(), status)
		return
	}

	rate := set.Rate
	if set.Mode == modeStream {
		rate = tinysdr.Rate16M.Hz() / set.Decimation
	}
	sent := false
	for samples := range rec.chunks {
		if !sent {
			download(w, "application/octet-stream", fmt.Sprintf("tinysdr_%dMHz_%dSps.%s", set.Freq, rate, format))
			sent = true
		}
		if write(w, samples) != nil {
			return
		}
	}
	if rec.err == nil {
		return
	}
	if sent {
		// This makes the browser show a failed download.
		panic(http.ErrAbortHandler)
	}
	http.Error(w, rec.err.Error(), http.StatusBadGateway)
}

func download(w http.ResponseWriter, kind, name string) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
}

func (s *Server) startRecording(rec *recording) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.device == nil:
		return s.set, errOffline
	case s.recording != nil:
		return s.set, errBusy
	}
	s.recording = rec
	s.notify()
	return s.set, nil
}

// feedRecording adds samples of a stream to the recording, if there is one.
func (s *Server) feedRecording(samples []complex64, rate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.recording
	if rec == nil {
		return
	}
	if rec.ctx.Err() != nil {
		s.endRecording(errInterrupt)
		return
	}
	if !rec.started {
		rec.started = true
		rec.left = int(rec.duration.Seconds() * float64(rate))
	}
	samples = slices.Clone(samples[:min(len(samples), rec.left)])
	select {
	case rec.chunks <- samples:
	default:
		s.endRecording(errSlow)
		return
	}
	if rec.left -= len(samples); rec.left == 0 {
		s.endRecording(nil)
	}
}

// finishRecording ends the recording, if there is one.
func (s *Server) finishRecording(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endRecording(err)
}

// endStarted ends a recording that already has samples.
func (s *Server) endStarted(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recording != nil && s.recording.started {
		s.endRecording(err)
	}
}

// endRecording needs a caller that holds mu.
func (s *Server) endRecording(err error) {
	if rec := s.recording; rec != nil {
		rec.err = err
		close(rec.chunks)
		s.recording = nil
	}
}

// csv sends the newest spectrum as a file.
func (s *Server) csv(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	sp := s.last
	s.mu.Unlock()
	if sp == nil {
		http.Error(w, "there is no spectrum yet", http.StatusNotFound)
		return
	}
	download(w, "text/csv", fmt.Sprintf("tinysdr_%dMHz.csv", sp.CenterMHz))
	export.CSV(w, sp)
}
