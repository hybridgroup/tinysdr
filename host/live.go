package host

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// UntilStopped is a Duration without an end. Return ErrStop to end it.
const UntilStopped time.Duration = -1

// ErrStop ends SpectrumFrames or Stream when the receive function returns it.
// They then return no error, and the Client is ready for the next command.
var ErrStop = errors.New("host: stop")

// milliseconds returns the duration for a command, where 0 has no end.
func milliseconds(d time.Duration) (int64, error) {
	if d == UntilStopped {
		return 0, nil
	}
	if d < time.Millisecond {
		return 0, fmt.Errorf("host: duration %v is too short", d)
	}
	return d.Milliseconds(), nil
}

// stopper asks the receiver to end a command that sends frames.
type stopper struct{ sent chan error }

func (s *stopper) active() bool { return s.sent != nil }

// check sends the stop request if err is ErrStop. It returns other errors.
func (s *stopper) check(c *Client, err error) error {
	if !errors.Is(err, ErrStop) {
		return err
	}
	// The receiver may only read this after its current frame, so keep reading.
	s.sent = make(chan error, 1)
	go func() {
		_, err := io.WriteString(c.rw, "\n")
		s.sent <- err
	}()
	return nil
}

// finish reads the last line of a command that sends frames.
func (c *Client) finish(name, what string, stop *stopper) error {
	end, err := c.readLine()
	if err != nil {
		return err
	}
	if stop.active() {
		if err := <-stop.sent; err != nil {
			return err
		}
	}
	fields := strings.Fields(end)
	if len(fields) != 13 || fields[0] != name {
		return fmt.Errorf("%w: %q", ErrReply, end)
	}
	if fields[1] != "0" {
		return DeviceError(what + " status " + fields[1])
	}
	return nil
}
