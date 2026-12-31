package protocol

import (
	"encoding/binary"
	"errors"
	"math/bits"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/spectrum"
)

// Flags of a SpectrumFrame.
const (
	SpectrumPeak    = 1 << 0 // the bins hold the maximum, not the mean
	SpectrumSkipped = 1 << 1 // some samples were not processed
	SpectrumDropped = 1 << 2 // an earlier frame was lost
	SpectrumGaps    = 1 << 3 // the frame comes from separate captures
)

const codesPerDB = 2

// SpectrumHeaderSize is the size of a frame before its bins.
const SpectrumHeaderSize = 28

// SpectrumFrame is the header of an SPC1 frame.
// See https://github.com/ESPARGOS/esp-sdr/blob/main/docs/spectrum.md
type SpectrumFrame struct {
	Sequence    uint32
	FirstSample uint64
	Samples     uint32
	FFTs        uint16
	Flags       uint8
	Gain        uint8
	Drops       uint16
	BinsLog2    uint8
}

// AppendHeader appends the header. The power codes follow it, then the checksum.
func (f *SpectrumFrame) AppendHeader(out []byte) []byte {
	out = append(out, "SPC1"...)
	out = binary.LittleEndian.AppendUint32(out, f.Sequence)
	out = binary.LittleEndian.AppendUint64(out, f.FirstSample)
	out = binary.LittleEndian.AppendUint32(out, f.Samples)
	out = binary.LittleEndian.AppendUint16(out, f.FFTs)
	out = append(out, f.Flags, f.Gain)
	out = binary.LittleEndian.AppendUint16(out, f.Drops)
	return append(out, f.BinsLog2, codesPerDB)
}

// AppendChecksum appends the CRC-32 of frame, which holds a header and its codes.
func AppendChecksum(frame []byte) []byte {
	return binary.LittleEndian.AppendUint32(frame, Checksum(frame))
}

var ErrFrame = errors.New("protocol: damaged spectrum frame")

// ParseSpectrumFrame returns the header and the power codes of a complete frame.
func ParseSpectrumFrame(frame []byte) (SpectrumFrame, []byte, error) {
	var f SpectrumFrame
	end := len(frame) - 4
	if end < SpectrumHeaderSize || string(frame[:4]) != "SPC1" ||
		binary.LittleEndian.Uint32(frame[end:]) != Checksum(frame[:end]) {
		return f, nil, ErrFrame
	}
	f = SpectrumFrame{
		Sequence:    binary.LittleEndian.Uint32(frame[4:]),
		FirstSample: binary.LittleEndian.Uint64(frame[8:]),
		Samples:     binary.LittleEndian.Uint32(frame[16:]),
		FFTs:        binary.LittleEndian.Uint16(frame[20:]),
		Flags:       frame[22],
		Gain:        frame[23],
		Drops:       binary.LittleEndian.Uint16(frame[24:]),
		BinsLog2:    frame[26],
	}
	codes := frame[SpectrumHeaderSize:end]
	if f.BinsLog2 > 15 || len(codes) != 1<<f.BinsLog2 || frame[27] != codesPerDB {
		return f, nil, ErrFrame
	}
	return f, codes, nil
}

// PowerDBFS converts a power code to dB below a full scale tone.
func PowerDBFS(code byte) float64 {
	// Full scale is 1<<15, or 90.3 dB. The Hann window takes 6.0 dB from a tone.
	return float64(code)/codesPerDB - 84.3
}

const statsInterval = 250 * time.Millisecond

// spectrumStream is the state of a SPEC command.
type spectrumStream struct {
	active   bool
	stats    bool
	bins     int
	rate     tinysdr.Rate
	duration time.Duration // zero runs until the client stops it
	start    time.Time
	heapFree uint32

	frames  uint32
	ffts    uint32
	samples uint64

	statsStart time.Time
	statsBusy  time.Duration
	statsFFTs  uint32
}

// startSpectrum handles SPEC <ms> <stride> <units> <detector> <rate> [<bins> [<stats>]].
func (s *Server) startSpectrum(args string) error {
	if s.analyzer == nil {
		return s.reply("ERR command")
	}
	v := [7]int{5: spectrum.MinBins}
	n, more := 0, true
	for ; more; n++ {
		var field string
		field, args, more = strings.Cut(args, " ")
		value, ok := parseInt(field)
		if !ok || n == len(v) {
			return s.reply("ERR spec_args")
		}
		v[n] = value
	}
	bins := v[5]
	if n < 5 || v[1] != 1 || v[2] < 1 || v[2] > 1000 || v[3] > 1 || !s.hasRate(v[4]) || v[6] > 1 ||
		bins < spectrum.MinBins || bins > spectrum.MaxBins || bins&(bins-1) != 0 || bins > s.device.MaxSamples {
		return s.reply("ERR spec_args")
	}
	s.analyzer.Peak = v[3] == 1
	rate := tinysdr.Rate(v[4])
	out := append(s.out[:0], "SPEC"...)
	s.out = appendInts(out, ' ', bins, rate.Hz(), s.device.MaxSamples, s.mhz)
	if err := s.flush(); err != nil {
		return err
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	now := time.Now()
	s.stream = spectrumStream{
		active: true, stats: v[6] == 1, bins: bins, rate: rate,
		duration: time.Duration(v[0]) * time.Millisecond,
		start:    now, statsStart: now, heapFree: uint32(mem.HeapIdle),
	}
	return nil
}

// streamSpectrum makes one capture and sends one frame.
func (s *Server) streamSpectrum() error {
	st := &s.stream
	begin := time.Now()
	elapsed := begin.Sub(st.start)
	if st.duration != 0 && elapsed >= st.duration {
		return s.endSpectrum(0, false)
	}
	samples, _, err := s.radio.Capture(s.device.MaxSamples, st.rate)
	if err != nil {
		status := uint64(1)
		if errors.Is(err, tinysdr.ErrTimeout) {
			status = 2
		}
		return s.endSpectrum(status, false)
	}
	gain := samples[0].Gain()
	ffts, err := s.analyzer.Analyze(samples, st.bins)
	if err != nil {
		return s.endSpectrum(1, false)
	}
	frame := SpectrumFrame{
		Sequence:    st.frames,
		FirstSample: uint64(elapsed.Microseconds()) * uint64(st.rate.Hz()/1000) / 1000,
		Samples:     uint32(len(samples)),
		FFTs:        uint16(ffts),
		Flags:       SpectrumGaps,
		Gain:        gain,
		BinsLog2:    uint8(bits.TrailingZeros(uint(st.bins))),
	}
	if s.analyzer.Peak {
		frame.Flags |= SpectrumPeak
	}
	s.out = AppendChecksum(s.analyzer.AppendCodes(frame.AppendHeader(s.out[:0])))
	st.statsBusy += time.Since(begin)
	st.frames++
	st.ffts += uint32(ffts)
	st.statsFFTs += uint32(ffts)
	st.samples += uint64(len(samples))
	if err := s.write(s.out); err != nil {
		return err
	}
	if st.stats && time.Since(st.statsStart) >= statsInterval {
		return s.sendStats()
	}
	return nil
}

// sendStats sends an SPS1 record, see esp-sdr docs/spectrum.md.
func (s *Server) sendStats() error {
	st := &s.stream
	now := time.Now()
	us := uint64(now.Sub(st.statsStart).Microseconds())
	analyzed := uint64(st.statsFFTs) * uint64(st.bins)
	total := us * uint64(st.rate.Hz()/1000) / 1000

	out := append(s.out[:0], "SPS1"...)
	out = binary.LittleEndian.AppendUint16(out, uint16(uint64(st.statsBusy.Microseconds())*1000/us))
	out = binary.LittleEndian.AppendUint16(out, 0) // there is no second core
	out = binary.LittleEndian.AppendUint16(out, uint16((analyzed*1000+total/2)/total))
	out = binary.LittleEndian.AppendUint16(out, 0)
	out = binary.LittleEndian.AppendUint32(out, st.heapFree)
	// TinyGo does not report the largest free block. The rest does not apply to snapshots.
	for range 4 {
		out = binary.LittleEndian.AppendUint32(out, 0)
	}
	out = binary.LittleEndian.AppendUint32(out, uint32(uint64(st.statsFFTs)*1000000/us))
	s.out = AppendChecksum(out)
	st.statsStart, st.statsBusy, st.statsFFTs = now, 0, 0
	return s.write(s.out)
}

// endSpectrum sends the last line of a stream. Its fields are status, detail, captures,
// samples, time in us, 2 timing values, frames, drops, abandoned, FFTs and stopped.
func (s *Server) endSpectrum(status uint64, stopped bool) error {
	st := &s.stream
	st.active = false
	values := [12]uint64{
		0: status, 2: uint64(st.frames), 3: st.samples, 4: uint64(time.Since(st.start).Microseconds()),
		7: uint64(st.frames), 10: uint64(st.ffts),
	}
	if stopped {
		values[11] = 1
	}
	out := append(s.out[:0], "SPECEND"...)
	for _, v := range values {
		out = strconv.AppendUint(append(out, ' '), v, 10)
	}
	s.out = out
	return s.flush()
}

// appendSpectrumInfo lists each profile as rate, code, bins, stride, units, continuous.
func (s *Server) appendSpectrumInfo(out []byte) []byte {
	transport, _, _ := strings.Cut(s.device.Transport, " ")
	out = append(out, `SPECINFO {"continuous":false,"transports":[`...)
	out = strconv.AppendQuote(out, transport)
	out = append(out, `],"profiles":[`...)
	first := true
	for code := range 256 {
		if !s.hasRate(code) {
			continue
		}
		for bins := spectrum.MinBins; bins <= spectrum.MaxBins; bins *= 2 {
			if !first {
				out = append(out, ',')
			}
			first = false
			profile := [...]int{tinysdr.Rate(code).Hz(), code, bins, 1, 1, 0}
			out = appendArray(out, profile[:])
		}
	}
	return append(out, "]}"...)
}

// setDC selects the DC correction of SPEC. The replies are not documented.
func (s *Server) setDC(args string) error {
	if s.analyzer == nil {
		return s.reply("ERR command")
	}
	if args != "0" && args != "1" {
		return s.reply("ERR dc_args")
	}
	s.analyzer.TrackDC = args == "1"
	return s.reply("OK")
}
