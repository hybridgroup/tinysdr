// Command tinysdr controls a tinysdr receiver over a serial port.
//
//	tinysdr info
//	tinysdr freq 2412
//	tinysdr gain auto
//	tinysdr bandwidth 40
//	tinysdr spectrum -freq 2437 -time 2s -o spectrum.csv
//	tinysdr stream -freq 2440 -time 10s -o out.cf32
//	tinysdr server -addr localhost:8080
//	tinysdr capture -freq 2412 -n 16380 -rate 0 -bits 16 -o out.cs8
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
	"go.bug.st/serial/enumerator"
)

const usage = `Usage: tinysdr <command> [flags] [value]

Commands:
  info              show the receiver and its limits
  freq <MHz>        tune the receiver
  gain <auto|n>     use hardware AGC or a fixed gain index
  bandwidth <MHz>   set the analog bandwidth, 0 is the widest
  spectrum          show the power at each frequency, or save it to a .csv file
  capture           record samples to a .cs8 or .cf32 file
  stream            record without gaps at up to 250 kS/s, on the ESP32-S3
  server            show a live spectrum on a web page

Run "tinysdr <command> -h" for the flags of a command.
`

func main() {
	err := run(os.Args[1:], os.Stdout, connect)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

type connector func(port string) (*host.Client, error)

func run(args []string, out io.Writer, connect connector) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
		fmt.Fprint(out, usage)
		return nil
	}
	name := args[0]
	fs := flag.NewFlagSet("tinysdr "+name, flag.ContinueOnError)
	port := fs.String("port", "", "serial port, found automatically if there is one Espressif USB device")

	var action func(c *host.Client) error
	var serve *serverOptions
	values := 0
	switch name {
	case "info":
		action = func(c *host.Client) error { return info(c, out) }
	case "freq", "bandwidth":
		values = 1
		action = func(c *host.Client) error {
			mhz, err := strconv.Atoi(fs.Arg(0))
			if err != nil {
				return fmt.Errorf("%q is not a whole number of MHz", fs.Arg(0))
			}
			if name == "freq" {
				return c.SetFrequency(mhz)
			}
			return c.SetBandwidth(mhz)
		}
	case "gain":
		values = 1
		action = func(c *host.Client) error { return setGain(c, fs.Arg(0)) }
	case "capture":
		var o captureOptions
		o.register(fs)
		action = func(c *host.Client) error { return o.run(c, out) }
	case "stream":
		var o streamOptions
		o.register(fs)
		action = func(c *host.Client) error { return o.run(c, out) }
	case "spectrum":
		var o spectrumOptions
		o.register(fs)
		action = func(c *host.Client) error { return o.run(c, out) }
	case "server":
		serve = new(serverOptions)
		serve.register(fs)
	default:
		return fmt.Errorf("unknown command %q, see tinysdr help", name)
	}

	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != values {
		return fmt.Errorf("%s needs %d value(s) after the flags, got %d", name, values, fs.NArg())
	}
	if serve != nil {
		// The server connects again when the receiver comes back.
		return serve.run(context.Background(), func() (*host.Client, error) { return connect(*port) }, out)
	}
	c, err := connect(*port)
	if err != nil {
		return err
	}
	defer c.Close()
	return action(c)
}

func connect(port string) (*host.Client, error) {
	if port == "" {
		var err error
		if port, err = findPort(); err != nil {
			return nil, err
		}
	}
	c, err := host.Open(port)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", port, err)
	}
	return c, nil
}

// espressifVID is the USB vendor of the ESP32 USB Serial/JTAG port.
const espressifVID = "303A"

func findPort() (string, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return "", err
	}
	var found []string
	for _, p := range ports {
		if p.IsUSB && p.VID == espressifVID {
			found = append(found, p.Name)
		}
	}
	switch len(found) {
	case 0:
		return "", errors.New("no Espressif USB device found, use -port")
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("more than one device found, use -port with one of %v", found)
}

func setGain(c *host.Client, value string) error {
	if value == "auto" {
		return c.SetGain(tinysdr.Gain{})
	}
	index, err := strconv.ParseUint(value, 10, 8)
	if err != nil {
		return fmt.Errorf("gain %q is not auto or an index", value)
	}
	return c.SetGain(tinysdr.Gain{Manual: true, Index: uint8(index)})
}

func info(c *host.Client, out io.Writer) error {
	i, err := c.Info()
	if err != nil {
		return err
	}
	l, err := c.Limits()
	if err != nil {
		return err
	}
	b, err := c.Build()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Receiver:    %s, protocol %d\n", i.Family, i.Protocol)
	fmt.Fprintf(out, "Firmware:    %s %s %s\n", b.Profile, b.Revision, b.Date)
	fmt.Fprintf(out, "Max samples: %d\n", i.MaxSamples)
	fmt.Fprintf(out, "Gain index:  %d to %d\n", l.Gain[0], l.Gain[1])
	if bw := l.Bandwidth; bw != nil {
		fmt.Fprintf(out, "Bandwidth:   %d to %d MHz, default %d\n", bw[0], bw[1], bw[3])
	}
	fmt.Fprintf(out, "Rate codes: ")
	for code := range tinysdr.Rate(math.MaxUint8) {
		if hz := code.Hz(); hz != 0 && slices.Contains(l.Rates, hz) {
			fmt.Fprintf(out, " %d=%g", code, float64(hz)/1e6)
		}
	}
	fmt.Fprintln(out, " MS/s")
	return nil
}
