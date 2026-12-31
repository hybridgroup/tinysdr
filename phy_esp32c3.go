//go:build esp32c3

package tinysdr

/*
#include <stdint.h>

extern volatile uint32_t _rf_dump_mem_needed;

extern void stop_tx_tone(int);
extern void rom_pbus_workmode(void);
extern void rom_pbus_xpd_tx_off(void);
extern void rom_pbus_xpd_rx_on(int);
extern void rom_set_rxclk_en(int);

static uint32_t capture_memory_reserved(void) { return _rf_dump_mem_needed; }
*/
import "C"

import (
	"errors"
	"time"
	"unsafe"

	"tinygo.org/x/espradio"
)

var errNoMemory = errors.New("tinysdr: capture memory is not reserved")

//go:extern _spare_ram_start
var spareRAMStart [0]byte

//go:extern _spare_ram_end
var spareRAMEnd [0]byte

// spareRAM returns the memory below the capture bank. The Go heap is above the bank.
func spareRAM() []byte {
	start := unsafe.Pointer(&spareRAMStart)
	return unsafe.Slice((*byte)(start), uintptr(unsafe.Pointer(&spareRAMEnd))-uintptr(start))
}

// Enable starts the radio on channel 1 and turns the transmitter off.
func Enable() error {
	if C.capture_memory_reserved() == 0 {
		return errNoMemory
	}
	arena := spareRAM()
	if len(arena) == 0 {
		return errNoMemory
	}
	if err := espradio.Enable(espradio.Config{ArenaPool: arena}); err != nil {
		return err
	}
	if err := espradio.Start(); err != nil {
		return err
	}
	if err := espradio.BeginMonitor(1); err != nil {
		return err
	}
	C.stop_tx_tone(1)
	C.rom_pbus_workmode()
	C.rom_pbus_xpd_tx_off()
	C.rom_pbus_xpd_rx_on(1)
	C.rom_set_rxclk_en(1)
	time.Sleep(3 * time.Millisecond)
	return nil
}
