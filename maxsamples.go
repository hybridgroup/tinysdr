//go:build !esp32

package tinysdr

// MaxSamples is the longest capture in samples. It is 15868 on the ESP32.
const MaxSamples = 16380
