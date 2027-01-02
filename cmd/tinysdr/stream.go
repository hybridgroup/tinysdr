package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"github.com/hybridgroup/tinysdr/host"
)

// streamOffset is how far the center of a stream is above the receiver frequency, in MHz.
const streamOffset = 4

type streamOptions struct {
	freq, decimation, bits int
	time                   time.Duration
	output                 string
}

func (o *streamOptions) register(fs *flag.FlagSet) {
	fs.IntVar(&o.freq, "freq", 0, "frequency in MHz")
	fs.IntVar(&o.decimation, "decimation", 64, "divides 16 MS/s, 64 to 1024 in powers of two")
	fs.IntVar(&o.bits, "bits", 8, "bits for I and for Q, 4, 8 or 16")
	fs.DurationVar(&o.time, "time", 10*time.Second, "how long to record")
	fs.StringVar(&o.output, "o", "", "output file, .cs8 or .cf32")
}

func (o *streamOptions) run(c *host.Client, out io.Writer) error {
	write, err := sampleWriter(o.output)
	if err != nil {
		return err
	}
	if o.freq == 0 {
		return errors.New("stream needs a frequency, use -freq")
	}
	if err := c.SetFrequency(o.freq - streamOffset); err != nil {
		return err
	}
	f, err := os.Create(o.output)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	sum := 0.0
	st, err := c.Stream(host.StreamOptions{Decimation: o.decimation, Bits: o.bits, Duration: o.time},
		func(_ uint64, samples []complex64) error {
			sum += math.Pow(10, power(samples)/10) * float64(len(samples))
			return write(w, samples)
		})
	if ferr := w.Flush(); err == nil {
		err = ferr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote %d samples at %g kS/s to %s, power %.1f dBFS\n",
		st.Samples, float64(st.Rate)/1e3, o.output, 10*math.Log10(sum/float64(st.Samples)))
	if st.Lost > 0 {
		fmt.Fprintf(out, "Lost %d samples in %d gaps, which are not in the file\n", st.Lost, st.Gaps)
	}
	return nil
}
