//go:build esp32

#include <stdint.h>

// This moves .wifibss to the last 2 KB of the capture memory, after the 9612 byte
// RX ring of espradio. See .rxring and .wifibss in TinyGo targets/esp32.ld.
uint8_t tinysdr_bank_end[0x7800 - 9616] __attribute__((section(".rxring"), aligned(16), used, retain));
