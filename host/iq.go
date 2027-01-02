package host

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/hybridgroup/tinysdr/protocol"
)

// StreamOptions are the settings of a stream.
type StreamOptions struct {
	Decimation int           // of the 16 MS/s input, 64 to 1024 in powers of two
	Bits       int           // width of I and of Q, 4, 8 or 16
	Duration   time.Duration // at least 1 ms, or UntilStopped
	// Direct centers the stream on the receiver frequency. It then has a false peak in
	// the middle. Without it, the center is 4 MHz higher.
	Direct bool
}

// StreamStats describes a finished stream.
type StreamStats struct {
	Rate    int    // samples per second
	Samples uint64 // received
	Lost    uint64 // missing between the first and the last sample
	Gaps    int
}

// streamRateCode is the input rate of a stream, 16 MS/s.
const streamRateCode = 6

// ErrNoStream means that the receiver does not support streams.
var ErrNoStream = errors.New("host: this receiver cannot stream")

// Stream records without gaps and calls receive with the samples. They are only valid
// during the call, and start with the given number. Return ErrStop to end early.
func (c *Client) Stream(o StreamOptions, receive func(first uint64, samples []complex64) error) (StreamStats, error) {
	var st StreamStats
	ms, err := milliseconds(o.Duration)
	if err != nil {
		return st, err
	}
	mode := 2
	if o.Direct {
		mode = 0
	}
	rest, err := c.query(fmt.Sprintf("IQS %d %d %d %d %d %d", ms, o.Decimation, o.Bits, streamRateCode, max(0, 15-o.Bits), mode), "IQS ")
	if errors.Is(err, DeviceError("command")) {
		return st, ErrNoStream
	}
	if err != nil {
		return st, err
	}
	var decimation int
	if _, err := fmt.Sscanf(rest, "%d %d", &st.Rate, &decimation); err != nil || decimation != o.Decimation {
		return st, fmt.Errorf("%w: %q", ErrReply, rest)
	}
	var next, first uint64
	var stop stopper
	var samples []complex64
	frame := make([]byte, 0, 4096)
	for {
		header, err := c.r.Peek(protocol.IQHeaderSize)
		if err != nil {
			return st, err
		}
		if string(header[:4]) == "IQSE" {
			break
		}
		h, size, err := protocol.ParseIQHeader(header)
		if err != nil {
			return st, err
		}
		frame = frame[:size]
		if _, err := io.ReadFull(c.r, frame); err != nil {
			return st, err
		}
		if stop.active() {
			continue
		}
		if samples, err = protocol.UnpackIQ(samples[:0], frame); err != nil {
			return st, err
		}
		if st.Samples == 0 {
			first = h.FirstSample
		} else if h.FirstSample != next {
			st.Gaps++
		}
		next = h.FirstSample + uint64(h.Samples)
		st.Samples += uint64(h.Samples)
		st.Lost = next - first - st.Samples
		if err := stop.check(c, receive(h.FirstSample, samples)); err != nil {
			return st, err
		}
	}
	return st, c.finish("IQSEND", "stream", &stop)
}
