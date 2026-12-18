package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/satoseino/cli-toolkit/version"
)

const (
	portEnvVar  = "TOOLKIT_SERVE_MD_PORT"
	rootsEnvVar = "TOOLKIT_SERVE_MD_ROOTS"

	defaultPort = "18090"
)

var (
	logger = log.New(os.Stderr, "toolkit-serve-md: ", 0)

	port string

	showVersion bool

	helpMsg = `Usage: %s [flags]

Serve Markdown files as GitHub style HTML pages on 127.0.0.1, until terminated.

The URL path is the absolute path of the file, e.g.
http://localhost:18090/home/me/docs/spec.md. An open page reloads itself when
its file changes.

Flags:
  -port <PORT>
        Port to listen on, from 1 to 65535. Takes precedence over
        TOOLKIT_SERVE_MD_PORT. Defaults to 18090 if neither is set.
  -version
        Print the version and exit.

Environment variables:
  TOOLKIT_SERVE_MD_ROOTS
        Required. Absolute paths of the folders to serve, separated by ":".
        Only .md files inside these folders are served. "~" is not expanded.
        Folders that do not exist are skipped with a warning.
  TOOLKIT_SERVE_MD_PORT
        Port to listen on if -port is not given.

The settings are read once at startup. Restart the server to apply changes.
`
)

// portFromEnv returns the port setting to use when -port is not given.
func portFromEnv() string {
	if value := os.Getenv(portEnvVar); value != "" {
		return value
	}

	return defaultPort
}

// parsePort validates a port setting.
func parsePort(value string) (int, error) {
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 || number > 65535 {
		return 0, fmt.Errorf("invalid port %q: -port or %s must be an integer from 1 to 65535", value, portEnvVar)
	}

	return number, nil
}

// parseRoots parses the value of TOOLKIT_SERVE_MD_ROOTS to resolved folder
// paths. It logs a warning for each folder that it skips.
func parseRoots(value string, logger *log.Logger) ([]string, error) {
	segments := slices.DeleteFunc(strings.Split(value, ":"), func(s string) bool { return s == "" })
	if len(segments) == 0 {
		return nil, fmt.Errorf("%s must be set to at least one absolute folder path", rootsEnvVar)
	}

	for _, segment := range segments {
		if !filepath.IsAbs(segment) {
			return nil, fmt.Errorf("%s contains %q, which is not an absolute path", rootsEnvVar, segment)
		}
	}

	var roots []string

	for _, segment := range segments {
		root, err := resolveRoot(segment)
		if err != nil {
			logger.Printf("warning: skipping %q in %s: %s", segment, rootsEnvVar, err)

			continue
		}

		roots = append(roots, root)
	}

	if len(roots) == 0 {
		return nil, fmt.Errorf("%s contains no usable folder", rootsEnvVar)
	}

	return roots, nil
}

// resolveRoot resolves the symlinks in path and checks that it is a folder.
func resolveRoot(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}

	stat, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}

	if !stat.IsDir() {
		return "", errors.New("not a folder")
	}

	return resolved, nil
}

// newServer returns a server that listens on the loopback interface only. Its
// timeouts keep dead connections from piling up over a long run.
func newServer(port int, handler http.Handler, logger *log.Logger) *http.Server {
	return &http.Server{
		Addr:              net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          logger,
	}
}

func main() {
	flag.StringVar(&port, "port", portFromEnv(), "Port to listen on.")
	flag.BoolVar(&showVersion, "version", false, "Print the version and exit.")

	flag.Usage = func() {
		_, _ = fmt.Fprintf(flag.CommandLine.Output(), helpMsg, os.Args[0])
	}

	flag.Parse()

	if showVersion {
		_, _ = fmt.Fprintln(flag.CommandLine.Output(), version.String())

		return
	}

	if flag.NArg() > 0 {
		logger.Fatalf("No positional arguments are permitted, got %q.", flag.Args())
	}

	portNumber, err := parsePort(port)
	if err != nil {
		logger.Fatalf("%s", err)
	}

	roots, err := parseRoots(os.Getenv(rootsEnvVar), logger)
	if err != nil {
		logger.Fatalf("%s", err)
	}

	server := newServer(portNumber, &handler{roots: roots, logger: logger}, logger)

	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		logger.Fatalf("Failed to listen: %s", err)
	}

	logger.Printf("Serving Markdown files on http://%s from %s", server.Addr, strings.Join(roots, ", "))

	logger.Fatal(server.Serve(listener))
}
