package terminal

import (
	"errors"
	"fmt"
	"os"
	"sync"
)

const (
	// Alternate screen, hidden cursor, mouse reporting with drags, bracketed paste.
	enterScreen = "\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1002h\x1b[?1006h\x1b[?2004h"
	leaveScreen = "\x1b[?2004l\x1b[?1006l\x1b[?1002l\x1b[?1000l\x1b[?25h\x1b[?1049l"

	// Synchronised output makes the terminal show a frame in one go; terminals
	// without it ignore the markers.
	beginFrame = "\x1b[?2026h"
	endFrame   = "\x1b[?2026l"

	// The window title is saved before it is set and put back on the way out;
	// terminals without a title stack ignore both.
	saveTitle    = "\x1b[22;0t"
	restoreTitle = "\x1b[23;0t"
	setTitle     = "\x1b]0;%s\x1b\\"

	pendingEventLimit = 256
	readBufferSize    = 1024
)

var ErrNotInteractive = errors.New("gogo-sheets needs an interactive terminal")

// Session owns the terminal while the viewer runs: raw input, the alternate
// screen and mouse reporting. Close puts everything back.
type Session struct {
	input   *os.File
	output  *os.File
	mode    ColorMode
	restore func()
	events  chan Event
	resized chan os.Signal
	closing sync.Once
}

func Open(input *os.File, output *os.File, mode ColorMode) (*Session, error) {
	restore, err := enableRawMode(input)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotInteractive, err)
	}

	session := &Session{
		input:   input,
		output:  output,
		mode:    mode,
		restore: restore,
		events:  make(chan Event, pendingEventLimit),
		resized: make(chan os.Signal, 1),
	}

	if _, _, err := session.Size(); err != nil {
		restore()

		return nil, fmt.Errorf("%w: %w", ErrNotInteractive, err)
	}

	notifyResize(session.resized)
	_, _ = output.WriteString(saveTitle + enterScreen)
	go session.readEvents()

	return session, nil
}

func (session *Session) Close() {
	session.closing.Do(func() {
		_, _ = session.output.WriteString(leaveScreen + restoreTitle)
		session.restore()
	})
}

// SetTitle names the terminal window or tab. The title is sanitised: it holds
// a file name, and an unescaped control character would end the sequence and
// let the rest be read as commands.
func (session *Session) SetTitle(title string) {
	_, _ = session.output.WriteString(TitleSequence(title))
}

func TitleSequence(title string) string {
	return fmt.Sprintf(setTitle, Sanitize(title))
}

func (session *Session) Events() <-chan Event {
	return session.events
}

func (session *Session) Resized() <-chan os.Signal {
	return session.resized
}

func (session *Session) Size() (width int, height int, err error) {
	return terminalSize(session.output)
}

func (session *Session) Draw(frame *Frame) error {
	painted := append([]byte(beginFrame), frame.Encode(session.mode)...)
	_, err := session.output.Write(append(painted, endFrame...))

	return err
}

// readEvents runs in its own goroutine because reading the terminal blocks.
func (session *Session) readEvents() {
	defer close(session.events)

	buffer := make([]byte, readBufferSize)
	var pending []byte

	for {
		count, err := session.input.Read(buffer)
		if err != nil {
			return
		}
		pending = append(pending, buffer[:count]...)

		for len(pending) > 0 {
			event, consumed, recognised := ParseEvent(pending)
			if consumed == 0 {
				break
			}
			pending = pending[consumed:]
			if recognised {
				session.events <- event
			}
		}
	}
}

// DetectColorMode uses 24-bit colour when the terminal announces it and the
// 256-colour palette otherwise.
func DetectColorMode(colorTerm string) ColorMode {
	if colorTerm == "truecolor" || colorTerm == "24bit" {
		return ColorTrue
	}

	return Color256
}
