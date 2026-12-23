// Command diskvis-cli is the command-line companion of DiskVis: it scans a
// directory and prints where the space went as a table, JSON or CSV, and it
// benchmarks the scanner.
//
//	diskvis-cli scan --depth 2 --top 10 C:\Users
//	diskvis-cli scan --json --files 20 /home > report.json
//	diskvis-cli bench /usr
//
// It is a separate binary because the GUI is linked as a Windows GUI
// program, which cannot write to a console.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

// Exit codes.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// usageError is a mistake in the command line; it exits with exitUsage.
type usageError struct {
	msg     string
	printed bool // the flag package has already reported it
}

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

const usageText = `diskvis-cli - see what takes up space on your disks

Usage:
  diskvis-cli scan [flags] [path]    scan a directory and print a report
  diskvis-cli bench [flags] [path]   time a scan and the GUI's queries
  diskvis-cli version                print the version

Run "diskvis-cli <command> -h" for the flags of a command.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run executes the command line args and returns the exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usageText)
		return exitUsage
	}
	var err error
	switch args[0] {
	case "scan":
		err = runScan(ctx, args[1:], stdout, stderr)
	case "bench":
		err = runBench(ctx, args[1:], stdout, stderr)
	case "version", "--version", "-version", "-v":
		_, err = fmt.Fprintln(stdout, "diskvis-cli", version)
	case "help", "--help", "-help", "-h":
		_, err = fmt.Fprint(stdout, usageText)
	default:
		err = usagef("unknown command %q", args[0])
	}
	var ue *usageError
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, flag.ErrHelp):
		return exitOK
	case errors.As(err, &ue):
		if !ue.printed {
			_, _ = fmt.Fprintf(stderr, "diskvis-cli: %v\nRun \"diskvis-cli -h\" for help.\n", err)
		}
		return exitUsage
	default:
		_, _ = fmt.Fprintln(stderr, "diskvis-cli:", err)
		return exitError
	}
}

// parseArgs parses flags and at most one positional path, which may come
// before, between or after the flags. The path defaults to ".".
func parseArgs(fs *flag.FlagSet, args []string) (string, error) {
	var paths []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return "", err
			}
			return "", &usageError{msg: err.Error(), printed: true}
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		paths = append(paths, args[0])
		args = args[1:]
	}
	switch len(paths) {
	case 0:
		return ".", nil
	case 1:
		return paths[0], nil
	default:
		return "", usagef("expected one path, got %d", len(paths))
	}
}

// newFlagSet returns a flag set that reports errors instead of exiting.
func newFlagSet(name, synopsis string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stderr, "Usage: diskvis-cli %s\n\nFlags:\n", synopsis)
		fs.PrintDefaults()
	}
	return fs
}
