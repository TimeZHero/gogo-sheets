package appbundle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	openerPath = "/usr/bin/open"

	warpApplication = "Warp.app"
	warpPlaceholder = "{{"
	// Warp reads the configuration when it handles the link, a moment after
	// open returns; the file is removed once it surely has.
	warpConfigurationLifetime = 10 * time.Second

	launcherName = "open.command"
)

var ErrUnsafeFilePath = errors.New("the spreadsheet path contains characters that cannot be passed on safely")

// Launcher opens spreadsheets in a terminal application. run starts a program
// and wait pauses; tests replace both.
type Launcher struct {
	BinaryPath   string
	TerminalPath string
	Home         string
	Logger       *slog.Logger

	run  func(ctx context.Context, program string, arguments ...string) error
	wait func(duration time.Duration)
}

func NewLauncher(logger *slog.Logger, binaryPath string, terminalPath string, home string) *Launcher {
	return &Launcher{
		BinaryPath:   binaryPath,
		TerminalPath: terminalPath,
		Home:         home,
		Logger:       logger,
		run: func(ctx context.Context, program string, arguments ...string) error {
			return exec.CommandContext(ctx, program, arguments...).Run()
		},
		wait: time.Sleep,
	}
}

// Launch opens the spreadsheet in a new tab or window of the terminal application.
func (launcher *Launcher) Launch(ctx context.Context, filePath string) error {
	filePath, err := filepath.Abs(filePath)
	if err != nil {
		return fmt.Errorf("locate the spreadsheet: %w", err)
	}
	for _, character := range filePath + launcher.BinaryPath {
		if unicode.IsControl(character) {
			return ErrUnsafeFilePath
		}
	}

	// Warp fills {{name}} placeholders in a tab configuration.
	isWarp := strings.EqualFold(filepath.Base(launcher.TerminalPath), warpApplication)
	if isWarp && !strings.Contains(filePath, warpPlaceholder) {
		launcher.Logger.Info("launching", "method", "warp tab configuration")

		return launcher.launchInWarp(ctx, filePath)
	}
	launcher.Logger.Info("launching", "method", "launcher script")

	return launcher.launchWithScript(ctx, filePath)
}

// launchWithScript hands the terminal application a throwaway shell script,
// which every terminal that opens .command files runs in a new window.
func (launcher *Launcher) launchWithScript(ctx context.Context, filePath string) error {
	// The folder is readable by this user only, so nothing else can swap the script.
	folder, err := os.MkdirTemp("", "gogo-sheets-")
	if err != nil {
		return fmt.Errorf("create the launcher: %w", err)
	}

	scriptPath := filepath.Join(folder, launcherName)
	if err := os.WriteFile(scriptPath, []byte(launcher.script(scriptPath, filePath)), 0o700); err != nil {
		_ = os.RemoveAll(folder)

		return fmt.Errorf("create the launcher: %w", err)
	}

	if err := launcher.run(ctx, openerPath, "-a", launcher.TerminalPath, scriptPath); err != nil {
		_ = os.RemoveAll(folder)

		return fmt.Errorf("open the terminal: %w", err)
	}

	return nil
}

// script removes itself and its folder, then becomes the viewer.
func (launcher *Launcher) script(scriptPath string, filePath string) string {
	return fmt.Sprintf("#!/bin/sh\n/bin/rm -f -- %s; /bin/rmdir -- %s\nexec %s -- %s\n",
		shellQuote(scriptPath), shellQuote(filepath.Dir(scriptPath)), shellQuote(launcher.BinaryPath), shellQuote(filePath))
}

// launchInWarp goes through a tab configuration, Warp's own way of opening a
// tab that runs a command: the tab joins the window already open and shows the
// command a person would type and the file name as its title, not the path of
// a launcher script.
func (launcher *Launcher) launchInWarp(ctx context.Context, filePath string) error {
	folder := filepath.Join(launcher.Home, ".warp", "tab_configs")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return fmt.Errorf("create the tab configuration: %w", err)
	}

	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Errorf("create the tab configuration: %w", err)
	}
	name := "gogo-sheets-" + hex.EncodeToString(suffix)
	configurationPath := filepath.Join(folder, name+".toml")

	configuration := warpConfiguration(name, filepath.Base(filePath), filepath.Dir(filePath), launcher.command(filePath))
	file, err := os.OpenFile(configurationPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create the tab configuration: %w", err)
	}
	defer os.Remove(configurationPath)
	if _, err := file.WriteString(configuration); err != nil {
		_ = file.Close()

		return fmt.Errorf("create the tab configuration: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("create the tab configuration: %w", err)
	}

	if err := launcher.run(ctx, openerPath, "-a", launcher.TerminalPath, "warp://tab_config/"+url.PathEscape(name)); err != nil {
		return fmt.Errorf("open the terminal: %w", err)
	}
	launcher.wait(warpConfigurationLifetime)

	return nil
}

// warpConfiguration is the tab configuration as TOML. Every value is written
// as a JSON string, which TOML reads as a basic string, so no file name can
// add keys or commands of its own.
func warpConfiguration(name string, title string, folder string, command string) string {
	quoted := func(text string) string {
		encoded, _ := json.Marshal(text)

		return string(encoded)
	}

	return fmt.Sprintf(`name = %s
title = %s

[[panes]]
id = "main"
type = "terminal"
directory = %s
commands = [%s]
`, quoted(name), quoted(title), quoted(folder), quoted(command))
}

// command is what the terminal window runs, written the way a person would
// type it in the spreadsheet's folder.
func (launcher *Launcher) command(filePath string) string {
	binary := shellQuote(launcher.BinaryPath)
	if relative, err := filepath.Rel(launcher.Home, launcher.BinaryPath); err == nil && launcher.Home != "" && isPlainWord(relative) && !strings.HasPrefix(relative, "..") {
		binary = "~/" + relative
	}

	// A bare name could be read as an option or as one of gogo-sheets' own commands.
	name := filepath.Base(filePath)
	if strings.HasPrefix(name, "-") || !strings.Contains(name, ".") {
		name = "./" + name
	}

	return binary + " " + shellQuote(name)
}

// isPlainWord reports text the shell reads as itself, unquoted.
func isPlainWord(text string) bool {
	if text == "" {
		return false
	}
	for _, character := range text {
		isLetter := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
		isDigit := character >= '0' && character <= '9'
		if !isLetter && !isDigit && !strings.ContainsRune("._/-+@%", character) {
			return false
		}
	}

	return true
}

// shellQuote makes text one word for the shell, quoting only when it has to.
func shellQuote(text string) string {
	if isPlainWord(text) {
		return text
	}

	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
