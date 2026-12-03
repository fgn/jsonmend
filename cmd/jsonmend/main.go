// Command jsonmend validates and repairs malformed JSON-like input from files or stdin.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/fgn/jsonmend"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("jsonmend", flag.ContinueOnError)
	fs.SetOutput(stderr)

	extract := fs.Bool("extract", false, "extract and repair the first JSON value or fenced block from surrounding text")
	escapeControl := fs.Bool("escape-control", false, "escape raw control characters in U+0000..U+001F as \\u00xx")
	maxDepth := fs.Int("max-depth", jsonmend.DefaultMaxDepth, "maximum nesting depth")
	check := fs.Bool("check", false, "validate input as strict RFC 8259 JSON and exit 0 if valid or 1 if invalid")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		_, _ = fmt.Fprintln(stderr, "usage: jsonmend [flags] [file]")
		return 2
	}

	data, err := readInput(fs.Args(), stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "jsonmend: %v\n", err)
		return 1
	}

	opts := jsonmend.Options{
		MaxDepth:           *maxDepth,
		ExtractJSON:        *extract,
		EscapeControlChars: *escapeControl,
	}

	if *check {
		if opts.Valid(data) {
			return 0
		}
		return 1
	}

	repaired, err := opts.RepairBytes(data)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "jsonmend: %v\n", err)
		return 1
	}
	if _, err := stdout.Write(repaired); err != nil {
		_, _ = fmt.Fprintf(stderr, "jsonmend: %v\n", err)
		return 1
	}
	return 0
}

func readInput(args []string, stdin io.Reader) ([]byte, error) {
	if len(args) == 0 || args[0] == "-" {
		return io.ReadAll(stdin)
	}
	//nolint:gosec // CLI explicitly reads a user-provided file path
	return os.ReadFile(args[0])
}
