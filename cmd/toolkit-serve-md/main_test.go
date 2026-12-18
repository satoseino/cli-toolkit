package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runMainEnvVar makes the test binary behave as toolkit-serve-md, so that tests
// can check exit codes and the real listener.
const runMainEnvVar = "TOOLKIT_SERVE_MD_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnvVar) != "" {
		main()
		os.Exit(0)
	}

	os.Exit(m.Run())
}

// command returns toolkit-serve-md with only the given environment variables.
func command(t *testing.T, env []string, args ...string) *exec.Cmd {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)

	cmd := exec.CommandContext(ctx, os.Args[0], args...)

	cmd.Env = append([]string{runMainEnvVar + "=1"}, env...)

	return cmd
}

func freePort(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	defer func() { _ = listener.Close() }()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)

	return port
}

func TestCommandServes(t *testing.T) {
	tr := newTree(t)
	path := tr.write("docs/a.md", fixture(t, "document.md"))
	roots := rootsEnvVar + "=" + tr.path("missing") + ":" + tr.path("docs")
	flagPort, envPort := freePort(t), freePort(t)

	cases := []struct {
		name string
		port string
		env  []string
		args []string
	}{
		{name: "port from the environment", port: envPort, env: []string{portEnvVar + "=" + envPort}},
		{name: "flag takes precedence", port: flagPort, env: []string{portEnvVar + "=invalid"}, args: []string{"-port", flagPort}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := command(t, append(tc.env, roots), tc.args...)

			stderr, err := cmd.StderrPipe()
			require.NoError(t, err)
			require.NoError(t, cmd.Start())

			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})

			lines := bufio.NewScanner(stderr)

			require.True(t, lines.Scan())
			assert.Contains(t, lines.Text(), "warning: skipping")
			assert.Contains(t, lines.Text(), tr.path("missing"))

			require.True(t, lines.Scan())
			assert.Contains(t, lines.Text(), "http://127.0.0.1:"+tc.port)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:"+tc.port+path, nil)
			require.NoError(t, err)

			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			assert.Equal(t, http.StatusOK, resp.StatusCode)
		})
	}
}

func TestCommandExits(t *testing.T) {
	roots := rootsEnvVar + "=" + t.TempDir()

	cases := []struct {
		name   string
		stderr string
		env    []string
		args   []string
		code   int
	}{
		{name: "help documents the roots", args: []string{"-h"}, stderr: rootsEnvVar},
		{name: "help documents the port", args: []string{"-h"}, stderr: portEnvVar},
		{name: "version", args: []string{"-version"}, stderr: "\n"},
		{name: "version with invalid settings", args: []string{"-version", "-port", "x"}, stderr: "\n"},
		{name: "roots unset", stderr: rootsEnvVar, code: 1},
		{name: "relative root", env: []string{rootsEnvVar + "=/:~/docs"}, stderr: `"~/docs"`, code: 1},
		{name: "invalid port flag", env: []string{roots}, args: []string{"-port", "0"}, stderr: `invalid port "0"`, code: 1},
		{name: "invalid port variable", env: []string{roots, portEnvVar + "=http"}, stderr: `invalid port "http"`, code: 1},
		{name: "positional argument", env: []string{roots}, args: []string{"a.md"}, stderr: "positional", code: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer

			cmd := command(t, tc.env, tc.args...)
			cmd.Stderr = &stderr

			if err := cmd.Run(); err != nil {
				var exitErr *exec.ExitError

				require.ErrorAs(t, err, &exitErr)
			}

			assert.Equal(t, tc.code, cmd.ProcessState.ExitCode())
			assert.Contains(t, stderr.String(), tc.stderr)
		})
	}
}

func TestPort(t *testing.T) {
	t.Setenv(portEnvVar, "")
	assert.Equal(t, "18090", portFromEnv())

	t.Setenv(portEnvVar, "8080")
	assert.Equal(t, "8080", portFromEnv())

	for _, valid := range []int{1, 18090, 65535} {
		got, err := parsePort(strconv.Itoa(valid))
		require.NoError(t, err)
		assert.Equal(t, valid, got)
	}

	for _, invalid := range []string{"", "0", "-1", "65536", "80.5", "http", " 80"} {
		_, err := parsePort(invalid)
		assert.Error(t, err, "%q", invalid)
	}
}

func TestParseRoots(t *testing.T) {
	tr := newTree(t)
	tr.write("docs/a.md", "a")
	tr.symlink("docs", "link")

	t.Run("resolves symlinks and skips unusable folders", func(t *testing.T) {
		var logs bytes.Buffer

		value := strings.Join([]string{"", tr.path("link"), "", tr.path("missing"), tr.path("docs/a.md"), ""}, ":")

		roots, err := parseRoots(value, log.New(&logs, "", 0))
		require.NoError(t, err)
		assert.Equal(t, []string{tr.path("docs")}, roots)
		assert.Equal(t, 2, strings.Count(logs.String(), "warning: skipping"))
	})

	for name, value := range map[string]string{
		"unset":               "",
		"only empty segments": "::",
		"relative":            tr.path("docs") + ":docs",
		"unexpanded home":     "~/docs",
		"no folder left":      tr.path("missing"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseRoots(value, log.New(io.Discard, "", 0))
			assert.ErrorContains(t, err, rootsEnvVar)
		})
	}
}

func TestNewServerListensOnLoopbackOnly(t *testing.T) {
	server := newServer(18090, http.NotFoundHandler(), log.New(io.Discard, "", 0))

	assert.Equal(t, "127.0.0.1:18090", server.Addr)
	assert.Positive(t, server.ReadHeaderTimeout)
	assert.Positive(t, server.WriteTimeout)
	assert.Positive(t, server.IdleTimeout)
}
