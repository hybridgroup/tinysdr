//go:build esp32c3

#include <stdint.h>

// The linker script keeps the capture memory free when this symbol exists.
// See _heap_end in TinyGo targets/esp32c3.ld.
volatile uint32_t _rf_dump_mem_needed = 1;
