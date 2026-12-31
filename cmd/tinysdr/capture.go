package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
)

type captureOptions struct {
	freq, n, bits int
	rate          uint
	output        string
}

func (o *captureOptions) register(fs *flag.FlagSet) {
	fs.IntVar(&o.freq, "freq", 0, "tune to this frequency in MHz first, 0 keeps the current one")
	fs.IntVar(&o.n, "n", 0, "number of samples, 0 is the longest capture")
	fs.UintVar(&o.rate, "rate", 0, "rate code such as 0=80 or 1=40 MS/s, tinysdr info lists all")
	fs.IntVar(&o.bits, "bits", 16, "bits per sample on the wire, 16, 20 or 32")
	fs.StringVar(&o.output, "o", "", "output file, .cs8 or .cf32")
}

func (o *captureOptions) run(c *host.Client, out io.Writer) error {
	write, err := sampleWriter(o.output)
	if err != nil {
		return err
	}
	if o.rate > math.MaxUint8 {
		return fmt.Errorf("rate code %d is too large", o.rate)
	}
	if o.freq != 0 {
		if err := c.SetFrequency(o.freq); err != nil {
			return err
		}
	}
	if o.n == 0 {
		i, err := c.Info()
		if err != nil {
			return err
		}
		o.n = i.MaxSamples
	}
	samples, err := c.Capture(o.n, tinysdr.Rate(o.rate), o.bits)
	if err != nil {
		return err
	}
	f, err := os.Create(o.output)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	err = write(w, samples)
	if err == nil {
		err = w.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote %d samples at %g MS/s to %s, power %.1f dBFS\n",
		len(samples), float64(tinysdr.Rate(o.rate).Hz())/1e6, o.output, power(samples))
	return nil
}

func sampleWriter(name string) (func(io.Writer, []complex64) error, error) {
	switch ext := filepath.Ext(name); {
	case name == "":
		return nil, fmt.Errorf("capture needs an output file, use -o")
	case ext == ".cs8":
		return writeCS8, nil
	case ext == ".cf32":
		return writeCF32, nil
	default:
		return nil, fmt.Errorf("unknown file type %q, use .cs8 or .cf32", ext)
	}
}

func writeCS8(w io.Writer, samples []complex64) error {
	buf := make([]byte, 0, 2*len(samples))
	for _, s := range samples {
		buf = append(buf, toInt8(real(s)), toInt8(imag(s)))
	}
	_, err := w.Write(buf)
	return err
}

func toInt8(v float32) byte {
	return byte(int8(min(max(math.Round(float64(v)*128), -128), 127)))
}

func writeCF32(w io.Writer, samples []complex64) error {
	return binary.Write(w, binary.LittleEndian, samples)
}

func power(samples []complex64) float64 {
	var sum float64
	for _, s := range samples {
		i, q := float64(real(s)), float64(imag(s))
		sum += i*i + q*q
	}
	return 10 * math.Log10(sum/float64(len(samples)))
}
