package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/pkg/browser"

	"github.com/satoseino/cli-toolkit/markdown"
	"github.com/satoseino/cli-toolkit/version"
)

var (
	logger = log.New(os.Stderr, "toolkit-show-md: ", 0)

	showVersion bool

	helpMsg = `Usage: %s [flags] <PATH>

Convert Markdown file to GitHub style HTML and display HTML in the default browser.

Arguments:
  <PATH>    Path to the Markdown file to convert.

Flags:
  -version
        Print the version and exit.
`
)

func main() {
	var stat os.FileInfo

	var err error

	flag.BoolVar(&showVersion, "version", false, "Print the version and exit.")

	flag.Usage = func() {
		_, _ = fmt.Fprintf(flag.CommandLine.Output(), helpMsg, os.Args[0])
	}

	flag.Parse()

	if showVersion {
		_, _ = fmt.Fprintln(flag.CommandLine.Output(), version.String())

		return
	}

	args := flag.Args()
	if len(args) != 1 {
		logger.Fatalln("Exactly one argument is permitted and it is <PATH>.")
	}

	inpath := filepath.Clean(args[0])

	if stat, err = os.Stat(inpath); os.IsNotExist(err) || stat.IsDir() {
		logger.Fatalf("The input path %q doesn't exist or is a directory.", inpath)
	}

	mdContents, err := os.ReadFile(filepath.Clean(inpath))
	if err != nil {
		logger.Fatalf("Failed to read the contents of the input file at %q: %s", inpath, err)
	}

	out, err := markdown.Render(mdContents)
	if err != nil {
		logger.Fatalf("%s", err)
	}

	err = browser.OpenReader(bytes.NewReader(out))
	if err != nil {
		logger.Fatalf("Failed to open rendered HTML in default browser: %s", err)
	}
}
