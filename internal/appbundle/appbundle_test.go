package appbundle

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestScriptEmbedsTheBinaryPathAsOneString(test *testing.T) {
	script, err := Script(`/Users/sam/My "Tools"\bin/gogo-sheets`)
	if err != nil {
		test.Fatal(err)
	}

	if !strings.Contains(script, `quoted form of "/Users/sam/My \"Tools\"\\bin/gogo-sheets" & " -- " & quoted form of POSIX path of spreadsheet`) {
		test.Errorf("binary path is not escaped:\n%s", script)
	}
}

func TestScriptRejectsControlCharacters(test *testing.T) {
	if _, err := Script("/tmp/gogo-sheets\"\nend open\ndo shell script \"id"); !errors.Is(err, ErrUnsafeBinaryPath) {
		test.Errorf("err = %v", err)
	}
}

func TestInstallIsRefusedOutsideMacOS(test *testing.T) {
	_, err := Install(context.Background(), slog.New(slog.DiscardHandler), "linux", "/usr/local/bin/gogo-sheets", test.TempDir())
	if !errors.Is(err, ErrUnsupportedPlatform) {
		test.Errorf("err = %v", err)
	}
}

// Builds a real bundle, so it only runs on macOS when asked for:
// GOGO_SHEETS_BUNDLE_TEST=1 go test ./internal/appbundle/
func TestInstallBuildsASignedBundleForSpreadsheets(test *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("GOGO_SHEETS_BUNDLE_TEST") == "" {
		test.Skip("set GOGO_SHEETS_BUNDLE_TEST=1 on macOS to build a real bundle")
	}

	logger := slog.New(slog.DiscardHandler)
	directory := test.TempDir()

	bundlePath, err := Install(context.Background(), logger, runtime.GOOS, "/usr/local/bin/gogo-sheets", directory)
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { _ = exec.Command(registerPath, "-u", bundlePath).Run() })

	informationPath := filepath.Join(bundlePath, "Contents", "Info.plist")
	for key, expected := range map[string]string{
		"CFBundleIdentifier":                           BundleIdentifier,
		"CFBundleDocumentTypes.0.LSItemContentTypes.0": "org.openxmlformats.spreadsheetml.sheet",
	} {
		value, err := exec.Command(plistPath, "-extract", key, "raw", informationPath).Output()
		if err != nil || strings.TrimSpace(string(value)) != expected {
			test.Errorf("%s = %q (%v)", key, value, err)
		}
	}

	if output, err := exec.Command(signerPath, "--verify", "--deep", bundlePath).CombinedOutput(); err != nil {
		test.Errorf("signature is not valid: %s", output)
	}

	if _, err := Install(context.Background(), logger, runtime.GOOS, "/usr/local/bin/gogo-sheets", directory); err != nil {
		test.Errorf("reinstalling over our own bundle: %v", err)
	}

	foreign := filepath.Join(test.TempDir(), BundleName)
	if err := os.MkdirAll(filepath.Join(foreign, "Contents"), 0o755); err != nil {
		test.Fatal(err)
	}
	if _, err := Install(context.Background(), logger, runtime.GOOS, "/usr/local/bin/gogo-sheets", filepath.Dir(foreign)); !errors.Is(err, ErrForeignBundle) {
		test.Errorf("a bundle we did not create must be left alone: %v", err)
	}
}
