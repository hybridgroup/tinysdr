//go:build esp32c3

package tinysdr

import (
	"device/riscv"
	"errors"
	"runtime/interrupt"
	"runtime/volatile"
	"time"
	"unsafe"
)

var (
	ErrLength     = errors.New("tinysdr: capture length out of range")
	ErrRate       = errors.New("tinysdr: sample rate not supported")
	ErrTimeout    = errors.New("tinysdr: capture timeout")
	ErrIncomplete = errors.New("tinysdr: capture incomplete")
)

// Register names are ours. See the ESP32-C3 parts of
// https://github.com/ESPARGOS/esp-sdr/blob/main/docs/how-it-works.md
const (
	ownerAddr   = 0x600C1020
	controlAddr = 0x60033D5C
	laneAddr    = 0x60033D90
	bankAddr    = 0x3FCB0000
	bankWords   = 16384

	ownerMask    = 7
	ownerCapture = 1<<1 | 1<<3

	laneIQ = 1<<6 | 2<<12 | 3<<18

	controlDiv2    = 1 << 15
	controlDiv5    = 1 << 16
	controlDone    = 1 << 18
	controlTrigger = 1 << 19
	controlEnable  = 1 << 31

	marker         = 0xA5A0055A
	captureTimeout = 20 * time.Millisecond
)

func reg(addr uintptr) *volatile.Register32 {
	return (*volatile.Register32)(unsafe.Pointer(addr))
}

func bank() *[bankWords]volatile.Register32 {
	return (*[bankWords]volatile.Register32)(unsafe.Pointer(uintptr(bankAddr)))
}

// Capture records n samples and returns them with the time the capture took.
// The samples are valid until the next call.
func Capture(n int, rate Rate) ([]Sample, time.Duration, error) {
	if n < 1 || n > MaxSamples {
		return nil, 0, ErrLength
	}
	control := controlEnable | uint32(n)
	switch rate {
	case Rate80M:
	case Rate40M:
		control |= controlDiv2
	case Rate16M:
		control |= controlDiv5
	default:
		return nil, 0, ErrRate
	}

	mem := bank()
	for i := range mem {
		mem[i].Set(marker)
	}

	elapsed, done := runCapture(control)
	if !done {
		return nil, elapsed, ErrTimeout
	}
	for i := range mem[:n] {
		if mem[i].Get() == marker {
			return nil, elapsed, ErrIncomplete
		}
	}
	return unsafe.Slice((*Sample)(unsafe.Pointer(mem)), n), elapsed, nil
}

// runCapture lends the bank to the capture hardware. The CPU cannot use
// 0x3FCA0000 to 0x3FCBFFFF until the owner register is restored.
func runCapture(control uint32) (elapsed time.Duration, done bool) {
	owner, ctrl, lane := reg(ownerAddr), reg(controlAddr), reg(laneAddr)

	mask := interrupt.Disable()
	oldOwner, oldLane := owner.Get(), lane.Get()
	riscv.Asm("fence")
	owner.Set(oldOwner&^ownerMask | ownerCapture)
	lane.Set(laneIQ)
	riscv.Asm("fence")

	ctrl.Set(control)
	ctrl.Set(control | controlTrigger)
	ctrl.Set(control)
	start := time.Now()
	for !done && elapsed < captureTimeout {
		done = ctrl.HasBits(controlDone)
		elapsed = time.Since(start)
	}

	ctrl.Set(0)
	lane.Set(oldLane)
	owner.Set(oldOwner)
	riscv.Asm("fence")
	interrupt.Restore(mask)
	return elapsed, done
}
