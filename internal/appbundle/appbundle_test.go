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
	script, err := Script(`/Users/sam/My "Tools"\bin/gogo-sheets`, `/Applications/My "Term".app`)
	if err != nil {
		test.Fatal(err)
	}

	if !strings.Contains(script, `quoted form of "/Users/sam/My \"Tools\"\\bin/gogo-sheets" & " -- " & quoted form of POSIX path of spreadsheet`) {
		test.Errorf("binary path is not escaped:\n%s", script)
	}
	if !strings.Contains(script, `/usr/bin/open -a " & quoted form of "/Applications/My \"Term\".app" & " " & quoted form of launcher`) {
		test.Errorf("terminal path is not escaped:\n%s", script)
	}
}

func TestTerminalIsTheOneInstallRanIn(test *testing.T) {
	for program, expected := range map[string]string{"WarpTerminal": "Warp", "ghostty": "Ghostty", "Apple_Terminal": "Terminal", "": "Terminal", "vscode": "Terminal"} {
		if got := TerminalFor(program); got != expected {
			test.Errorf("TerminalFor(%q) = %q, want %q", program, got, expected)
		}
	}
}

func TestFindTerminalLooksInTheApplicationFolders(test *testing.T) {
	root := test.TempDir()
	installed := filepath.Join(root, "second", "Warp.app")
	if err := os.MkdirAll(installed, 0o755); err != nil {
		test.Fatal(err)
	}
	roots := []string{filepath.Join(root, "first"), filepath.Join(root, "second")}

	for _, name := range []string{"Warp", "Warp.app", installed} {
		if found, err := FindTerminal(name, roots); err != nil || found != installed {
			test.Errorf("FindTerminal(%q) = %q, %v", name, found, err)
		}
	}
	for _, name := range []string{"Nope", filepath.Join(root, "second"), "../second/Warp"} {
		if _, err := FindTerminal(name, roots[:1]); !errors.Is(err, ErrUnknownTerminal) {
			test.Errorf("FindTerminal(%q): err = %v", name, err)
		}
	}
}

func TestScriptRejectsControlCharacters(test *testing.T) {
	if _, err := Script("/tmp/gogo-sheets\"\nend open\ndo shell script \"id", "/Applications/Warp.app"); !errors.Is(err, ErrUnsafeBinaryPath) {
		test.Errorf("err = %v", err)
	}
}

func TestInstallIsRefusedOutsideMacOS(test *testing.T) {
	_, err := Install(context.Background(), slog.New(slog.DiscardHandler), "linux", "/usr/local/bin/gogo-sheets", "/System/Applications/Utilities/Terminal.app", test.TempDir())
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

	bundlePath, err := Install(context.Background(), logger, runtime.GOOS, "/usr/local/bin/gogo-sheets", "/System/Applications/Utilities/Terminal.app", directory)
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

	if _, err := Install(context.Background(), logger, runtime.GOOS, "/usr/local/bin/gogo-sheets", "/System/Applications/Utilities/Terminal.app", directory); err != nil {
		test.Errorf("reinstalling over our own bundle: %v", err)
	}

	foreign := filepath.Join(test.TempDir(), BundleName)
	if err := os.MkdirAll(filepath.Join(foreign, "Contents"), 0o755); err != nil {
		test.Fatal(err)
	}
	if _, err := Install(context.Background(), logger, runtime.GOOS, "/usr/local/bin/gogo-sheets", "/System/Applications/Utilities/Terminal.app", filepath.Dir(foreign)); !errors.Is(err, ErrForeignBundle) {
		test.Errorf("a bundle we did not create must be left alone: %v", err)
	}
}
