package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"unicode/utf16"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// keyInputRecord is the Win32 INPUT_RECORD holding a KEY_EVENT_RECORD.
type keyInputRecord struct {
	eventType       uint16
	_               uint16
	keyDown         int32
	repeatCount     uint16
	virtualKeyCode  uint16
	virtualScanCode uint16
	unicodeChar     uint16
	controlKeyState uint32
}

const (
	childEnv         = "TOOLKIT_TEST_CONSOLE_CHILD"
	createNewConsole = 0x00000010
	keyEvent         = 0x0001
)

// typeKeys puts key presses into the console's input buffer.
func typeKeys(t *testing.T, text string) {
	t.Helper()

	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0600)
	require.NoError(t, err)

	defer func() { _ = in.Close() }()

	records := make([]keyInputRecord, 0, len(text))

	for _, char := range utf16.Encode([]rune(text)) {
		// The virtual key codes of digits and Enter equal their ASCII codes.
		records = append(records, keyInputRecord{
			eventType: keyEvent, keyDown: 1, repeatCount: 1, virtualKeyCode: char, unicodeChar: char,
		})
	}

	var written uint32

	ok, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("WriteConsoleInputW").Call(
		in.Fd(), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&written)))
	require.NotZero(t, ok, "WriteConsoleInputW failed: %s", err)
	require.EqualValues(t, len(records), written)
}

// TestOpen runs itself in a new console with redirected standard streams, which
// is how the AWS CLI runs a credential process.
func TestOpen(t *testing.T) {
	if os.Getenv(childEnv) != "" {
		device, err := Open()
		require.NoError(t, err)

		defer func() { _ = device.Close() }()

		_, err = device.Write([]byte("MFA code: "))
		require.NoError(t, err)

		typeKeys(t, "123456\r")

		buf := make([]byte, 256)

		n, err := device.Read(buf)
		require.NoError(t, err)

		_, err = fmt.Fprintf(os.Stdout, "read %q\n", buf[:n])
		require.NoError(t, err)

		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestOpen$", "-test.timeout=30s")

	cmd.Env = append(os.Environ(), childEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNewConsole}

	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "child output: %s", output)

	assert.Contains(t, string(output), `read "123456\r\n"`)
	assert.NotContains(t, string(output), "MFA code", "the prompt should go to the console, not to the standard streams")
}
