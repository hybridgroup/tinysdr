// Package export writes samples and spectra in common file formats.
package export

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/hybridgroup/tinysdr/host"
)

// CS8 writes I and Q as signed bytes.
func CS8(w io.Writer, samples []complex64) error {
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

// CF32 writes I and Q as 32-bit floats.
func CF32(w io.Writer, samples []complex64) error {
	return binary.Write(w, binary.LittleEndian, samples)
}

// CSV writes one line for each bin.
func CSV(out io.Writer, s *host.Spectrum) error {
	w := bufio.NewWriter(out)
	fmt.Fprintln(w, "mhz,dbfs")
	for i, p := range s.Power {
		fmt.Fprintf(w, "%.6f,%.2f\n", s.MHz(i), p)
	}
	return w.Flush()
}
