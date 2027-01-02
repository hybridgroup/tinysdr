package protocol

import (
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/decimate"
)

// Flags of an IQFrame.
const (
	IQGap     = 1 << 0 // samples were lost before this frame
	IQDropped = 1 << 1 // one or more frames before this one were not sent
)

// IQHeaderSize is the size of a frame before its samples.
const IQHeaderSize = 24

const (
	iqPayload = 1024
	// iqQueue frames hold 8 ms at the highest rate.
	iqQueue = 8
	// iqBlocked is how long the host may stop reading.
	iqBlocked = 2 * time.Second
)

// IQFrame is the header of an IQS1 frame.
// See https://github.com/ESPARGOS/esp-sdr/blob/main/docs/iq-stream.md
type IQFrame struct {
	Sequence    uint32
	FirstSample uint64
	Samples     uint16
	Bits        uint8
	Flags       uint8
	Decimation  uint16
	Gain        uint8
	Shift       uint8
}

// put writes the header to the start of out.
func (f *IQFrame) put(out []byte) {
	copy(out, "IQS1")
	binary.LittleEndian.PutUint32(out[4:], f.Sequence)
	binary.LittleEndian.PutUint64(out[8:], f.FirstSample)
	binary.LittleEndian.PutUint16(out[16:], f.Samples)
	out[18], out[19] = f.Bits, f.Flags
	binary.LittleEndian.PutUint16(out[20:], f.Decimation)
	out[22], out[23] = f.Gain, f.Shift
}

// ParseIQHeader returns the header at the start of a frame and the size of the whole frame.
func ParseIQHeader(b []byte) (f IQFrame, size int, err error) {
	if len(b) < IQHeaderSize || string(b[:4]) != "IQS1" {
		return f, 0, ErrFrame
	}
	f = IQFrame{
		Sequence:    binary.LittleEndian.Uint32(b[4:]),
		FirstSample: binary.LittleEndian.Uint64(b[8:]),
		Samples:     binary.LittleEndian.Uint16(b[16:]),
		Bits:        b[18],
		Flags:       b[19],
		Decimation:  binary.LittleEndian.Uint16(b[20:]),
		Gain:        b[22],
		Shift:       b[23],
	}
	payload := int(f.Samples) * int(f.Bits) / 4
	if f.Bits != 4 && f.Bits != 8 && f.Bits != 16 || payload > iqPayload {
		return f, 0, ErrFrame
	}
	return f, IQHeaderSize + payload + 4, nil
}

// UnpackIQ checks a whole frame and appends its samples to dst, scaled to -1..1. It restores
// the sign of Q.
func UnpackIQ(dst []complex64, frame []byte) ([]complex64, error) {
	f, size, err := ParseIQHeader(frame)
	if err != nil {
		return dst, err
	}
	end := size - 4
	if len(frame) != size || binary.LittleEndian.Uint32(frame[end:]) != Checksum(frame[:end]) {
		return dst, ErrFrame
	}
	// The filter output of a full scale signal is 1<<14.
	scale := float32(int(1)<<(f.Shift&15)) / (1 << 14)
	p := frame[IQHeaderSize:end]
	for k := range int(f.Samples) {
		var i, q int
		switch f.Bits {
		case 4:
			i, q = int(int8(p[k]<<4)>>4), int(int8(p[k])>>4)
		case 8:
			i, q = int(int8(p[2*k])), int(int8(p[2*k+1]))
		default:
			i, q = int(int16(binary.LittleEndian.Uint16(p[4*k:]))), int(int16(binary.LittleEndian.Uint16(p[4*k+2:])))
		}
		dst = append(dst, complex(float32(i)*scale, -float32(q)*scale))
	}
	return dst, nil
}

// iqStream is the state of an IQS command. The worker fills frames and the Server sends them.
type iqStream struct {
	// Settings, which do not change while the worker runs.
	decimation int
	bits       int
	shift      int
	limit      uint64 // input samples, zero runs until the client stops it
	start      time.Time

	jobs    chan struct{}
	running atomic.Bool // the worker has a job
	stop    atomic.Bool
	failed  atomic.Uint32 // status for the end line

	filter *decimate.Filter
	i, q   [streamOutputs]int16
	next   uint64 // number of the next input sample
	output uint64 // number of the next output sample
	waits  bool   // skip until the input fits the decimation
	frame  IQFrame
	used   int  // samples in the frame that the worker fills
	drop   bool // the queue has no room for this frame

	frames [iqQueue][IQHeaderSize + iqPayload + 4]byte
	sizes  [iqQueue]int
	filled atomic.Uint32 // frames that the worker has finished
	sent   atomic.Uint32 // frames that the Server has sent

	// Results, which the Server reads after the worker ends.
	input, lost uint64
	made, drops uint32

	active   bool
	stopped  bool // by the client
	offset   int  // bytes of the frame that are sent
	progress time.Time
}

// StreamMemory is 15 KB that Work uses. As a global it cannot fail to fit at run time.
type StreamMemory struct {
	iq     iqStream
	filter decimate.Memory
}

// streaming reports whether an IQS command is active. It is safe before Work has started.
func (s *Server) streaming() bool { return s.canStream.Load() && s.iq.active }

// streamOutputs is enough for the samples of one call at the lowest decimation.
const streamOutputs = 64

// Work filters the samples of IQS commands. Run it on a core of its own, before Serve.
// It does nothing if the Radio does not implement Stream.
func (s *Server) Work(m *StreamMemory) {
	if _, ok := s.radio.(Stream); !ok {
		return
	}
	m.iq.filter = m.filter.Filter()
	m.iq.jobs = make(chan struct{}, 1)
	s.iq = &m.iq
	s.canStream.Store(true)
	for range s.iq.jobs {
		q := s.iq
		err := s.radio.(Stream).Stream(q.process)
		q.finish()
		switch {
		case errors.Is(err, tinysdr.ErrTimeout):
			q.failed.Store(2)
		case err != nil:
			q.failed.Store(1)
		}
		q.running.Store(false)
	}
}

// startIQ handles IQS <ms> <decimation> <bits> <rate> [<shift> [<mode>]].
func (s *Server) startIQ(args string) error {
	if !s.canStream.Load() {
		return s.reply("ERR command")
	}
	v := [6]int{4: -1}
	n, more := 0, true
	for ; more; n++ {
		var field string
		field, args, more = strings.Cut(args, " ")
		value, ok := parseInt(field)
		if !ok || n == len(v) {
			return s.reply("ERR args")
		}
		v[n] = value
	}
	bits, shift, mode := v[2], v[4], v[5]
	rate := s.radio.(Stream).StreamRate()
	if n < 4 || bits != 4 && bits != 8 && bits != 16 || v[3] != int(rate) || shift > 15 || mode != 0 && mode != 2 {
		return s.reply("ERR args")
	}
	if shift < 0 {
		shift = max(0, 15-bits)
	}
	q := s.iq
	if q.filter.Init(v[1], mode == 2) != nil {
		return s.reply("ERR args")
	}
	q.decimation, q.bits, q.shift = v[1], bits, shift
	q.limit = uint64(v[0]) * uint64(rate.Hz()/1000)
	out := append(s.out[:0], "IQS"...)
	s.out = appendInts(out, ' ', rate.Hz()/q.decimation, q.decimation, bits, shift, mode, s.mhz)
	if err := s.flush(); err != nil {
		return err
	}
	q.next, q.output, q.waits, q.used = 0, 0, false, 0
	q.input, q.lost, q.made, q.drops = 0, 0, 0, 0
	q.frame = IQFrame{}
	q.filled.Store(0)
	q.sent.Store(0)
	q.failed.Store(0)
	q.stop.Store(false)
	q.stopped, q.offset = false, 0
	q.start = time.Now()
	q.progress = q.start
	q.active = true
	q.running.Store(true)
	q.jobs <- struct{}{}
	return nil
}

// process filters samples and puts the result in frames. It returns false at the end.
//
//go:section .iram1
func (q *iqStream) process(first uint64, samples []tinysdr.Sample) bool {
	if first == 0 {
		q.filter.Start()
	}
	if first != q.next {
		q.lost += first - q.next
		q.waits = true
		q.finish()
		q.frame.Flags |= IQGap
	}
	q.next = first + uint64(len(samples))
	if q.waits {
		// Start the filter again at a sample that is a multiple of the decimation.
		skip := uint64(-first) & uint64(q.decimation-1)
		if skip >= uint64(len(samples)) {
			q.lost += uint64(len(samples))
			return q.more()
		}
		q.lost += skip
		samples = samples[skip:]
		q.output = (first + skip) / uint64(q.decimation)
		q.filter.Reset()
		q.waits = false
	}
	q.input += uint64(len(samples))
	i, im := q.filter.Process(samples, q.i[:0], q.q[:0])
	if len(i) > 0 {
		q.pack(i, im, samples[0].Gain())
	}
	return q.more()
}

func (q *iqStream) more() bool {
	return !q.stop.Load() && (q.limit == 0 || q.next < q.limit)
}

// pack adds filter output to the current frame.
//
//go:section .iram1
func (q *iqStream) pack(i, im []int16, gain uint8) {
	size := iqPayload * 4 / q.bits
	half := int32(1) << q.shift >> 1
	low, high := int32(-1)<<(q.bits-1), int32(1)<<(q.bits-1)-1
	for len(i) > 0 {
		if q.used == 0 {
			q.frame.FirstSample = q.output
			q.frame.Gain = gain
			q.drop = q.filled.Load()-q.sent.Load() == iqQueue
		}
		n := min(len(i), size-q.used)
		var out []byte
		if !q.drop {
			out = q.frames[q.filled.Load()%iqQueue][IQHeaderSize+q.used*q.bits/4:]
		}
		for k := range out[:min(len(out), n)] {
			a := max(low, min(high, (int32(i[k])+half)>>q.shift))
			b := max(low, min(high, (int32(im[k])+half)>>q.shift))
			switch q.bits {
			case 4:
				out[k] = byte(a&15 | b<<4)
			case 8:
				out[2*k], out[2*k+1] = byte(a), byte(b)
			default:
				binary.LittleEndian.PutUint16(out[4*k:], uint16(a))
				binary.LittleEndian.PutUint16(out[4*k+2:], uint16(b))
			}
		}
		i, im = i[n:], im[n:]
		q.used += n
		q.output += uint64(n)
		if q.used == size {
			q.finish()
		}
	}
}

// finish completes the current frame, which can be shorter than the others.
func (q *iqStream) finish() {
	if q.used == 0 {
		return
	}
	f := &q.frame
	f.Sequence = q.made
	f.Samples = uint16(q.used)
	q.made++
	q.used = 0
	if q.drop {
		q.drops++
		f.Flags |= IQDropped
		return
	}
	f.Bits, f.Shift, f.Decimation = uint8(q.bits), uint8(q.shift), uint16(q.decimation)
	n := q.filled.Load()
	b := q.frames[n%iqQueue][:]
	f.put(b)
	end := IQHeaderSize + int(f.Samples)*q.bits/4
	q.sizes[n%iqQueue] = end + 4
	q.filled.Store(n + 1)
	f.Flags = 0
}

// sendIQ writes one frame, or the end line after the last one.
func (s *Server) sendIQ() error {
	q := s.iq
	// Read this first, because the worker can finish a frame just before it ends.
	running := q.running.Load()
	n := q.sent.Load()
	if n == q.filled.Load() {
		if !running {
			return s.endIQ()
		}
		q.progress = time.Now()
		time.Sleep(200 * time.Microsecond)
		return nil
	}
	b := q.frames[n%iqQueue][:q.sizes[n%iqQueue]]
	if q.offset == 0 {
		// The worker has no time for this.
		end := len(b) - 4
		binary.LittleEndian.PutUint32(b[end:], Checksum(b[:end]))
	}
	c, err := s.rw.Write(b[q.offset:])
	if c > 0 {
		q.offset += c
		q.progress = time.Now()
	}
	if q.offset == len(b) {
		q.offset = 0
		q.sent.Store(n + 1)
		return nil
	}
	if time.Since(q.progress) > iqBlocked {
		if err == nil {
			err = io.ErrShortWrite
		}
		return err
	}
	time.Sleep(time.Millisecond)
	return nil
}

// stopIQ ends a stream early. The frames that are ready are still sent.
func (s *Server) stopIQ() error {
	q := s.iq
	q.stopped = true
	q.stop.Store(true)
	for q.active {
		if err := s.sendIQ(); err != nil {
			return err
		}
	}
	return nil
}

// abortIQ waits for the worker and sends nothing.
func (s *Server) abortIQ() {
	if !s.streaming() {
		return
	}
	s.iq.stop.Store(true)
	for s.iq.running.Load() {
		time.Sleep(time.Millisecond)
	}
	s.iq.active = false
}

// endIQ sends the last line, which has the fields of SPECEND. The FFTs are the lost samples.
func (s *Server) endIQ() error {
	q := s.iq
	q.active = false
	values := [12]uint64{
		0: uint64(q.failed.Load()), 2: uint64(q.made), 3: q.input,
		4: uint64(time.Since(q.start).Microseconds()),
		7: uint64(q.sent.Load()), 8: uint64(q.drops), 10: q.lost,
	}
	if q.stopped {
		values[11] = 1
	}
	out := append(s.out[:0], "IQSEND"...)
	for _, v := range values {
		out = strconv.AppendUint(append(out, ' '), v, 10)
	}
	s.out = out
	return s.flush()
}
