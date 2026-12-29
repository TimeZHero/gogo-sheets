package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/TimeZHero/gogo-sheets/internal/appbundle"
	"github.com/TimeZHero/gogo-sheets/internal/sample"
	"github.com/TimeZHero/gogo-sheets/internal/terminal"
	"github.com/TimeZHero/gogo-sheets/internal/viewer"
	"github.com/TimeZHero/gogo-sheets/internal/workbook"
)

// Set at build time with -ldflags "-X main.version=1.2.3".
var version = "dev"

const (
	exitFailure = 1
	exitUsage   = 2

	maximumLogBytes = 1 << 20
	runIDBytes      = 4

	usage = `gogo-sheets opens and edits Excel spreadsheets in the terminal.

Usage:
  gogo-sheets [options] <file.xlsx>   open a spreadsheet
  gogo-sheets install [terminal]      create GogoSheets.app so Finder can open spreadsheets with gogo-sheets (macOS);
                                      terminal is the application to open them in, such as Warp or Ghostty
                                      (default: the one this command runs in)
  gogo-sheets sample <file.xlsx>      write a demonstration spreadsheet
  gogo-sheets launch <app> <file>     open a spreadsheet in a terminal app (what GogoSheets.app runs)
  gogo-sheets version                 print the version

Options:
`
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(arguments []string, errorOutput io.Writer) int {
	flags := flag.NewFlagSet("gogo-sheets", flag.ContinueOnError)
	flags.SetOutput(errorOutput)
	logPath := flags.String("log", "", "write the log to this file (default: gogo-sheets/gogo-sheets.log in the user cache folder)")
	colors := flags.String("colors", "auto", "colour depth: auto, truecolor or 256")
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), usage)
		flags.PrintDefaults()
	}

	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}

		return exitUsage
	}

	logger, closeLog := openLog(*logPath)
	defer closeLog()

	var err error
	switch command := flags.Arg(0); {
	case command == "":
		flags.Usage()

		return exitUsage
	case command == "version" && flags.NArg() == 1:
		fmt.Println(version)
	case command == "install" && flags.NArg() <= 2:
		err = installApp(logger, flags.Arg(1))
	case command == "launch" && flags.NArg() == 3:
		err = launch(logger, flags.Arg(1), flags.Arg(2))
	case command == "sample" && flags.NArg() == 2:
		err = writeSample(flags.Arg(1))
	case flags.NArg() == 1:
		err = view(logger, command, *colors, errorOutput)
	default:
		flags.Usage()

		return exitUsage
	}

	if err != nil {
		logger.Error("command failed", "error", err)
		report(errorOutput, err.Error())

		return exitFailure
	}

	return 0
}

// report prints a message that may quote a file name or file content, so it is
// sanitised like everything else that reaches the terminal.
func report(errorOutput io.Writer, message string) {
	fmt.Fprintln(errorOutput, "gogo-sheets:", terminal.Sanitize(message))
}

func view(logger *slog.Logger, filePath string, colors string, errorOutput io.Writer) error {
	mode, err := colorMode(colors)
	if err != nil {
		return err
	}

	// The file name and cell contents stay out of the log: both can be personal.
	started := time.Now()
	logger.Info("opening workbook", "extension", strings.ToLower(filepath.Ext(filePath)))

	book, err := workbook.Open(filePath)
	if err != nil {
		return fmt.Errorf("cannot open %s: %w", filePath, err)
	}
	logger.Info("workbook loaded",
		"sheets", len(book.Sheets), "cells", book.CellCount(), "warnings", len(book.Warnings),
		"duration", time.Since(started).Round(time.Millisecond).String())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	session, err := terminal.Open(os.Stdin, os.Stdout, mode)
	if err != nil {
		return err
	}
	// The terminal must be restored on every way out, panics included.
	defer session.Close()
	session.SetTitle(filepath.Base(filePath) + " · gogo-sheets")

	err = viewer.New(book, filepath.Base(filePath), logger).Run(ctx, session)
	session.Close()

	for _, warning := range book.Warnings {
		logger.Warn("workbook warning", "warning", warning)
		report(errorOutput, warning)
	}

	return err
}

func colorMode(colors string) (terminal.ColorMode, error) {
	switch colors {
	case "auto":
		return terminal.DetectColorMode(os.Getenv("COLORTERM")), nil
	case "truecolor":
		return terminal.ColorTrue, nil
	case "256":
		return terminal.Color256, nil
	}

	return 0, fmt.Errorf("unknown -colors value %q: use auto, truecolor or 256", colors)
}

func installApp(logger *slog.Logger, terminalName string) error {
	binaryPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate the gogo-sheets binary: %w", err)
	}
	if binaryPath, err = filepath.EvalSymlinks(binaryPath); err != nil {
		return fmt.Errorf("locate the gogo-sheets binary: %w", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("locate the home folder: %w", err)
	}

	if terminalName == "" {
		terminalName = appbundle.TerminalFor(os.Getenv("TERM_PROGRAM"))
	}
	terminalPath, err := appbundle.FindTerminal(terminalName, appbundle.ApplicationRoots(home))
	if err != nil && runtime.GOOS == "darwin" {
		return err
	}

	bundlePath, err := appbundle.Install(context.Background(), logger, runtime.GOOS, binaryPath, terminalPath, filepath.Join(home, "Applications"))
	if err != nil {
		return err
	}

	fmt.Printf(`Created %s
Spreadsheets will open in %s. For another terminal: gogo-sheets install <name>

To open spreadsheets with a double-click:
  1. In Finder, select any .xlsx file and press Cmd+I.
  2. Under "Open with", choose GogoSheets, then click "Change All".

Run "gogo-sheets install" again if you move the gogo-sheets binary.
`, bundlePath, strings.TrimSuffix(filepath.Base(terminalPath), ".app"))

	return nil
}

// launch is what GogoSheets.app runs for each spreadsheet it is given.
func launch(logger *slog.Logger, terminalPath string, filePath string) error {
	binaryPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate the gogo-sheets binary: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("locate the home folder: %w", err)
	}

	err = appbundle.NewLauncher(logger, binaryPath, terminalPath, home).Launch(context.Background(), filePath)
	if err != nil {
		logger.Error("launch failed", "error", launchErrorKind(err))
	}

	return err
}

// launchErrorKind names a failure without the paths its message carries.
func launchErrorKind(err error) string {
	if errors.Is(err, appbundle.ErrUnsafeFilePath) {
		return "unsafe path"
	}

	return "launch failed"
}

func writeSample(filePath string) error {
	file, err := os.OpenFile(filePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("create the sample: %w", err)
	}

	if err := sample.Write(file); err != nil {
		_ = file.Close()

		return err
	}

	return file.Close()
}

// openLog never fails the command: without a writable log file, logging is dropped.
func openLog(logPath string) (*slog.Logger, func()) {
	discard := slog.New(slog.DiscardHandler)

	if logPath == "" {
		cacheDirectory, err := os.UserCacheDir()
		if err != nil {
			return discard, func() {}
		}
		logPath = filepath.Join(cacheDirectory, "gogo-sheets", "gogo-sheets.log")
		if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
			return discard, func() {}
		}
	}

	if information, err := os.Stat(logPath); err == nil && information.Size() > maximumLogBytes {
		_ = os.Truncate(logPath, 0)
	}

	file, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return discard, func() {}
	}

	return slog.New(slog.NewTextHandler(file, nil)).With("run", runID()), func() { _ = file.Close() }
}

// runID ties together the log lines of one run.
func runID() string {
	identifier := make([]byte, runIDBytes)
	if _, err := io.ReadFull(rand.Reader, identifier); err != nil {
		return "unknown"
	}

	return hex.EncodeToString(identifier)
}
