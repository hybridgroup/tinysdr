// This example serves the esp-sdr serial protocol over USB, or a UART on the ESP32.
//
// make flash
package main

import (
	"machine"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/protocol"
	"github.com/hybridgroup/tinysdr/spectrum"
)

var device = protocol.Device{
	Family:     tinysdr.Family,
	MaxSamples: tinysdr.MaxSamples,
	MinMHz:     tinysdr.MinMHz,
	MaxMHz:     tinysdr.MaxMHz,
	// The web app rejects a UART if the adapter is slower than the 2 Mbaud it asks for.
	Transport: "USB 0",
	Limits: protocol.Limits{
		Gain: [3]int{0, 0, 1}, // main sets the maximum
		Bandwidth: &[4]int{
			tinysdr.MinBandwidth, tinysdr.MaxBandwidth, 1, tinysdr.DefaultBandwidth,
		},
		Bits: []int{8, 10},
	},
}

// The Makefile sets these with -ldflags. See esp-sdr docs/firmware-version.md.
var revision, buildDate, buildTimestamp string

func main() {
	work := startWorker()
	if tinysdr.BaudRate != 0 {
		machine.Serial.Configure(machine.UARTConfig{BaudRate: tinysdr.BaudRate})
	}
	if err := tinysdr.Enable(); err != nil {
		for {
			println("enable:", err.Error())
			time.Sleep(time.Second)
		}
	}
	device.Build = protocol.Build{
		Revision:  revision,
		Date:      buildDate,
		Timestamp: buildTimestamp,
		Profile:   tinysdr.Profile,
	}
	if revision == "" {
		device.Build.Revision = "unknown"
	}
	device.Limits.Gain[1] = int(tinysdr.MaxGain())
	for _, rate := range tinysdr.Rates {
		device.Limits.Rates = append(device.Limits.Rates, rate.Hz())
	}
	server := protocol.NewServer(port{}, radio{}, device)
	work(server)
	for {
		// Serve stops when no host reads the port.
		server.Serve()
		time.Sleep(10 * time.Millisecond)
	}
}

type radio struct{}

func (radio) SetFrequency(mhz int) error { return tinysdr.SetFrequency(mhz) }

func (radio) SetGain(gain tinysdr.Gain) error { return tinysdr.SetGain(gain) }

func (radio) SetBandwidth(mhz int) error { return tinysdr.SetBandwidth(mhz) }

func (radio) SetFilterCode(code int) error { return tinysdr.SetFilterCode(code) }

func (radio) FilterCode() (selected, calibrated int) { return tinysdr.FilterCode() }

func (radio) Workspace() *spectrum.Workspace {
	return (*spectrum.Workspace)(tinysdr.Scratch())
}

func (radio) Capture(n int, rate tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error) {
	return tinysdr.Capture(n, rate)
}

// port adds Read to machine.Serial.
type port struct{}

func (port) Write(p []byte) (int, error) { return machine.Serial.Write(p) }

func (port) Read(p []byte) (n int, err error) {
	for n < len(p) && machine.Serial.Buffered() > 0 {
		p[n], err = machine.Serial.ReadByte()
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
