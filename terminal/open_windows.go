package terminal

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// console joins the two devices that Windows has in place of /dev/tty.
type console struct {
	in  *os.File
	out *os.File
}

func (c console) Read(p []byte) (n int, err error) {
	return c.in.Read(p)
}

func (c console) Write(p []byte) (n int, err error) {
	return c.out.Write(p)
}

func (c console) Close() error {
	return errors.Join(c.in.Close(), c.out.Close())
}

// Open opens the console of the current process for reading and writing, even
// when the standard streams are redirected.
// It fails when the process has no console.
func Open() (io.ReadWriteCloser, error) {
	// Microsoft recommends read and write access for both devices.
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("failed to open the console for input: %s", err.Error())
	}

	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0600)
	if err != nil {
		_ = in.Close()

		return nil, fmt.Errorf("failed to open the console for output: %s", err.Error())
	}

	return console{in: in, out: out}, nil
}
