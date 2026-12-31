//go:build esp32s3

package tinysdr

import (
	"unsafe"

	"tinygo.org/x/espradio"
)

// Names of the receiver in the esp-sdr serial protocol.
const (
	Family  = "S3SDR"
	Profile = "esp32s3"
)

// Analog bandwidth in MHz that SetBandwidth accepts, at -3 dB.
const (
	MinBandwidth = 13
	MaxBandwidth = 69
)

var filterCodes = filterS3

// SENSITIVE_INTERNAL_SRAM_USAGE_3_REG in the ESP32-S3 technical reference manual.
const (
	ownerAddr = 0x600C101C
	ownerMask = 15
)

const bankSize = bankWords * 4

// memory holds one aligned bank, and at least 32 KB before or after it.
var memory []byte

var (
	bankAddr     uintptr
	scratchAddr  uintptr
	ownerCapture uint32
)

// The compiler adds memw to each volatile access.
func fence() {}

func enableRadio() error {
	if err := espradio.Enable(espradio.Config{}); err != nil {
		return err
	}
	if memory == nil {
		memory = make([]byte, 2*bankSize)
	}
	start := uintptr(unsafe.Pointer(&memory[0]))
	bankAddr = (start + bankSize - 1) &^ (bankSize - 1)
	// The owner bits were measured on a XIAO ESP32S3, the esp-sdr docs do not give them.
	switch bankAddr {
	case 0x3FCB0000:
		ownerCapture = 1 << 0
	case 0x3FCC0000:
		ownerCapture = 1 << 1
	case 0x3FCD0000:
		ownerCapture = 1 << 2
	default:
		return errNoMemory
	}
	scratchAddr = start
	if bankAddr-start < bankSize/2 {
		scratchAddr = bankAddr + bankSize
	}
	return nil
}

// Scratch returns at least 32 KB of RAM that programs can use between captures.
// Call it after Enable.
func Scratch() unsafe.Pointer {
	return unsafe.Pointer(scratchAddr)
}
