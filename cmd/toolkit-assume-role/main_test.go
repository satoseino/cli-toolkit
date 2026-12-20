package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const runMainEnv = "TOOLKIT_ASSUME_ROLE_TEST_RUN_MAIN"

// TestMain lets the test binary run itself as toolkit-assume-role.
func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) != "" {
		main()

		return
	}

	os.Exit(m.Run())
}

func TestNoTerminal(t *testing.T) {
	var stdout, stderr bytes.Buffer

	cmd := exec.Command(os.Args[0], "-mfa-serial=serial", "-profile=profile", "role-arn")

	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	cmd.SysProcAttr = withoutTerminal()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	var exitErr *exec.ExitError

	require.True(t, errors.As(err, &exitErr), "should exit with an error, got %v", err)
	assert.Equal(t, 1, exitErr.ExitCode())
	assert.Empty(t, stdout.String(), "stdout carries only credentials")
	assert.Contains(t, stderr.String(), "toolkit-assume-role: failed to open the ")
}
