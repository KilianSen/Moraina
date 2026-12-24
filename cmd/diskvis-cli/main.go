// Command diskvis-cli is the command-line companion of DiskVis: it scans a
// directory and prints where the space went as a table, JSON or CSV, and it
// benchmarks the scanner.
//
//	diskvis-cli scan --depth 2 --top 10 C:\Users
//	diskvis-cli scan --json --files 20 /home > report.json
//	diskvis-cli bench /usr
//	ssh nas diskvis-cli scan --snapshot - /data > nas.diskvis  (open it in DiskVis)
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
	"runtime/debug"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

// currentVersion is version, or for builds without -X (go install, go
// build in a git checkout) the module version Go recorded in the binary.
func currentVersion() string {
	bi, ok := debug.ReadBuildInfo()
	return resolveVersion(version, bi, ok)
}

func resolveVersion(v string, bi *debug.BuildInfo, ok bool) string {
	if v != "dev" || !ok || bi == nil {
		return v
	}
	if mv := bi.Main.Version; mv != "" && mv != "(devel)" {
		return mv
	}
	return v
}

// Exit codes.
const (
	exitOK          = 0
	exitError       = 1
	exitUsage       = 2
	exitInterrupted = 130 // 128 + SIGINT, as shells report it
	// exitClosedPipe: the program reading the output stopped (head,
	// Select-Object -First). On Unix SIGPIPE ends the process with this
	// status; Windows reports the closed pipe as a write error instead.
	exitClosedPipe = 141 // 128 + SIGPIPE
)

// usageError is a mistake in the command line; it exits with exitUsage.
type usageError struct {
	msg string
	cmd string // the subcommand whose -h to suggest, if any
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
	// After the first Ctrl-C, restore the default handling so a second one
	// kills a scan that does not stop.
	go stopWhenDone(ctx, stop)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// stopWhenDone calls stop once ctx is done.
func stopWhenDone(ctx context.Context, stop context.CancelFunc) {
	<-ctx.Done()
	stop()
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
		_, err = fmt.Fprintln(stdout, "diskvis-cli", currentVersion())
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
	case closedPipe(err):
		return exitClosedPipe
	case errors.Is(err, errInterrupted):
		_, _ = fmt.Fprintln(stderr, "diskvis-cli: interrupted")
		return exitInterrupted
	case errors.As(err, &ue):
		help := "diskvis-cli -h"
		if ue.cmd != "" {
			help = "diskvis-cli " + ue.cmd + " -h"
		}
		_, _ = fmt.Fprintf(stderr, "diskvis-cli: %v\nRun %q for help.\n", err, help)
		return exitUsage
	default:
		_, _ = fmt.Fprintln(stderr, "diskvis-cli:", err)
		return exitError
	}
}

// command is the flag set of a subcommand.
type command struct {
	fs       *flag.FlagSet
	name     string
	synopsis string
	// stdout gets the usage -h asks for (as "diskvis-cli -h" prints it).
	stdout io.Writer
}

// newCommand returns a flag set that reports errors instead of exiting.
func newCommand(name, synopsis string, stdout io.Writer) *command {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	// Errors are reported in one line by run, and -h prints the usage, so
	// the flag package itself prints nothing.
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return &command{fs: fs, name: name, synopsis: synopsis, stdout: stdout}
}

func (c *command) usage() {
	c.fs.SetOutput(c.stdout)
	defer c.fs.SetOutput(io.Discard)
	_, _ = fmt.Fprintf(c.stdout, "Usage: diskvis-cli %s\n\nFlags:\n", c.synopsis)
	c.fs.PrintDefaults()
}

// parse parses flags and at most one positional path, which may come
// before, between or after the flags. The path defaults to ".".
func (c *command) parse(args []string) (string, error) {
	var paths []string
	for {
		if err := c.fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				c.usage()
				return "", err
			}
			return "", &usageError{msg: err.Error(), cmd: c.name}
		}
		rest := c.fs.Args()
		if len(rest) < len(args) && args[len(args)-len(rest)-1] == "--" {
			// After "--" everything is a path, even if it starts with "-".
			paths = append(paths, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		paths = append(paths, rest[0])
		args = rest[1:]
	}
	switch len(paths) {
	case 0:
		return ".", nil
	case 1:
		return paths[0], nil
	default:
		return "", &usageError{msg: fmt.Sprintf("expected one path, got %d", len(paths)), cmd: c.name}
	}
}
