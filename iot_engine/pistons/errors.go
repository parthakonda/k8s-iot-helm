package pistons

import (
	"errors"
	"fmt"
	"net"
	"os"
)

// DeviceError means the device could not be reached or answered with a
// failure. The API reports it as 502, or 504 when it was a timeout.
type DeviceError struct {
	Device  string
	Timeout bool
	Err     error
}

func (e *DeviceError) Error() string {
	return fmt.Sprintf("device %q: %v", e.Device, e.Err)
}

func (e *DeviceError) Unwrap() error { return e.Err }

func deviceError(device Device, err error) error {
	return &DeviceError{Device: device.Name, Timeout: isTimeout(err), Err: err}
}

// CallError means the call itself cannot be carried out: an address out of
// range, an unknown kind, a column that does not exist. The API reports it
// as 422.
type CallError struct {
	Message string
}

func (e *CallError) Error() string { return e.Message }

func callErrorf(format string, args ...interface{}) error {
	return &CallError{Message: fmt.Sprintf(format, args...)}
}

// NotFoundError means the thing addressed does not exist (a database row).
// The API reports it as 404.
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string { return e.Message }

func isTimeout(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
