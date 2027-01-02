# tinysdr

![The tinysdr web page with a live spectrum and a waterfall](./images/server.png)

[TinyGo](https://tinygo.org/) package that turns the WiFi radio of an ESP32, ESP32-C3, ESP32-C5, ESP32-C6 or ESP32-S3 into a receive-only software defined radio.

It records short bursts of raw I/Q samples and sends them to your computer over USB, or a serial port on the ESP32. It uses the same serial protocol as [esp-sdr](https://github.com/ESPARGOS/esp-sdr).

## What it can do

- Up to 16380 samples per capture at 80, 40 or 16 MS/s, 10 bits each for I and Q. The ESP32 is limited to 15868 samples. The ESP32-C5 has 80, 40, 20, 10, 8 and 4 MS/s.
- Tuning in steps of 1 MHz. Tested with real signals near 1860, 2140 and 2400 to 2480 MHz. The ESP32-C5 also receives the 5 GHz band.
- Analog bandwidth from about 13 to 60 MHz, or up to 69 MHz depending on the chip. The ESP32-C5 has 11 to 44 MHz.
- Hardware AGC, or a fixed gain index
- Power spectra of 256 to 2048 bins, calculated on the board

Captures are bursts with gaps between them. Only the ESP32-S3 can also stream without gaps, at up to 250 kS/s. The transmitter is turned off.

## Supported boards

| Chip | Tested on | Target |
|---|---|---|
| ESP32 | ESP32 CoreBoard V2 | `esp32-coreboard-v2` |
| ESP32-C3 | [Seeed Studio XIAO-ESP32C3](https://www.seeedstudio.com/Seeed-XIAO-ESP32C3-p-5431.html) | `xiao-esp32c3` |
| ESP32-C5 | [Seeed Studio XIAO ESP32C5](https://wiki.seeedstudio.com/xiao_esp32c5_getting_started/) | `xiao-esp32c5` |
| ESP32-C6 | [Seeed Studio XIAO ESP32C6](https://www.seeedstudio.com/Seeed-Studio-XIAO-ESP32C6-p-5884.html) | `xiao-esp32c6` |
| ESP32-S3 | [Seeed Studio XIAO ESP32S3](https://www.seeedstudio.com/XIAO-ESP32S3-p-5627.html) | `xiao-esp32s3` |

## Before you start

tinysdr needs the TinyGo [`dev`](https://github.com/tinygo-org/tinygo/tree/dev) branch until the next release. For the ESP32-C3, it must include [#7757](https://github.com/tinygo-org/tinygo/pull/7757).

## Flash the firmware

```sh
make flash
```

This is for the ESP32-C3. For another chip, add its target, such as `make flash TARGET=xiao-esp32s3`.

Add `PORT=/dev/ttyACM0` if you have more than one board. The Makefile also stores the git revision and build date, which `tinysdr info` shows.

The ESP32 has no USB of its own, so the board uses a USB to serial adapter at 1 Mbaud. Add the port to each `tinysdr` command, such as `tinysdr info -port /dev/ttyUSB0`.

## Record a signal

```sh
go install github.com/hybridgroup/tinysdr/cmd/tinysdr@latest

tinysdr info
tinysdr bandwidth 0
tinysdr capture -freq 2412 -o ch1.cs8
```

Open the file in a viewer such as [inspectrum](https://github.com/miek/inspectrum) with a sample rate of 80000000. Use a name that ends in `.cf32` for 32-bit float samples.

The default bandwidth is 22 MHz, so the edges of an 80 MS/s capture are empty until you widen it. The receiver keeps its settings until it restarts.

| Command | What it does |
|---|---|
| `tinysdr info` | Show the receiver and its limits |
| `tinysdr freq 2437` | Tune to a frequency in MHz |
| `tinysdr gain 40` | Use a fixed gain index, or `auto` for AGC |
| `tinysdr bandwidth 40` | Set the bandwidth in MHz, 0 is the widest |
| `tinysdr spectrum -freq 2437` | Show the power at each frequency |
| `tinysdr server` | Show a live spectrum on a web page |
| `tinysdr capture -o out.cs8` | Record samples to a file |
| `tinysdr stream -freq 2440 -o out.cf32` | Record without gaps, on the ESP32-S3 |

## Use the web page

```sh
tinysdr server
```

Open http://localhost:8080 in any browser. The page shows a live spectrum and a waterfall, and has controls for the receiver. There are three modes:

- **Spectrum from the board** uses the spectra that the board calculates.
- **Raw I/Q bursts** sends the samples to your computer, for up to 4096 bins. This is slow on the ESP32.
- **Stream without gaps** shows up to 250 kHz, on the ESP32-S3.

Turn the mouse wheel to zoom, drag to move, and click to tune. Double click to see everything again. You can also save samples or the spectrum to a file.

The server starts with automatic gain and the widest bandwidth, and changes these settings on the board. Add `-freq 2437` to start at another frequency.

Only your own computer can open the page. Use `-addr :8080` to allow other computers. Anyone on your network can then control the receiver. Only one program can use the serial port, so stop the server before you use another command.

## Show a spectrum

```sh
tinysdr spectrum -freq 2437 -time 2s
```

This prints a simple chart. Add `-o spectrum.csv` to save every bin to a file, `-peak` to keep the maximum instead of the average, or `-bins 2048` for more detail. Use `tinysdr bandwidth 0` first to see the full 80 MHz.

There can be a small false peak at the center frequency. Raw captures of the ESP32-C6 have a larger one, because of a constant offset.

## Record without gaps

The ESP32-S3 can record a narrow band for as long as you want:

```sh
make flash TARGET=xiao-esp32s3

tinysdr stream -freq 2440 -time 30s -o out.cf32
```

Use `make flash` to get streams. They need the second core and about 15 KB more heap, so the Makefile selects the `cores` scheduler and a linker script from tinysdr. The script puts some WiFi code in memory that TinyGo does not use. Firmware from a plain `tinygo flash` works, but it has no streams. Do not use the script for a program with Bluetooth.

The board records at 16 MS/s, and the second core filters that down. Choose the rate with `-decimation`, from 64 for 250 kS/s to 1024 for 15.6 kS/s. About 80% of that width is usable.

USB can carry about 700 KB per second. That is enough for 250 kS/s with `-bits 8`, or 125 kS/s with `-bits 16`. If samples are lost, the command tells you how many.

The receiver is tuned 4 MHz below the frequency that you ask for, to keep its false center peak out of the stream.

## Use the esp-sdr web app

The [esp-sdr web app](https://espargos.net/espsdr/app) also works with this firmware. Open it in a browser with WebSerial, such as Chrome, and connect to the board. Only one program can use the serial port at a time.

## Use it in your own program

- `github.com/hybridgroup/tinysdr` runs on the board. See [examples/capture](./examples/capture/main.go).
- `github.com/hybridgroup/tinysdr/host` controls the receiver from a Go program on your computer.
- `github.com/hybridgroup/tinysdr/decimate` filters samples down to a lower rate.
- `github.com/hybridgroup/tinysdr/spectrum` calculates power spectra on the board.
- `github.com/hybridgroup/tinysdr/protocol` has the serial protocol for both sides.

## How it works

The chip has debug hardware that copies raw samples from the receiver into a 64 KB block of RAM. tinysdr starts the radio with espradio, tunes it, and lends that RAM to the debug hardware for each capture. Then it reads the samples back and sends them to the computer.

For a spectrum, the board does the FFTs itself in the same RAM between captures. It uses integer math because the ESP32-C3, ESP32-C5 and ESP32-C6 have no floating point hardware.

On the ESP32-C3, the 128 KB around that block cannot hold anything else. The Go heap goes above it and the WiFi driver memory goes below it. On the ESP32-C5 and ESP32-C6, tinysdr allocates the block from the Go heap. On the ESP32-S3, it allocates three of them, and the WiFi driver memory goes above them. A stream fills them in turn. On the ESP32, it uses 32 KB that TinyGo leaves free.

## Credits

The capture method was found and documented by the [ESPARGOS](https://github.com/ESPARGOS/esp-sdr) project. tinysdr is a new implementation written from their documentation. A few flag names and reply formats that the documentation does not give were taken from their web app. It does not contain their source code.

The web page was inspired by [esp-web-sdr](https://github.com/ESPARGOS/esp-web-sdr), also from ESPARGOS. It is new code too.

## License

BSD-3-Clause. See [LICENSE](./LICENSE).
