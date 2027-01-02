// Package host controls a receiver over the esp-sdr serial protocol.
package host

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/protocol"
	"go.bug.st/serial"
)

const (
	readTimeout = 500 * time.Millisecond
	syncTimeout = 10 * time.Second
	baudTimeout = 1500 * time.Millisecond
)

// baudRates are the speeds to try. USB devices ignore them, tinysdr uses the first
// on a UART, and esp-sdr the second.
var baudRates = [...]int{1_000_000, 2_000_000}

var (
	ErrTimeout  = errors.New("host: no reply from the receiver")
	ErrChecksum = errors.New("host: capture has a bad CRC")
	ErrReply    = errors.New("host: unexpected reply")
)

// DeviceError is an ERR reply from the receiver.
type DeviceError string

func (e DeviceError) Error() string { return "host: receiver error " + string(e) }

// Info is the INFO reply.
type Info struct {
	Family     string
	Protocol   int
	Mode       string
	MaxSamples int
}

// Client talks to one receiver. It is not safe for concurrent use.
// Call Sync after an error other than DeviceError, to drop old data.
type Client struct {
	rw io.ReadWriter
	r  *bufio.Reader
}

// New returns a Client that uses rw. Reads from rw should time out.
func New(rw io.ReadWriter) *Client {
	return &Client{rw: rw, r: bufio.NewReaderSize(rw, 1<<16)}
}

// timeoutPort turns the empty read of a serial timeout into an error.
type timeoutPort struct{ serial.Port }

func (p timeoutPort) Read(b []byte) (int, error) {
	n, err := p.Port.Read(b)
	if n == 0 && err == nil && len(b) > 0 {
		err = ErrTimeout
	}
	return n, err
}

// Open opens a serial port and waits for the receiver to answer.
func Open(port string) (*Client, error) {
	p, err := serial.Open(port, &serial.Mode{BaudRate: baudRates[0]})
	if err != nil {
		return nil, err
	}
	if err := p.SetReadTimeout(readTimeout); err != nil {
		p.Close()
		return nil, err
	}
	c := New(timeoutPort{p})
	for start, i := time.Now(), 0; time.Since(start) < syncTimeout; i++ {
		// Changing the speed does not reset the board, opening the port can.
		if err = p.SetMode(&serial.Mode{BaudRate: baudRates[i%len(baudRates)]}); err != nil {
			break
		}
		if err = c.sync(baudTimeout); !errors.Is(err, ErrTimeout) {
			break
		}
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return c, nil
}

// Close closes the connection if it can be closed.
func (c *Client) Close() error {
	if cl, ok := c.rw.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}

// Sync drops old data and waits until the receiver answers. The board may be
// starting, so it tries for up to 10 seconds.
func (c *Client) Sync() error { return c.sync(syncTimeout) }

func (c *Client) sync(timeout time.Duration) error {
	for start := time.Now(); time.Since(start) < timeout; {
		want := fmt.Sprintf("SYNC %08x", rand.Uint32())
		// The first newline ends any partial command.
		if _, err := io.WriteString(c.rw, "\n"+want+"\n"); err != nil {
			return err
		}
		for time.Since(start) < timeout {
			line, err := c.readLine()
			if errors.Is(err, ErrTimeout) {
				break
			}
			if err != nil {
				return err
			}
			if strings.HasSuffix(line, want) {
				return nil
			}
		}
	}
	return ErrTimeout
}

// Info returns the receiver family and capture length.
func (c *Client) Info() (Info, error) {
	var i Info
	rest, err := c.query("INFO", "")
	if err != nil {
		return i, err
	}
	if _, err := fmt.Sscanf(rest, "%s %d %s %d", &i.Family, &i.Protocol, &i.Mode, &i.MaxSamples); err != nil {
		return i, fmt.Errorf("%w: %q", ErrReply, rest)
	}
	return i, nil
}

// Limits returns the settings that the receiver accepts.
func (c *Client) Limits() (protocol.Limits, error) {
	var l protocol.Limits
	return l, c.queryJSON("LIMITS?", "LIMITS ", &l)
}

// Caps returns the names of the features that the receiver has, such as SPEC and IQS.
func (c *Client) Caps() ([]string, error) {
	rest, err := c.query("CAPS", "CAPS")
	return strings.Fields(rest), err
}

// Range returns the lowest and highest frequency in MHz that SetFrequency accepts.
func (c *Client) Range() (low, high int, err error) {
	rest, err := c.query("RANGE?", "RANGE ")
	if err != nil {
		return 0, 0, err
	}
	if _, err := fmt.Sscanf(rest, "%d %d", &low, &high); err != nil {
		return 0, 0, fmt.Errorf("%w: %q", ErrReply, rest)
	}
	return low, high, nil
}

// Build returns the firmware version.
func (c *Client) Build() (protocol.Build, error) {
	var b protocol.Build
	return b, c.queryJSON("VERSION?", "VERSION ", &b)
}

// SetFrequency tunes the receiver.
func (c *Client) SetFrequency(mhz int) error {
	return c.set("FREQ " + strconv.Itoa(mhz))
}

// SetBandwidth sets the analog bandwidth. Zero selects the widest setting.
func (c *Client) SetBandwidth(mhz int) error {
	return c.set("BANDWIDTH " + strconv.Itoa(mhz))
}

// SetGain selects hardware AGC or a fixed gain index.
func (c *Client) SetGain(g tinysdr.Gain) error {
	if !g.Manual {
		return c.set("GAIN HARDWARE")
	}
	return c.set("GAIN MANUAL " + strconv.Itoa(int(g.Index)))
}

// Capture records n samples, scaled to -1..1. Bits is the size of one sample
// on the wire, protocol.Bits16, Bits20 or Bits32.
func (c *Client) Capture(n int, rate tinysdr.Rate, bits int) ([]complex64, error) {
	var name string
	switch bits {
	case protocol.Bits16:
		name = "CAP16"
	case protocol.Bits20:
		name = "CAP20"
	case protocol.Bits32:
		name = "CAP"
	default:
		return nil, fmt.Errorf("host: %d bits per sample not supported", bits)
	}
	rest, err := c.query(fmt.Sprintf("%s %d %d", name, n, rate), "DATA ")
	if err != nil {
		return nil, err
	}
	var count, us int
	var crc uint32
	if _, err := fmt.Sscanf(rest, "%d %x %d", &count, &crc, &us); err != nil || count != n {
		return nil, fmt.Errorf("%w: %q", ErrReply, rest)
	}
	payload := make([]byte, protocol.Size(n, bits))
	if _, err := io.ReadFull(c.r, payload); err != nil {
		return nil, err
	}
	if protocol.Checksum(payload) != crc {
		return nil, ErrChecksum
	}
	samples := make([]complex64, n)
	protocol.Unpack(samples, payload, bits)
	return samples, nil
}

func (c *Client) set(command string) error {
	rest, err := c.query(command, "OK")
	if err == nil && rest != "" {
		return fmt.Errorf("%w: %q", ErrReply, "OK"+rest)
	}
	return err
}

func (c *Client) queryJSON(command, prefix string, v any) error {
	rest, err := c.query(command, prefix)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(rest), v); err != nil {
		return fmt.Errorf("%w: %v", ErrReply, err)
	}
	return nil
}

// query sends a command and returns the reply without prefix.
func (c *Client) query(command, prefix string) (string, error) {
	if _, err := io.WriteString(c.rw, command+"\n"); err != nil {
		return "", err
	}
	line, err := c.readLine()
	if err != nil {
		return "", err
	}
	if e, ok := strings.CutPrefix(line, "ERR"); ok {
		return "", DeviceError(strings.TrimSpace(e))
	}
	rest, ok := strings.CutPrefix(line, prefix)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrReply, line)
	}
	return rest, nil
}

func (c *Client) readLine() (string, error) {
	line, err := c.r.ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err
}
