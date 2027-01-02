// Package protocol implements the esp-sdr serial protocol.
// See https://github.com/ESPARGOS/esp-sdr/blob/main/docs/protocol.md
package protocol

import (
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/spectrum"
)

// Version is the protocol version in the INFO reply.
const Version = 6

// Radio is the receiver that a Server controls.
type Radio interface {
	SetFrequency(mhz int) error
	SetGain(gain tinysdr.Gain) error
	// SetBandwidth sets the analog bandwidth. Zero selects the widest setting.
	SetBandwidth(mhz int) error
	// Capture returns samples that the Server may overwrite.
	Capture(n int, rate tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error)
}

// Filter is an optional part of a Radio. It gives access to the raw code of the
// analog filter, see LPF in esp-sdr docs/esp32h2.md.
type Filter interface {
	// SetFilterCode sets a raw code, or tinysdr.FilterAuto for the calibrated one.
	SetFilterCode(code int) error
	FilterCode() (selected, calibrated int)
}

// Spectrum is an optional part of a Radio. It lets the Server send power spectra.
// Read of the serial port must return at once without data, or the stream waits for it.
type Spectrum interface {
	// Workspace returns memory that only has to keep its content until the next Capture.
	Workspace() *spectrum.Workspace
}

// Stream is an optional part of a Radio. It records without gaps. The Server needs its
// Work method to run on another core to use it.
type Stream interface {
	StreamRate() tinysdr.Rate
	// Stream calls process with samples and the number of the first one, until it returns
	// false. Lost samples leave a gap in the numbers.
	Stream(process func(first uint64, samples []tinysdr.Sample) bool) error
}

// Device describes the receiver to clients.
type Device struct {
	Family     string // such as C3SDR
	MaxSamples int
	MinMHz     int
	MaxMHz     int
	Transport  string // such as USB 0 or UART 2000000
	Limits     Limits
	Build      Build
}

// Limits is the JSON in the LIMITS reply.
type Limits struct {
	Gain      [3]int  `json:"gain"`      // min, max, step
	Bandwidth *[4]int `json:"bandwidth"` // min, max, step, default
	Rates     []int   `json:"rates"`     // samples per second
	Bits      []int   `json:"bits"`      // width of I and of Q
}

// Build is the JSON in the VERSION reply.
type Build struct {
	Revision  string `json:"revision"`
	Date      string `json:"build_date"`
	Timestamp string `json:"build_timestamp"`
	Profile   string `json:"profile"`
}
