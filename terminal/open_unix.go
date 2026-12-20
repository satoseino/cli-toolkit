//go:build !windows

package terminal

import (
	"fmt"
	"io"
	"os"
)

// Open opens the controlling terminal of the current process for reading and
// writing, even when the standard streams are redirected.
// It fails when the process has no controlling terminal.
func Open() (io.ReadWriteCloser, error) {
	device, err := os.OpenFile("/dev/tty", os.O_RDWR|os.O_SYNC, 0600)
	if err != nil {
		return nil, fmt.Errorf("failed to open the terminal: %s", err.Error())
	}

	return device, nil
}
