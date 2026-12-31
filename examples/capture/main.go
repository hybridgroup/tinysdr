// This example captures raw samples on WiFi channel 1 and prints the signal power.
//
// make flash EXAMPLE=capture
package main

import (
	"runtime"
	"time"

	"github.com/hybridgroup/tinysdr"
	"tinygo.org/x/espradio"
)

func main() {
	time.Sleep(time.Second)
	err := tinysdr.Enable()
	var mem runtime.MemStats
	for {
		println("start")
		if err != nil {
			println("enable:", err.Error())
		} else {
			for _, rate := range tinysdr.Rates {
				capture(rate)
			}
		}
		used, size := espradio.ArenaStats()
		runtime.ReadMemStats(&mem)
		println("arena", used, "of", size, "heap free", uint32(mem.HeapIdle))
		println("end")
		time.Sleep(time.Second)
	}
}

func capture(rate tinysdr.Rate) {
	samples, elapsed, err := tinysdr.Capture(tinysdr.MaxSamples, rate)
	if err != nil {
		println(rate.Hz()/1e6, "MS/s error:", err.Error(), "us", elapsed.Microseconds())
		return
	}
	var power uint64
	lo, hi := int16(511), int16(-512)
	for _, s := range samples {
		i, q := s.IQ()
		power += uint64(int32(i)*int32(i) + int32(q)*int32(q))
		lo, hi = min(lo, i, q), max(hi, i, q)
	}
	println(rate.Hz()/1e6, "MS/s samples", len(samples), "us", elapsed.Microseconds(),
		"power", uint32(power/uint64(len(samples))), "min", lo, "max", hi,
		"gain", samples[0].Gain(), "first", uint32(samples[0]), uint32(samples[1]), uint32(samples[2]), uint32(samples[3]))
}
