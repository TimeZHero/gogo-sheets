package terminal

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

type EventKind int

const (
	EventKey EventKind = iota + 1
	EventMouse
	EventPaste
)

type Key int

const (
	KeyRune Key = iota + 1
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyTab
	KeyBackTab
	KeyEnter
	KeyEscape
	KeyInterrupt
	KeyBackspace
	KeyDelete
	KeyEditCell
)

type MouseAction int

const (
	MousePress MouseAction = iota + 1
	MouseRelease
	MouseDrag
	MouseWheelUp
	MouseWheelDown
	MouseWheelLeft
	MouseWheelRight
)

const (
	MouseButtonLeft  = 0
	MouseButtonRight = 2
)

type Event struct {
	Kind    EventKind
	Key     Key
	Rune    rune
	Shift   bool
	Alt     bool
	Control bool

	Mouse  MouseAction
	Button int
	Column int
	Row    int

	// Text is what was pasted, for EventPaste.
	Text string
}

const (
	escape                = 0x1b
	controlC              = 0x03
	backspace             = 0x08
	deleteCharacter       = 0x7f
	lastControlLetter     = 0x1a
	maximumSequenceLength = 64
	maximumPasteBytes     = 1 << 20

	// Bracketed paste: the terminal wraps pasted text in these markers, so it
	// is never mistaken for typed keys.
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"

	mouseButtonMask  = 0b11
	mouseShiftBit    = 4
	mouseAltBit      = 8
	mouseControlBit  = 16
	mouseMotionBit   = 32
	mouseWheelBit    = 64
	modifierShiftBit = 1
	modifierAltBit   = 2
	modifierCtrlBit  = 4
)

// ParseEvent decodes the first event in pending. consumed is how many bytes to
// drop; zero means the event is incomplete and more input is needed. recognised
// is false for input that is dropped without producing an event.
func ParseEvent(pending []byte) (event Event, consumed int, recognised bool) {
	if len(pending) == 0 {
		return Event{}, 0, false
	}

	switch first := pending[0]; {
	case first == escape:
		return parseEscape(pending)
	case first == controlC:
		return Event{Kind: EventKey, Key: KeyInterrupt}, 1, true
	case first == backspace || first == deleteCharacter:
		return Event{Kind: EventKey, Key: KeyBackspace}, 1, true
	case first == '\r' || first == '\n':
		return Event{Kind: EventKey, Key: KeyEnter}, 1, true
	case first == '\t':
		return Event{Kind: EventKey, Key: KeyTab}, 1, true
	case first >= 1 && first <= lastControlLetter:
		return Event{Kind: EventKey, Key: KeyRune, Rune: rune('a' + first - 1), Control: true}, 1, true
	case first < 0x20:
		return Event{}, 1, false
	}

	if !utf8.FullRune(pending) {
		return Event{}, 0, false
	}
	character, size := utf8.DecodeRune(pending)
	if character == utf8.RuneError {
		return Event{}, size, false
	}

	return Event{Kind: EventKey, Key: KeyRune, Rune: character}, size, true
}

func parseEscape(pending []byte) (Event, int, bool) {
	// A lone escape is the Escape key: terminals send a whole sequence in one write.
	if len(pending) == 1 {
		return Event{Kind: EventKey, Key: KeyEscape}, 1, true
	}

	switch pending[1] {
	case '[':
		return parseControlSequence(pending)
	case 'O':
		if len(pending) < 3 {
			return Event{}, 0, false
		}
		if pending[2] == 'Q' {
			return Event{Kind: EventKey, Key: KeyEditCell}, 3, true
		}
		key, known := finalByteKeys[pending[2]]

		return Event{Kind: EventKey, Key: key}, 3, known
	}

	return Event{Kind: EventKey, Key: KeyEscape}, 1, true
}

var finalByteKeys = map[byte]Key{
	'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd, 'Z': KeyBackTab,
}

// 12 is F2, the key spreadsheets use to edit a cell.
var tildeKeys = map[int]Key{1: KeyHome, 7: KeyHome, 4: KeyEnd, 8: KeyEnd, 5: KeyPageUp, 6: KeyPageDown, 3: KeyDelete, 12: KeyEditCell}

func parsePaste(pending []byte) (Event, int, bool) {
	end := bytes.Index(pending, []byte(pasteEnd))
	if end < 0 {
		if len(pending) > maximumPasteBytes {
			return Event{}, len(pending), false
		}

		return Event{}, 0, false
	}

	return Event{Kind: EventPaste, Text: string(pending[len(pasteStart):end])}, end + len(pasteEnd), true
}

func parseControlSequence(pending []byte) (Event, int, bool) {
	if bytes.HasPrefix(pending, []byte(pasteStart)) {
		return parsePaste(pending)
	}

	finalOffset := -1
	for offset := 2; offset < len(pending); offset++ {
		if pending[offset] >= 0x40 && pending[offset] <= 0x7e {
			finalOffset = offset
			break
		}
	}
	if finalOffset < 0 {
		if len(pending) > maximumSequenceLength {
			return Event{}, len(pending), false
		}

		return Event{}, 0, false
	}

	consumed := finalOffset + 1
	final := pending[finalOffset]
	body := string(pending[2:finalOffset])

	if mouseBody, isMouse := strings.CutPrefix(body, "<"); isMouse {
		event, valid := parseMouse(mouseBody, final)

		return event, consumed, valid
	}

	parameters := parseParameters(body)
	event := Event{Kind: EventKey}
	if len(parameters) >= 2 {
		modifiers := parameters[1] - 1
		event.Shift = modifiers&modifierShiftBit != 0
		event.Alt = modifiers&modifierAltBit != 0
		event.Control = modifiers&modifierCtrlBit != 0
	}

	if final == '~' && len(parameters) >= 1 {
		key, known := tildeKeys[parameters[0]]
		event.Key = key

		return event, consumed, known
	}

	key, known := finalByteKeys[final]
	event.Key = key
	if key == KeyBackTab {
		event.Shift = true
	}

	return event, consumed, known
}

func parseParameters(body string) []int {
	if body == "" {
		return nil
	}

	var parameters []int
	for _, field := range strings.Split(body, ";") {
		value, err := strconv.Atoi(field)
		if err != nil {
			return nil
		}
		parameters = append(parameters, value)
	}

	return parameters
}

// parseMouse reads the SGR mouse report "<buttons;column;row" ending in M (press
// or motion) or m (release).
func parseMouse(body string, final byte) (Event, bool) {
	parameters := parseParameters(body)
	if len(parameters) != 3 || (final != 'M' && final != 'm') {
		return Event{}, false
	}

	buttons := parameters[0]
	event := Event{
		Kind:    EventMouse,
		Button:  buttons & mouseButtonMask,
		Column:  parameters[1] - 1,
		Row:     parameters[2] - 1,
		Shift:   buttons&mouseShiftBit != 0,
		Alt:     buttons&mouseAltBit != 0,
		Control: buttons&mouseControlBit != 0,
	}

	switch {
	case buttons&mouseWheelBit != 0:
		event.Mouse = []MouseAction{MouseWheelUp, MouseWheelDown, MouseWheelLeft, MouseWheelRight}[event.Button]
	case final == 'm':
		event.Mouse = MouseRelease
	case buttons&mouseMotionBit != 0:
		event.Mouse = MouseDrag
	default:
		event.Mouse = MousePress
	}

	return event, true
}
