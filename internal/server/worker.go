package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
)

const (
	frameInterval = 40 * time.Millisecond
	retryInterval = 2 * time.Second
	// maxFailures is how many damaged replies in a row lead to a new connection.
	maxFailures = 5
)

var (
	errBusy      = errors.New("another recording is running")
	errOffline   = errors.New("the receiver is not connected")
	errInterrupt = errors.New("the recording was interrupted")
	errSlow      = errors.New("the browser reads the recording too slowly")
)

// recording is a request for raw samples.
type recording struct {
	ctx      context.Context
	duration time.Duration // only for streams
	chunks   chan []complex64
	started  bool
	left     int   // samples of a stream
	err      error // valid after chunks is closed
}

// Run connects to the receiver and reads from it until ctx ends.
func (s *Server) Run(ctx context.Context) {
	for ctx.Err() == nil {
		c, err := s.open(ctx)
		if err == nil {
			err = s.session(ctx, c)
			c.Close()
		}
		if ctx.Err() != nil {
			return
		}
		s.offline(err)
		sleep(ctx, retryInterval)
	}
}

// open does not wait for a slow connection after ctx ends.
func (s *Server) open(ctx context.Context) (*host.Client, error) {
	type result struct {
		c   *host.Client
		err error
	}
	opened := make(chan result, 1)
	go func() {
		c, err := s.connect()
		opened <- result{c, err}
	}()
	select {
	case r := <-opened:
		return r.c, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// session uses one connection until it fails or ctx ends.
func (s *Server) session(ctx context.Context, c *host.Client) error {
	d, err := readDevice(c)
	if err != nil {
		return err
	}
	s.online(d)
	r := &receiver{s: s, c: c, ctx: ctx}
	defer func() { s.finishRecording(errInterrupt) }()
	for failures := 0; ctx.Err() == nil; {
		frames := r.frames
		err := r.step()
		if r.frames > frames {
			failures = 0
		}
		var de host.DeviceError
		switch {
		case err == nil:
			continue
		case errors.As(err, &de) || errors.Is(err, host.ErrNoStream):
			s.finishRecording(err)
			s.setError(err)
			// Try again later, or at once with new settings.
			select {
			case <-ctx.Done():
			case <-s.wake:
			case <-time.After(retryInterval):
			}
		default:
			s.finishRecording(err)
			if failures++; failures == maxFailures {
				return err
			}
			if serr := c.Sync(); serr != nil {
				return serr
			}
			s.setError(err)
		}
	}
	return nil
}

// receiver is the state of one connection.
type receiver struct {
	s   *Server
	c   *host.Client
	ctx context.Context

	generation int // of set
	set        Settings
	applied    bool
	freq       int // that the receiver is tuned to
	gain       int
	bandwidth  int

	frames int
	sent   time.Time
}

// step applies new settings, then receives until something changes.
func (r *receiver) step() error {
	set, generation, rec, idle := r.s.job()
	r.set, r.generation = set, generation
	if idle {
		select {
		case <-r.ctx.Done():
		case <-r.s.wake:
		}
		return nil
	}
	if err := r.apply(); err != nil {
		return err
	}
	if rec != nil && set.Mode != modeStream {
		return r.record(rec)
	}
	switch set.Mode {
	case modeSpectrum:
		return r.spectrum()
	case modeIQ:
		return r.bursts()
	default:
		return r.stream()
	}
}

// apply sends the settings that the receiver does not have yet.
func (r *receiver) apply() error {
	freq := r.set.Freq
	if r.set.Mode == modeStream {
		freq -= streamOffset
	}
	if !r.applied || r.freq != freq {
		if err := r.c.SetFrequency(freq); err != nil {
			return fmt.Errorf("frequency: %w", err)
		}
		r.freq = freq
	}
	if !r.applied || r.bandwidth != r.set.Bandwidth {
		if !r.s.fixedBandwidth() {
			if err := r.c.SetBandwidth(r.set.Bandwidth); err != nil {
				return fmt.Errorf("bandwidth: %w", err)
			}
		}
		r.bandwidth = r.set.Bandwidth
	}
	if !r.applied || r.gain != r.set.Gain {
		var g tinysdr.Gain
		if r.set.Gain != autoGain {
			g = tinysdr.Gain{Manual: true, Index: uint8(r.set.Gain)}
		}
		if err := r.c.SetGain(g); err != nil {
			return fmt.Errorf("gain: %w", err)
		}
		r.gain = r.set.Gain
	}
	r.applied = true
	return nil
}

// stop reports whether the current command should end.
func (r *receiver) stop() bool {
	if r.ctx.Err() != nil {
		return true
	}
	_, generation, rec, idle := r.s.job()
	return idle || generation != r.generation || rec != nil && r.set.Mode != modeStream
}

// publish sends the combined spectra to the pages, but not too often.
func (r *receiver) publish(sum *combiner, rate int, lost uint64) {
	r.frames++
	if sum.ffts == 0 || time.Since(r.sent) < frameInterval {
		return
	}
	r.sent = time.Now()
	r.s.publish(sum.take(r.set.Freq, rate), lost)
}

func (r *receiver) spectrum() error {
	rate, _ := rateCode(r.set.Rate)
	sum := newCombiner(r.set.Bins, r.set.Peak)
	power := make([]float64, r.set.Bins)
	return r.c.SpectrumFrames(host.SpectrumOptions{
		Bins: r.set.Bins, Rate: rate, Peak: r.set.Peak, Duration: host.UntilStopped,
	}, func(f *host.Spectrum) error {
		for i, db := range f.Power {
			power[i] = math.Pow(10, db/10)
		}
		sum.add(power, f.FFTs)
		r.publish(sum, r.set.Rate, 0)
		if r.stop() {
			return host.ErrStop
		}
		return nil
	})
}

func (r *receiver) bursts() error {
	rate, _ := rateCode(r.set.Rate)
	sum := newCombiner(r.set.Bins, r.set.Peak)
	f := newFFT(r.set.Bins, true)
	n := r.s.maxSamples()
	for !r.stop() {
		samples, err := r.c.Capture(n, rate, 2*r.set.Bits)
		if err != nil {
			return err
		}
		for ; len(samples) >= r.set.Bins; samples = samples[r.set.Bins:] {
			sum.add(f.run(samples), 1)
		}
		r.publish(sum, r.set.Rate, 0)
	}
	return nil
}

func (r *receiver) stream() error {
	rate := tinysdr.Rate16M.Hz() / r.set.Decimation
	sum := newCombiner(r.set.Bins, r.set.Peak)
	// The receiver is tuned lower, so a signal in the center is real.
	f := newFFT(r.set.Bins, false)
	var block []complex64
	var next, lost uint64
	started := false
	_, err := r.c.Stream(host.StreamOptions{
		Decimation: r.set.Decimation, Bits: r.set.StreamBits, Duration: host.UntilStopped,
	}, func(first uint64, samples []complex64) error {
		if started && first != next {
			lost += first - next
			block = block[:0]
		}
		started, next = true, first+uint64(len(samples))
		r.s.feedRecording(samples, rate)
		block = append(block, samples...)
		used := 0
		for ; len(block)-used >= r.set.Bins; used += r.set.Bins {
			sum.add(f.run(block[used:]), 1)
		}
		block = append(block[:0], block[used:]...)
		r.publish(sum, rate, lost)
		if r.stop() {
			return host.ErrStop
		}
		return nil
	})
	// A recording that is still active here would have a gap.
	r.s.endStarted(errInterrupt)
	return err
}

// record makes one capture with the most bits that the receiver has.
func (r *receiver) record(rec *recording) error {
	rate, _ := rateCode(r.set.Rate)
	samples, err := r.c.Capture(r.s.maxSamples(), rate, 2*r.s.mostBits())
	if err != nil {
		return err
	}
	rec.chunks <- samples
	r.s.finishRecording(nil)
	return nil
}
