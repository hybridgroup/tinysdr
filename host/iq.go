package host

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/hybridgroup/tinysdr/protocol"
)

// StreamOptions are the settings of a stream.
type StreamOptions struct {
	Decimation int           // of the 16 MS/s input, 64 to 1024 in powers of two
	Bits       int           // width of I and of Q, 4, 8 or 16
	Duration   time.Duration // at least 1 ms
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
// during the call, and start with the given number.
func (c *Client) Stream(o StreamOptions, receive func(first uint64, samples []complex64) error) (StreamStats, error) {
	var st StreamStats
	ms := o.Duration.Milliseconds()
	if ms < 1 {
		return st, fmt.Errorf("host: stream duration %v is too short", o.Duration)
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
		if err := receive(h.FirstSample, samples); err != nil {
			return st, err
		}
	}
	end, err := c.readLine()
	if err != nil {
		return st, err
	}
	fields := strings.Fields(end)
	if len(fields) != 13 || fields[0] != "IQSEND" {
		return st, fmt.Errorf("%w: %q", ErrReply, end)
	}
	if fields[1] != "0" {
		return st, DeviceError("stream status " + fields[1])
	}
	return st, nil
}
