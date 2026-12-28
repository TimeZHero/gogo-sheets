package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runQuietly(test *testing.T, arguments ...string) (exitCode int, errorOutput string) {
	test.Helper()

	var captured bytes.Buffer
	logPath := filepath.Join(test.TempDir(), "gogo-sheets.log")
	exitCode = run(append([]string{"-log", logPath}, arguments...), &captured)

	return exitCode, captured.String()
}

func TestErrorsNeverCarryControlCharactersFromAFileName(test *testing.T) {
	exitCode, errorOutput := runQuietly(test, filepath.Join(test.TempDir(), "evil\x1b]0;owned\x07\u009b2J.xlsx"))

	if exitCode != exitFailure {
		test.Errorf("exit code = %d", exitCode)
	}
	if strings.ContainsAny(errorOutput[:len(errorOutput)-1], "\x1b\x07\n") || strings.Contains(errorOutput, "\u009b") {
		test.Errorf("error output carries control characters: %q", errorOutput)
	}
	if !strings.Contains(errorOutput, "gogo-sheets: cannot open") {
		test.Errorf("error output = %q", errorOutput)
	}
}

func TestOtherFilesAreRejected(test *testing.T) {
	notWorkbook := filepath.Join(test.TempDir(), "notes.xlsx")
	if err := os.WriteFile(notWorkbook, []byte("plain text"), 0o600); err != nil {
		test.Fatal(err)
	}

	if exitCode, errorOutput := runQuietly(test, notWorkbook); exitCode != exitFailure || !strings.Contains(errorOutput, "not an .xlsx workbook") {
		test.Errorf("exit code = %d, output = %q", exitCode, errorOutput)
	}
}

func TestSampleIsAReadableWorkbookAndIsNeverOverwritten(test *testing.T) {
	samplePath := filepath.Join(test.TempDir(), "sample.xlsx")

	if exitCode, errorOutput := runQuietly(test, "sample", samplePath); exitCode != 0 {
		test.Fatalf("exit code = %d, output = %q", exitCode, errorOutput)
	}
	if exitCode, _ := runQuietly(test, "sample", samplePath); exitCode != exitFailure {
		test.Error("an existing file must not be overwritten")
	}

	// Without a terminal the workbook loads and the viewer then refuses to start.
	if exitCode, errorOutput := runQuietly(test, samplePath); exitCode != exitFailure || !strings.Contains(errorOutput, "interactive terminal") {
		test.Errorf("exit code = %d, output = %q", exitCode, errorOutput)
	}
}

func TestUsage(test *testing.T) {
	if exitCode, errorOutput := runQuietly(test); exitCode != exitUsage || !strings.Contains(errorOutput, "Usage:") {
		test.Errorf("exit code = %d, output = %q", exitCode, errorOutput)
	}
	if exitCode, _ := runQuietly(test, "-colors", "many", "book.xlsx"); exitCode != exitFailure {
		test.Errorf("exit code = %d", exitCode)
	}
}
