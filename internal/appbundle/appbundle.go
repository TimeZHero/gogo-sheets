// Package appbundle builds the macOS application that lets Finder open
// spreadsheets with gogo-sheets: a double-clicked file opens a window of the
// chosen terminal application running the viewer.
package appbundle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	BundleName       = "GogoSheets.app"
	BundleIdentifier = "io.github.timezhero.gogo-sheets"

	compilerPath = "/usr/bin/osacompile"
	plistPath    = "/usr/bin/plutil"
	signerPath   = "/usr/bin/codesign"
	registerPath = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

	documentTypes = `[{"CFBundleTypeName":"Excel spreadsheet","CFBundleTypeRole":"Viewer","LSHandlerRank":"Alternate","LSItemContentTypes":["org.openxmlformats.spreadsheetml.sheet"]}]`
)

var (
	ErrUnsupportedPlatform = errors.New("install is only available on macOS")
	ErrForeignBundle       = errors.New("an application that gogo-sheets did not create is already there")
	ErrUnsafeBinaryPath    = errors.New("the gogo-sheets binary path contains characters that cannot be embedded safely")
	ErrUnknownTerminal     = errors.New("no such terminal application")
)

const DefaultTerminal = "Terminal"

// terminalPrograms maps what a terminal puts in TERM_PROGRAM to its application name.
var terminalPrograms = map[string]string{
	"Apple_Terminal": DefaultTerminal,
	"WarpTerminal":   "Warp",
	"ghostty":        "Ghostty",
	"iTerm.app":      "iTerm",
}

// TerminalFor names the terminal application install was run from, or the
// system one when that cannot be told.
func TerminalFor(terminalProgram string) string {
	if name, known := terminalPrograms[terminalProgram]; known {
		return name
	}

	return DefaultTerminal
}

// FindTerminal resolves an application name, or a path to an .app, to the
// application's path. roots are the folders applications are installed in.
func FindTerminal(name string, roots []string) (string, error) {
	candidates := []string{name}
	if !filepath.IsAbs(name) {
		// A name is looked up in the application folders only, never as a relative path.
		if strings.ContainsRune(name, filepath.Separator) {
			return "", fmt.Errorf("%w: %s", ErrUnknownTerminal, name)
		}
		candidates = nil
		for _, root := range roots {
			candidates = append(candidates, filepath.Join(root, strings.TrimSuffix(name, ".app")+".app"))
		}
	}

	for _, candidate := range candidates {
		if information, err := os.Stat(candidate); err == nil && information.IsDir() && strings.HasSuffix(candidate, ".app") {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("%w: %s", ErrUnknownTerminal, name)
}

// ApplicationRoots are the folders macOS applications are installed in.
func ApplicationRoots(home string) []string {
	return []string{filepath.Join(home, "Applications"), "/Applications", "/System/Applications/Utilities", "/System/Applications"}
}

// Script is the AppleScript the application runs. Finder hands the opened
// files to "on open"; each one is passed to "gogo-sheets launch", which opens
// it in a window of the terminal application. The script itself stays this
// small so that everything worth testing is Go.
func Script(binaryPath string, terminalPath string) (string, error) {
	for _, character := range binaryPath + terminalPath {
		if unicode.IsControl(character) {
			return "", ErrUnsafeBinaryPath
		}
	}

	// Paths reach the shell only through "quoted form of", which escapes them.
	// The launch runs in the background so Finder is not kept waiting.
	return fmt.Sprintf(`on open spreadsheets
	repeat with spreadsheet in spreadsheets
		do shell script quoted form of %s & " launch " & quoted form of %s & " " & quoted form of POSIX path of spreadsheet & " > /dev/null 2>&1 &"
	end repeat
end open

on run
	display dialog "Double-click an .xlsx file, or drop one on this icon, to open it in gogo-sheets." buttons {"OK"} default button "OK"
end run
`, appleScriptString(binaryPath), appleScriptString(terminalPath)), nil
}

func appleScriptString(text string) string {
	escaped := strings.ReplaceAll(text, `\`, `\\`)

	return `"` + strings.ReplaceAll(escaped, `"`, `\"`) + `"`
}

// Install creates the application inside directory and returns its path. An
// application created by an earlier run is replaced; anything else is left alone.
func Install(ctx context.Context, logger *slog.Logger, operatingSystem string, binaryPath string, terminalPath string, directory string) (string, error) {
	if operatingSystem != "darwin" {
		return "", ErrUnsupportedPlatform
	}

	script, err := Script(binaryPath, terminalPath)
	if err != nil {
		return "", err
	}

	bundlePath := filepath.Join(directory, BundleName)
	informationPath := filepath.Join(bundlePath, "Contents", "Info.plist")
	logger.Info("installing application", "replacing", exists(bundlePath))

	if exists(bundlePath) {
		identifier, err := exec.CommandContext(ctx, plistPath, "-extract", "CFBundleIdentifier", "raw", informationPath).Output()
		if err != nil || strings.TrimSpace(string(identifier)) != BundleIdentifier {
			return "", fmt.Errorf("%w: %s", ErrForeignBundle, bundlePath)
		}
		if err := os.RemoveAll(bundlePath); err != nil {
			return "", fmt.Errorf("remove the previous application: %w", err)
		}
	}

	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", directory, err)
	}

	scriptFile, err := os.CreateTemp("", "gogo-sheets-*.applescript")
	if err != nil {
		return "", fmt.Errorf("create the script: %w", err)
	}
	defer os.Remove(scriptFile.Name())
	if _, err := scriptFile.WriteString(script); err != nil {
		return "", fmt.Errorf("write the script: %w", err)
	}
	if err := scriptFile.Close(); err != nil {
		return "", fmt.Errorf("write the script: %w", err)
	}

	steps := []struct {
		name      string
		program   string
		arguments []string
	}{
		{"compile the application", compilerPath, []string{"-o", bundlePath, scriptFile.Name()}},
		{"set the identifier", plistPath, []string{"-replace", "CFBundleIdentifier", "-string", BundleIdentifier, informationPath}},
		{"declare the spreadsheet type", plistPath, []string{"-replace", "CFBundleDocumentTypes", "-json", documentTypes, informationPath}},
		{"keep the application out of the Dock", plistPath, []string{"-replace", "LSUIElement", "-bool", "true", informationPath}},
		// Editing Info.plist breaks the signature the compiler made; macOS refuses to launch the app without a valid one.
		{"sign the application", signerPath, []string{"--force", "--deep", "--sign", "-", bundlePath}},
		{"register the application", registerPath, []string{"-f", bundlePath}},
	}

	for _, step := range steps {
		output, err := exec.CommandContext(ctx, step.program, step.arguments...).CombinedOutput()
		if err != nil {
			logger.Error("installation step failed", "step", step.name, "error", err)

			return "", fmt.Errorf("%s: %w: %s", step.name, err, strings.TrimSpace(string(output)))
		}
		logger.Info("installation step done", "step", step.name)
	}

	return bundlePath, nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)

	return err == nil
}
