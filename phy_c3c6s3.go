//go:build esp32c3 || esp32c6 || esp32s3

package tinysdr

/*
extern void phy_set_freq(int mhz, int khz);
extern void phy_force_rx_gain(int force, int index);
*/
import "C"

// The ESP32-C3, ESP32-C6 and ESP32-S3 have these in common.
const (
	bankWords = 16384

	laneIQ = 1<<6 | 2<<12 | 3<<18

	filterReg   = 4
	filterMask  = 0x3F
	dividerHost = 1

	// BaudRate is the speed of the serial port, or zero for USB.
	BaudRate = 0
)

func setPLL(mhz, khz int) { C.phy_set_freq(C.int(mhz), C.int(khz)) }

func forceGain(on, index int) { C.phy_force_rx_gain(C.int(on), C.int(index)) }
