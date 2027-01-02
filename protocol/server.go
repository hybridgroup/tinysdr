package protocol

import (
	"errors"
	"io"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/spectrum"
)

const maxLine = 128

// Server answers commands from one client.
type Server struct {
	rw     io.ReadWriter
	radio  Radio
	device Device
	gain   tinysdr.Gain
	mhz    int

	line    [maxLine]byte
	n       int
	tooLong bool
	out     []byte

	analyzer *spectrum.Analyzer // nil without Spectrum
	stream   spectrumStream

	iq        *iqStream // set by Work before canStream
	canStream atomic.Bool
}

// NewServer returns a Server for radio that uses rw, such as a serial port.
func NewServer(rw io.ReadWriter, radio Radio, device Device) *Server {
	s := &Server{rw: rw, radio: radio, device: device, mhz: tinysdr.DefaultMHz}
	size := 256
	if r, ok := radio.(Spectrum); ok {
		s.analyzer = spectrum.New(r.Workspace())
		size = SpectrumHeaderSize + spectrum.MaxBins + 4
	}
	s.out = make([]byte, 0, size)
	return s
}

// Serve handles commands until rw returns an error. It returns nil on io.EOF.
func (s *Server) Serve() error {
	in := make([]byte, 64)
	s.stream.active = false
	s.abortIQ()
	for {
		n, err := s.rw.Read(in)
		for _, c := range in[:n] {
			if err := s.input(c); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if s.streaming() {
			if err := s.sendIQ(); err != nil {
				return err
			}
		} else if s.stream.active {
			if err := s.streamSpectrum(); err != nil {
				return err
			}
			// Capture and Write do not let other goroutines run.
			runtime.Gosched()
		} else if n == 0 {
			// TinyGo serial ports do not block when there is no data.
			time.Sleep(time.Millisecond)
		}
	}
}

func (s *Server) input(c byte) error {
	if s.streaming() {
		// Any byte stops the stream.
		return s.stopIQ()
	}
	if s.stream.active {
		// Any newline stops the stream.
		if c == '\n' {
			return s.endSpectrum(0, true)
		}
		return nil
	}
	if c != '\n' {
		if s.n == len(s.line) {
			s.tooLong = true
			return nil
		}
		s.line[s.n] = c
		s.n++
		return nil
	}
	line, tooLong := s.line[:s.n], s.tooLong
	s.n, s.tooLong = 0, false
	if tooLong {
		return s.reply("ERR command")
	}
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	if len(line) == 0 {
		return nil
	}
	// The string shares s.line, so it is only valid until the next input.
	return s.command(unsafe.String(&line[0], len(line)))
}

func (s *Server) command(line string) error {
	name, args, _ := strings.Cut(line, " ")
	switch name {
	case "SYNC":
		s.out = append(append(s.out[:0], "SYNC "...), args...)
		return s.flush()
	case "FREQ":
		mhz, ok := parseInt(args)
		if !ok || mhz < s.device.MinMHz || mhz > s.device.MaxMHz {
			return s.reply("ERR freq_args")
		}
		err := s.radio.SetFrequency(mhz)
		if err == nil {
			s.mhz = mhz
		}
		return s.result(err)
	case "BANDWIDTH":
		mhz, ok := parseInt(args)
		bw := s.device.Limits.Bandwidth
		if !ok || bw == nil || mhz != 0 && (mhz < bw[0] || mhz > bw[1]) {
			return s.reply("ERR bandwidth_args")
		}
		return s.result(s.radio.SetBandwidth(mhz))
	case "GAIN":
		return s.setGain(args)
	case "LPF":
		return s.setFilter(args)
	case "SPEC":
		return s.startSpectrum(args)
	case "IQS":
		return s.startIQ(args)
	case "DC":
		return s.setDC(args)
	case "CAP":
		return s.capture(args, Bits32)
	case "CAP16":
		return s.capture(args, Bits16)
	case "CAP20":
		return s.capture(args, Bits20)
	}
	if args != "" {
		return s.reply("ERR command")
	}
	return s.query(name)
}

func (s *Server) query(name string) error {
	d := &s.device
	out := s.out[:0]
	switch name {
	case "INFO":
		out = append(out, d.Family...)
		out = appendInts(out, ' ', Version)
		out = append(out, " burst"...)
		out = appendInts(out, ' ', d.MaxSamples)
	case "CAPS":
		out = append(out, "CAPS VERSION RXLIMITS TUNEEXT GAIN HWAGC"...)
		if _, ok := s.radio.(Filter); ok {
			out = append(out, " LPFANA"...)
		}
		if s.analyzer != nil {
			// Clients only ask for TRANSPORT? if UARTBAUD is there, and SPEC needs it.
			out = append(out, " UARTBAUD SPEC SPECN SPECCAPS SPECSTAT DCT"...)
		}
		if s.canStream.Load() {
			out = append(out, " IQS"...)
		}
	case "VERSION?":
		out = append(out, `VERSION {"revision":`...)
		out = strconv.AppendQuote(out, d.Build.Revision)
		out = append(out, `,"build_date":`...)
		out = strconv.AppendQuote(out, d.Build.Date)
		out = append(out, `,"build_timestamp":`...)
		out = strconv.AppendQuote(out, d.Build.Timestamp)
		out = append(out, `,"profile":`...)
		out = strconv.AppendQuote(out, d.Build.Profile)
		out = append(out, '}')
	case "TRANSPORT?":
		out = append(append(out, "TRANSPORT "...), d.Transport...)
	case "RANGE?":
		out = append(out, "RANGE"...)
		out = appendInts(out, ' ', d.MinMHz, d.MaxMHz, 1)
	case "LIMITS?":
		out = append(out, `LIMITS {"gain":`...)
		out = appendArray(out, d.Limits.Gain[:])
		out = append(out, `,"bandwidth":`...)
		if d.Limits.Bandwidth == nil {
			out = append(out, "null"...)
		} else {
			out = appendArray(out, d.Limits.Bandwidth[:])
		}
		out = append(out, `,"rates":`...)
		out = appendArray(out, d.Limits.Rates)
		out = append(out, `,"bits":`...)
		out = appendArray(out, d.Limits.Bits)
		out = append(out, '}')
	case "GAIN?":
		// Clients expect an index in both modes. It is 0 for AGC.
		mode, index := "GAIN HARDWARE", 0
		if s.gain.Manual {
			mode, index = "GAIN MANUAL", int(s.gain.Index)
		}
		out = append(out, mode...)
		out = appendInts(out, ' ', index)
	case "LPF?":
		f, ok := s.radio.(Filter)
		if !ok {
			return s.reply("ERR command")
		}
		selected, calibrated := f.FilterCode()
		out = append(out, "LPF"...)
		out = appendInts(out, ' ', selected, calibrated)
	case "SPECINFO?":
		if s.analyzer == nil {
			return s.reply("ERR command")
		}
		out = s.appendSpectrumInfo(out)
	case "DC?":
		if s.analyzer == nil {
			return s.reply("ERR command")
		}
		out = append(out, "DC 0"...)
		if s.analyzer.TrackDC {
			out[len(out)-1] = '1'
		}
	case "RELEASE":
		out = append(out, "OK"...)
	default:
		out = append(out, "ERR command"...)
	}
	s.out = out
	return s.flush()
}

func (s *Server) setGain(args string) error {
	var gain tinysdr.Gain
	mode, value, _ := strings.Cut(args, " ")
	switch {
	case args == "HARDWARE":
	case mode == "MANUAL":
		index, ok := parseInt(value)
		if !ok || index < s.device.Limits.Gain[0] || index > s.device.Limits.Gain[1] {
			return s.reply("ERR gain_args")
		}
		gain = tinysdr.Gain{Manual: true, Index: uint8(index)}
	default:
		return s.reply("ERR gain_args")
	}
	err := s.radio.SetGain(gain)
	if err == nil {
		s.gain = gain
	}
	return s.result(err)
}

func (s *Server) setFilter(args string) error {
	f, ok := s.radio.(Filter)
	if !ok {
		return s.reply("ERR command")
	}
	code := tinysdr.FilterAuto
	if args != "AUTO" {
		if code, ok = parseInt(args); !ok {
			return s.reply("ERR lpf_args")
		}
	}
	if f.SetFilterCode(code) != nil {
		return s.reply("ERR lpf_args")
	}
	return s.reply("OK")
}

func (s *Server) capture(args string, bits int) error {
	first, second, _ := strings.Cut(args, " ")
	n, ok1 := parseInt(first)
	rate, ok2 := parseInt(second)
	if !ok1 || !ok2 || n < 1 || n > s.device.MaxSamples || !s.hasRate(rate) {
		return s.reply("ERR capture_args")
	}
	samples, elapsed, err := s.radio.Capture(n, tinysdr.Rate(rate))
	switch {
	case errors.Is(err, tinysdr.ErrTimeout):
		return s.reply("ERR capture_timeout")
	case err != nil:
		return s.reply("ERR capture")
	}
	payload := pack(samples, bits)

	out := append(s.out[:0], "DATA"...)
	out = appendInts(out, ' ', len(samples))
	out = append(out, ' ')
	crc := Checksum(payload)
	for shift := 28; shift >= 0; shift -= 4 {
		out = append(out, "0123456789abcdef"[crc>>shift&15])
	}
	s.out = appendInts(out, ' ', int(elapsed.Microseconds()))
	if err := s.flush(); err != nil {
		return err
	}
	return s.write(payload)
}

func (s *Server) hasRate(code int) bool {
	if code > 255 {
		return false
	}
	hz := tinysdr.Rate(code).Hz()
	for _, r := range s.device.Limits.Rates {
		if r == hz && hz != 0 {
			return true
		}
	}
	return false
}

func (s *Server) result(err error) error {
	if err != nil {
		return s.reply("ERR radio")
	}
	return s.reply("OK")
}

func (s *Server) reply(line string) error {
	s.out = append(s.out[:0], line...)
	return s.flush()
}

func (s *Server) flush() error {
	s.out = append(s.out, '\n')
	return s.write(s.out)
}

func (s *Server) write(p []byte) error {
	for len(p) > 0 {
		n, err := s.rw.Write(p)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

// parseInt accepts plain decimal digits only.
func parseInt(s string) (int, bool) {
	if len(s) == 0 || len(s) > 9 {
		return 0, false
	}
	v := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		v = v*10 + int(s[i]-'0')
	}
	return v, true
}

// appendInts writes sep before each value.
func appendInts(out []byte, sep byte, values ...int) []byte {
	for _, v := range values {
		out = append(out, sep)
		out = strconv.AppendInt(out, int64(v), 10)
	}
	return out
}

func appendArray(out []byte, values []int) []byte {
	out = append(out, '[')
	for i, v := range values {
		if i > 0 {
			out = append(out, ',')
		}
		out = strconv.AppendInt(out, int64(v), 10)
	}
	return append(out, ']')
}
